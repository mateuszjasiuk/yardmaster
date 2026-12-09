package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/agent"
	"github.com/mateuszjasiuk/yardmaster/internal/config"
	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/ghstack"
	"github.com/mateuszjasiuk/yardmaster/internal/repo"
	"github.com/mateuszjasiuk/yardmaster/internal/session"
	"github.com/mateuszjasiuk/yardmaster/internal/state"
)

func TestClaudeProjectName(t *testing.T) {
	got := claudeProjectName("/Users/me/Projects/yardmaster/.worktrees/orchestrator")
	want := "-Users-me-Projects-yardmaster--worktrees-orchestrator"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestLastAssistantText(t *testing.T) {
	transcript := strings.Join([]string{
		`{"type":"user","message":{"role":"user","content":"hi"}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"First reply."}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"x","name":"Bash","input":{}}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Done: "},{"type":"text","text":"tests pass."}]}}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"y","name":"Read","input":{}}]}}`,
		`not json at all`,
	}, "\n")
	got := lastAssistantText(strings.NewReader(transcript))
	if got != "Done:\ntests pass." {
		t.Fatalf("got %q", got)
	}
	if lastAssistantText(strings.NewReader("")) != "" {
		t.Fatal("empty transcript should give no message")
	}
}

func TestLastAssistantTextCaps(t *testing.T) {
	long := strings.Repeat("x", lastMessageMax+50)
	line := `{"type":"assistant","message":{"content":[{"type":"text","text":"` + long + `"}]}}`
	got := lastAssistantText(strings.NewReader(line))
	if len([]rune(got)) != lastMessageMax+2 || !strings.HasSuffix(got, " …") {
		t.Fatalf("got length %d", len([]rune(got)))
	}
}

// ctlModel is a deck with one repo and two closed worktrees, ready for a
// control request.
func ctlModel(t *testing.T) Model {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := New(&Controller{}, session.NewManager())
	m.groups = []Group{{
		Repo: repo.Repo{Name: "r", Path: "/r"},
		Worktrees: []WorktreeView{
			{WT: repo.Worktree{Repo: "r", Name: "(main)", Path: "/r", IsMain: true}},
			{WT: repo.Worktree{Repo: "r", Name: "a", Path: "/r/.worktrees/a", Branch: "a"}, HasBase: true, BaseBranch: "main", Ahead: 2},
			{WT: repo.Worktree{Repo: "r", Name: "b", Path: "/r/.worktrees/b", Branch: "b"}, Dirty: true, Add: 4, Del: 1},
		},
	}}
	m.groupsLoaded = true
	m.recomputeActive()
	return m
}

func pending(req ctl.Request) (*ctl.Pending, <-chan ctl.Response) {
	p, ch := ctl.NewPendingForTest(req)
	return p, ch
}

func TestCtlListShowsMainFirstAndReportsQueue(t *testing.T) {
	m := ctlModel(t)
	m.state.Enqueue("r/b", "later")
	p, ch := pending(ctl.Request{Op: ctl.OpList})
	m.handleCtl(p)
	resp := <-ch
	if !resp.OK || len(resp.Worktrees) != 3 {
		t.Fatalf("resp %+v", resp)
	}
	if main := resp.Worktrees[0]; main.Key != "r/main" || main.Base != "" {
		t.Fatalf("main = %+v", main)
	}
	a, b := resp.Worktrees[1], resp.Worktrees[2]
	if a.Key != "r/a" || a.Base != "main" || a.Ahead != 2 || a.Open {
		t.Fatalf("a = %+v", a)
	}
	if b.Key != "r/b" || !b.Dirty || b.Added != 4 || b.Queued != 1 {
		t.Fatalf("b = %+v", b)
	}
}

func TestCtlUnknownWorktree(t *testing.T) {
	m := ctlModel(t)
	for _, op := range []ctl.Op{ctl.OpSummary, ctl.OpInterrupt, ctl.OpStop, ctl.OpRemove} {
		p, ch := pending(ctl.Request{Op: op, Worktree: "r/zzz"})
		m.handleCtl(p)
		if resp := <-ch; resp.OK || !strings.Contains(resp.Error, "no worktree") {
			t.Fatalf("%s: resp %+v", op, resp)
		}
	}
}

func TestCtlSpawnRefusesExistingAndBadNames(t *testing.T) {
	m := ctlModel(t)
	p, ch := pending(ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "a", Text: "x"})
	m.handleCtl(p)
	if resp := <-ch; resp.OK || !strings.Contains(resp.Error, "already exists") {
		t.Fatalf("resp %+v", resp)
	}
	p, ch = pending(ctl.Request{Op: ctl.OpSpawn, Repo: "nope", Name: "c", Text: "x"})
	m.handleCtl(p)
	if resp := <-ch; resp.OK || !strings.Contains(resp.Error, "no repo") {
		t.Fatalf("resp %+v", resp)
	}
	p, ch = pending(ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "../c", Text: "x"})
	m.handleCtl(p)
	if resp := <-ch; resp.OK || !strings.Contains(resp.Error, "invalid name") {
		t.Fatalf("resp %+v", resp)
	}
}

