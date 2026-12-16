package tui

import (
	"fmt"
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
// the base it is compared with ("" for origin's default branch).
type readsTarget struct {
	path   string
	branch string
	base   string
}

// sessionReadsMsg carries the counts by worktree path, and why some session
// has none.
type sessionReadsMsg struct {
	counts  map[string]review.Counts
	problem string
}

// startSessionReads counts, off the UI loop, what is left to read of each
// session of the feature on the overview. It does nothing while a count runs,
// or when the last one is younger than sessionReadsEvery unless forced (r).
func (m Model) startSessionReads(now time.Time, force bool) (Model, tea.Cmd) {
	if m.sessionReadsRunning {
		return m, nil
	}
	if !force && now.Sub(m.sessionReadsAt) < sessionReadsEvery {
		return m, nil
	}
	targets := m.readsTargets()
	if len(targets) == 0 {
		return m, nil
	}

	m.sessionReadsRunning, m.sessionReadsAt = true, now

	return m, func() tea.Msg { return countSessionReads(targets) }
}

// handleSessionReads keeps a count.
func (m Model) handleSessionReads(msg sessionReadsMsg) (tea.Model, tea.Cmd) {
	m.sessionReadsRunning = false
	m.sessionReads, m.sessionReadsProblem = msg.counts, msg.problem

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

// readsTargets are the sessions of the feature on the overview that are on a
// branch. A session whose open PR is known is compared with the PR's base, as
// nvim's review view does.
func (m Model) readsTargets() []readsTarget {
	key := m.overviewFeature()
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
		targets = append(targets, readsTarget{path: session.Path, branch: session.Branch, base: m.prBase(key, session.Branch)})
	}

	return targets
}

// prBase is the remote branch the open PR of branch targets, e.g.
// "origin/sch-1101-api", or "" when no open PR of the feature has it.
func (m Model) prBase(feature, branch string) string {
	for _, pr := range m.featureBoards[feature].prs {
		if pr.Branch == branch && pr.State == "OPEN" && pr.Base != "" {
			return "origin/" + pr.Base
		}
	}

	return ""
}

// countSessionReads counts each target; one that fails leaves only its own
// count out, and the first failure is kept to show. It runs git, so it stays
// off the UI loop.
func countSessionReads(targets []readsTarget) sessionReadsMsg {
	msg := sessionReadsMsg{counts: map[string]review.Counts{}}
	stateDir, err := review.StateDir()
	if err != nil {
		msg.problem = "nvim reads: " + err.Error()
		return msg
	}

	for _, target := range targets {
		counts, err := countBranch(stateDir, target)
		if err != nil {
			if msg.problem == "" {
				msg.problem = fmt.Sprintf("nvim reads of %s: %s", target.branch, err)
			}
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
	base, err := countBase(target, ticks)
	if err != nil {
		return review.Counts{}, err
	}
	files, err := review.ChangedFiles(target.path, base)
	if err != nil {
		return review.Counts{}, err
	}

	return review.Count(files, ticks.Files), nil
}

// countBase is what target's branch is compared with: the base the review
// view last used, so ym counts the files nvim showed (a lane stacked on
// another lane is reviewed against that lane); else the open PR's base; else
// origin's default branch.
func countBase(target readsTarget, ticks review.Ticks) (string, error) {
	if ticks.Base != "" {
		return ticks.Base, nil
	}
	if target.base != "" {
		return target.base, nil
	}

	return review.DefaultBase(target.path)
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
