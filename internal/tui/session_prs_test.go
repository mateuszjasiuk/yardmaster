package tui

import (
	"errors"
	"testing"
	"time"

	"github.com/mateuszjasiuk/yardmaster/internal/ghstack"
	"github.com/mateuszjasiuk/yardmaster/internal/repo"
	"github.com/mateuszjasiuk/yardmaster/internal/stack"
)

// prsModel is a deck of the given repos, each with one worktree on branch
// "feat", whose lookup answers #7 for every branch it is asked about.
func prsModel(repos ...string) Model {
	var m Model
	for _, name := range repos {
		m.groups = append(m.groups, Group{
			Repo:      repo.Repo{Name: name, Path: "/tmp/" + name},
			Worktrees: []WorktreeView{{WT: repo.Worktree{Branch: "feat"}}, {WT: repo.Worktree{}}},
		})
	}
	m.prLookup = func(dir string, branches []string) (map[string]stack.PRSummary, error) {
		prs := map[string]stack.PRSummary{}
		for _, b := range branches {
			prs[b] = stack.PRSummary{Number: 7, State: "OPEN"}
		}
		return prs, nil
	}

	return m
}

func TestSessionPRFetchesRunTwoReposAtATime(t *testing.T) {
	m := prsModel("a", "b", "c")

	m.wantSessionPRs(nil, false)
	m.startSessionPRFetches()

	if !m.sessionPRs["a"].loading || !m.sessionPRs["b"].loading {
		t.Fatalf("a and b should be fetching: %+v", m.sessionPRs)
	}
	if c := m.sessionPRs["c"]; c.loading || !c.pending {
		t.Fatalf("c should wait for a free slot: %+v", c)
	}

	m.applySessionPRs(sessionPRsMsg{repo: "a", prs: map[string]stack.PRSummary{"feat": {Number: 7}}})
	m.startSessionPRFetches()

	if !m.sessionPRs["c"].loading {
		t.Fatalf("c should start once a is done: %+v", m.sessionPRs["c"])
	}
	if pr, ok := m.sessionPR("a", "feat"); !ok || pr.Number != 7 {
		t.Fatalf("a/feat should show #7, got %+v %v", pr, ok)
	}
}

func TestSessionPRFetchWantedDuringACallRunsAfterTheMinGap(t *testing.T) {
	m := prsModel("a")
	m.wantSessionPRs(nil, false)
	m.startSessionPRFetches()

	m.wantSessionPRsForWorktree("x/wt") // no such repo: nothing starts
	if m.sessionPRs["a"].pending {
		t.Fatal("a worktree of another repo should not mark a")
	}
	m.wantSessionPRs([]string{"a"}, false)
	m.applySessionPRs(sessionPRsMsg{repo: "a", prs: map[string]stack.PRSummary{}})
	cmd := m.startSessionPRFetches()

	if a := m.sessionPRs["a"]; a.loading || !a.pending || !m.sessionPRsWaking || cmd == nil {
		t.Fatalf("the wanted fetch should wait for the min gap with a wake-up armed: %+v", a)
	}

	m.wantSessionPRs([]string{"a"}, true)
	m.startSessionPRFetches()

	if !m.sessionPRs["a"].loading {
		t.Fatal("a forced fetch should skip the min gap")
	}
}

func TestSessionPRFailures(t *testing.T) {
	m := prsModel("a")
	m.ghStacks = map[string]ghstack.Stacks{"a": {"feat": {Index: 1, Total: 2, PR: 5, Bottom: "feat"}}}

	if pr, ok := m.sessionPR("a", "feat"); !ok || pr.Number != 5 {
		t.Fatalf("before any fetch the gh stack number should show, got %+v %v", pr, ok)
	}

	m.applySessionPRs(sessionPRsMsg{repo: "a", prs: map[string]stack.PRSummary{"feat": {Number: 7}}})
	offline := &stack.LookupError{Kind: stack.FailOffline, Err: errors.New("error connecting")}
	m.applySessionPRs(sessionPRsMsg{repo: "a", err: offline})

	if pr, _ := m.sessionPR("a", "feat"); pr.Number != 7 || m.sessionPRs["a"].failure != stack.FailOffline {
		t.Fatalf("offline should keep the last PRs and note why: %+v", m.sessionPRs["a"])
	}

	auth := &stack.LookupError{Kind: stack.FailAuth, Err: errors.New("Bad credentials")}
	m.applySessionPRs(sessionPRsMsg{repo: "a", err: auth})

	if _, ok := m.sessionPR("a", "feat"); ok {
		t.Fatal("not logged in should show no PR")
	}

	noGH := &stack.LookupError{Kind: stack.FailNoGH, Err: errors.New("gh CLI not found on PATH")}
	m.applySessionPRs(sessionPRsMsg{repo: "a", err: noGH})
	m.wantSessionPRs(nil, true)
	m.startSessionPRFetches()

	if a := m.sessionPRs["a"]; a.loading || a.pending {
		t.Fatalf("gh missing should stop asking for the repo, and not leave it pending: %+v", a)
	}
	m.wantSessionPRsForWorktree("~/config")
	if _, ok := m.sessionPRs["~"]; ok {
		t.Fatal("a repo that isn't on the deck should not be marked")
	}
	if pr, ok := m.sessionPR("a", "feat"); !ok || pr.Number != 5 {
		t.Fatalf("gh missing should fall back to the gh stack number, got %+v %v", pr, ok)
	}
}

func TestSessionPRMinGapIsMeasuredFromTheLastStart(t *testing.T) {
	m := prsModel("a")
	m.sessionPRs = map[string]repoPRs{"a": {lastStartedAt: time.Now().Add(-sessionPRsMinGap)}}

	m.wantSessionPRs(nil, false)
	m.startSessionPRFetches()

	if !m.sessionPRs["a"].loading {
		t.Fatal("a fetch past the min gap should start")
	}
}

func TestPaletteOpensASessionPR(t *testing.T) {
	m, _ := stackModel()
	m.sessionPRs = map[string]repoPRs{"repo": {fetched: true, prs: map[string]stack.PRSummary{
		"wt": {Number: 142, State: "OPEN", URL: "https://github.com/me/app/pull/142"},
	}}}

	found := false
	for _, c := range m.paletteCommands() {
		found = found || c.title == "open PR #142: repo/wt"
	}

	if !found {
		t.Fatal("the palette should offer the worktree's PR")
	}
}

func TestCtlPR(t *testing.T) {
	m := prsModel("a", "b", "c")
	m.sessionPRs = map[string]repoPRs{
		"a": {fetched: true, prs: map[string]stack.PRSummary{
			"open": {Number: 1, State: "OPEN"}, "draft": {Number: 2, State: "OPEN", Draft: true}, "merged": {Number: 3, State: "MERGED"},
		}},
		"b": {fetched: true, failure: stack.FailAuth},
		"c": {fetched: true, failure: stack.FailNotGitHub},
	}

	type want struct {
		number         int
		state, unknown string
	}
	cases := map[[2]string]want{
		{"a", "open"}:   {1, "", ""},
		{"a", "draft"}:  {2, "draft", ""},
		{"a", "merged"}: {3, "merged", ""},
		{"a", "none"}:   {0, "", ""},
		{"b", "feat"}:   {0, "", "auth"},
		{"c", "feat"}:   {0, "", ""},
		{"d", "feat"}:   {0, "", "loading"},
	}
	for at, w := range cases {
		n, state, unknown := m.ctlPR(at[0], at[1])
		if (want{n, state, unknown}) != w {
			t.Errorf("%v: got %d %q %q, want %+v", at, n, state, unknown, w)
		}
	}
}
