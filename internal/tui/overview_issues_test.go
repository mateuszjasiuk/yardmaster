package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

// issuesModel is overviewModel on the Issues view of feature r/f, tracked by
// Linear, with one fetch: SCH-1 links PR #11 (worktree a's branch), and the
// feature's branches have PR #12 on no issue.
func issuesModel(t *testing.T) Model {
	t.Helper()
	m, _ := overviewModel(t)
	m.state.Features["r/f"].LinearProject = "TOIL"
	m.overviewView = overviewIssues
	now := time.Now()
	m.featureBoards = map[string]featureBoard{"r/f": {
		board: tracker.Board{Milestones: []string{"V1"}, Issues: []tracker.Issue{
			{ID: "SCH-2", Title: "web", Status: "Todo", Kind: tracker.KindTodo, Milestone: "V1"},
			{ID: "SCH-1", Title: "api", Status: "In Review", Kind: tracker.KindReview, Milestone: "V1", URL: "https://linear/SCH-1",
				PRs: []tracker.PRRef{{Repo: "o/r", Number: 11}}},
		}},
		prs: map[int]tracker.PR{
			11: {Number: 11, State: "OPEN", Branch: "a", URL: "https://github.com/o/r/pull/11", Files: 4, FilesViewed: 1},
			12: {Number: 12, State: "MERGED", Branch: "x", Title: "side fix"},
		},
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
		"▌ SCH-1  In Review    api",
		"#11  open · +0/−0 · 1/4 files viewed",
		"SCH-2  Todo         web",
		"Other PRs",
		"#12  merged · +0/−0  side fix",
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
	if m.overviewIssueSelected != "pr:11" {
		t.Fatalf("j from SCH-1 should select its PR, got %q", m.overviewIssueSelected)
	}
	for range 5 {
		mm, _ = m.handleOverviewKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
		m = mm.(Model)
	}
	if m.overviewIssueSelected != "pr:12" {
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

func TestTabSwitchesTheOverviewView(t *testing.T) {
	m, _ := overviewModel(t)
	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if mm.(Model).overviewView != overviewIssues {
		t.Fatal("tab should show the Issues view")
	}
	mm, _ = mm.(Model).handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if mm.(Model).overviewView != overviewSessions {
		t.Fatal("shift+tab should go back to Sessions")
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
