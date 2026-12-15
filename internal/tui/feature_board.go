package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/review"
	"github.com/mateuszjasiuk/yardmaster/internal/stack"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

const (
	// featureIssuesEvery and featurePRsEvery are how often the overview fetches
	// the shown feature's issues and PRs while it is on screen.
	featureIssuesEvery = 5 * time.Minute
	featurePRsEvery    = 2 * time.Minute
	// featureStaleOnOpen: opening the overview fetches at once when the last
	// try is older than this.
	featureStaleOnOpen = time.Minute
)

// featureBoard is what was last fetched for one feature: its issues and the
// details of their PRs, and how the last tries went. Only memory holds it.
type featureBoard struct {
	board tracker.Board
	// prs are the PRs of repo ("owner/name"), the feature's repo on GitHub.
	prs      map[int]tracker.PR
	repo     string
	issuesAt time.Time
	prsAt    time.Time
	// issuesTried and prsTried are when the last fetch started, so a failure
	// waits a full interval too.
	issuesTried time.Time
	prsTried    time.Time
	issuesErr   string
	prsErr      string
	loading     bool
	// stopped: Linear refused the key twice; no more fetches until the user
	// presses r.
	stopped bool
	// nvimReads is how much of each PR the user read in nvim's review view,
	// for PRs whose branch was opened there; prFiles are those PRs' files at
	// their head, kept so an unchanged head isn't asked for again; nvimErr is
	// why some PR's count is missing.
	nvimReads map[int]review.Counts
	prFiles   map[int]prFilesAtHead
	nvimErr   string
}

// featureFetchedMsg is the answer of one fetch for feature. issues is nil when
// the fetch read only PRs.
type featureFetchedMsg struct {
	feature string
	// tracker is the feature's tracker when the fetch started (trackerName),
	// so an answer for a tracker changed since is dropped.
	tracker   string
	repo      string
	issues    *tracker.Board
	issuesErr error
	prs       map[int]tracker.PR
	prsErr    error
	nvim      nvimReadsFetched
}

// featureFetch is everything one fetch needs, read on the UI loop so the fetch
// itself never touches the model.
type featureFetch struct {
	feature string
	tracker string
	dir     string
	// linearProject or githubIssue is the tracker; neither means PRs only.
	linearProject string
	githubIssue   int
	linear        *tracker.Linear
	// noLinear says why Linear can't be asked (no key_command); the PRs are
	// still fetched.
	noLinear   error
	withIssues bool
	// board is the last board, for its PRs when the issues aren't fetched.
	board tracker.Board
	// branchPRs are the PRs of the feature's worktrees, for "Other PRs".
	branchPRs []int
	// prFiles are the PRs' files from the last fetch, reused for a PR whose
	// head hasn't moved.
	prFiles map[int]prFilesAtHead
}

// featureFetchCmd starts a fetch for the shown feature when one is due: issues
// every featureIssuesEvery, PRs every featurePRsEvery, or both when opening
// and the last try is older than featureStaleOnOpen. force fetches both now
// (the r key) and lifts a stop. It returns nil when nothing is due.
func (m *Model) featureFetchCmd(opening, force bool) tea.Cmd {
	key := m.overviewFeature()
	if key == "" {
		return nil
	}
	entry := m.featureBoards[key]
	if entry.loading || entry.stopped && !force {
		return nil
	}

	now := time.Now()
	issuesDue := force || due(entry.issuesTried, now, featureIssuesEvery, opening)
	prsDue := issuesDue || due(entry.prsTried, now, featurePRsEvery, opening)
	if !prsDue {
		return nil
	}
	fetch, err := m.startFeatureFetch(key, issuesDue)
	if err != nil {
		return nil
	}

	return func() tea.Msg { return runFeatureFetch(context.Background(), fetch) }
}

// startFeatureFetch marks a fetch of feature key as running and returns what
// it needs. When it can't start (no repo, no key_command), the reason is kept
// as the issues' failure and also returned.
func (m *Model) startFeatureFetch(key string, withIssues bool) (featureFetch, error) {
	if m.featureBoards == nil {
		m.featureBoards = map[string]featureBoard{}
	}
	entry := m.featureBoards[key]
	now := time.Now()
	fetch, err := m.featureFetchFor(key, withIssues)
	if err != nil {
		entry.issuesErr, entry.issuesTried, entry.prsTried = err.Error(), now, now
		m.featureBoards[key] = entry
		return featureFetch{}, err
	}

	entry.loading, entry.stopped, entry.prsTried = true, false, now
	if withIssues {
		entry.issuesTried = now
	}
	m.featureBoards[key] = entry

	return fetch, nil
}

// due reports whether a fetch last tried at tried is due: never tried, older
// than every, or older than featureStaleOnOpen when the overview just opened.
func due(tried, now time.Time, every time.Duration, opening bool) bool {
	age := now.Sub(tried)
	if tried.IsZero() || age >= every {
		return true
	}

	return opening && age >= featureStaleOnOpen
}

