package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/contextuse"
	"github.com/mateuszjasiuk/yardmaster/internal/state"
)

// contextModel is a strip model with the context mark on and alpha's session
// holding a reading of tokens, its last turn at.
func contextModel(t *testing.T, tokens int, at time.Time) Model {
	t.Helper()
	m := stripModel(t, 140, "alpha", "beta") // beta is current
	m.sidePanel = true
	m.ctrl.cfg.Usage.ContextHintTokens = 150000
	ws, _ := m.mgr.Workspace("repo/alpha")
	ws.Agents[0].SessionID = "s1"
	m.contextReadings = map[string]contextuse.Reading{"s1": {Tokens: tokens, At: at, TTL: time.Hour}}

	return m
}

func TestSidePanelMarksABigIdleSession(t *testing.T) {
	m := contextModel(t, 210000, time.Now())

	// Rows: the top row, "repo", then alpha's box.
	got := panelRows(m)[4]
	want := " ╰ ⌫ 210k " + strings.Repeat("─", sidePanelWidth-1-ansi.StringWidth("╰ ⌫ 210k ")-1) + "╯"
	if got != want {
		t.Fatalf("bottom border = %q, want %q", got, want)
	}
	if !strings.Contains(m.sidePanelRows()[4].text, dirtyStyle.Render("⌫ 210k")) {
		t.Fatalf("a warm cache should draw the mark in yellow: %q", m.sidePanelRows()[4].text)
	}
}

func TestSidePanelMarksAnExpiredCacheInRed(t *testing.T) {
	m := contextModel(t, 210000, time.Now().Add(-2*time.Hour))

	if !strings.Contains(m.sidePanelRows()[4].text, boldRed.Render("⌫ 210k")) {
		t.Fatalf("an expired cache should draw the mark in bold red: %q", m.sidePanelRows()[4].text)
	}
}

func TestCtlListReportsTheContextHint(t *testing.T) {
	m := contextModel(t, 210000, time.Now().Add(-2*time.Hour))

	_, agents := m.ctlAgents("repo/alpha")
	if agents[0].ContextHint != "cold" || agents[0].ContextTokens != 210000 {
		t.Fatalf("agent = %+v, want a cold hint with 210000 tokens", agents[0])
	}
	_, agents = m.ctlAgents("repo/beta")
	if agents[0].ContextHint != "" || agents[0].ContextTokens != 0 {
		t.Fatalf("a session without a reading should have no hint, got %+v", agents[0])
	}
}

func TestSidePanelHidesTheMarkWhileTheAgentWorks(t *testing.T) {
	m := contextModel(t, 210000, time.Now())
	ws, _ := m.mgr.Workspace("repo/alpha")
	m.agentStatus = map[int]AgentStatus{ws.Agents[0].Pid(): {Status: "busy"}}

	if got := panelRows(m)[4]; strings.Contains(got, contextGlyph) {
		t.Fatalf("a working agent should have no mark: %q", got)
	}
}

func TestSidePanelNoMarkUnderTheThresholdOrWhenOff(t *testing.T) {
	m := contextModel(t, 149000, time.Now())
	if got := panelRows(m)[4]; strings.Contains(got, contextGlyph) {
		t.Fatalf("a context under the threshold should have no mark: %q", got)
	}

	m = contextModel(t, 210000, time.Now())
	m.ctrl.cfg.Usage.ContextHintTokens = 0
	if got := panelRows(m)[4]; strings.Contains(got, contextGlyph) {
		t.Fatalf("threshold 0 should turn the mark off: %q", got)
	}
}

