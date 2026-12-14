package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
)

// removeRequestModel is ctlModel with an agent hosted in r/a, whose token a
// `ym ctl remove` can carry, and the user away from the keyboard.
func removeRequestModel(t *testing.T) (Model, string) {
	t.Helper()
	ws, _, m := stageModel(t)
	m.lastKeyAt = time.Now().Add(-time.Minute)

	return m, ws.Agents[0].Token
}

// askRemove sends a `ym ctl remove` for key and returns the model and the reply.
func askRemove(t *testing.T, m Model, key, token string) (Model, ctl.Response) {
	t.Helper()
	p, ch := pending(ctl.Request{Op: ctl.OpRemove, Worktree: key, AgentToken: token})
	mm, _ := m.handleCtl(p)

	return mm.(Model), <-ch
}

// pastGrace makes an open ym ctl panel take keys, as it does after its first
// half second.
func pastGrace(m Model) Model {
	m.confirm.shownAt = time.Now().Add(-time.Second)
	return m
}

func pressOnPanel(t *testing.T, m Model, key tea.KeyPressMsg) (Model, tea.Cmd) {
	t.Helper()
	mm, cmd := m.handleKey(key)
	return mm.(Model), cmd
}

var (
	escKey   = tea.KeyPressMsg{Code: tea.KeyEscape}
	enterKey = tea.KeyPressMsg{Code: tea.KeyEnter}
	bKey     = tea.KeyPressMsg{Code: 'b', Text: "b"}
)

func TestCtlRemoveOpensOnTheAgentScreenWhenTheUserIsIdle(t *testing.T) {
	m, token := removeRequestModel(t)
	m.screen = screenAgent

	m, resp := askRemove(t, m, "r/b", token)
	if !resp.OK || !strings.Contains(resp.Message, "sends you a message") {
		t.Fatalf("resp %+v", resp)
	}
	if m.mode != modeConfirmRemove || m.screen != screenAgent {
		t.Fatalf("the panel should open on the agent screen: mode %v, screen %v", m.mode, m.screen)
	}
	if m.confirm.target == nil || m.confirm.target.view.WT.Name != "b" {
		t.Fatalf("the panel should target r/b: %+v", m.confirm.target)
	}
	if got := m.confirm.options[m.confirm.cursor].key; got != "esc" {
		t.Fatalf("the cursor should start on cancel, got %q", got)
	}
	if !strings.Contains(strings.Join(m.confirm.context, "\n"), "requested through ym ctl") {
		t.Fatalf("context %v", m.confirm.context)
	}
}

func TestCtlRemoveWaitsUntilTheUserStopsTyping(t *testing.T) {
	m, token := removeRequestModel(t)
	m.screen = screenAgent
	m.lastKeyAt = time.Now()

	m, _ = askRemove(t, m, "r/b", token)
	if m.mode != modeNormal || len(m.ctlRemoves) != 1 {
		t.Fatalf("a typing user should not get the panel yet: mode %v, waiting %v", m.mode, m.ctlRemoves)
	}
	if !m.ctlRemoveWaiting {
		t.Fatal("the returned model should know a look is scheduled, or a second tick loop starts")
	}

	m.lastKeyAt = time.Now().Add(-ctlRemoveQuiet)
	mm, _ := m.handleCtlRemoveTick()
	m = mm.(Model)
	if m.mode != modeConfirmRemove {
		t.Fatalf("after a quiet moment the panel should open, mode %v", m.mode)
	}
}

func TestCtlRemoveWaitsForAnOpenOverlay(t *testing.T) {
	m, token := removeRequestModel(t)
	m.boardOpen = true

	m, _ = askRemove(t, m, "r/b", token)
	mm, _ := m.handleCtlRemoveTick()
	m = mm.(Model)
	if m.mode != modeNormal {
		t.Fatalf("the panel should not open over the board, mode %v", m.mode)
	}

	m.boardOpen = false
	mm, _ = m.handleCtlRemoveTick()
	if mm.(Model).mode != modeConfirmRemove {
		t.Fatal("the panel should open once the board closes")
	}
}

func TestCtlRemovePanelIgnoresKeysRightAfterOpening(t *testing.T) {
	m, token := removeRequestModel(t)
	m.screen = screenAgent
	m, _ = askRemove(t, m, "r/b", token)

	m, cmd := pressOnPanel(t, m, bKey)
	if m.mode != modeConfirmRemove || cmd != nil {
		t.Fatalf("a key in the first half second must do nothing: mode %v", m.mode)
	}
}

func TestCtlRemoveCancelTellsTheRequester(t *testing.T) {
	m, token := removeRequestModel(t)
	m.screen = screenAgent
	m, _ = askRemove(t, m, "r/b", token)
	m = pastGrace(m)

	// enter picks the starting row, cancel.
	m, _ = pressOnPanel(t, m, enterKey)
	if m.mode != modeNormal || len(m.ctlRemoves) != 0 {
		t.Fatalf("enter on cancel should close the panel and answer: mode %v, waiting %v", m.mode, m.ctlRemoves)
	}
	queued := m.state.Queue("r/a")
	if len(queued) != 1 || queued[0] != "ym ctl remove r/b: the user chose not to remove it." {
		t.Fatalf("the requester should hear the answer, queue %q", queued)
	}
}

