package tui

import (
	"errors"
	"maps"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/stack"
)

const (
	// sessionPRsEvery is how often each repo's branch PRs are fetched again.
	sessionPRsEvery = 60 * time.Second
	// sessionPRsMinGap is the least time between two fetches of one repo that
	// nobody forced, so many agents finishing their turns at once ask once.
	sessionPRsMinGap = 15 * time.Second
	// sessionPRsAtOnce is how many repos are fetched at the same time.
	sessionPRsAtOnce = 2
)

// repoPRs is what GitHub last said about the PRs of one repo's worktree
// branches, and the state of fetching them. Only memory holds it.
type repoPRs struct {
	prs map[string]stack.PRSummary
	// fetched: a fetch has succeeded at least once.
	fetched bool
	// failure is the last fetch's failure, "" after a success. A final one
	// stops the repo: it isn't asked again until ym restarts.
	failure stack.LookupFailure
	// loading: a fetch is running.
	loading bool
	// pending: a fetch is wanted but waits for the running one, the min gap,
	// or a free slot; forced lets it skip the min gap.
	pending, forced bool
	// lastStartedAt is when the last fetch started; the min gap counts from it.
	lastStartedAt time.Time
}

// prLookupFunc finds the PRs of a repo's branches: stack.BranchPRSummaries.
type prLookupFunc func(dir string, branches []string) (map[string]stack.PRSummary, error)

type sessionPRsMsg struct {
	repo string
	prs  map[string]stack.PRSummary
	err  error
}

// sessionPRsTickMsg fires every sessionPRsEvery; sessionPRsWakeMsg when a
// fetch held back by the min gap may start.
type (
	sessionPRsTickMsg struct{}
	sessionPRsWakeMsg struct{}
)

// scheduleSessionPRsTick arms the next periodic fetch.
func scheduleSessionPRsTick() tea.Cmd {
	return tea.Tick(sessionPRsEvery, func(time.Time) tea.Msg { return sessionPRsTickMsg{} })
}

// sessionPR is the PR the side panel and `ym ctl list` show for a branch. Until
// a fetch for the repo has succeeded, and when gh is missing, a gh stack branch
// shows the number gh stack keeps locally, as open and without a link.
func (m Model) sessionPR(repoName, branch string) (stack.PRSummary, bool) {
	if branch == "" {
		return stack.PRSummary{}, false
	}

	e := m.sessionPRs[repoName]
	if e.fetched && e.failure != stack.FailNoGH {
		pr, ok := e.prs[branch]
		return pr, ok
	}
	if pos, ok := m.ghStackPosition(repoName, branch); ok && pos.PR > 0 {
		return stack.PRSummary{Number: pos.PR, State: "OPEN"}, true
	}

	return stack.PRSummary{}, false
}

// worktreeBranch is the branch of the worktree key, "" when it is detached or
// not on the deck.
func (m Model) worktreeBranch(key string) string {
	if it, ok := m.activeByKey(key); ok {
		return it.view.WT.Branch
	}
	repoName, _, _ := strings.Cut(key, "/")
	if it, ok := m.mainItem(repoName); ok && wsKey(it.repo.Name, it.view.WT.Name) == key {
		return it.view.WT.Branch
	}

	return ""
}

// wantSessionPRs marks repos as wanting a fetch; nil means every repo on the
// deck. force skips the min gap (the deck's `r`). startSessionPRFetches runs
// them.
func (m *Model) wantSessionPRs(repos []string, force bool) {
	onDeck := map[string]bool{}
	var deck []string
	for _, g := range m.groups {
		onDeck[g.Repo.Name] = true
		deck = append(deck, g.Repo.Name)
	}
	if repos == nil {
		repos = deck
	}

	m.cloneSessionPRs()
	for _, name := range repos {
		e := m.sessionPRs[name]
		// A repo ym never asks again would stay pending for good.
		if !onDeck[name] || e.failure.Final() {
			continue
		}
		e.pending, e.forced = true, e.forced || force
		m.sessionPRs[name] = e
	}
}

// wantSessionPRsForWorktree marks the repo of the worktree key as wanting a
// fetch, after one of its agents finished a turn.
func (m *Model) wantSessionPRsForWorktree(key string) {
	repoName, _, _ := strings.Cut(key, "/")
	m.wantSessionPRs([]string{repoName}, false)
}

