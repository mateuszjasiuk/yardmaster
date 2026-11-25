//go:build e2e

package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// A queued `ym ctl send` waits while the user has a draft in the agent's
// input box (docs/ctl.md). The first ten tests are the manual flows of the
// branch that built it; the rest cover its other key rules.

const heldSign = "1 queued · waiting for your draft"

// Flow 1.
func TestSendWhileTypingIsHeld(t *testing.T) {
	term, alpha := openAgent(t)

	term.Type("fix the")
	alpha.WaitBox("fix the")
	reply := send(term, "hi")

	if !strings.Contains(reply, "held: the user is typing") {
		t.Errorf("send reply = %q, want it to say the message is held", reply)
	}
	term.WaitForColor(heldSign, "yellow")
	assertHeld(t, term, alpha, 1, "fix the")
}

// Flow 2.
func TestEnterSendsTheDraftThenTheQueue(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("fix the")
	alpha.WaitBox("fix the")
	send(term, "hi")
	term.WaitFor(heldSign)

	term.Press("enter")
	alpha.WaitLog(`got: "fix the"`)
	alpha.WaitStatus("busy")
	term.WaitGone(heldSign)
	alpha.Idle()

	alpha.WaitLog(`got: "fix the"`, `got: "hi"`)
}

// Flow 3.
func TestCtrlCReleasesTheHold(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("fix the")
	alpha.WaitBox("fix the")
	send(term, "hi")
	term.WaitFor(heldSign)

	term.Press("ctrl+c")

	alpha.WaitLog(`got: "hi"`)
	term.WaitGone(heldSign)
}

// Flow 4, first half, and two Esc more than a second apart.
func TestOneEscKeepsTheHold(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("fix the")
	alpha.WaitBox("fix the")
	send(term, "hi")

	term.Press("esc")
	assertHeld(t, term, alpha, 1, "fix the")

	// The second Esc comes after the double-Esc window (1 s) closed.
	time.Sleep(1200 * time.Millisecond)
	term.Press("esc")
	assertHeld(t, term, alpha, 1, "fix the")
}

// Flow 4, second half: a double Esc arrives as one alt+esc key when both
// bytes come in one read, or as two Esc keys.
func TestDoubleEscReleasesTheHold(t *testing.T) {
	presses := map[string]func(term *Term){
		"one write": func(term *Term) { term.SendRaw("\x1b\x1b") },
		"two writes": func(term *Term) {
			term.Press("esc")
			time.Sleep(300 * time.Millisecond)
			term.Press("esc")
		},
	}
	for name, press := range presses {
		t.Run(name, func(t *testing.T) {
			term, alpha := openAgent(t)
			term.Type("fix the")
			alpha.WaitBox("fix the")
			send(term, "hi")
			term.WaitFor(heldSign)

			press(term)

			alpha.WaitLog(`got: "hi"`)
		})
	}
}

// Flow 5: Enter that picks a file in Claude's @ menu sends nothing, so the
// draft stays. More typing and an Enter that does send release it once the
// turn starts.
func TestFilePickKeepsTheHold(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("@ma")
	alpha.WaitBox("@ma")
	send(term, "hi")

	term.Press("enter")
	alpha.WaitBox("@ma ")
	assertHeld(t, term, alpha, 1, "@ma ")

	term.Type("fix")
	alpha.WaitBox("@ma fix")
	assertHeld(t, term, alpha, 1, "@ma fix")

	term.Press("enter")
	alpha.WaitStatus("busy")
	alpha.Idle()
	alpha.WaitLog(`got: "@ma fix"`, `got: "hi"`)
}

// After an Enter that sent nothing, ctrl+c still empties the box and frees
// the queue.
func TestCtrlCAfterAPickReleasesTheHold(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("@ma")
	alpha.WaitBox("@ma")
	send(term, "hi")
	term.Press("enter")
	alpha.WaitBox("@ma ")

	term.Press("ctrl+c")

	alpha.WaitLog(`got: "hi"`)
}

// Flow 6: a message typed while the agent is busy goes to Claude's own queue
// on Enter, so ym's queue is not held by it. Each message arrives whole.
func TestTypingWhileBusyDoesNotMixMessages(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("first")
	term.Press("enter")
	alpha.WaitStatus("busy")
	reply := send(term, "hi")
	if !strings.Contains(reply, "delivered when the agent is idle") {
		t.Errorf("send reply = %q, want it queued for idle, not held", reply)
	}

	term.Type("second")
	alpha.WaitBox("second")
	term.Press("enter")
	alpha.WaitLog(`got: "first"`, `got: "second"`)
	alpha.Idle()

	alpha.WaitLog(`got: "first"`, `got: "second"`, `got: "hi"`)
}

