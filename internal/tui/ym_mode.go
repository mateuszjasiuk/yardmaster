package tui

import (
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/config"
	"github.com/mateuszjasiuk/yardmaster/internal/session"
)

// ymLetterBoxDelay is how long ym mode waits for a letter before it shows the box
// that lists them.
const ymLetterBoxDelay = time.Second

// actionScope is where an action's chord is ym's own key rather than input
// for the program in the pane.
type actionScope int

const (
	scopeEverywhere actionScope = iota
	// scopeAgentScreen: the usage key, only where the usage gauge is.
	scopeAgentScreen
	// scopeTerminalScreen: the pane keys, only on the terminal view.
	scopeTerminalScreen
	// scopeClosesHelpOnly: keys that only close help when it is open. The help
	// key (closing help answers it) and back (its target may be the screen
	// help covers).
	scopeClosesHelpOnly
)

// ymAction is one ym action, keyed by its `[keys]` name. Its chord comes from
// `[keys]` and its letter from `[leader]`, both by that name. stays keeps ym
// mode open after the letter, so it can be pressed again.
type ymAction struct {
	name  string
	title string
	stays bool
	scope actionScope
	run   func(Model) (tea.Model, tea.Cmd)
}

// ymActions lists every action a chord or a ym mode letter can run, the ones
// that stay in ym mode first. The board-only keys are not here: they work
// only inside the board.
var ymActions = []ymAction{
	{name: "goto_editor", title: "editor view", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.gotoScreen(screenEditor) }},
	{name: "goto_agent", title: "agent view", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.gotoScreen(screenAgent) }},
	{name: "goto_overview", title: "feature overview", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.gotoScreen(screenOverview) }},
	{name: "goto_term", title: "terminal view", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.gotoScreen(screenTerminal) }},
	{name: "cycle", title: "next view", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.cycleView(true) }},
	{name: "cycle_back", title: "previous view", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.cycleView(false) }},
	{name: "next_worktree", title: "next worktree", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.rotateWorktree(+1) }},
	{name: "prev_worktree", title: "previous worktree", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.rotateWorktree(-1) }},
	{name: "next_agent", title: "next agent", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.rotateSessionAgent(+1) }},
	{name: "prev_agent", title: "previous agent", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.rotateSessionAgent(-1) }},
	{name: "term_focus_left", title: "focus left", stays: true, scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) { return m.ymFocus(session.FocusLeft) }},
	{name: "term_focus_down", title: "focus down", stays: true, scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) { return m.ymFocus(session.FocusDown) }},
	{name: "term_focus_up", title: "focus up", stays: true, scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) { return m.ymFocus(session.FocusUp) }},
	{name: "term_focus_right", title: "focus right", stays: true, scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) { return m.ymFocus(session.FocusRight) }},
	{name: "term_scroll_up", title: "scroll up", stays: true, scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) { return m.ymScroll(-1) }},
	{name: "term_scroll_down", title: "scroll down", stays: true, scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) { return m.ymScroll(+1) }},
	{name: "attention", title: "waiting agent", stays: true, run: func(m Model) (tea.Model, tea.Cmd) { return m.jumpAttention() }},

	{name: "back", title: "back", scope: scopeClosesHelpOnly, run: func(m Model) (tea.Model, tea.Cmd) { return m.returnToPrevious() }},
	{name: "palette", title: "agent board", run: func(m Model) (tea.Model, tea.Cmd) { return m.openBoard() }},
	{name: "command_palette", title: "command palette", run: func(m Model) (tea.Model, tea.Cmd) { return m.openPalette() }},
	{name: "stack_popup", title: "stack popup", run: func(m Model) (tea.Model, tea.Cmd) { return m.openGhStackPopup() }},
	{name: "toggle_stacks", title: "collapse / expand stacks", run: func(m Model) (tea.Model, tea.Cmd) { return m.toggleStacks() }},
	{name: "highlight", title: "flag worktree", run: func(m Model) (tea.Model, tea.Cmd) {
		m.toggleHighlight()
		return m, nil
	}},
	{name: "side_panel", title: "session list", run: func(m Model) (tea.Model, tea.Cmd) { return m.toggleSidePanel() }},
	{name: "side_by_side", title: "side by side", run: func(m Model) (tea.Model, tea.Cmd) { return m.toggleSideBySide() }},
	{name: "picker", title: "deck", run: func(m Model) (tea.Model, tea.Cmd) { return m.togglePicker() }},
	{name: "global_config", title: "home workspace", run: func(m Model) (tea.Model, tea.Cmd) { return m.activateGlobalConfig() }},
	{name: "usage", title: "usage", scope: scopeAgentScreen, run: func(m Model) (tea.Model, tea.Cmd) { return m.ymUsage() }},
	{name: "help", title: "help", scope: scopeClosesHelpOnly, run: func(m Model) (tea.Model, tea.Cmd) {
		m.helpOpen, m.helpOffset = true, 0
		return m, nil
	}},
	{name: "quit", title: "quit ym", run: func(m Model) (tea.Model, tea.Cmd) { return m.askQuit() }},
	{name: "term_split_v", title: "split right", scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) {
		return m.onTerminal(func(m Model) (tea.Model, tea.Cmd) { return m.splitTerm(session.SplitV) })
	}},
	{name: "term_split_h", title: "split below", scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) {
		return m.onTerminal(func(m Model) (tea.Model, tea.Cmd) { return m.splitTerm(session.SplitH) })
	}},
	{name: "term_zoom", title: "zoom pane", scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) { return m.onTerminal(Model.toggleZoom) }},
	{name: "term_close", title: "close pane", scope: scopeTerminalScreen, run: func(m Model) (tea.Model, tea.Cmd) { return m.onTerminal(Model.closeTermPane) }},
}

