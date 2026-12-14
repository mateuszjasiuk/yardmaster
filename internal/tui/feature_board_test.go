package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/state"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

func TestCtlFeatureSetAndRename(t *testing.T) {
	m := featureModel(t)
	project := "TOIL"
	m.featureBoards = map[string]featureBoard{"r/f": {board: tracker.Board{Milestones: []string{"V1"}}}}

	m, resp := ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureSet, Feature: "r/f", Change: &state.FeatureChange{LinearProject: &project}})
	if !resp.OK || m.state.Features["r/f"].LinearProject != "TOIL" {
		t.Fatalf("set: %+v %+v", resp, m.state.Features["r/f"])
	}
	if _, kept := m.featureBoards["r/f"]; kept {
		t.Fatal("a new tracker should forget the old fetch")
	}
	m.featureBoards["r/f"] = featureBoard{loading: true}
	notes := "~/notae/f2"
	m, _ = ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureSet, Feature: "r/f", Change: &state.FeatureChange{Notes: &notes}})
	if !m.featureBoards["r/f"].loading {
		t.Fatal("a new notes folder should keep the running fetch")
	}

	if _, resp = ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureSet, Feature: "r/f"}); resp.OK {
		t.Fatal("a feature-set request without a change should be refused")
	}

	m.overviewPick = "r/f"
	m, resp = ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureRename, Feature: "r/f", NewName: "toil"})
	if !resp.OK || m.state.Features["r/toil"] == nil || m.overviewPick != "r/toil" {
		t.Fatalf("rename: %+v pick=%q", resp, m.overviewPick)
	}
	if _, resp = ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureRename, Feature: "r/toil", NewName: "bad name"}); resp.OK {
		t.Fatal("a name that isn't a valid worktree name should be refused")
	}
}

func TestFeatureFetchIsDue(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		tried   time.Time
		opening bool
		want    bool
	}{
		{"never tried", time.Time{}, false, true},
		{"tried 30 s ago", now.Add(-30 * time.Second), false, false},
		{"tried 30 s ago, opening", now.Add(-30 * time.Second), true, false},
		{"tried 90 s ago, opening", now.Add(-90 * time.Second), true, true},
		{"tried 90 s ago, on screen", now.Add(-90 * time.Second), false, false},
		{"tried 2 min ago", now.Add(-2 * time.Minute), false, true},
	}
	for _, tc := range cases {
		if got := due(tc.tried, now, featurePRsEvery, tc.opening); got != tc.want {
			t.Errorf("%s: due = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLinearProjectWithoutAKeyCommandNeverCallsLinear(t *testing.T) {
	m := featureModel(t)
	project := "TOIL"
	if err := m.state.SetFeature("r/f", state.FeatureChange{LinearProject: &project}); err != nil {
		t.Fatal(err)
	}
	m.current = &workspaceRef{repo: "r", worktree: "a", key: "r/a", path: "/r/.worktrees/a"}

	fetch, err := m.startFeatureFetch("r/f", true)
	if err != nil {
		t.Fatal(err)
	}
	board, err := fetchIssues(context.Background(), fetch)
	if err == nil || !strings.Contains(err.Error(), "[repos.r.linear] key_command") || len(board.Issues) != 0 {
		t.Fatalf("issues: %v, %+v", err, board)
	}
	if fetch.linear != nil || len(fetch.branchPRs) != 1 || fetch.branchPRs[0] != 11 {
		t.Fatalf("the PRs should still be fetched without asking Linear: %+v", fetch)
	}
}

func TestAnAnswerForAnOldTrackerIsDropped(t *testing.T) {
	m := featureModel(t)
	project, other := "TOIL", "Rota"
	if err := m.state.SetFeature("r/f", state.FeatureChange{LinearProject: &project}); err != nil {
		t.Fatal(err)
	}
	m.featureBoards = map[string]featureBoard{"r/f": {loading: true}}
	old := featureFetchedMsg{feature: "r/f", tracker: `Linear "TOIL"`, issues: &tracker.Board{Milestones: []string{"V1"}}}

	m, _ = ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureSet, Feature: "r/f", Change: &state.FeatureChange{LinearProject: &other}})
	mm, _ := m.handleFeatureFetched(old)
	if _, kept := mm.(Model).featureBoards["r/f"]; kept {
		t.Fatal("TOIL's answer should not show as Rota's issues")
	}

	current := featureFetchedMsg{feature: "r/f", tracker: `Linear "Rota"`, issues: &tracker.Board{Milestones: []string{"R1"}}}
	mm, _ = m.handleFeatureFetched(current)
	if got := mm.(Model).featureBoards["r/f"].board.Milestones; len(got) != 1 || got[0] != "R1" {
		t.Fatalf("Rota's own answer should be kept, got %v", got)
	}
}

func TestDroppingAFeatureForgetsItsFetch(t *testing.T) {
	m := featureModel(t)
	m.featureBoards = map[string]featureBoard{"r/f": {loading: true}}

	m, resp := ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureDrop, Feature: "r/f"})
	if _, kept := m.featureBoards["r/f"]; !resp.OK || kept {
		t.Fatal("a dropped feature's fetch would block a feature made again under its name")
	}
}

func TestAFetchThatCannotStartWaitsAFullInterval(t *testing.T) {
	m := featureModel(t)
	m.state.Features["gone/f"] = &state.Feature{Manager: "gone/main"}

	if _, err := m.startFeatureFetch("gone/f", true); err == nil {
		t.Fatal("a feature in a repo ym doesn't know can't be fetched")
	}
	entry := m.featureBoards["gone/f"]
	prsDue := due(entry.prsTried, time.Now(), featurePRsEvery, false)
	issuesDue := due(entry.issuesTried, time.Now(), featureIssuesEvery, false)
	if prsDue || issuesDue {
		t.Fatalf("the next try should wait a full interval: %+v", entry)
	}
}
