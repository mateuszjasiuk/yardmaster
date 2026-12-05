package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestYMModeShowsTheSignOnTheBar(t *testing.T) {
	m := ymModel(t)
	if strings.Contains(ansi.Strip(m.renderBar()), "YM") {
		t.Fatal("the bar should show no sign outside ym mode")
	}

	m = typeKeys(t, m, keyLeader)
	if bar := ansi.Strip(m.renderBar()); !strings.Contains(strings.Split(bar, "\n")[0], " YM ") {
		t.Fatalf("the bar should show the YM sign in ym mode:\n%s", bar)
	}
}

func TestYMModeKeepsThePaneBorder(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor
	// The SGR the focus colour starts with, then the box's corner.
	lit := strings.Split(accentStyle.Render("x"), "x")[0] + "╭"

	m = typeKeys(t, m, keyLeader)
	if !strings.Contains(m.View().Content, lit) {
		t.Fatal("ym mode should leave the pane border in the focus colour; the bar's sign shows the mode")
	}
}

func TestYMModeSignsTheFocusedPaneAndHidesItsCursor(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor
	if m.View().Cursor == nil {
		t.Fatal("outside ym mode the pane should show its cursor")
	}
	if strings.Contains(ansi.Strip(m.View().Content), "╰─ YM ─") {
		t.Fatal("outside ym mode the pane's bottom border should have no sign")
	}

	m = typeKeys(t, m, keyLeader)
	if m.View().Cursor != nil {
		t.Fatal("in ym mode the pane should hide its cursor")
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "╰─ YM ─") {
		t.Fatalf("in ym mode the pane's bottom border should show the YM sign:\n%s", view)
	}
	lines := strings.Split(view, "\n")
	_, h := m.sessionSize()
	top, bottom := lines[m.barHeight()], lines[m.barHeight()+h-1]
	if lipgloss.Width(bottom) != lipgloss.Width(top) {
		t.Fatalf("the signed bottom border should be as wide as the top one:\n%s\n%s", top, bottom)
	}
}

func TestYMLetterBoxBoxCoversThePaneWithoutResizingIt(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor
	m = typeKeys(t, m, keyLeader)
	before := strings.Split(m.View().Content, "\n")
	w, h := m.sessionSize()
	if strings.Contains(ansi.Strip(m.View().Content), "move") {
		t.Fatal("the hint box should wait for the tick")
	}

	m = m.showYMLetterBox(ymLetterBoxMsg{seq: m.ymSeq})
	view := ansi.Strip(m.View().Content)
	lines := strings.Split(view, "\n")
	for _, want := range []string{"move", "2 editor view", "] next worktree", "open", "s stack popup", "i type in the pane"} {
		if !strings.Contains(view, want) {
			t.Errorf("the hint box should list %q:\n%s", want, view)
		}
	}
	if len(lines) != len(before) {
		t.Fatalf("the hint box should take no rows: %d lines, was %d", len(lines), len(before))
	}
	if gw, gh := m.sessionSize(); gw != w || gh != h {
		t.Fatalf("the pane should keep its size %dx%d, got %dx%d", w, h, gw, gh)
	}
	if bottom := lines[m.barHeight()+h-1]; !strings.HasPrefix(bottom, "╰") {
		t.Fatalf("the box should stay above the pane's bottom border, got %q", bottom)
	}

	m = typeKeys(t, m, letter('i'))
	if strings.Contains(ansi.Strip(m.View().Content), "i type in the pane") {
		t.Fatal("leaving ym mode should hide the hint box")
	}
}

func TestPaletteShowsTheLeaderFormWithoutAChord(t *testing.T) {
	m := ymModel(t)

	hints := map[string]string{}
	for _, c := range m.paletteCommands() {
		hints[c.title] = c.hint
	}
	if got := hints["show the stack's PRs and reviews"]; got != "ctrl+space s" {
		t.Errorf("the stack popup row hint = %q, want the leader form", got)
	}
	if got := hints["open agent board (find a session)"]; got != "alt+a" {
		t.Errorf("the board row hint = %q, want its chord", got)
	}
	if got := hints["flag this worktree in the bar"]; got != "ctrl+space f" {
		t.Errorf("the flag row hint = %q, want the leader form", got)
	}

	m.keys.StackPopup = "ctrl+s"
	for _, c := range m.paletteCommands() {
		if c.title == "show the stack's PRs and reviews" && c.hint != "ctrl+s" {
			t.Errorf("a chord set in [keys] should win, got %q", c.hint)
		}
	}
}

func TestHelpShowsTheChordAndTheLetter(t *testing.T) {
	m := ymModel(t)
	help := ansi.Strip(renderAllHelp(m))

	for _, want := range []string{"after ctrl+space", "alt+a", "a       agent board"} {
		if !strings.Contains(help, want) {
			t.Errorf("help should show %q:\n%s", want, help)
		}
	}
	if !strings.Contains(help, "s       the stack's PRs") {
		t.Errorf("an action without a chord should still show its letter:\n%s", help)
	}

	m.leader.Key = ""
	if help := ansi.Strip(renderAllHelp(m)); strings.Contains(help, "after ctrl+space") {
		t.Error("with ym mode off the help should not name the leader")
	}
}

func TestSessionFooterShowsTheLeader(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor

	footer := ansi.Strip(m.sessionFooter())
	for _, want := range []string{"ctrl+space ym mode", "ctrl+space 1 deck"} {
		if !strings.Contains(footer, want) {
			t.Errorf("the footer should show %q:\n%s", want, footer)
		}
	}
}
