package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateuszjasiuk/yardmaster/internal/config"
	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/repo"
)

// ctlDo runs one request against m and returns the updated model and the reply.
func ctlDo(t *testing.T, m Model, req ctl.Request) (Model, ctl.Response) {
	t.Helper()
	p, ch := pending(req)
	mm, _ := m.handleCtl(p)
	return mm.(Model), <-ch
}

// featureModel is ctlModel with feature r/f, managed from the main checkout,
// and worktree a in it. a is also the bottom of gh stack #7.
func featureModel(t *testing.T) Model {
	t.Helper()
	m, _ := ghStackModel(t)
	m, resp := ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureNew, Feature: "r/f", Manager: "r/main", Notes: "~/notae/f"})
	if !resp.OK {
		t.Fatalf("feature new: %+v", resp)
	}
	m, resp = ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureAdd, Feature: "r/f", Worktree: "r/a"})
	if !resp.OK {
		t.Fatalf("feature add: %+v", resp)
	}
	return m
}

func TestCtlFeatureListShowsManagerMembersAndStacks(t *testing.T) {
	m := featureModel(t)

	_, resp := ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureList})
	if len(resp.Features) != 1 {
		t.Fatalf("features = %+v", resp.Features)
	}
	f := resp.Features[0]
	if f.Key != "r/f" || f.Manager != "r/main" || f.Notes != "~/notae/f" ||
		len(f.Worktrees) != 1 || f.Worktrees[0] != "r/a" || len(f.Stacks) != 1 || f.Stacks[0] != "#7" {
		t.Fatalf("feature = %+v", f)
	}
}

func TestCtlListMarksAndFiltersByFeature(t *testing.T) {
	m := featureModel(t)

	_, resp := ctlDo(t, m, ctl.Request{Op: ctl.OpList, Feature: "r/f"})
	if len(resp.Worktrees) != 2 {
		t.Fatalf("want the manager and a, got %+v", resp.Worktrees)
	}
	main, a := resp.Worktrees[0], resp.Worktrees[1]
	if main.Key != "r/main" || main.Feature != "r/f" || !main.Manager {
		t.Fatalf("main = %+v", main)
	}
	if a.Key != "r/a" || a.Feature != "r/f" || a.Manager {
		t.Fatalf("a = %+v", a)
	}

	if _, resp = ctlDo(t, m, ctl.Request{Op: ctl.OpList, Feature: "r/nope"}); resp.OK {
		t.Fatalf("an unknown feature should fail: %+v", resp)
	}
}

func TestCtlFeatureHidesRemovedWorktrees(t *testing.T) {
	m := featureModel(t)
	m.groups[0].Worktrees = m.groups[0].Worktrees[2:] // only b is left
	m.recomputeActive()

	_, resp := ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureList})
	if f := resp.Features[0]; f.Manager != "" || len(f.Worktrees) != 0 {
		t.Fatalf("removed worktrees should not be listed: %+v", f)
	}
}

func TestCtlFeatureRefusals(t *testing.T) {
	m := featureModel(t)
	m.groups = append(m.groups, Group{
		Repo:      repo.Repo{Name: "other", Path: t.TempDir()},
		Worktrees: []WorktreeView{{WT: repo.Worktree{Repo: "other", Name: "x", Path: t.TempDir(), Branch: "x"}}},
	})
	m.recomputeActive()

	cases := []struct {
		name string
		req  ctl.Request
		want string
	}{
		{"name taken", ctl.Request{Op: ctl.OpFeatureNew, Feature: "r/f", Manager: "r/b"}, "already exists"},
		{"manager missing", ctl.Request{Op: ctl.OpFeatureNew, Feature: "r/g", Manager: "r/zzz"}, "no worktree"},
		{"manager in another repo", ctl.Request{Op: ctl.OpFeatureNew, Feature: "r/g", Manager: "other/x"}, "one repo"},
		{"repo missing", ctl.Request{Op: ctl.OpFeatureNew, Feature: "zzz/g", Manager: "r/b"}, "no repo"},
		{"bad name", ctl.Request{Op: ctl.OpFeatureNew, Feature: "r/..", Manager: "r/b"}, "invalid feature name"},
		{"member in another repo", ctl.Request{Op: ctl.OpFeatureAdd, Feature: "r/f", Worktree: "other/x"}, "one repo"},
		{"spawn into a missing feature", ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "c", Feature: "g", Text: "x"}, "no feature r/g"},
		{"spawn into another repo's feature", ctl.Request{Op: ctl.OpSpawn, Repo: "other", Name: "c", Feature: "r/f", Text: "x"}, "one repo"},
		{"drop a missing feature", ctl.Request{Op: ctl.OpFeatureDrop, Feature: "r/g"}, "no feature"},
	}
	for _, tc := range cases {
		if _, resp := ctlDo(t, m, tc.req); resp.OK || !strings.Contains(resp.Error, tc.want) {
			t.Errorf("%s: resp %+v, want error with %q", tc.name, resp, tc.want)
		}
	}
	if len(m.creating) != 0 {
		t.Fatalf("a refused spawn must not start creating a worktree: %+v", m.creating)
	}
}