// startSessionPRFetches starts the wanted fetches, in deck order, that have no
// fetch running, are past the min gap (or forced) and fit in sessionPRsAtOnce.
// For one held back by the min gap it arms a single wake-up.
func (m *Model) startSessionPRFetches() tea.Cmd {
	running, pending := 0, 0
	for _, e := range m.sessionPRs {
		if e.loading {
			running++
		}
		if e.pending {
			pending++
		}
	}
	if m.prLookup == nil || pending == 0 {
		return nil
	}

	m.cloneSessionPRs()
	var cmds []tea.Cmd
	var wake time.Duration
	for _, g := range m.groups {
		name := g.Repo.Name
		e := m.sessionPRs[name]
		if !e.pending || e.loading || e.failure.Final() || running >= sessionPRsAtOnce {
			continue
		}
		if wait := sessionPRsMinGap - time.Since(e.lastStartedAt); !e.forced && wait > 0 {
			if wake == 0 || wait < wake {
				wake = wait
			}
			continue
		}

		e.loading, e.pending, e.forced, e.lastStartedAt = true, false, false, time.Now()
		m.sessionPRs[name] = e
		running++
		cmds = append(cmds, fetchSessionPRsCmd(m.prLookup, name, g.Repo.Path, groupBranches(g)))
	}
	if wake > 0 && !m.sessionPRsWaking {
		m.sessionPRsWaking = true
		cmds = append(cmds, tea.Tick(wake, func(time.Time) tea.Msg { return sessionPRsWakeMsg{} }))
	}

	return tea.Batch(cmds...)
}

// applySessionPRs stores a fetch's answer. A failure that asking again can't
// fix stops the repo; not being logged in shows no PRs; any other failure
// keeps the PRs fetched before, so a moment offline doesn't blank them.
func (m *Model) applySessionPRs(msg sessionPRsMsg) {
	m.cloneSessionPRs()
	e := m.sessionPRs[msg.repo]
	e.loading = false

	var lookup *stack.LookupError
	switch {
	case msg.err == nil:
		e.prs, e.fetched, e.failure = msg.prs, true, ""
	case errors.As(msg.err, &lookup):
		e.failure = lookup.Kind
		if lookup.Kind == stack.FailAuth || lookup.Kind == stack.FailNotGitHub {
			e.prs, e.fetched = nil, true
		}
	default:
		e.failure = stack.FailOther
	}
	m.sessionPRs[msg.repo] = e
}

// cloneSessionPRs gives m its own copy of sessionPRs to change, so an earlier
// Model value keeps the map it had.
func (m *Model) cloneSessionPRs() {
	m.sessionPRs = maps.Clone(m.sessionPRs)
	if m.sessionPRs == nil {
		m.sessionPRs = map[string]repoPRs{}
	}
}

// fetchSessionPRsCmd looks up the PRs of one repo's branches off the UI
// goroutine.
func fetchSessionPRsCmd(lookup prLookupFunc, repoName, dir string, branches []string) tea.Cmd {
	return func() tea.Msg {
		prs, err := lookup(dir, branches)
		return sessionPRsMsg{repo: repoName, prs: prs, err: err}
	}
}

// groupBranches lists the branches of a repo's worktrees, open or not, once
// each. A detached worktree has none.
func groupBranches(g Group) []string {
	seen := map[string]bool{}
	var branches []string
	for _, wt := range g.Worktrees {
		b := wt.WT.Branch
		if b == "" || seen[b] {
			continue
		}
		seen[b] = true
		branches = append(branches, b)
	}

	return branches
}

// ctlPR is a branch's PR for `ym ctl list`: its number and state word ("draft",
// "merged", "" when open), or, when it shows none, why ym can't tell yet. A
// repo that isn't on GitHub has no PRs, so it gives no reason.
func (m Model) ctlPR(repoName, branch string) (number int, state, unknown string) {
	if pr, ok := m.sessionPR(repoName, branch); ok {
		return pr.Number, pr.StateWord(), ""
	}

	e := m.sessionPRs[repoName]
	if branch == "" || e.failure == stack.FailNotGitHub {
		return 0, "", ""
	}
	if e.failure != "" {
		return 0, "", string(e.failure)
	}
	if !e.fetched {
		return 0, "", "loading"
	}

	return 0, "", ""
}
