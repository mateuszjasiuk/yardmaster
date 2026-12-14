package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/config"
)

var (
	keyLeader = tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl}
	keySpace  = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
)

func letter(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

// ymModel is sidePanelModel with the default keys and leader, so the dropped
// chords are off as they are for a user without a config.
func ymModel(t *testing.T) Model {
	t.Helper()
	m, _, _ := sidePanelModel(t, 100)
	m.keys = config.Default().Keys
	m.leader = config.Default().Leader

	return m
}

func TestYMActionsCoverEveryKey(t *testing.T) {
	var names []string
	for _, a := range ymActions {
		names = append(names, a.name)
	}
	for _, name := range config.KeyNames() {
		if !config.IsBoardKey(name) && !slices.Contains(names, name) {
			t.Errorf("[keys] %s has no ym action", name)
		}
	}
	for _, name := range names {
		if !slices.Contains(config.KeyNames(), name) {
			t.Errorf("ym action %s is not a [keys] name", name)
		}
	}
	for name := range config.DefaultLeaderLetters() {
		if name != config.TypeInPane && !slices.Contains(names, name) {
			t.Errorf("default letter for %s has no ym action", name)
		}
	}
}

func TestYMModeMoveKeysStayOpen(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor

	m = typeKeys(t, m, keyLeader, letter('3'))
	if m.screen != screenAgent || !m.ymMode {
		t.Fatalf("3 should show the agent and keep ym mode, got screen %v ym %v", m.screen, m.ymMode)
	}
	m = typeKeys(t, m, letter('4'))
	if m.screen != screenOverview || !m.ymMode {
		t.Fatalf("4 should show the feature overview and keep ym mode, got screen %v ym %v", m.screen, m.ymMode)
	}
	m = typeKeys(t, m, letter('5'))
	if m.screen != screenTerminal || !m.ymMode {
		t.Fatalf("5 should show the terminal and keep ym mode, got screen %v ym %v", m.screen, m.ymMode)
	}
	m = typeKeys(t, m, letter('i'))
	if m.ymMode {
		t.Fatal("i should leave ym mode")
	}
}

func TestYMModeEscPointsToTheTypeLetter(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor

	m = typeKeys(t, m, keyLeader, keyEsc)
	if !m.ymMode || !strings.Contains(m.status, "ym mode: i to type in the pane") {
		t.Fatalf("esc should stay in ym mode and point to i, got ym %v status %q", m.ymMode, m.status)
	}

	m.leader.Letters[config.TypeInPane] = ""
	m = typeKeys(t, m, keyEsc)
	if m.ymMode {
		t.Fatal("with no type letter, esc should leave ym mode")
	}
}

func TestYMModeOpenKeysLeave(t *testing.T) {
	m := ymModel(t)

	m = typeKeys(t, m, keyLeader, letter('p'))
	if !m.paletteOpen || m.ymMode {
		t.Fatalf("p should open the palette and leave ym mode, got palette %v ym %v", m.paletteOpen, m.ymMode)
	}
	m = typeKeys(t, m, letter('z'))
	if got := m.paletteInput.Value(); got != "z" {
		t.Fatalf("the palette should own the next key, its search is %q", got)
	}
}

func TestYMModeSpaceOpensThePalette(t *testing.T) {
	m := ymModel(t)

	m = typeKeys(t, m, keyLeader, keySpace)
	if !m.paletteOpen || m.ymMode {
		t.Fatalf("space should open the palette and leave ym mode, got palette %v ym %v", m.paletteOpen, m.ymMode)
	}
}

func TestYMModeUnknownLetterLeavesAndIsDropped(t *testing.T) {
	m := ymModel(t)
	m.hintSeen = false

	m = typeKeys(t, m, keyLeader, letter('y'))
	if m.ymMode {
		t.Fatal("an unknown letter should leave ym mode")
	}
	if !strings.Contains(m.status, "ym mode: y does nothing") {
		t.Fatalf("status = %q, want the unknown letter named", m.status)
	}
	if m.hintSeen {
		t.Fatal("the letter must not reach the pane")
	}
}

func TestYMModeShiftedLetters(t *testing.T) {
	for name, key := range map[string]tea.KeyPressMsg{
		"text":  {Code: 's', Mod: tea.ModShift, ShiftedCode: 'S', Text: "S"},
		"kitty": {Code: 's', Mod: tea.ModShift, ShiftedCode: 'S'},
		"plain": {Code: 's', Mod: tea.ModShift},
	} {
		m := ymModel(t)
		before := m.stacksExpanded
		m = typeKeys(t, m, keyLeader, key)
		if m.stacksExpanded == before || m.ymMode {
			t.Errorf("%s: S should toggle stacks and leave ym mode", name)
		}
	}

	m := ymModel(t)
	before := m.sideBySide
	m = typeKeys(t, m, keyLeader, tea.KeyPressMsg{Code: '\\', Mod: tea.ModShift, ShiftedCode: '|'})
	if m.sideBySide == before {
		t.Error("| from a kitty terminal should toggle side by side")
	}
}

func TestYMModeLeaderTwiceSendsNUL(t *testing.T) {
	m := ymModel(t)
	m.screen = screenTerminal
	s := m.activeSession()

	// A kitty terminal may give the key a text; the pane must still get NUL.
	m = typeKeys(t, m, keyLeader, tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl, Text: " "}, keyEnter)
	if m.ymMode {
		t.Fatal("the leader twice should leave ym mode")
	}
	waitForSession(t, s, "^@")
}

