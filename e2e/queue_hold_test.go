//go:build e2e

package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mateuszjasiuk/yardmaster/internal/tui"
)

// A queued `ym ctl send` waits while the user has a draft in the agent's
// input box (docs/ctl.md).

// heldSign is what the agent pane's top border shows while one message is
// held.
const heldSign = "1 queued · waiting for your draft"

// The reply says the message is held, and the agent pane shows the sign.
func TestSendWhileTypingIsHeld(t *testing.T) {
	term, alpha := openAgent(t)

	term.Type("fix the")
	alpha.WaitBox("fix the")
	reply := send(term, "hi")

	assertReply(t, reply, "held: the user is typing")
	term.WaitForColor(heldSign, "yellow")
	assertHeld(t, term, alpha, 1, "fix the")
}

// Enter sends the draft; the queue follows when that turn ends.
func TestEnterSendsTheDraftThenTheQueue(t *testing.T) {
	term, alpha := heldDraft(t)

	term.Press("enter")
	alpha.WaitLog(`got: "fix the"`)
	alpha.WaitStatus("busy")
	term.WaitGone(heldSign)
	assertQueuedDuringTurn(t, term, alpha, `got: "fix the"`)
	alpha.Idle()

	alpha.WaitLog(`got: "fix the"`, `got: "hi"`)
}

func TestCtrlCReleasesTheHold(t *testing.T) {
	term, alpha := heldDraft(t)

	term.Press("ctrl+c")

	alpha.WaitLog(`got: "hi"`)
	term.WaitGone(heldSign)
}

// One Esc keeps the draft, and so does a second one after the double-Esc
// window.
func TestOneEscKeepsTheHold(t *testing.T) {
	term, alpha := heldDraft(t)

	term.Press("esc")
	assertHeld(t, term, alpha, 1, "fix the")

	time.Sleep(tui.DraftEscWindow + 200*time.Millisecond)
	term.Press("esc")
	assertHeld(t, term, alpha, 1, "fix the")
}

// A double Esc arrives as one alt+esc key when both bytes come in one read,
// or as two Esc keys.
func TestDoubleEscReleasesTheHold(t *testing.T) {
	presses := map[string]func(term *Term){
		"one write": func(term *Term) { term.Type("\x1b\x1b") },
		"two writes": func(term *Term) {
			term.Press("esc")
			time.Sleep(300 * time.Millisecond)
			term.Press("esc")
		},
	}
	for name, press := range presses {
		t.Run(name, func(t *testing.T) {
			term, alpha := heldDraft(t)

			press(term)

			alpha.WaitLog(`got: "hi"`)
		})
	}
}

// Enter that picks a file in Claude's @ menu sends nothing, so the draft
// stays. More typing and an Enter that does send release it once the turn
// starts.
func TestFilePickKeepsTheHold(t *testing.T) {
	term, alpha := pickedFile(t)
	assertHeld(t, term, alpha, 1, "@ma ")

	term.Type("fix")
	alpha.WaitBox("@ma fix")
	assertHeld(t, term, alpha, 1, "@ma fix")

	term.Press("enter")
	alpha.WaitStatus("busy")
	assertQueuedDuringTurn(t, term, alpha, `got: "@ma fix"`)
	alpha.Idle()
	alpha.WaitLog(`got: "@ma fix"`, `got: "hi"`)
}

// After an Enter that sent nothing, ctrl+c still empties the box and frees
// the queue.
func TestCtrlCAfterAPickReleasesTheHold(t *testing.T) {
	term, alpha := pickedFile(t)

	term.Press("ctrl+c")

	alpha.WaitLog(`got: "hi"`)
}

// A message typed while the agent is busy goes to Claude's own queue on
// Enter, so ym's queue is not held by it. Each message arrives whole.
func TestTypingWhileBusyDoesNotMixMessages(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("first")
	term.Press("enter")
	alpha.WaitStatus("busy")

	assertReply(t, send(term, "hi"), "delivered when the agent is idle")
	term.Type("second")
	alpha.WaitBox("second")
	term.Press("enter")
	alpha.WaitLog(`got: "first"`, `got: "second"`)
	assertQueuedDuringTurn(t, term, alpha, `got: "first"`, `got: "second"`)
	alpha.Idle()

	alpha.WaitLog(`got: "first"`, `got: "second"`, `got: "hi"`)
}

// Keys that answer a permission prompt are not a draft.
func TestPromptAnswerDoesNotHold(t *testing.T) {
	term, alpha := openAgent(t)
	alpha.Waiting()

	term.Press("1")
	alpha.WaitLog("answered: 1")
	alpha.WaitStatus("busy")
	alpha.Idle()

	assertReply(t, send(term, "hi"), "sent to")
	alpha.WaitLog("answered: 1", `got: "hi"`)
}

// Esc on a permission prompt stops the turn; it is not a draft either.
func TestEscOnAPromptDoesNotHold(t *testing.T) {
	term, alpha := openAgent(t)
	alpha.Waiting()

	term.Press("esc")
	alpha.WaitLog("answered: esc")
	alpha.WaitStatus("idle")

	assertReply(t, send(term, "hi"), "sent to")
	alpha.WaitLog("answered: esc", `got: "hi"`)
}