// featureFetchFor reads what a fetch of feature needs. A Linear project in a
// repo without a key_command fails the issues only: that repo never calls
// Linear, but its PRs are still fetched.
func (m *Model) featureFetchFor(key string, withIssues bool) (featureFetch, error) {
	feature := m.state.Features[key]
	overview, err := m.featureOverview(key)
	if err != nil {
		return featureFetch{}, err
	}
	dir, err := m.repoDir(overview.Repo)
	if err != nil {
		return featureFetch{}, err
	}

	fetch := featureFetch{
		feature: key, tracker: trackerName(feature), dir: dir, withIssues: withIssues,
		linearProject: feature.LinearProject, githubIssue: feature.GitHubIssue,
		board: m.featureBoards[key].board, prFiles: m.featureBoards[key].prFiles,
	}
	if feature.LinearProject != "" {
		fetch.linear, fetch.noLinear = m.linearFor(overview.Repo)
	}
	for _, session := range overview.Sessions {
		if pr, ok := m.sessionPR(session.Repo, session.Branch); ok && !slices.Contains(fetch.branchPRs, pr.Number) {
			fetch.branchPRs = append(fetch.branchPRs, pr.Number)
		}
	}

	return fetch, nil
}

// linearFor is repoName's Linear client, made once so the key it reads stays
// in memory for the next fetch.
func (m *Model) linearFor(repoName string) (*tracker.Linear, error) {
	command := m.ctrl.cfg.Repos[repoName].Linear.KeyCommand
	if command == "" {
		return nil, fmt.Errorf("the feature has a Linear project, but the ym config has no [repos.%s.linear] key_command", repoName)
	}
	if m.linearClients == nil {
		m.linearClients = map[string]*tracker.Linear{}
	}
	client, ok := m.linearClients[repoName]
	if !ok || client.KeyCommand != command {
		client = &tracker.Linear{KeyCommand: command}
		m.linearClients[repoName] = client
	}

	return client, nil
}

// runFeatureFetch fetches the issues (when asked) and then the PRs they and
// the feature's worktrees link to, in the feature's repo. PRs in other repos
// are not fetched. It runs gh and HTTP, so it stays off the UI loop.
func runFeatureFetch(ctx context.Context, fetch featureFetch) featureFetchedMsg {
	msg := featureFetchedMsg{feature: fetch.feature, tracker: fetch.tracker}
	board := fetch.board
	if fetch.withIssues {
		fetched, err := fetchIssues(ctx, fetch)
		msg.issuesErr = err
		if err == nil {
			msg.issues, board = &fetched, fetched
		}
	}

	repoName, err := stack.RepoNameWithOwner(fetch.dir)
	if err != nil {
		msg.prsErr = err
		return msg
	}
	msg.repo = repoName
	numbers := slices.Clone(fetch.branchPRs)
	for _, issue := range board.Issues {
		for _, pr := range issue.PRs {
			if pr.Repo == repoName && !slices.Contains(numbers, pr.Number) {
				numbers = append(numbers, pr.Number)
			}
		}
	}
	slices.Sort(numbers)
	msg.prs, msg.prsErr = tracker.PRDetails(fetch.dir, numbers)
	if msg.prsErr == nil {
		msg.nvim = fetchNvimReads(fetch, msg.prs)
	}

	return msg
}

// fetchIssues reads the feature's tracker; a feature without one has no issues.
func fetchIssues(ctx context.Context, fetch featureFetch) (tracker.Board, error) {
	switch {
	case fetch.noLinear != nil:
		return tracker.Board{}, fetch.noLinear
	case fetch.linearProject != "":
		return fetch.linear.Project(ctx, fetch.linearProject)
	case fetch.githubIssue != 0:
		return tracker.GitHubSubIssues(fetch.dir, fetch.githubIssue)
	}

	return tracker.Board{}, nil
}

// handleFeatureFetched keeps a fetch's answer. An answer for a feature that
// was renamed, dropped or given another tracker while it ran is dropped: its
// entry was already forgotten.
func (m Model) handleFeatureFetched(msg featureFetchedMsg) (tea.Model, tea.Cmd) {
	feature, exists := m.state.Features[msg.feature]
	if !exists || trackerName(feature) != msg.tracker {
		return m, nil
	}
	if m.featureBoards == nil {
		m.featureBoards = map[string]featureBoard{}
	}
	m.featureBoards[msg.feature] = m.featureBoards[msg.feature].with(msg, time.Now())

	return m, nil
}

// with is the entry after a fetch's answer arrived at now. A failure keeps the
// last good data and says why next to it; a refused Linear key stops the
// fetches.
func (entry featureBoard) with(msg featureFetchedMsg, now time.Time) featureBoard {
	entry.loading = false
	switch {
	case msg.issues != nil:
		entry.board, entry.issuesAt, entry.issuesErr = *msg.issues, now, ""
	case msg.issuesErr != nil:
		entry.issuesErr = msg.issuesErr.Error()
		entry.stopped = errors.Is(msg.issuesErr, tracker.ErrLinearKey)
	}
	if msg.prsErr != nil {
		entry.prsErr = msg.prsErr.Error()
	} else {
		entry.prs, entry.repo, entry.prsAt, entry.prsErr = msg.prs, msg.repo, now, ""
		entry.nvimReads, entry.prFiles, entry.nvimErr = msg.nvim.counts, msg.nvim.files, msg.nvim.problem
	}

	return entry
}