func TestCtlSpawnRefusesBadModelNames(t *testing.T) {
	m := ctlModel(t)
	for _, model := range []string{"--force", "claude opus", "opus\n"} {
		p, ch := pending(ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "c", Model: model, Text: "x"})
		m.handleCtl(p)
		if resp := <-ch; resp.OK || !strings.Contains(resp.Error, "invalid model name") {
			t.Fatalf("%q: resp %+v", model, resp)
		}
	}
}

func TestCtlStopNeedsOpenWorkspace(t *testing.T) {
	m := ctlModel(t)
	p, ch := pending(ctl.Request{Op: ctl.OpStop, Worktree: "r/a"})
	m.handleCtl(p)
	if resp := <-ch; resp.OK || !strings.Contains(resp.Error, "not open") {
		t.Fatalf("resp %+v", resp)
	}
}

func TestCtlRemoveParksUntilDeckIdle(t *testing.T) {
	m := ctlModel(t)
	m.screen = screenAgent // the user is inside a session
	p, ch := pending(ctl.Request{Op: ctl.OpRemove, Worktree: "r/b"})
	mm, _ := m.handleCtl(p)
	m = mm.(Model)
	if resp := <-ch; !resp.OK || !strings.Contains(resp.Message, "confirm") {
		t.Fatalf("resp %+v", resp)
	}
	if m.ctlRemoveKey != "r/b" || m.mode != modeNormal {
		t.Fatalf("expected a parked request, got key %q mode %v", m.ctlRemoveKey, m.mode)
	}

	// Back on the deck, the confirm panel opens for that worktree.
	mm, _ = m.returnToDeck()
	m = mm.(Model)
	if m.mode != modeConfirmRemove || m.ctlRemoveKey != "" {
		t.Fatalf("mode %v, parked %q", m.mode, m.ctlRemoveKey)
	}
	if it, ok := m.selectedActive(); !ok || it.view.WT.Name != "b" {
		t.Fatalf("confirm targets %+v", it)
	}
	if !strings.Contains(strings.Join(m.confirm.context, "\n"), "requested through ym ctl") {
		t.Fatalf("context %v", m.confirm.context)
	}
}

func TestCtlRemoveRefusesWhileCreating(t *testing.T) {
	m := ctlModel(t)
	m.beginCreating("r", "a", "a")
	p, ch := pending(ctl.Request{Op: ctl.OpRemove, Worktree: "r/a"})
	mm, _ := m.handleCtl(p)
	m = mm.(Model)
	if resp := <-ch; resp.OK || resp.Error != "r/a is still being created" {
		t.Fatalf("resp %+v", resp)
	}
	if m.mode == modeConfirmRemove || m.ctlRemoveKey != "" {
		t.Fatalf("a refused remove must not ask the user: mode %v, parked %q", m.mode, m.ctlRemoveKey)
	}
}

func TestCtlRemoveShowsAtOnceOnIdleDeck(t *testing.T) {
	m := ctlModel(t)
	p, ch := pending(ctl.Request{Op: ctl.OpRemove, Worktree: "r/a"})
	mm, _ := m.handleCtl(p)
	m = mm.(Model)
	<-ch
	if m.mode != modeConfirmRemove {
		t.Fatalf("mode %v", m.mode)
	}
}

func TestQueueStateRoundTrip(t *testing.T) {
	m := ctlModel(t)
	m.state.Enqueue("r/a", "one")
	m.state.Enqueue("r/a", "two")
	if got := m.state.Queue("r/a"); len(got) != 2 {
		t.Fatalf("queue %v", got)
	}
	if text, ok := m.state.Dequeue("r/a"); !ok || text != "one" {
		t.Fatalf("dequeue %q %v", text, ok)
	}
	if text, ok := m.state.Dequeue("r/a"); !ok || text != "two" {
		t.Fatalf("dequeue %q %v", text, ok)
	}
	if _, ok := m.state.Dequeue("r/a"); ok {
		t.Fatal("queue should be empty")
	}
}

func TestRepoOfKey(t *testing.T) {
	if repoOfKey("r/a") != "r" {
		t.Fatal("repoOfKey")
	}
}

func TestWorktreePathIncludesMainCheckout(t *testing.T) {
	m := ctlModel(t)
	if p, ok := m.worktreePath("r/(main)"); !ok || p != "/r" {
		t.Fatalf("main checkout path = %q %v", p, ok)
	}
	if p, ok := m.worktreePath("r/a"); !ok || p != "/r/.worktrees/a" {
		t.Fatalf("worktree path = %q %v", p, ok)
	}
	if _, ok := m.worktreePath("r/gone"); ok {
		t.Fatal("a missing worktree should not resolve")
	}
}

