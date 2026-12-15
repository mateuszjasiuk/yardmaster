package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

// issuesModel is overviewModel on the Issues view of feature r/f, tracked by
// Linear, with one fetch: SCH-1 links PR #11 (worktree a's branch), and the
// feature's branches have PR #12 on no issue.
func issuesModel(t *testing.T) Model {
	t.Helper()
	m, _ := overviewModel(t)
	m.state.Features["r/f"].LinearProject = "TOIL"
	m.overviewFocus = overviewIssues
	now := time.Now()
	m.featureBoards = map[string]featureBoard{"r/f": {
		board: tracker.Board{Milestones: []string{"V1"}, Issues: []tracker.Issue{
			{ID: "SCH-2", Title: "web", Status: "Todo", Kind: tracker.KindTodo, Milestone: "V1",
				PRs: []tracker.PRRef{{Repo: "o/web", Number: 12}}},
			{ID: "SCH-1", Title: "api", Status: "In Review", Kind: tracker.KindReview, Milestone: "V1", URL: "https://linear/SCH-1",
				PRs: []tracker.PRRef{{Repo: "o/r", Number: 11}}},
		}},
		prs: map[int]tracker.PR{
			11: {Number: 11, State: "OPEN", Branch: "a", URL: "https://github.com/o/r/pull/11", Files: 4, FilesViewed: 1},
			12: {Number: 12, State: "MERGED", Branch: "x", Title: "side fix"},
		},
		repo:     "o/r",
		issuesAt: now, prsAt: now, prsTried: now, issuesTried: now,
	}}

	return m
}

func plainOverview(m Model) string {
	return ansi.Strip(m.renderOverview(100, 30))
}