// actionHint is how to run the action name: its chord when it has one, else
// the leader and its letter ("ctrl+space s"), else "".
func (m Model) actionHint(name string) string {
	if chord := m.keys.KeyChord(name); chord != "" {
		return chord
	}

	return m.leaderHint(name)
}

// leaderHint is the leader and the action's letter ("ctrl+space s"), or ""
// when ym mode is off or the action has no letter.
func (m Model) leaderHint(name string) string {
	letter := m.leader.Letters[name]
	if m.leader.Key == "" || letter == "" {
		return ""
	}

	return m.leader.Key + " " + letter
}

// ymLetterBoxMsg asks to show the letter box, unless a key came after it was sent.
type ymLetterBoxMsg struct{ seq int }

// isReservedActionKey reports whether s is one of ym's own chords that should
// still fire when it dismisses the help overlay (see dispatchKey). The help
// and back keys only close help (see scopeClosesHelpOnly). The usage key
// counts only on the agent screen and the terminal-pane keys only on the
// terminal screen: elsewhere they are input for the session, and running them
// would send the key to the session beneath.
func (m Model) isReservedActionKey(s string) bool {
	if s == "" {
		return false
	}
	for _, a := range ymActions {
		chord := m.keys.KeyChord(a.name)
		if chord != s {
			continue
		}
		switch a.scope {
		case scopeEverywhere:
			return true
		case scopeAgentScreen:
			return m.screen == screenAgent && m.usageEnabled()
		case scopeTerminalScreen:
			return m.screen == screenTerminal
		}
	}

	return false
}

// handleLeader runs ym mode around the normal key path: the leader key enters
// it, and while it is on every key is a letter. handled is false when the key
// goes the normal path.
func (m Model) handleLeader(msg tea.KeyPressMsg) (Model, tea.Cmd, bool) {
	isLeader := m.leader.Key != "" && msg.String() == m.leader.Key
	// The leader closes help and enters ym mode, as other reserved keys close
	// help and run. Where help covered a text input, a prompt or another
	// overlay, it only closes help, as it did before ym mode.
	closedHelp := isLeader && m.helpOpen && !m.ymMode
	if closedHelp {
		m.helpOpen, m.helpOffset = false, 0
	}
	if m.ymMode && !m.leaderAllowed() {
		m = m.stepAsideYMMode()
	}
	if m.ymMode {
		return m.handleYMKey(msg)
	}
	if isLeader && m.leaderAllowed() {
		m.ymMode = true
		cmd := m.ymLetterBoxCmd()
		return m, cmd, true
	}

	return m, nil, closedHelp
}