func TestCtlRemoveDoneTellsTheRequester(t *testing.T) {
	m, token := removeRequestModel(t)
	m.lastKeyAt = time.Now() // keep the panel closed; only the answer matters here
	m, _ = askRemove(t, m, "r/b", token)
	m, _ = askRemove(t, m, "r/a", token)

	mm, _ := m.removeDone(removeDoneMsg{key: "r/b", deleteBranch: true})
	m = mm.(Model)
	mm, _ = m.removeDone(removeDoneMsg{key: "r/a"})
	m = mm.(Model)

	queued := m.state.Queue("r/a")
	if len(queued) != 1 || queued[0] != "ym ctl remove r/b: the user removed it and deleted its branch." {
		t.Fatalf("only r/b's answer should go to r/a (it was removed itself), queue %q", queued)
	}
	if len(m.ctlRemoves) != 0 {
		t.Fatalf("both requests are answered, waiting %v", m.ctlRemoves)
	}
}

func TestCtlRemoveRequestsComeOneAfterAnother(t *testing.T) {
	m, token := removeRequestModel(t)
	m, _ = askRemove(t, m, "r/a", token)
	m, _ = askRemove(t, m, "r/b", token)
	m, _ = askRemove(t, m, "r/b", token) // the same request again counts once
	if len(m.ctlRemoves) != 2 {
		t.Fatalf("waiting %v", m.ctlRemoves)
	}
	if m.confirm.target.view.WT.Name != "a" {
		t.Fatalf("the oldest request goes first, panel for %q", m.confirm.target.view.WT.Name)
	}

	m = pastGrace(m)
	m, _ = pressOnPanel(t, m, escKey)
	mm, _ := m.handleCtlRemoveTick()
	m = mm.(Model)
	if m.mode != modeConfirmRemove || m.confirm.target.view.WT.Name != "b" {
		t.Fatalf("the next request should follow, mode %v", m.mode)
	}
}

func TestCtlRemoveViewDiffKeepsTheRequest(t *testing.T) {
	m, token := removeRequestModel(t)
	m.screen = screenAgent
	m, _ = askRemove(t, m, "r/b", token)
	m = pastGrace(m)

	m, _ = pressOnPanel(t, m, tea.KeyPressMsg{Code: 'v', Text: "v"})
	if !m.diffOpen || m.diffView.key != "r/b" || len(m.ctlRemoves) != 1 {
		t.Fatalf("v should open r/b's diff and keep the request: diff %v %q, waiting %v", m.diffOpen, m.diffView.key, m.ctlRemoves)
	}

	// x in the diff goes back to the panel for the same worktree, not the deck cursor's.
	m.activeCursor = 0
	m, _ = pressOnPanel(t, m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	if m.mode != modeConfirmRemove || m.confirm.target.view.WT.Name != "b" {
		t.Fatalf("x should reopen the panel for r/b, mode %v", m.mode)
	}
}

func TestDeckRemoveCancelLeavesACtlRequestWaiting(t *testing.T) {
	m, token := removeRequestModel(t)
	m.lastKeyAt = time.Now()
	m, _ = askRemove(t, m, "r/b", token)

	// The user opens the panel themselves with x, without seeing the request.
	m.activeCursor = 1
	m, _ = pressOnPanel(t, m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	if m.mode != modeConfirmRemove || m.confirm.fromCtl {
		t.Fatalf("x should open a user panel, mode %v", m.mode)
	}
	m, _ = pressOnPanel(t, m, escKey)
	if len(m.ctlRemoves) != 1 || len(m.state.Queue("r/a")) != 0 {
		t.Fatalf("cancelling the user's own panel must not answer the request: waiting %v", m.ctlRemoves)
	}
}

func TestCtlRemoveOfAGoneWorktreeIsAnswered(t *testing.T) {
	m, _ := removeRequestModel(t)
	m.ctlRemoves = []ctlRemoveRequest{{key: "r/gone", requester: "r/a"}}

	mm, _ := m.handleCtlRemoveTick()
	m = mm.(Model)
	queued := m.state.Queue("r/a")
	if len(m.ctlRemoves) != 0 || len(queued) != 1 || !strings.Contains(queued[0], "no longer exists") {
		t.Fatalf("waiting %v, queue %q", m.ctlRemoves, queued)
	}
}

func TestCtlRemoveWithoutAnAgentRepliesAsBefore(t *testing.T) {
	m := ctlModel(t)
	m, resp := askRemove(t, m, "r/b", "")
	if !resp.OK || !strings.Contains(resp.Message, "ym ctl list") {
		t.Fatalf("resp %+v", resp)
	}
	if len(m.ctlRemoves) != 1 || m.ctlRemoves[0].requester != "" {
		t.Fatalf("waiting %v", m.ctlRemoves)
	}
}

func TestCtlRemoveRefusesWhileCreating(t *testing.T) {
	m := ctlModel(t)
	m.beginCreating("r", "a", "a")
	m, resp := askRemove(t, m, "r/a", "")
	if resp.OK || resp.Error != "r/a is still being created" {
		t.Fatalf("resp %+v", resp)
	}
	if m.mode == modeConfirmRemove || len(m.ctlRemoves) != 0 {
		t.Fatalf("a refused remove must not ask the user: mode %v, waiting %v", m.mode, m.ctlRemoves)
	}
}