func TestIssuesViewListsMilestonesIssuesAndPRs(t *testing.T) {
	m := issuesModel(t)
	got := plainOverview(m)

	for _, want := range []string{
		`Linear "TOIL" · issues just now · PRs just now`,
		"V1 · 0 of 2 done",
		"▌ SCH-1   In Review    api",
		"#11  open · +0/−0 · 1/4 files viewed",
		"SCH-2   Todo         web",
		"#12  in o/web",
		"Other PRs",
		"#12  merged · +0/−0 · not read  side fix",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Index(got, "SCH-1 ") > strings.Index(got, "SCH-2 ") {
		t.Errorf("the issue in review should come before the one to do:\n%s", got)
	}
}

func TestIssuesViewMovesOverRowsAndOpensTheSession(t *testing.T) {
	m := issuesModel(t)

	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m = mm.(Model)
	if m.overviewIssueSelected != "pr:SCH-1:11" {
		t.Fatalf("j from SCH-1 should select its PR, got %q", m.overviewIssueSelected)
	}
	for range 6 {
		mm, _ = m.handleOverviewKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
		m = mm.(Model)
	}
	if m.overviewIssueSelected != "pr:other:12" {
		t.Fatalf("j should stop on the last row, got %q", m.overviewIssueSelected)
	}

	m.overviewIssueSelected = "issue:SCH-1"
	mm, _ = m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if opened := mm.(Model); opened.current == nil || opened.current.key != "r/a" {
		t.Fatalf("enter on SCH-1 should open worktree a, whose branch is PR #11's")
	}
}

func TestIssuesViewWithoutTrackerSaysHowToSetOne(t *testing.T) {
	m := issuesModel(t)
	m.state.Features["r/f"].LinearProject = ""
	m.featureBoards = nil

	got := plainOverview(m)
	if !strings.Contains(got, "No tracker: ym ctl feature set r/f --linear-project") {
		t.Errorf("no hint in\n%s", got)
	}
}

func TestTabAndNumbersMoveTheFocusBetweenBoxes(t *testing.T) {
	m, _ := overviewModel(t)
	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if mm.(Model).overviewFocus != overviewQuestions {
		t.Fatal("tab should focus the open questions")
	}
	mm, _ = mm.(Model).handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if mm.(Model).overviewFocus != overviewSessions {
		t.Fatal("shift+tab should go back to Sessions")
	}
	mm, _ = mm.(Model).handleOverviewKey(tea.KeyPressMsg{Code: '4', Text: "4"})
	if mm.(Model).overviewFocus != overviewTimeline {
		t.Fatal("4 should focus the timeline")
	}
}

func TestCtlFeatureShowReportsTheLastFetch(t *testing.T) {
	m := issuesModel(t)
	overview := featureShow(t, m).Overview

	issues := overview.Issues
	if issues.Tracker != `Linear "TOIL"` || len(issues.Groups) != 1 || len(issues.OtherPRs) != 1 || issues.OtherPRs[0] != 12 {
		t.Fatalf("issues = %+v", issues)
	}
}

func TestMarkingAPRReadShowsWhatCameAfter(t *testing.T) {
	m := issuesModel(t)
	authored := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	entry := m.featureBoards["r/f"]
	pr := entry.prs[11]
	pr.Head, pr.CommitCount = "abc", 1
	pr.Commits = []tracker.Commit{{SHA: "abc", Authored: authored}}
	entry.prs[11] = pr
	m.featureBoards["r/f"] = entry
	m.overviewIssueSelected = "pr:SCH-1:11"

	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: 'm', Text: "m"})
	m = mm.(Model)
	mark, ok := m.state.PRReadOf("r", 11)
	if !ok || mark.SHA != "abc" || !mark.Authored.Equal(authored) {
		t.Fatalf("mark = %+v %v", mark, ok)
	}
	if got := plainOverview(m); !strings.Contains(got, "· nothing new") || !strings.Contains(got, "#12  merged · +0/−0 · not read") {
		t.Fatalf("after marking:\n%s", got)
	}

	// A re-sign gives the read commit a new SHA, and a fix commit comes after it.
	pr.Head, pr.CommitCount = "fix", 2
	pr.Commits = []tracker.Commit{
		{SHA: "abc-signed", Authored: authored},
		{SHA: "fix", Authored: authored.Add(time.Hour), Additions: 7, Deletions: 1},
	}
	m.featureBoards["r/f"].prs[11] = pr
	if got := plainOverview(m); !strings.Contains(got, "1 commit +7/−1 since") {
		t.Fatalf("after a re-sign and a fix:\n%s", got)
	}

	m, resp := ctlDo(t, m, ctl.Request{Op: ctl.OpPRUnread, Repo: "r", Number: 11})
	if _, still := m.state.PRReadOf("r", 11); !resp.OK || still {
		t.Fatalf("unread: %+v", resp)
	}
	if _, resp = ctlDo(t, m, ctl.Request{Op: ctl.OpPRUnread, Repo: "r", Number: 11}); resp.OK {
		t.Fatal("unread without a mark should say so")
	}
}

func TestReadMarkAtTakesAShortSHA(t *testing.T) {
	pr := tracker.PR{Number: 5, Head: "ffff", Commits: []tracker.Commit{{SHA: "abc123456"}, {SHA: "ffff"}}}
	if mark, err := readMarkAt(pr, "abc1"); err != nil || mark.SHA != "abc123456" {
		t.Fatalf("mark = %+v %v", mark, err)
	}
	if _, err := readMarkAt(pr, "zzz"); err == nil {
		t.Fatal("a SHA the PR doesn't have should be refused")
	}
}

func TestTheCursorPassesAPRUnderTwoIssues(t *testing.T) {
	m := issuesModel(t)
	entry := m.featureBoards["r/f"]
	entry.board.Issues[0].PRs = []tracker.PRRef{{Repo: "o/r", Number: 11}}
	m.featureBoards["r/f"] = entry
	m.overviewIssueSelected = "issue:SCH-2"

	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
	mm, _ = mm.(Model).handleOverviewKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if got := mm.(Model).overviewIssueSelected; got != "pr:other:12" {
		t.Fatalf("j twice from SCH-2 should pass its #11 and reach the other PRs, got %q", got)
	}
}

