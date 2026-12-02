package tui

import (
	"strings"
	"testing"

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

func TestYMModeColoursThePaneBorder(t *testing.T) {
	m := ymModel(t)
	m.screen = screenEditor
	// The SGR the ym colour starts with, then the box's corner.
	cyan := strings.Split(ymBorderStyle.Render("x"), "x")[0] + "╭"
	if strings.Contains(m.View().Content, cyan) {
		t.Fatal("the box should not have the ym colour outside ym mode")
	}

	m = typeKeys(t, m, keyLeader)
	if !strings.Contains(m.View().Content, cyan) {
		t.Fatal("the box border should take the ym colour in ym mode")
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
	for _, want := range []string{"move", "1 editor view", "] next worktree", "open", "s stack popup", "esc leave ym mode"} {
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

	m = typeKeys(t, m, keyEsc)
	if strings.Contains(ansi.Strip(m.View().Content), "esc leave ym mode") {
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
	for _, want := range []string{"ctrl+space ym mode", "ctrl+space g deck"} {
		if !strings.Contains(footer, want) {
			t.Errorf("the footer should show %q:\n%s", want, footer)
		}
	}
}