// leaveYMMode turns ym mode off and hides the letter box.
func (m Model) leaveYMMode() Model {
	m.ymMode, m.ymLetterBox, m.ymResume = false, false, false
	m.ymSeq++

	return m
}

// stepAsideYMMode turns ym mode off for an overlay, text input or prompt
// that needs the keys. Sticky ym mode comes back when it closes.
func (m Model) stepAsideYMMode() Model {
	m = m.leaveYMMode()
	m.ymResume = m.leader.Sticky

	return m
}

// resumeYMMode turns sticky ym mode back on once the keys are free again
// after it stepped aside.
func (m Model) resumeYMMode(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	if !m.ymResume || m.ymMode || !m.leaderAllowed() {
		return m, cmd
	}
	m.ymMode, m.ymResume = true, false
	box := m.ymLetterBoxCmd()

	return m, tea.Batch(cmd, box)
}

// actionForLetter returns the action whose letter is key, if one has it.
func (m Model) actionForLetter(key string) (ymAction, bool) {
	for _, a := range ymActions {
		if letter := m.leader.Letters[a.name]; letter != "" && letter == key {
			return a, true
		}
	}

	return ymAction{}, false
}

// ymLetterBoxCmd starts the wait for the letter box, counted from this key,
// or returns nil when the config turned the box off.
func (m *Model) ymLetterBoxCmd() tea.Cmd {
	m.ymSeq++
	seq := m.ymSeq
	if !m.leader.LetterBox {
		return nil
	}

	return tea.Tick(ymLetterBoxDelay, func(time.Time) tea.Msg { return ymLetterBoxMsg{seq: seq} })
}

// showYMLetterBox opens the letter box when no key came since msg was sent.
func (m Model) showYMLetterBox(msg ymLetterBoxMsg) Model {
	if m.ymMode && msg.seq == m.ymSeq {
		m.ymLetterBox = true
	}

	return m
}

// leaderAllowed reports whether the leader can work now: on a session screen
// or the deck in its normal mode, with no overlay, text input or confirm
// prompt taking the keys.
func (m Model) leaderAllowed() bool {
	if m.screen == screenSetup || m.overlayOpen() || m.confirmActive() {
		return false
	}

	return m.screen != screenPicker || m.mode == modeNormal
}

// handleYMKey reads one key in ym mode. The leader again sends it to the
// program; Esc leaves; a letter runs its action, and leaves unless the action
// stays or ym mode is sticky; any other key is dropped, and leaves unless ym
// mode is sticky.
func (m Model) handleYMKey(msg tea.KeyPressMsg) (Model, tea.Cmd, bool) {
	key := ymKey(msg)
	typeLetter := m.leader.Letters[config.TypeInPane]

	switch {
	case msg.String() == m.leader.Key:
		m = m.leaveYMMode()
		// x/vt writes nothing for a key with text, and ctrl+space must reach
		// the program as NUL.
		msg.Text = ""
		mm, cmd := m.dispatchKey(msg)
		return mm.(Model), cmd, true
	case typeLetter != "" && key == typeLetter:
		return m.leaveYMMode(), nil, true
	case key == "esc" && typeLetter == "":
		return m.leaveYMMode(), nil, true
	case key == "esc":
		// Esc means "stop typing" in nvim, so here it would teach the opposite
		// habit: it stays in ym mode and points to the letter that types.
		cmd := m.flashCmd("ym mode: " + typeLetter + " to type in the pane")
		return m, cmd, true
	case key == "space" && m.leader.Letters["command_palette"] != "":
		key = m.leader.Letters["command_palette"]
	}

	action, ok := m.actionForLetter(key)
	if !ok {
		if !m.leader.Sticky {
			m = m.leaveYMMode()
		}
		cmd := m.flashCmd("ym mode: " + key + " does nothing")
		return m, cmd, true
	}
	stays := action.stays || m.leader.Sticky
	if !stays {
		m = m.leaveYMMode()
	}
	mm, cmd := action.run(m)
	m = mm.(Model)
	if m.ymMode {
		if !m.leaderAllowed() {
			m = m.stepAsideYMMode()
		} else if !m.ymLetterBox {
			cmd = tea.Batch(cmd, m.ymLetterBoxCmd())
		}
	}

	return m, cmd, true
}