func TestMarkingAnUnfetchedPRSaysItWasntFetched(t *testing.T) {
	m := issuesModel(t)
	delete(m.featureBoards["r/f"].prs, 11)
	m.overviewIssueSelected = "pr:SCH-1:11"

	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: 'm', Text: "m"})
	pressed := mm.(Model)
	if _, marked := pressed.state.PRReadOf("r", 11); marked {
		t.Fatal("a PR whose head isn't known can't be marked")
	}
	if pressed.status != "#11 wasn't fetched, so its head isn't known" {
		t.Fatalf("flash = %q", pressed.status)
	}
	if row := otherRepoPRLine("SCH-2", tracker.PRRef{Repo: "o/web", Number: 12}); row.key != "pr:SCH-2:o/web#12" || row.pr != 0 {
		t.Fatalf("another repo's PR row = %+v; want a key per issue and no PR number to mark", row)
	}
}

func TestBranchNamedAfterAnIssue(t *testing.T) {
	cases := []struct {
		branch, id string
		want       bool
	}{
		{"sch-1102-core-toil-month-calculation", "SCH-1102", true},
		{"mateusz/sch-1102-core", "SCH-1102", true},
		{"SCH-1102", "SCH-1102", true},
		{"12-oauth-login", "#12", true},
		{"sch-11021-other", "SCH-1102", false},
		{"toil-coordinator", "SCH-1102", false},
		{"", "SCH-1102", false},
	}
	for _, named := range cases {
		if got := branchNamedAfter(named.branch, named.id); got != named.want {
			t.Errorf("branchNamedAfter(%q, %q) = %v, want %v", named.branch, named.id, got, named.want)
		}
	}
}

func TestIssueSessionPrefersTheIssuesOwnBranch(t *testing.T) {
	issue := tracker.Issue{ID: "SCH-7", Branch: "sch-7-linear-name"}
	sessions := []ctl.WorktreeInfo{
		{Name: "named", Branch: "sch-7-other"},
		{Name: "pr", Branch: "pr-branch"},
		{Name: "linear", Branch: "sch-7-linear-name"},
	}

	if got, _ := issueSession(issue, []string{"pr-branch"}, sessions); got.Name != "linear" {
		t.Errorf("got %q, want the session on Linear's branch", got.Name)
	}
	issue.Branch = ""
	if got, _ := issueSession(issue, []string{"pr-branch"}, sessions); got.Name != "pr" {
		t.Errorf("got %q, want the session on the PR's branch", got.Name)
	}
	if got, _ := issueSession(issue, nil, sessions); got.Name != "named" {
		t.Errorf("got %q, want the session on a branch named after the issue", got.Name)
	}
	if _, found := issueSession(tracker.Issue{ID: "SCH-8"}, nil, sessions); found {
		t.Error("no session works on SCH-8")
	}
}

func TestIssueRowShowsItsSessionWithoutAPR(t *testing.T) {
	m := issuesModel(t)
	entry := m.featureBoards["r/f"]
	entry.board.Issues[0].Branch = "a"
	entry.board.Issues[0].PRs = nil
	m.featureBoards["r/f"] = entry

	var sch2 string
	for _, line := range strings.Split(plainOverview(m), "\n") {
		if strings.Contains(line, "SCH-2 ") {
			sch2 = line
		}
	}
	if !strings.Contains(sch2, "a · closed") {
		t.Errorf("SCH-2 is on worktree a's branch, so its row should name it: %q", sch2)
	}
}

func TestEnterOnAnIssueOpensTheSessionItNames(t *testing.T) {
	sessions := []ctl.WorktreeInfo{{Name: "waiting", Branch: "pr-branch"}, {Name: "named", Branch: "linear-branch"}}

	// The row names the session on Linear's branch first; the other one comes
	// first in the session list, as sessions waiting for the user do.
	got, found := sessionOnBranches(sessions, []string{"linear-branch", "pr-branch"})
	if !found || got.Name != "named" {
		t.Fatalf("got %q; want the session the row names", got.Name)
	}
	if _, found := sessionOnBranches(sessions, []string{"", "other"}); found {
		t.Error("no session is on those branches")
	}
}
