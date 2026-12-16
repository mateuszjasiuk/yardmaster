package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/repo"
	"github.com/mateuszjasiuk/yardmaster/internal/review"
)

// sessionReadsEvery is how often the overview counts again what is left to
// read of each session's branch. It runs only local git, so it can be often.
const sessionReadsEvery = 15 * time.Second

// readsTarget is one session's branch to count: its worktree, its branch, and
// the bases to try after the review's own, best first (origin's default
// branch is tried last).
type readsTarget struct {
	path   string
	branch string
	bases  []string
}

// sessionReadsMsg carries the counts by worktree path, and why a session has
// none, also by worktree path.
type sessionReadsMsg struct {
	feature  string
	counts   map[string]review.Counts
	problems map[string]string
}

// startSessionReads counts, off the UI loop, what is left to read of each
// session of the feature on the overview. It does nothing while a count runs,
// or when the last one is younger than sessionReadsEvery unless forced (r).
func (m Model) startSessionReads(now time.Time, force bool) (Model, tea.Cmd) {
	if m.sessionReadsRunning {
		return m, nil
	}
	feature := m.overviewFeature()
	// Another feature on screen counts at once, not after the old one's wait.
	if !force && feature == m.sessionReadsFeature && now.Sub(m.sessionReadsAt) < sessionReadsEvery {
		return m, nil
	}
	targets := m.readsTargets(feature)
	if len(targets) == 0 {
		return m, nil
	}

	m.sessionReadsRunning, m.sessionReadsAt, m.sessionReadsFeature = true, now, feature

	return m, func() tea.Msg { return countSessionReads(feature, targets) }
}

// handleSessionReads keeps a count.
func (m Model) handleSessionReads(msg sessionReadsMsg) (tea.Model, tea.Cmd) {
	m.sessionReadsRunning = false
	m.sessionReads, m.sessionReadsProblems = msg.counts, msg.problems

	return m, nil
}

// hasCodeToRead reports whether session's branch has files not read in nvim
// yet: never ticked, or changed since.
func hasCodeToRead(session ctl.WorktreeInfo) bool {
	return session.ToRead != nil && session.ToRead.Unread() > 0
}

// toReadMark is how much of session's branch is left to read, for its line:
// yellow while code is left, green once all is read, "" before the first
// count or when the branch changes nothing.
func toReadMark(session ctl.WorktreeInfo) string {
	if session.ToRead == nil {
		return ""
	}
	text := ctl.ToReadText(*session.ToRead)
	if text == "" {
		return ""
	}
	if hasCodeToRead(session) {
		return dirtyStyle.Render(text)
	}

	return liveStyle.Render(text)
}

// readsTargets are the sessions of feature key that are on a branch. Each is
// compared with its open PR's base when known, as nvim's review view does,
// else with the base ym tracks the worktree against (dev in a repo that
// branches from dev).
func (m Model) readsTargets(key string) []readsTarget {
	if key == "" {
		return nil
	}
	overview, err := m.featureOverview(key)
	if err != nil {
		return nil
	}

	var targets []readsTarget
	for _, session := range overview.Sessions {
		if session.Branch == "" || session.Path == "" {
			continue
		}
		targets = append(targets, readsTarget{path: session.Path, branch: session.Branch, bases: m.sessionBases(key, session)})
	}

	return targets
}

// sessionBases are the bases to compare session's branch with, best first:
// its open PR's base, then the branch ym tracks the worktree against, on
// origin and then locally. For example ["origin/sch-1101-api",
// "origin/dev", "dev"].
func (m Model) sessionBases(feature string, session ctl.WorktreeInfo) []string {
	var bases []string
	for _, pr := range m.featureBoards[feature].prs {
		if pr.Branch == session.Branch && pr.State == "OPEN" && pr.Base != "" {
			bases = append(bases, "origin/"+pr.Base)
		}
	}
	if session.Base != "" {
		bases = append(bases, "origin/"+session.Base, session.Base)
	}

	return bases
}

// countSessionReads counts each target of feature; one that fails leaves only
// its own count out, with its problem. It runs git, so it stays off the UI
// loop.
func countSessionReads(feature string, targets []readsTarget) sessionReadsMsg {
	msg := sessionReadsMsg{feature: feature, counts: map[string]review.Counts{}, problems: map[string]string{}}
	stateDir, err := review.StateDir()
	if err != nil {
		for _, target := range targets {
			msg.problems[target.path] = "nvim reads: " + err.Error()
		}
		return msg
	}

	for _, target := range targets {
		counts, err := countBranch(stateDir, target)
		if err != nil {
			msg.problems[target.path] = fmt.Sprintf("nvim reads of %s: %s", target.branch, err)
			continue
		}
		msg.counts[target.path] = counts
	}

	return msg
}

// countBranch compares the files target's branch changes with its ticks. A
// branch never opened in the review view has no ticks: all its files are
// still to read.
func countBranch(stateDir string, target readsTarget) (review.Counts, error) {
	commonDir, err := gitCommonDir(target.path)
	if err != nil {
		return review.Counts{}, err
	}
	ticks, _, err := review.ReadTicks(review.TicksFile(stateDir, commonDir, target.branch))
	if err != nil {
		return review.Counts{}, err
	}
	files, err := changedSinceBase(target, ticks.Base)
	if err != nil {
		return review.Counts{}, err
	}

	return review.Count(files, ticks.Files), nil
}

// changedSinceBase lists the files target's branch changes, against the
// first base that works: the one the review view last used, so ym counts the
// files nvim showed (a lane stacked on another lane is reviewed against that
// lane); then target.bases; then origin's default branch. A base that is gone
// (a merged lane, deleted) is skipped. The error is the last base's.
func changedSinceBase(target readsTarget, reviewBase string) ([]review.File, error) {
	bases := slices.Clone(target.bases)
	if reviewBase != "" {
		bases = append([]string{reviewBase}, bases...)
	}

	var err error
	for _, base := range bases {
		var files []review.File
		files, err = review.ChangedFiles(target.path, base)
		if err == nil {
			return files, nil
		}
	}
	defaultBase, defaultErr := review.DefaultBase(target.path)
	if defaultErr != nil {
		return nil, cmp.Or(err, defaultErr)
	}

	return review.ChangedFiles(target.path, defaultBase)
}

// gitCommonDir is the repo's shared git folder as an absolute path, the
// same for every worktree. The plugin hashes it without git's newline.
func gitCommonDir(dir string) (string, error) {
	out, err := repo.Git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(out), nil
}
