package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
)

// ctlRemoveQuiet is how long the user must not have typed before a `ym ctl
// remove` opens its panel, so the panel doesn't take a key meant for an agent.
const ctlRemoveQuiet = 1500 * time.Millisecond

// ctlRemoveGrace is how long a panel opened by `ym ctl remove` ignores keys,
// in case the user started typing just as it opened.
const ctlRemoveGrace = 500 * time.Millisecond

// ctlRemoveRetry is how often waiting remove requests look for a quiet moment.
const ctlRemoveRetry = 300 * time.Millisecond

// ctlRemoveRequest is a `ym ctl remove` waiting for the user's answer.
type ctlRemoveRequest struct {
	key       string // the worktree to remove, "repo/name"
	requester string // the worktree of the session that asked; "" when unknown
}

// ctlRemoveTickMsg asks waiting remove requests to look for a quiet moment.
type ctlRemoveTickMsg struct{}

// removeDoneMsg is the end of a worktree removal the user confirmed.
type removeDoneMsg struct {
	key          string
	deleteBranch bool
	err          error
}

// ctlRemove never deletes on its own: it queues the request, and ym asks the
// user with its usual remove panel on whatever screen they are on, at the
// first quiet moment. The requester hears the answer later as a message.
func (m Model) ctlRemove(p *ctl.Pending) (tea.Model, tea.Cmd) {
	it, err := m.ctlLookup(p.Req.Worktree)
	if err != nil {
		p.Fail(err)
		return m, nil
	}
	if it.view.WT.IsMain {
		p.Fail(fmt.Errorf("%s is the repo's main checkout and can't be removed", p.Req.Worktree))
		return m, nil
	}
	stillCreating := m.isCreating(it.repo.Name, it.view.WT.Branch)
	if stillCreating {
		p.Fail(fmt.Errorf("%s is still being created", p.Req.Worktree))
		return m, nil
	}

	key := wsKey(it.repo.Name, it.view.WT.Name)
	request := ctlRemoveRequest{key: key, requester: m.ctlRequester(p.Req.AgentToken)}
	if !m.ctlRemoveQueued(request) {
		m.ctlRemoves = append(m.ctlRemoves, request)
	}
	reply := "asked the user to confirm removing " + key + "; check `ym ctl list` later to see whether it is gone"
	if request.requester != "" {
		reply = "asked the user to confirm removing " + key + "; ym sends you a message with the answer"
	}
	p.Reply(ctl.Response{OK: true, Message: reply})

	m = m.showCtlRemove()
	if m.mode == modeConfirmRemove {
		return m, m.waitForCtlRemove()
	}

	return m, tea.Batch(m.flashCmd("ym ctl asks to remove "+key), m.waitForCtlRemove())
}

// handleCtlRemoveTick opens the panel for the first waiting request if the
// user is at a quiet moment, and keeps looking while requests wait.
func (m Model) handleCtlRemoveTick() (tea.Model, tea.Cmd) {
	m.ctlRemoveWaiting = false
	first, ok := m.firstCtlRemove()
	if !ok {
		return m, nil
	}
	if _, exists := m.activeByKey(first.key); !exists {
		// Removed some other way while it waited, or gone from disk.
		var answer tea.Cmd
		m, answer = m.answerCtlRemove(first.key, "ym ctl remove "+first.key+": the worktree no longer exists, so there was nothing to remove.", false)
		return m, tea.Batch(answer, m.waitForCtlRemove())
	}
	m = m.showCtlRemove()

	return m, m.waitForCtlRemove()
}