func TestYMModeTermKeysOffTheTerminal(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor

	m = typeKeys(t, m, keyLeader, letter('j'))
	if m.ymMode || !strings.Contains(m.status, "only on the terminal view") {
		t.Fatalf("j on the editor should leave ym mode and say why, got ym %v status %q", m.ymMode, m.status)
	}

	m = typeKeys(t, m, keyLeader, letter('v'))
	if m.screen != screenTerminal || len(m.current.ws.Terms) != 2 {
		t.Fatalf("v should switch to the terminal and split it, got screen %v and %d panes", m.screen, len(m.current.ws.Terms))
	}
}

func TestYMModeSideBySideFocus(t *testing.T) {
	m := ymModel(t)
	m.sideBySide = true
	m.width = 200
	m.screen = screenEditor
	if !m.sideBySideShown() {
		t.Skip("side by side needs a wider screen in this setup")
	}

	m = typeKeys(t, m, keyLeader, letter('l'))
	if m.screen != screenAgent || !m.ymMode {
		t.Fatalf("l side by side should move to the agent and stay, got screen %v ym %v", m.screen, m.ymMode)
	}
	m = typeKeys(t, m, letter('h'))
	if m.screen != screenEditor {
		t.Fatalf("h side by side should move back to nvim, got %v", m.screen)
	}
}

func TestYMModeLeaderClosesHelp(t *testing.T) {
	m := ymModel(t)
	m.helpOpen = true

	m = typeKeys(t, m, keyLeader)
	if m.helpOpen || !m.ymMode {
		t.Fatalf("the leader should close help and enter ym mode, got help %v ym %v", m.helpOpen, m.ymMode)
	}
}

func TestYMModeLeaderGoesToAnOpenOverlay(t *testing.T) {
	m := ymModel(t)
	mm, _ := m.openBoard()
	m = mm.(Model)

	m = typeKeys(t, m, keyLeader)
	if m.ymMode || !m.boardOpen {
		t.Fatalf("with the board open the leader is the board's key, got ym %v board %v", m.ymMode, m.boardOpen)
	}
}

func TestYMModeEndsOnClickAndPaste(t *testing.T) {
	m := ymModel(t)

	m = typeKeys(t, m, keyLeader)
	mm, _ := m.Update(tea.MouseClickMsg{X: 1, Y: 1})
	if mm.(Model).ymMode {
		t.Fatal("a click should leave ym mode")
	}

	m = typeKeys(t, m, keyLeader)
	mm, _ = m.Update(tea.PasteMsg{Content: "x"})
	if mm.(Model).ymMode {
		t.Fatal("a paste should leave ym mode")
	}
}

func TestYMModeDeckLetters(t *testing.T) {
	m := ymModel(t)

	m = typeKeys(t, m, keyLeader, letter('1'))
	if m.screen != screenPicker || m.ymMode {
		t.Fatalf("1 should go to the deck and leave ym mode, got screen %v ym %v", m.screen, m.ymMode)
	}
	m = typeKeys(t, m, keyLeader, letter('3'))
	if m.screen != screenAgent {
		t.Fatalf("3 on the deck should open the agent view, got %v", m.screen)
	}
}

func TestYMLetterBoxOffInConfig(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor
	m.leader.LetterBox = false

	mm, cmd := m.handleKey(keyLeader)
	m = mm.(Model)
	if !m.ymMode || cmd != nil {
		t.Fatalf("the leader should enter ym mode with no letter box wait, ym %v cmd %v", m.ymMode, cmd != nil)
	}
	mm, cmd = m.handleKey(letter('2'))
	if cmd != nil {
		t.Fatal("a letter should start no letter box wait")
	}
	if mm.(Model).ymLetterBox {
		t.Fatal("the letter box should stay closed")
	}
}

func TestYMLetterBoxWaitsForTheLatestKey(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor

	m = typeKeys(t, m, keyLeader)
	first := ymLetterBoxMsg{seq: m.ymSeq}
	m = typeKeys(t, m, letter('2'))
	m = m.showYMLetterBox(first)
	if m.ymLetterBox {
		t.Fatal("a tick sent before the latest key must not open the hint")
	}
	m = m.showYMLetterBox(ymLetterBoxMsg{seq: m.ymSeq})
	if !m.ymLetterBox {
		t.Fatal("the tick of the latest key should open the hint")
	}

	m = typeKeys(t, m, letter('i'), keyLeader)
	m = m.showYMLetterBox(first)
	if m.ymLetterBox {
		t.Fatal("a tick from an earlier ym mode must not open the hint")
	}
}