func TestContextSizeToggleHidesOnlyTheSessionListMark(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := contextModel(t, 210000, time.Now())
	m.state = state.Load()

	mm, cmd := m.toggleContextSize()
	m = mm.(Model)
	if got := panelRows(m)[4]; strings.Contains(got, contextGlyph) {
		t.Fatalf("a hidden context size should leave the mark out: %q", got)
	}
	if _, agents := m.ctlAgents("repo/alpha"); agents[0].ContextHint != "warm" {
		t.Fatalf("ym ctl list should keep the hint while the marks are hidden, got %+v", agents[0])
	}
	if cmd == nil {
		t.Fatal("the choice should be saved")
	}
	cmd()
	if !state.Load().HideContextSize {
		t.Fatal("the saved state should remember the hidden context size")
	}

	mm, cmd = m.toggleContextSize()
	if got := panelRows(mm.(Model))[4]; !strings.Contains(got, contextGlyph) {
		t.Fatalf("showing the context size again should bring the mark back: %q", got)
	}
	cmd()
	if state.Load().HideContextSize {
		t.Fatal("the saved state should remember the shown context size")
	}
}

func TestPaletteContextSizeRowFollowsTheState(t *testing.T) {
	const hideTitle, showTitle = "hide context size on the session list", "show context size on the session list"
	m := contextModel(t, 210000, time.Now())
	if !hasPaletteTitle(m, hideTitle) {
		t.Fatal("with the marks shown the palette should offer to hide them")
	}

	m.hideContextSize = true
	if !hasPaletteTitle(m, showTitle) {
		t.Fatal("with the marks hidden the palette should offer to show them")
	}

	m.ctrl.cfg.Usage.ContextHintTokens = 0
	offered := hasPaletteTitle(m, showTitle) || hasPaletteTitle(m, hideTitle)
	if offered {
		t.Fatal("with context_hint_tokens = 0 the palette should leave the row out")
	}
}

func TestBottomBorderKeepsALongStageWhole(t *testing.T) {
	const boxW = sidePanelWidth - 1
	mark := contextMark{text: "⌫ 210k", st: dirtyStyle}

	tests := []struct{ stage, want string }{
		{"review", "╰ ⌫ 210k " + strings.Repeat("─", boxW-ansi.StringWidth("╰ ⌫ 210k ")-len("review")-4) + " review ─╯"},
		{"sixteen chars ok", "╰ ⌫ " + strings.Repeat("─", boxW-4-16-4) + " sixteen chars ok ─╯"},
	}
	for _, tt := range tests {
		got := bottomBorder(lipgloss.RoundedBorder(), barSep, tt.stage, mark, boxW)
		if ansi.Strip(got) != tt.want {
			t.Errorf("stage %q: border = %q, want %q", tt.stage, ansi.Strip(got), tt.want)
		}
		if w := ansi.StringWidth(got); w != boxW {
			t.Errorf("stage %q: width = %d, want %d", tt.stage, w, boxW)
		}
	}
}

func TestPollContextReadsTheOpenSessionsTranscripts(t *testing.T) {
	m := stripModel(t, 140, "alpha")
	m.ctrl.cfg.Usage.ContextHintTokens = 150000
	m.ctrl.projectsDir = t.TempDir()
	ws, _ := m.mgr.Workspace("repo/alpha")
	ws.Agents[0].SessionID = "s1"
	it, _ := m.activeByKey("repo/alpha")

	dir := filepath.Join(m.ctrl.projectsDir, claudeProjectName(it.view.WT.Path))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","timestamp":"2026-11-30T10:00:00Z","message":{"model":"claude-opus-5-5","usage":{"input_tokens":2,"cache_read_input_tokens":200000,"cache_creation_input_tokens":0,"output_tokens":10}}}`
	if err := os.WriteFile(filepath.Join(dir, "s1.jsonl"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	msg := m.pollContextCmd()().(contextReadingsMsg)
	if got := msg.readings["s1"].Tokens; got != 200012 {
		t.Fatalf("Tokens = %d, want 200012 (readings %v)", got, msg.readings)
	}
}

// hasPaletteTitle reports whether the palette offers a row with this title.
func hasPaletteTitle(m Model, title string) bool {
	return slices.ContainsFunc(m.paletteCommands(), func(c paletteCmd) bool { return c.title == title })
}