func TestCtlSpawnedWorktreeJoinsTheFeature(t *testing.T) {
	m := featureModel(t)
	m.ctrl = &Controller{cfg: config.Config{Editor: "cat", Agent: "cat", Shell: "sh", Keys: chordKeys()}}
	t.Cleanup(m.mgr.CloseAll)

	p, ch := pending(ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "c", Feature: "f"})
	wt := repo.Worktree{Repo: "r", Name: "c", Path: t.TempDir(), Branch: "c"}
	mm, _ := m.handleCtlSpawned(ctlSpawnedMsg{p: p, repo: m.groups[0].Repo, name: "c", wt: wt, provider: m.defaultAgentProvider, feature: "r/f"})
	m = mm.(Model)

	if resp := <-ch; !resp.OK || !strings.Contains(resp.Message, "part of feature r/f") {
		t.Fatalf("resp %+v", resp)
	}
	if got, ok := m.state.FeatureOf("r/c"); !ok || got != "r/f" {
		t.Fatalf("c should be in feature r/f, got %q", got)
	}
}

func TestCtlFeatureDropKeepsWorktrees(t *testing.T) {
	m := featureModel(t)
	m, resp := ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureDrop, Feature: "r/f"})
	if !resp.OK {
		t.Fatalf("drop: %+v", resp)
	}
	if _, resp = ctlDo(t, m, ctl.Request{Op: ctl.OpList}); len(resp.Worktrees) != 3 || resp.Worktrees[1].Feature != "" {
		t.Fatalf("worktrees should stay, without a feature: %+v", resp.Worktrees)
	}
}

// featureShow runs `feature show` for r/f and waits for its reply, which comes
// from a command because it reads the notes.
func featureShow(t *testing.T, m Model) ctl.Response {
	t.Helper()
	p, ch := pending(ctl.Request{Op: ctl.OpFeatureShow, Feature: "r/f"})
	_, cmd := m.ctlFeatureShow(p)
	if cmd != nil {
		cmd()
	}
	return <-ch
}

func TestCtlFeatureShowListsSessionsAndOpenQuestions(t *testing.T) {
	m := featureModel(t)
	notes := t.TempDir()
	m.state.Features["r/f"].Notes = notes
	decisions := "## Open questions for the user\n- R14: ask Tali\n- (Closed) done\n"
	if err := os.WriteFile(filepath.Join(notes, "decisions.md"), []byte(decisions), 0o644); err != nil {
		t.Fatal(err)
	}

	resp := featureShow(t, m)

	o := resp.Overview
	if !resp.OK || o == nil {
		t.Fatalf("resp = %+v", resp)
	}
	if len(o.Sessions) != 2 || o.Sessions[0].Key != "r/main" || o.Sessions[1].Key != "r/a" {
		t.Fatalf("want the manager, then a: %+v", o.Sessions)
	}
	if len(o.Questions) != 1 || o.Questions[0].Text != "R14: ask Tali" || o.Questions[0].Line != 2 || o.NotesProblem != "" {
		t.Fatalf("questions = %+v, problem %q", o.Questions, o.NotesProblem)
	}
}

func TestSortWaitingFirstKeepsTheOrderWithinEachGroup(t *testing.T) {
	// More than 12 sessions: below that Go sorts by insertion, which keeps the
	// order anyway, so the spec couldn't tell a stable sort from another one.
	var sessions []ctl.WorktreeInfo
	var wantWaiting, wantOthers []string
	for i := range 16 {
		key := fmt.Sprintf("r/s%02d", i)
		session := ctl.WorktreeInfo{Key: key, Agents: []ctl.AgentInfo{{Status: "idle"}}}
		if i%3 == 0 {
			session.Agents[0].Stage = "ready"
			wantWaiting = append(wantWaiting, key)
		} else {
			wantOthers = append(wantOthers, key)
		}
		sessions = append(sessions, session)
	}

	sortWaitingFirst(sessions)

	var keys []string
	for _, session := range sessions {
		keys = append(keys, session.Key)
	}
	want := append(wantWaiting, wantOthers...)
	if got := strings.Join(keys, " "); got != strings.Join(want, " ") {
		t.Fatalf("order = %s\nwant    %s", got, strings.Join(want, " "))
	}
}

func TestCtlFeatureShowSaysWhyThereAreNoQuestions(t *testing.T) {
	m := featureModel(t)
	notes := t.TempDir()

	m.state.Features["r/f"].Notes = notes
	if o := featureShow(t, m).Overview; o.NotesProblem != "no decisions.md in "+notes {
		t.Fatalf("missing file: %q", o.NotesProblem)
	}

	m.state.Features["r/f"].Notes = ""
	if o := featureShow(t, m).Overview; !strings.HasPrefix(o.NotesProblem, "no notes folder") {
		t.Fatalf("no notes: %q", o.NotesProblem)
	}
}

func TestCtlFeatureShowRefusesAnUnknownFeature(t *testing.T) {
	m := featureModel(t)

	_, resp := ctlDo(t, m, ctl.Request{Op: ctl.OpFeatureShow, Feature: "r/nope"})

	if resp.OK || !strings.Contains(resp.Error, "no feature r/nope") {
		t.Fatalf("resp = %+v", resp)
	}
}