func TestReservedKeysComeFromTheActionTable(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor
	m.keys.StackPopup = "ctrl+s"

	if !m.isReservedActionKey("ctrl+s") {
		t.Error("a chord set in [keys] should be reserved")
	}
	if m.isReservedActionKey("") {
		t.Error("an empty key is never reserved")
	}
	if m.isReservedActionKey(m.keys.TermSplitV) {
		t.Error("a pane key is only reserved on the terminal view")
	}
	if m.isReservedActionKey(m.keys.Help) {
		t.Error("the help key only closes help")
	}
}

func TestYMModeLeaderOverHelpOnTheBoardOnlyClosesHelp(t *testing.T) {
	m := ymModel(t)
	mm, _ := m.openBoard()
	m = mm.(Model)
	m.helpOpen = true

	m, _, handled := m.handleLeader(keyLeader)
	if !handled {
		t.Fatal("the leader that closes help must not go on to the board")
	}
	if m.helpOpen || m.ymMode || !m.boardOpen {
		t.Fatalf("the leader over help on the board should only close help, got help %v ym %v board %v", m.helpOpen, m.ymMode, m.boardOpen)
	}
}

func TestYMModeSideBySideUpDownLeave(t *testing.T) {
	m := ymModel(t)
	m.sideBySide = true
	m.width = 200
	m.screen = screenEditor
	if !m.sideBySideShown() {
		t.Skip("side by side needs a wider screen in this setup")
	}

	m = typeKeys(t, m, keyLeader, letter('j'))
	if m.ymMode || !strings.Contains(m.status, "only on the terminal view") {
		t.Fatalf("j side by side should leave ym mode and say why, got ym %v status %q", m.ymMode, m.status)
	}
}

func TestStickyYMModeKeepsOnAfterOpenLetters(t *testing.T) {
	m := ymModel(t)
	m.leader.Sticky = true
	before := m.stacksExpanded

	m = typeKeys(t, m, keyLeader, letter('S'), letter('y'))
	if m.stacksExpanded == before || !m.ymMode {
		t.Fatalf("S should toggle stacks and keep sticky ym mode, got ym %v", m.ymMode)
	}
	if !strings.Contains(m.status, "ym mode: y does nothing") {
		t.Fatalf("an unknown letter should still say so, status %q", m.status)
	}
	m = typeKeys(t, m, letter('i'))
	if m.ymMode {
		t.Fatal("i should leave sticky ym mode")
	}
}

func TestStickyYMModeComesBackAfterAnOverlay(t *testing.T) {
	m := ymModel(t)
	m.leader.Sticky = true

	m = typeKeys(t, m, keyLeader, letter('p'))
	if !m.paletteOpen || m.ymMode {
		t.Fatalf("p should open the palette and step aside, got palette %v ym %v", m.paletteOpen, m.ymMode)
	}
	m = typeKeys(t, m, letter('z'))
	if got := m.paletteInput.Value(); got != "z" || m.ymMode {
		t.Fatalf("the palette should own the keys while open, search %q ym %v", got, m.ymMode)
	}
	m = typeKeys(t, m, keyEsc)
	if m.paletteOpen || !m.ymMode {
		t.Fatalf("closing the palette should bring sticky ym mode back, got palette %v ym %v", m.paletteOpen, m.ymMode)
	}
}

func TestYMModeNotStickyDoesNotComeBack(t *testing.T) {
	m := ymModel(t)

	m = typeKeys(t, m, keyLeader, letter('p'), keyEsc)
	if m.ymMode {
		t.Fatal("without sticky, closing the palette must not turn ym mode back on")
	}
}

func TestYMModeQAsksBeforeQuitting(t *testing.T) {
	m := ymModel(t)
	m.leader.Sticky = true

	m = typeKeys(t, m, keyLeader, letter('q'))
	if m.mode != modeConfirmQuit || m.screen != screenPicker || m.ymMode {
		t.Fatalf("q should ask on the deck and step aside, got mode %v screen %v ym %v", m.mode, m.screen, m.ymMode)
	}
	mm, cmd := m.handleKey(keyEsc)
	m = mm.(Model)
	if m.mode == modeConfirmQuit || !m.ymMode {
		t.Fatalf("esc should cancel and bring sticky ym mode back, got mode %v ym %v", m.mode, m.ymMode)
	}
	if cmd != nil {
		if _, quit := cmd().(tea.QuitMsg); quit {
			t.Fatal("esc must not quit")
		}
	}

	// Sticky ym mode is back on, so q alone asks again.
	m = typeKeys(t, m, letter('q'))
	_, cmd = m.handleKey(letter('y'))
	if cmd == nil {
		t.Fatal("y should quit")
	}
	if _, quit := cmd().(tea.QuitMsg); !quit {
		t.Fatal("y should quit")
	}
}