func TestCtlOpenLeavesAnOpenWorkspaceAlone(t *testing.T) {
	m := ctlModel(t)
	if _, err := m.mgr.Activate("r/a", t.TempDir(), nil, session.SameSize(80, 24)); err != nil {
		t.Fatal(err)
	}
	p, ch := pending(ctl.Request{Op: ctl.OpOpen, Worktree: "r/a"})
	m.handleCtl(p)
	if resp := <-ch; !resp.OK || !strings.Contains(resp.Message, "already open") {
		t.Fatalf("resp %+v", resp)
	}
	for _, op := range []ctl.Op{ctl.OpOpen, ctl.OpReopen} {
		p, ch := pending(ctl.Request{Op: op, Worktree: "r/nope"})
		m.handleCtl(p)
		if resp := <-ch; resp.OK {
			t.Fatalf("%s on an unknown worktree should fail: %+v", op, resp)
		}
	}
}

func TestCheckStage(t *testing.T) {
	cases := []struct {
		text    string
		clear   bool
		want    string
		wantErr bool
	}{
		{text: "  step 2 ", want: "step 2"},
		{text: "sixteen-chars-ok", want: "sixteen-chars-ok"},
		{text: "seventeen-chars!!", wantErr: true},
		{text: "", wantErr: true},
		{text: "   ", wantErr: true},
		{text: "two\nlines", wantErr: true},
		{text: "tab\there", wantErr: true},
		{clear: true, want: ""},
		{text: "review", clear: true, wantErr: true},
	}
	for _, tc := range cases {
		got, err := checkStage(tc.text, tc.clear)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("checkStage(%q, %v) = %q, %v; want %q, err %v", tc.text, tc.clear, got, err, tc.want, tc.wantErr)
		}
	}
}

// stageModel has worktree r/a open with two agent sessions, the first active,
// and a helper that sends one stage request and returns the reply.
func stageModel(t *testing.T) (*session.Workspace, func(ctl.Request) ctl.Response, Model) {
	t.Helper()
	m := ctlModel(t)
	ws, err := m.mgr.Activate("r/a", t.TempDir(), []session.Spec{
		{Kind: session.Agent, SessionID: "first", Argv: []string{"cat"}},
		{Kind: session.Agent, SessionID: "second", Argv: []string{"cat"}},
	}, session.SameSize(80, 24))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.mgr.CloseAll)
	ws.ActiveAgent = 0
	stage := func(req ctl.Request) ctl.Response {
		req.Op = ctl.OpStage
		p, ch := pending(req)
		m.handleCtl(p)
		return <-ch
	}

	return ws, stage, m
}

func TestCtlStageSetsAndSavesASessionsStage(t *testing.T) {
	ws, stage, m := stageModel(t)

	if resp := stage(ctl.Request{Worktree: "r/a", Text: "in review"}); !resp.OK {
		t.Fatalf("a worktree's stage should go to its active session: %+v", resp)
	}
	if resp := stage(ctl.Request{AgentToken: ws.Agents[1].Token, Text: "step 2"}); !resp.OK {
		t.Fatalf("a session should set its own stage by its token: %+v", resp)
	}
	if ws.Agents[0].Stage != "in review" || ws.Agents[1].Stage != "step 2" {
		t.Fatalf("stages = %q, %q; want \"in review\", \"step 2\"", ws.Agents[0].Stage, ws.Agents[1].Stage)
	}
	saved, _ := m.savedAgents("r/a")
	if len(saved) != 2 || saved[0].Stage != "in review" || saved[1].Stage != "step 2" {
		t.Fatalf("the stages should be saved with the sessions: %+v", saved)
	}
}

func TestCtlSessionStartedFollowsTheNewConversation(t *testing.T) {
	ws, _, m := stageModel(t)
	started := func(req ctl.Request) ctl.Response {
		req.Op = ctl.OpSessionStarted
		p, ch := pending(req)
		m.handleCtl(p)
		return <-ch
	}

	newID := "4f1c2a9e-0b7d-4e6a-9c3f-2d8b5a7e1f00"
	if resp := started(ctl.Request{AgentToken: ws.Agents[1].Token, SessionID: newID}); !resp.OK {
		t.Fatalf("session-started should be accepted: %+v", resp)
	}
	if ws.Agents[0].SessionID != "first" || ws.Agents[1].SessionID != newID {
		t.Fatalf("session ids = %q, %q; want only the second to move", ws.Agents[0].SessionID, ws.Agents[1].SessionID)
	}
	saved, _ := m.savedAgents("r/a")
	if len(saved) != 2 || saved[1].SessionID != newID {
		t.Fatalf("the new id should be saved, so a restore resumes it: %+v", saved)
	}

	// ym refuses bad input itself, whatever the hook sent.
	for _, req := range []ctl.Request{
		{AgentToken: ws.Agents[1].Token, SessionID: ""},
		{AgentToken: ws.Agents[1].Token, SessionID: "../../etc/passwd"},
		{AgentToken: ws.Agents[1].Token, SessionID: strings.Repeat("a", 65)},
		{AgentToken: "no-such-token", SessionID: "abc"},
	} {
		if resp := started(req); resp.OK {
			t.Errorf("%+v should be refused: %+v", req, resp)
		}
	}
	if ws.Agents[1].SessionID != newID {
		t.Fatalf("a refused request should leave the id alone, got %q", ws.Agents[1].SessionID)
	}
}