// showCtlRemove opens the remove panel for the first waiting request when the
// user is at a quiet moment: no key for ctlRemoveQuiet, and no overlay, form
// or other confirm open. The panel's cursor starts on "cancel", and it ignores
// keys for ctlRemoveGrace, so a stray enter can't remove a worktree.
func (m Model) showCtlRemove() Model {
	first, ok := m.firstCtlRemove()
	if !ok || !m.quietForCtlRemove() {
		return m
	}
	it, exists := m.activeByKey(first.key)
	if !exists {
		return m
	}

	m = m.beginRemove(it)
	if m.mode != modeConfirmRemove {
		return m
	}
	m.confirm.context = append(m.confirm.context, "requested through ym ctl")
	m.confirm.fromCtl = true
	m.confirm.shownAt = time.Now()
	m.confirm.cursor = len(m.confirm.options) - 1 // "cancel"

	return m
}

// waitForCtlRemove schedules the next look for a quiet moment while remove
// requests wait, unless one is already scheduled.
func (m *Model) waitForCtlRemove() tea.Cmd {
	if len(m.ctlRemoves) == 0 || m.ctlRemoveWaiting {
		return nil
	}
	m.ctlRemoveWaiting = true

	return tea.Tick(ctlRemoveRetry, func(time.Time) tea.Msg { return ctlRemoveTickMsg{} })
}

// answerCtlRemove drops every waiting request to remove key and sends each
// requester text through its send queue. A requester whose own worktree was
// removed gets nothing: there is no one left to read it.
func (m Model) answerCtlRemove(key, text string, removed bool) (Model, tea.Cmd) {
	var cmds []tea.Cmd
	var waiting []ctlRemoveRequest
	for _, request := range m.ctlRemoves {
		if request.key != key {
			waiting = append(waiting, request)
			continue
		}
		if request.requester == "" || (removed && request.requester == key) {
			continue
		}
		var send tea.Cmd
		m, send, _ = m.enqueue(request.requester, text)
		cmds = append(cmds, send)
	}
	m.ctlRemoves = waiting

	return m, tea.Batch(cmds...)
}

// removeDone reports a confirmed removal: an error in the bar, and the answer
// to any session that asked for it through `ym ctl remove`.
func (m Model) removeDone(msg removeDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.setError(msg.err.Error())
	}
	m, answer := m.answerCtlRemove(msg.key, removeOutcome(msg), msg.err == nil)

	return m, tea.Batch(m.loadCmd(), answer, m.waitForCtlRemove())
}

// removeOutcome is the message a requester gets once the removal ended, e.g.
// "ym ctl remove r/b: the user removed it and kept its branch."
func removeOutcome(msg removeDoneMsg) string {
	prefix := "ym ctl remove " + msg.key + ": "
	if msg.err != nil {
		return prefix + "the user confirmed, but removing failed: " + msg.err.Error()
	}
	if msg.deleteBranch {
		return prefix + "the user removed it and deleted its branch."
	}

	return prefix + "the user removed it and kept its branch."
}

// ctlRequester is the worktree of the agent session token names, or "" when
// the request came from outside an agent ym hosts.
func (m Model) ctlRequester(token string) string {
	if token == "" {
		return ""
	}
	key, _, found := m.agentByToken(token)
	if !found {
		return ""
	}

	return key
}

// ctlRemoveQueued reports whether the same session already asked to remove
// the same worktree.
func (m Model) ctlRemoveQueued(request ctlRemoveRequest) bool {
	for _, waiting := range m.ctlRemoves {
		if waiting == request {
			return true
		}
	}

	return false
}

// firstCtlRemove is the oldest waiting remove request.
func (m Model) firstCtlRemove() (ctlRemoveRequest, bool) {
	if len(m.ctlRemoves) == 0 {
		return ctlRemoveRequest{}, false
	}

	return m.ctlRemoves[0], true
}

// quietForCtlRemove reports whether a remove panel may open now: nothing else
// holds the screen and the user hasn't typed for ctlRemoveQuiet.
func (m Model) quietForCtlRemove() bool {
	busy := m.screen == screenSetup || m.mode != modeNormal || m.overlayOpen()
	if busy {
		return false
	}

	return time.Since(m.lastKeyAt) >= ctlRemoveQuiet
}