// Flow 7: keys that answer a permission prompt are not a draft.
func TestPromptAnswerDoesNotHold(t *testing.T) {
	term, alpha := openAgent(t)
	alpha.Waiting()

	term.Press("1")
	alpha.WaitLog("answered: 1")
	alpha.WaitStatus("busy")
	alpha.Idle()
	reply := send(term, "hi")

	if !strings.Contains(reply, "sent to") {
		t.Errorf("send reply = %q, want it sent at once", reply)
	}
	alpha.WaitLog("answered: 1", `got: "hi"`)
}

// Esc on a permission prompt stops the turn; it is not a draft either.
func TestEscOnAPromptDoesNotHold(t *testing.T) {
	term, alpha := openAgent(t)
	alpha.Waiting()

	term.Press("esc")
	alpha.WaitLog("answered: esc")
	alpha.WaitStatus("idle")
	reply := send(term, "hi")

	if !strings.Contains(reply, "sent to") {
		t.Errorf("send reply = %q, want it sent at once", reply)
	}
	alpha.WaitLog("answered: esc", `got: "hi"`)
}

// Flow 8: two held messages are counted in the sign and in ym ctl list, and
// go out together as one message.
func TestTwoHeldSendsGoAsOneMessage(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("fix the")
	alpha.WaitBox("fix the")
	send(term, "hi")
	send(term, "there")

	term.WaitForColor("2 queued · waiting for your draft", "yellow")
	assertHeld(t, term, alpha, 2, "fix the")
	if list := term.Ctl("list"); !strings.Contains(list, "queued=2  held") {
		t.Errorf("ym ctl list = %q, want queued=2  held", list)
	}

	term.Press("ctrl+c")
	alpha.WaitLog(`got: "hi\n\nthere"`)
}

// Flow 9.
func TestSendToAnIdleAgentIsDeliveredAtOnce(t *testing.T) {
	term, alpha := openAgent(t)

	reply := send(term, "hi")

	if !strings.Contains(reply, "sent to repo/e2e") {
		t.Errorf("send reply = %q, want it sent at once", reply)
	}
	alpha.WaitLog(`got: "hi"`)
}

// Flow 10: only a draft in the active agent holds the queue.
func TestDraftInAnotherAgentDoesNotHold(t *testing.T) {
	term, alpha := openAgent(t)
	term.Type("fix the")
	alpha.WaitBox("fix the")

	beta := term.NewAgent("repo/e2e", alpha)
	reply := send(term, "hi")

	if strings.Contains(reply, "held") {
		t.Errorf("send reply = %q, want it not held", reply)
	}
	beta.WaitLog(`got: "hi"`)
	if got := alpha.Box(); got != "fix the" {
		t.Errorf("Alpha's box = %q, want the draft untouched", got)
	}
	if got := alpha.Log(); len(got) != 0 {
		t.Errorf("Alpha got %q, want nothing", got)
	}
}

// A paste into the agent is a draft too.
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

	reply := send(term, "hi")

	if !strings.Contains(reply, "sent to") {
		t.Errorf("send reply = %q, want it sent at once", reply)
	}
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

func send(term *Term, text string) string {
	term.t.Helper()

	return term.Ctl("send", "repo/e2e", text)
}

// assertHeld gives ym two status polls to deliver, then checks that nothing
// went out: ym still lists n held messages, the agent's box still holds the
// draft, and the agent received nothing.
func assertHeld(t *testing.T, term *Term, a *Agent, n int, box string) {
	t.Helper()
	term.WaitPolls(2)

	wt := term.Worktree("repo/e2e")
	if wt.Queued != n || !wt.Held {
		t.Errorf("ym ctl list: queued=%d held=%v, want queued=%d held\n%s", wt.Queued, wt.Held, n, term.report())
	}
	if got := a.Box(); got != box {
		t.Errorf("%s's box = %q, want %q", a.Label, got, box)
	}
	if got := a.Log(); !slices.Equal(got, nil) {
		t.Errorf("%s got %q, want nothing", a.Label, got)
	}
}