func TestCtlStageRefusesBadInput(t *testing.T) {
	ws, stage, _ := stageModel(t)
	stage(ctl.Request{Worktree: "r/a", Text: "in review"})

	// ym refuses bad input itself, whatever the client checked.
	for _, req := range []ctl.Request{
		{Worktree: "r/a", Text: "far too long for the box"},
		{Worktree: "r/a", Text: ""},
		{AgentToken: "no-such-token", Text: "review"},
		{Worktree: "r/b", Text: "review"},
	} {
		if resp := stage(req); resp.OK {
			t.Errorf("%+v should be refused: %+v", req, resp)
		}
	}
	if ws.Agents[0].Stage != "in review" {
		t.Fatalf("a refused request should leave the stage alone, got %q", ws.Agents[0].Stage)
	}
}

func TestCtlStageClears(t *testing.T) {
	ws, stage, _ := stageModel(t)
	stage(ctl.Request{Worktree: "r/a", Text: "in review"})

	if resp := stage(ctl.Request{Worktree: "r/a", Clear: true}); !resp.OK || ws.Agents[0].Stage != "" {
		t.Fatalf("--clear should remove the stage: resp %+v, stage %q", resp, ws.Agents[0].Stage)
	}
}

func TestCheckDescription(t *testing.T) {
	cases := []struct {
		text    string
		clear   bool
		want    string
		wantErr bool
	}{
		{text: "  API reads in the overtime report ", want: "API reads in the overtime report"},
		{text: strings.Repeat("x", maxDescriptionWidth), want: strings.Repeat("x", maxDescriptionWidth)},
		{text: strings.Repeat("x", maxDescriptionWidth+1), wantErr: true},
		{text: "  ", wantErr: true},
		{text: "two\nlines", wantErr: true},
		{clear: true, want: ""},
		{text: "x", clear: true, wantErr: true},
	}
	for _, tc := range cases {
		got, err := checkDescription(tc.text, tc.clear)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("checkDescription(%q, %v) = %q, %v; want %q, err %v", tc.text, tc.clear, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestCtlDescribeSetsSavesAndClearsADescription(t *testing.T) {
	ws, _, m := stageModel(t)
	describe := func(req ctl.Request) ctl.Response {
		req.Op = ctl.OpDescribe
		p, ch := pending(req)
		m.handleCtl(p)
		return <-ch
	}

	if resp := describe(ctl.Request{AgentToken: ws.Agents[1].Token, Text: "Deck shows what a session is about"}); !resp.OK {
		t.Fatalf("a session should describe itself by its token: %+v", resp)
	}
	if resp := describe(ctl.Request{Worktree: "r/a", Text: "Overtime report"}); !resp.OK {
		t.Fatalf("a worktree's description should go to its active session: %+v", resp)
	}
	if ws.Agents[0].Description != "Overtime report" || ws.Agents[1].Description != "Deck shows what a session is about" {
		t.Fatalf("descriptions = %q, %q", ws.Agents[0].Description, ws.Agents[1].Description)
	}
	saved, _ := m.savedAgents("r/a")
	if len(saved) != 2 || saved[0].Description != "Overtime report" || saved[1].Description != "Deck shows what a session is about" {
		t.Fatalf("the descriptions should be saved with the sessions: %+v", saved)
	}

	if resp := describe(ctl.Request{Worktree: "r/a", Text: strings.Repeat("x", maxDescriptionWidth+1)}); resp.OK {
		t.Fatalf("a too long description should be refused: %+v", resp)
	}
	if resp := describe(ctl.Request{Worktree: "r/a", Clear: true}); !resp.OK || ws.Agents[0].Description != "" {
		t.Fatalf("--clear should remove the description: resp %+v, description %q", resp, ws.Agents[0].Description)
	}
	if ws.Agents[0].Stage != "" {
		t.Fatalf("describe should leave the stage alone, got %q", ws.Agents[0].Stage)
	}
}

func TestRestoredAgentKeepsItsStageAndDescription(t *testing.T) {
	m := ctlModel(t)
	m.ctrl = &Controller{cfg: config.Config{Agent: "cat"}}
	spec, err := m.restoreAgentSpec(state.AgentState{Provider: agent.Claude, SessionID: "s1", Label: "x", Stage: "QA", Description: "Overtime report"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Stage != "QA" {
		t.Fatalf("stage = %q, want the saved one", spec.Stage)
	}
	if spec.Description != "Overtime report" {
		t.Fatalf("description = %q, want the saved one", spec.Description)
	}
}

// TestClaudeAgentsGetTheirAccount checks that a Claude agent in a repo of an
// extra account starts with that account's config folder, also when the
// worktree sits outside the repo, and that other agents are left alone.
func TestClaudeAgentsGetTheirAccount(t *testing.T) {
	m := ctlModel(t)
	m.ctrl = &Controller{cfg: config.Config{ClaudeAccounts: map[string]config.ClaudeAccount{
		"private": {ConfigDir: "/home/.mjclaude", Folders: []string{"/r"}},
	}}}
	m.groups[0].Worktrees = append(m.groups[0].Worktrees,
		WorktreeView{WT: repo.Worktree{Repo: "r", Name: "far", Path: "/elsewhere/far"}})
	m.groups = append(m.groups, Group{
		Repo:      repo.Repo{Name: "s", Path: "/s"},
		Worktrees: []WorktreeView{{WT: repo.Worktree{Repo: "s", Name: "(main)", Path: "/s", IsMain: true}}},
	})
	cases := map[string]string{
		"/r/.worktrees/a": "/home/.mjclaude",
		"/elsewhere/far":  "/home/.mjclaude",
		"/s":              "",
	}
	for dir, want := range cases {
		spec, err := m.prepareAgentSpec(dir, session.Spec{Provider: agent.Claude})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, e := range spec.Env {
			if v, ok := strings.CutPrefix(e, "CLAUDE_CONFIG_DIR="); ok {
				got = v
			}
		}
		if got != want {
			t.Errorf("%s: CLAUDE_CONFIG_DIR = %q, want %q", dir, got, want)
		}
	}
}

// mainModel is ctlModel plus a repo that has only its main checkout.
func mainModel(t *testing.T) Model {
	t.Helper()
	m := ctlModel(t)
	m.groups = append(m.groups, Group{
		Repo: repo.Repo{Name: "solo", Path: "/solo"},
		Worktrees: []WorktreeView{
			{WT: repo.Worktree{Repo: "solo", Name: "(main)", Path: "/solo", IsMain: true}},
		},
	})
	m.recomputeActive()
	return m
}

func TestMainRowFirstAndOnlyWhenUsed(t *testing.T) {
	m := mainModel(t)
	if len(m.active) != 3 || !m.active[0].view.WT.IsMain {
		t.Fatalf("main should be first in a repo with worktrees: %+v", m.active)
	}
	if _, listed := m.activeByKey("solo/(main)"); listed {
		t.Fatal("a repo with only a never-opened main should have no row")
	}

	m.state.Touch("r/b") // opening a worktree must not move it above main
	m.state.Touch("solo/(main)")
	m.recomputeActive()
	if !m.active[0].view.WT.IsMain || m.active[1].view.WT.Name != "b" {
		t.Fatalf("main should stay first: %+v", m.active)
	}
	if _, listed := m.activeByKey("solo/(main)"); !listed {
		t.Fatal("a main opened before should have a row")
	}
}

func TestPaletteOffersUnlistedMain(t *testing.T) {
	m := mainModel(t)
	has := func(m Model, title string) bool {
		for _, c := range m.paletteCommands() {
			if c.title == title {
				return true
			}
		}
		return false
	}
	if !has(m, "open main of solo") || has(m, "open main of r") {
		t.Fatal("the palette should offer main only for a repo the deck doesn't list it for")
	}

	m.state.Touch("solo/(main)")
	m.recomputeActive()
	if has(m, "open main of solo") {
		t.Fatal("a listed main needs no extra palette row")
	}
}

func TestCtlReachesMainByAlias(t *testing.T) {
	m := mainModel(t)
	for _, key := range []string{"r/main", "r/(main)", "solo/main"} {
		p, ch := pending(ctl.Request{Op: ctl.OpStop, Worktree: key})
		m.handleCtl(p)
		if resp := <-ch; resp.OK || !strings.Contains(resp.Error, "is not open") {
			t.Fatalf("%s should be found, and closed: %+v", key, resp)
		}
	}
}

func TestCtlRefusesSpawnAndRemoveOfMain(t *testing.T) {
	m := mainModel(t)
	p, ch := pending(ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "main", Text: "x"})
	m.handleCtl(p)
	if resp := <-ch; resp.OK || !strings.Contains(resp.Error, "main checkout") {
		t.Fatalf("spawn: %+v", resp)
	}

	p, ch = pending(ctl.Request{Op: ctl.OpRemove, Worktree: "r/main"})
	mm, _ := m.handleCtl(p)
	if resp := <-ch; resp.OK || !strings.Contains(resp.Error, "can't be removed") {
		t.Fatalf("remove: %+v", resp)
	}
	if mm.(Model).ctlRemoveKey != "" {
		t.Fatal("a refused remove must not wait for the user")
	}
}

func TestRealWorktreeNamedMainKeepsItsName(t *testing.T) {
	m := ctlModel(t)
	m.groups[0].Worktrees = append(m.groups[0].Worktrees, WorktreeView{
		WT: repo.Worktree{Repo: "r", Name: "main", Path: "/r/.worktrees/main", Branch: "main"},
	})
	m.recomputeActive()

	if got := m.ctlKey("r/main"); got != "r/main" {
		t.Fatalf("r/main should reach the real worktree, got %q", got)
	}
	keys := map[string]bool{}
	for _, w := range m.ctlWorktrees() {
		keys[w.Key] = true
	}
	if !keys["r/main"] || !keys["r/(main)"] {
		t.Fatalf("both should be listed under their own names: %v", keys)
	}
}

func TestNewSessionNamedMainOpensTheCheckout(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	m := New(&Controller{cfg: config.Config{
		Editor: "cat", Agent: "cat", Shell: "sh", Keys: chordKeys(),
	}}, session.NewManager())
	t.Cleanup(m.mgr.CloseAll)
	m.groups = []Group{{
		Repo: repo.Repo{Name: "solo", Path: dir},
		Worktrees: []WorktreeView{
			{WT: repo.Worktree{Repo: "solo", Name: "(main)", Path: dir, IsMain: true}},
		},
	}}
	m.groupsLoaded = true
	m.recomputeActive()

	mm, _ := m.beginCreateFor(m.groups[0].Repo)
	m = mm.(Model)
	m.nameInput.SetValue("main")
	mm, _ = m.handleCreateKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = mm.(Model)

	if m.current == nil || m.current.key != "solo/(main)" || m.current.path != dir {
		t.Fatalf("typing main should open the checkout, current = %+v", m.current)
	}
	if m.mode != modeNormal {
		t.Fatalf("the form should close, mode = %v", m.mode)
	}
	if _, listed := m.activeByKey("solo/(main)"); !listed {
		t.Fatal("the opened main should be listed on the deck")
	}
}

// ghStackModel is ctlModel with a real repo folder holding a gh stack state file
// in which a is first of two branches.
func ghStackModel(t *testing.T) (Model, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := ctlModel(t)
	m.groups[0].Repo.Path = dir
	writeGhStack(t, dir, `[{"branch": "a", "pullRequest": {"number": 11}}, {"branch": "x"}]`)
	return refreshGhStacks(t, m), dir
}

func writeGhStack(t *testing.T, repoDir, branches string) {
	t.Helper()
	state := `{"schemaVersion": 1, "stacks": [{"number": 7, "branches": ` + branches + `}]}`
	path := filepath.Join(repoDir, ".git", "gh-stack")
	before := ghstack.ModTime(repoDir)
	if err := os.WriteFile(path, []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
	// Two writes can land within one tick of the file clock, and ym re-reads
	// only a file whose time changed.
	if !before.IsZero() {
		later := before.Add(time.Second)
		if err := os.Chtimes(path, later, later); err != nil {
			t.Fatal(err)
		}
	}
}

func refreshGhStacks(t *testing.T, m Model) Model {
	t.Helper()
	mm, _ := m.Update(m.refreshGhStacksCmd()())
	return mm.(Model)
}

func TestCtlListReportsGhStackPosition(t *testing.T) {
	m, _ := ghStackModel(t)
	byKey := map[string]ctl.WorktreeInfo{}
	for _, w := range m.ctlWorktrees() {
		byKey[w.Key] = w
	}

	a := byKey["r/a"]
	if a.Stack != 7 || a.StackIndex != 1 || a.StackTotal != 2 || a.PR != 11 {
		t.Fatalf("a = %+v", a)
	}
	if b := byKey["r/b"]; b.StackTotal != 0 || b.PR != 0 {
		t.Fatalf("b is not in a stack: %+v", b)
	}
}

func TestBarLabelShowsGhStackPosition(t *testing.T) {
	m, _ := ghStackModel(t)
	label := func(worktree string) string {
		m.current = &workspaceRef{repo: "r", worktree: worktree, key: "r/" + worktree}
		return ansi.Strip(m.barContextLabel())
	}

	if got := label("a"); !strings.HasSuffix(got, "r / a  1/2 #11") {
		t.Errorf("a in a stack: %q", got)
	}
	if got := label("b"); !strings.HasSuffix(got, "r / b") {
		t.Errorf("b outside a stack: %q", got)
	}
}

func TestGhStackRefreshFollowsTheFile(t *testing.T) {
	m, dir := ghStackModel(t)
	state := filepath.Join(dir, ".git", "gh-stack")

	// An unchanged file is not read again.
	if msg := m.refreshGhStacksCmd()().(ghStacksMsg); len(msg.stacks) != 0 {
		t.Fatalf("an unchanged file should not be re-read: %+v", msg)
	}

	writeGhStack(t, dir, `[{"branch": "x"}, {"branch": "a"}, {"branch": "y"}]`)
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(state, later, later); err != nil {
		t.Fatal(err)
	}
	m = refreshGhStacks(t, m)
	if pos, _ := m.ghStackPosition("r", "a"); pos.Index != 2 || pos.Total != 3 || pos.PR != 0 {
		t.Fatalf("a after the change = %+v", pos)
	}

	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	m = refreshGhStacks(t, m)
	if _, ok := m.ghStackPosition("r", "a"); ok {
		t.Fatal("a removed file should clear the stack")
	}
}

// deckStackModel has worktrees a and b in repo r, in one gh stack with b at the
// bottom, so stack order differs from the deck's usual order.
func deckStackModel(t *testing.T) Model {
	t.Helper()
	m, dir := ghStackModel(t)
	writeGhStack(t, dir, `[{"branch": "b"}, {"branch": "a", "pullRequest": {"number": 11}}]`)
	return refreshGhStacks(t, m)
}

func TestDeckKeepsStackTogetherUnderHeader(t *testing.T) {
	m := deckStackModel(t)

	lines, rowItem := m.activeDisplay(60)
	var header, first, second = -1, -1, -1
	for i, line := range lines {
		plain := ansi.Strip(line)
		switch {
		case strings.Contains(plain, "⛁ #7"):
			header = i
			if rowItem[i] != -1 {
				t.Fatalf("the cursor must skip the stack header: %v", rowItem)
			}
		case strings.Contains(plain, "1/2"):
			first = i
		case strings.Contains(plain, "2/2 #11"):
			second = i
		}
	}
	if header < 0 || first != header+1 || second <= first {
		t.Fatalf("want header, then 1/2, then 2/2 #11, got:\n%s", ansi.Strip(strings.Join(lines, "\n")))
	}
}

func TestDeckCursorStaysOnWorktreeWhenStacksChange(t *testing.T) {
	m, dir := ghStackModel(t)
	m.selectActiveByKey("r/a")

	writeGhStack(t, dir, `[{"branch": "b"}, {"branch": "a"}]`)
	m = refreshGhStacks(t, m)

	if it, ok := m.selectedActive(); !ok || it.view.WT.Name != "a" {
		t.Fatalf("the cursor should stay on a, got %+v", it)
	}
}

func TestUsedAgentNamesSkipsDeletedWorktrees(t *testing.T) {
	m := ctlModel(t)
	if _, err := m.mgr.Activate("r/b", t.TempDir(), []session.Spec{
		{Kind: session.Agent, Title: "Abra", SessionID: "open", Argv: []string{"cat"}},
	}, session.SameSize(80, 24)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.mgr.CloseAll)
	m.state.SetAgents("r/a", []state.AgentState{{SessionID: "saved", Label: "Mew"}}, 0)
	m.state.SetAgents("r/gone", []state.AgentState{{SessionID: "old", Label: "Onix"}}, 0)

	used := m.usedAgentNames()

	if !used["Abra"] || !used["Mew"] {
		t.Errorf("open and saved names on the deck should be used: %v", used)
	}
	if used["Onix"] {
		t.Errorf("a saved name of a deleted worktree should be free: %v", used)
	}
}

func TestCtlSpawnForgetsAgentsOfARemovedWorktree(t *testing.T) {
	m := ctlModel(t)
	m.ctrl = &Controller{cfg: config.Config{Editor: "cat", Agent: "cat", Shell: "sh", Keys: config.Default().Keys}}
	m.state.SetAgents("r/c", []state.AgentState{{SessionID: "old", Label: "Onix"}}, 0)
	t.Cleanup(m.mgr.CloseAll)

	p, ch := pending(ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "c"})
	wt := repo.Worktree{Repo: "r", Name: "c", Path: t.TempDir(), Branch: "c"}
	mm, _ := m.handleCtlSpawned(ctlSpawnedMsg{p: p, repo: m.groups[0].Repo, name: "c", wt: wt, provider: m.defaultAgentProvider, model: "haiku"})
	m = mm.(Model)

	if resp := <-ch; !resp.OK {
		t.Fatalf("spawn: %+v", resp)
	}
	ws, _ := m.mgr.Workspace("r/c")
	if len(ws.Agents) != 1 || ws.Agents[0].SessionID == "old" {
		t.Fatalf("spawn should start one new agent, got %d, first %q", len(ws.Agents), ws.Agents[0].SessionID)
	}
}

func TestCtlSpawnNamesTheAgentFromTheList(t *testing.T) {
	m := ctlModel(t)
	m.ctrl = &Controller{cfg: config.Config{Editor: "cat", Agent: "cat", Shell: "sh", Keys: chordKeys(), AgentNames: []string{"Abra", "Mew"}}}
	if _, err := m.mgr.Activate("r/b", t.TempDir(), []session.Spec{
		{Kind: session.Agent, Title: "Abra", SessionID: "open", Argv: []string{"cat"}},
	}, session.SameSize(80, 24)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.mgr.CloseAll)

	p, ch := pending(ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "c"})
	wt := repo.Worktree{Repo: "r", Name: "c", Path: t.TempDir(), Branch: "c"}
	mm, _ := m.handleCtlSpawned(ctlSpawnedMsg{p: p, repo: m.groups[0].Repo, name: "c", wt: wt, provider: m.defaultAgentProvider, model: "haiku"})
	m = mm.(Model)

	if resp := <-ch; !resp.OK || !strings.Contains(resp.Message, "agent named Mew on model haiku") {
		t.Fatalf("the reply should name the free agent Mew and its model: %+v", resp)
	}
	ws, _ := m.mgr.Workspace("r/c")
	if got := ws.ActiveAgentSession().Title; got != "Mew" {
		t.Fatalf("the new agent should be Mew, got %q", got)
	}
}

func TestCtlSendAfterAClearGoesOutOnceTheClearIsDone(t *testing.T) {
	ws, _, m := stageModel(t)
	active, other := ws.Agents[0], ws.Agents[1]
	m.agentStatus = map[int]AgentStatus{active.Pid(): {Status: "idle"}, other.Pid(): {Status: "idle"}}
	send := func(text string) ctl.Response {
		p, ch := pending(ctl.Request{Op: ctl.OpSend, Worktree: "r/a", Text: text})
		mm, _ := m.handleCtl(p)
		m = mm.(Model)
		return <-ch
	}
	started := func(s *session.Session) {
		p, ch := pending(ctl.Request{Op: ctl.OpSessionStarted, AgentToken: s.Token, SessionID: "4f1c2a9e-0b7d-4e6a-9c3f-2d8b5a7e1f00"})
		mm, _ := m.handleCtl(p)
		m = mm.(Model)
		if resp := <-ch; !resp.OK {
			t.Fatalf("session-started should be accepted: %+v", resp)
		}
	}

	if resp := send("/clear"); !strings.HasPrefix(resp.Message, "sent to") {
		t.Fatalf("an idle agent should get /clear at once: %+v", resp)
	}
	resp := send("the handoff")
	if !strings.Contains(resp.Message, "hasn't started on the last message yet") {
		t.Fatalf("the reply should say the last message is still going out: %+v", resp)
	}
	it, _ := m.activeByKey("r/a")
	if info := m.ctlInfo(it); info.Wait != "sending" || info.Held {
		t.Fatalf("ym ctl list should say the queue waits on the last delivery: %+v", info)
	}

	started(other)
	m.deliverQueued() // the next status poll
	if got := len(m.state.Queue("r/a")); got != 1 {
		t.Fatalf("another agent's clear says nothing about the active one; queue has %d", got)
	}
	started(active)
	if got := len(m.state.Queue("r/a")); got != 1 {
		t.Fatalf("claude is still inside /clear when the hook comes: nothing should be pasted yet; queue has %d", got)
	}
	m.deliverQueued() // the next status poll
	if got := len(m.state.Queue("r/a")); got != 0 {
		t.Fatalf("the clear is done: the handoff should go at once, not after %s; queue has %d", queueRetry, got)
	}
}

func TestCtlSendAndListSayWhyTheQueueWaits(t *testing.T) {
	tests := []struct {
		name     string
		status   *AgentStatus
		draft    bool
		closed   bool
		wantWait string
		wantNote string
	}{
		{"the user's draft", &AgentStatus{Status: "idle"}, true, false, "held", "held: the user is typing"},
		{"a turn", &AgentStatus{Status: "busy"}, false, false, "busy", "the agent is busy"},
		{"a prompt", &AgentStatus{Status: "waiting", WaitingFor: "permission prompt"}, false, false, "prompt", "waits on a prompt"},
		{"no status yet", nil, false, false, "no-status", "ym has no status for the agent yet"},
		{"an ended agent", &AgentStatus{Status: "idle"}, false, true, "no-agent", "the worktree's agent is not running"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws, _, m := stageModel(t)
			s := ws.ActiveAgentSession()
			m.agentStatus = map[int]AgentStatus{}
			if tt.status != nil {
				m.agentStatus[s.Pid()] = *tt.status
			}
			if tt.draft {
				m.drafts[s] = draft{inputAt: time.Now()}
			}
			if tt.closed {
				s.Close()
			}

			p, ch := pending(ctl.Request{Op: ctl.OpSend, Worktree: "r/a", Text: "a note"})
			mm, _ := m.handleCtl(p)
			m = mm.(Model)
			if resp := <-ch; !strings.Contains(resp.Message, tt.wantNote) {
				t.Fatalf("reply = %q, want it to say %q", resp.Message, tt.wantNote)
			}
			it, _ := m.activeByKey("r/a")
			if info := m.ctlInfo(it); info.Wait != tt.wantWait || info.Held != tt.draft {
				t.Fatalf("wait = %q, held = %t; want %q, %t", info.Wait, info.Held, tt.wantWait, tt.draft)
			}
		})
	}
}