// Two held messages are counted in the sign and in ym ctl list, and go out
// together as one message.
func TestTwoHeldSendsGoAsOneMessage(t *testing.T) {
	term, alpha := heldDraft(t)

	send(term, "there")

	term.WaitForColor("2 queued · waiting for your draft", "yellow")
	assertHeld(t, term, alpha, 2, "fix the")
	assertReply(t, term.Ctl("list"), "queued=2  held")
	term.Press("ctrl+c")
	alpha.WaitLog(`got: "hi\n\nthere"`)
}

func TestSendToAnIdleAgentIsDeliveredAtOnce(t *testing.T) {
	term, alpha := openAgent(t)

	assertReply(t, send(term, "hi"), "sent to repo/e2e")

	alpha.WaitLog(`got: "hi"`)
}

// Only a draft in the active agent holds the queue.
func TestDraftInAnotherAgentDoesNotHold(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("fix the")
	alpha.WaitBox("fix the")

	second := term.NewAgent("repo/e2e")
	assertReply(t, send(term, "hi"), "sent to")

	second.WaitLog(`got: "hi"`)
	assertUntouched(t, alpha, "fix the")
}

func TestPasteIsADraft(t *testing.T) {
	term, alpha := openAgent(t)

	term.Paste("fix the")
	alpha.WaitBox("fix the")
	send(term, "hi")

	assertHeld(t, term, alpha, 1, "fix the")
}

// Typing in the worktree's terminal is not a draft for its agent.
func TestTypingInTheTerminalDoesNotHold(t *testing.T) {
	term, alpha := openAgent(t)
	term.Press("alt+3")
	term.WaitFor("alt+x close") // the terminal's key hints
	term.Type("echo")
	term.WaitFor("echo")

	assertReply(t, send(term, "hi"), "sent to")

	alpha.WaitLog(`got: "hi"`)
}

// openAgent starts ym with one worktree, repo/e2e, and shows its agent.
func openAgent(t *testing.T) (*Term, *Agent) {
	t.Helper()
	term := Start(t)
	alpha := term.Spawn("e2e")
	term.OpenAgent(alpha)

	return term, alpha
}

// heldDraft opens the agent, types "fix the" and sends "hi", which ym holds.
func heldDraft(t *testing.T) (*Term, *Agent) {
	t.Helper()
	term, alpha := openAgent(t)
	term.Type("fix the")
	alpha.WaitBox("fix the")
	send(term, "hi")
	term.WaitFor(heldSign)

	return term, alpha
}

// pickedFile opens the agent, types "@ma", sends "hi", and presses the Enter
// that picks a file in the fake's @ menu.
func pickedFile(t *testing.T) (*Term, *Agent) {
	t.Helper()
	term, alpha := openAgent(t)
	term.Type("@ma")
	alpha.WaitBox("@ma")
	send(term, "hi")
	term.Press("enter")
	alpha.WaitBox("@ma ")

	return term, alpha
}

// send runs `ym ctl send repo/e2e text` and returns ym's reply.
func send(term *Term, text string) string {
	term.t.Helper()

	return term.Ctl("send", "repo/e2e", text)
}

// assertReply checks that ym ctl's output contains want.
func assertReply(t *testing.T, reply, want string) {
	t.Helper()
	if !strings.Contains(reply, want) {
		t.Errorf("ym ctl replied %q, want it to contain %q", reply, want)
	}
}

// assertHeld gives ym two status polls to deliver, then checks that nothing
// went out: ym still lists n held messages, the agent's input box still holds
// the draft, and the agent received nothing.
func assertHeld(t *testing.T, term *Term, a *Agent, n int, box string) {
	t.Helper()
	term.WaitPolls(2)

	wt := term.Worktree("repo/e2e")
	if wt.Queued != n || !wt.Held {
		t.Errorf("ym ctl list: queued=%d held=%v, want queued=%d held\n%s", wt.Queued, wt.Held, n, term.report())
	}
	assertUntouched(t, a, box)
}

// assertQueuedDuringTurn gives ym two status polls while the agent is busy,
// then checks that "hi" is still queued and the agent received only log.
func assertQueuedDuringTurn(t *testing.T, term *Term, a *Agent, log ...string) {
	t.Helper()
	term.WaitPolls(2)

	wt := term.Worktree("repo/e2e")
	if wt.Queued != 1 {
		t.Errorf("ym ctl list: queued=%d, want 1 during the turn\n%s", wt.Queued, term.report())
	}
	if got := a.Log(); !slices.Equal(got, log) {
		t.Errorf("%s got %q during the turn, want %q", a.Label, got, log)
	}
}

// assertUntouched checks that the agent's input box holds exactly box and the
// agent received nothing.
func assertUntouched(t *testing.T, a *Agent, box string) {
	t.Helper()
	if got := a.Box(); got != box {
		t.Errorf("%s's input box = %q, want %q", a.Label, got, box)
	}
	if got := a.Log(); len(got) != 0 {
		t.Errorf("%s got %q, want nothing", a.Label, got)
	}
}