// ymKey names a key the way `[leader]` letters do. A shifted letter is its
// shifted character ("S", "|"), also from a kitty terminal that reports only
// the key and the shift.
func ymKey(msg tea.KeyPressMsg) string {
	if msg.Text != "" && msg.Text != " " {
		return msg.Text
	}
	if msg.Mod == tea.ModShift {
		if msg.ShiftedCode != 0 {
			return string(msg.ShiftedCode)
		}
		if unicode.IsLower(msg.Code) {
			return strings.ToUpper(string(msg.Code))
		}
	}

	return msg.String()
}

// cycleView moves one view right or left, on a session screen only.
func (m Model) cycleView(forward bool) (tea.Model, tea.Cmd) {
	if m.screen == screenPicker {
		return m, nil
	}

	return m.cycleScreen(forward), nil
}

// rotateSessionAgent moves to the next or previous agent, on a session screen
// only, as the chords do.
func (m Model) rotateSessionAgent(delta int) (tea.Model, tea.Cmd) {
	if m.screen == screenPicker {
		return m, nil
	}

	return m.rotateAgent(delta)
}

// togglePicker goes to the deck from a session, and from the deck back to the
// most recent worktree, as the picker chord does on each.
func (m Model) togglePicker() (tea.Model, tea.Cmd) {
	if m.screen != screenPicker {
		return m.returnToDeck()
	}
	if r, w, p, ok := m.mostRecentWorktree(); ok {
		return m.activate(r, w, p)
	}

	return m, nil
}

// ymFocus moves the focus one pane in dir: between nvim and the agent side by
// side, between terminal panes on the terminal view, and between the boxes of
// a feature's overview.
func (m Model) ymFocus(dir session.FocusDir) (tea.Model, tea.Cmd) {
	if m.screen == screenOverview && m.current != nil && m.overviewFeature() != "" {
		w, h := m.overviewSize()
		layout := m.overviewLayout(m.overviewFeature(), w, h)
		m.overviewFocus = overviewNeighbour(layout.columns, m.overviewFocus, dir)
		return m, nil
	}
	if m.sideBySideShown() {
		switch {
		case dir == session.FocusLeft && m.screen == screenAgent:
			return m.gotoScreen(screenEditor)
		case dir == session.FocusRight && m.screen == screenEditor:
			return m.gotoScreen(screenAgent)
		case dir == session.FocusUp || dir == session.FocusDown:
			return m.ymOnlyOnTerminal()
		}
		return m, nil
	}
	if m.screen != screenTerminal || m.current == nil {
		return m.ymOnlyOnTerminal()
	}

	w, h := m.sessionSize()
	m.mgr.FocusTermPaneDir(m.current.key, dir, w, h)

	return m, nil
}

// ymScroll walks the terminal pane's scrollback, on the terminal view only.
func (m Model) ymScroll(pages int) (tea.Model, tea.Cmd) {
	if m.screen != screenTerminal || m.current == nil {
		return m.ymOnlyOnTerminal()
	}

	return m.scrollTermPane(pages)
}

// askQuit goes to the deck and asks before quitting, also with no agent
// busy: one letter is easy to press by mistake, and quitting stops every
// session.
func (m Model) askQuit() (tea.Model, tea.Cmd) {
	m.screen = screenPicker
	m = m.beginQuitConfirm(m.busyHostedAgents(""))

	return m, nil
}

// ymOnlyOnTerminal leaves ym mode and says why the letter did nothing.
func (m Model) ymOnlyOnTerminal() (tea.Model, tea.Cmd) {
	if !m.leader.Sticky {
		m = m.leaveYMMode()
	}
	cmd := m.flashCmd("ym mode: only on the terminal view")
	return m, cmd
}

// onTerminal switches to the terminal view and runs a pane action there, as
// the palette rows do. A no-op without a current worktree.
func (m Model) onTerminal(run func(Model) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	if m.current == nil {
		return m, nil
	}
	m.screen = screenTerminal

	return run(m)
}

// ymUsage opens the usage overlay, as the palette row does.
func (m Model) ymUsage() (tea.Model, tea.Cmd) {
	if !m.usageEnabled() {
		cmd := m.flashCmd("ym mode: usage is off")
		return m, cmd
	}
	m.usageOpen = true

	return m, nil
}
