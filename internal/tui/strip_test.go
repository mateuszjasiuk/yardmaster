package tui

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/config"
	"github.com/mateuszjasiuk/yardmaster/internal/ghstack"
	"github.com/mateuszjasiuk/yardmaster/internal/repo"
	"github.com/mateuszjasiuk/yardmaster/internal/session"
)

// stripModel returns a model w columns wide with the agent strip on and one
// open workspace per name in wts (all in repo "repo"); the last one is current.
func stripModel(t *testing.T, w int, wts ...string) Model {
	t.Helper()
	var keys []string
	for _, name := range wts {
		keys = append(keys, "repo/"+name)
	}
	return stripModelKeys(t, w, keys...)
}

// stripModelKeys is stripModel with "repo/worktree" keys, for several repos.
func stripModelKeys(t *testing.T, w int, keys ...string) Model {
	t.Helper()
	ctrl := &Controller{cfg: config.Config{
		Editor: "cat", Agent: drawingAgent(t), Shell: "sh",
		Keys:    config.Default().Keys,
		Display: config.Display{AgentStrip: true},
	}}
	mgr := session.NewManager()
	t.Cleanup(mgr.CloseAll)

	m := New(ctrl, mgr)
	m.sidePanel, m.sideBySide, m.hideContextSize = false, false, false // New reads the real state file
	mm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: 24})
	m = mm.(Model)
	for _, key := range keys {
		repoName, name, _ := strings.Cut(key, "/")
		dir := t.TempDir()
		m.active = append(m.active, activeItem{
			repo: repo.Repo{Name: repoName},
			view: WorktreeView{WT: repo.Worktree{Name: name, Path: dir}},
		})
		mm, _ = m.activate(repoName, name, dir)
		m = mm.(Model)
	}
	// Wait after opening them all, so the agents start side by side.
	for _, key := range keys {
		ws, _ := m.mgr.Workspace(key)
		for _, a := range ws.Agents {
			waitStarted(t, a)
		}
	}
	m.screen = screenEditor
	return m
}

// drawingAgent is a stand-in agent command that draws a line and keeps
// running, whatever arguments ym passes it. `cat` would print an error about
// those arguments and exit, and a pty may lose that last output.
func drawingAgent(t *testing.T) string {
	t.Helper()
	return scriptAgent(t, "echo ready\nexec cat >/dev/null")
}

// scriptAgent writes a stand-in agent command that runs the shell script body.
func scriptAgent(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	return path
}

// waitStarted waits until s has drawn or exited, so it no longer shows as
// starting.
func waitStarted(t *testing.T, s *session.Session) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for s.Starting() {
		if time.Now().After(deadline) {
			t.Fatal("the session never drew")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func barFirstRow(m Model) string {
	return ansi.Strip(strings.SplitN(m.renderBar(), "\n", 2)[0])
}

// barStripRow is the agent strip's own row in the bar while it shows.
func barStripRow(m Model) string {
	return ansi.Strip(strings.Split(m.renderBar(), "\n")[stripRow])
}

func TestAgentStripListsWorktreesByName(t *testing.T) {
	m := stripModel(t, 120, "zeta", "alpha", "mid")
	row := barStripRow(m)
	a, z, mid := strings.Index(row, "alpha"), strings.Index(row, "zeta"), strings.Index(row, "mid")
	if a < 0 || z < 0 || mid < 0 || !(a < mid && mid < z) {
		t.Fatalf("strip should list worktrees by name: %q", row)
	}
	if got := ansi.StringWidth(row); got > m.width {
		t.Fatalf("bar row width %d > %d: %q", got, m.width, row)
	}
}

func TestAgentStripShowsAttention(t *testing.T) {
	m := stripModel(t, 120, "alpha", "beta")
	ws, _ := m.mgr.Workspace("repo/alpha")
	if len(ws.Agents) == 0 {
		t.Skip("workspace started without an agent")
	}
	m.agentStatus = map[int]AgentStatus{ws.Agents[0].Pid(): {Status: "waiting"}}
	if row := barStripRow(m); !strings.Contains(row, "! alpha") {
		t.Fatalf("a waiting worktree should show \"! alpha\": %q", row)
	}
}

func TestAgentStripMarksCurrentWorktree(t *testing.T) {
	m := stripModel(t, 120, "alpha", "beta")
	raw, _ := m.agentStripLayout()
	blue := "38;2;130;170;255" // cAccent as a truecolor foreground

	if st := stripStyleOf(t, raw, "beta"); !strings.Contains(st, blue) || !strings.HasPrefix(st, "\x1b[4;") {
		t.Fatalf("the current worktree should be blue and underlined: %q", st)
	}
	if st := stripStyleOf(t, raw, "alpha"); strings.Contains(st, blue) {
		t.Fatalf("another worktree should not be blue: %q", st)
	}
}

// stripStyleOf is the escape code right before name in the raw strip. Underlined
// text is written one letter at a time, so it looks for the first letter only.
func stripStyleOf(t *testing.T, raw, name string) string {
	t.Helper()
	at := strings.Index(raw, "m"+name[:1])
	if at < 0 {
		t.Fatalf("no %s in %q", name, raw)
	}

	return raw[strings.LastIndex(raw[:at], "\x1b["):at]
}

// TestHighlightHandsOutColoursInOrder checks that each flag takes the first free
// colour, that clearing a flag frees its colour, and that a full pool wraps.
func TestHighlightHandsOutColoursInOrder(t *testing.T) {
	m := stripModel(t, 120, "a", "b", "c", "d") // d is current
	m.highlightColors = m.highlightColors[:2]

	m = pressCtrl(t, m, 'q')                    // d
	m = pressCtrl(t, pressCtrl(t, m, 'h'), 'q') // c
	m = pressCtrl(t, pressCtrl(t, m, 'h'), 'q') // b: the pool is used up
	want := map[string]int{"repo/d": 0, "repo/c": 1, "repo/b": 0}
	if !maps.Equal(m.highlighted, want) {
		t.Fatalf("flags = %v, want %v", m.highlighted, want)
	}

	m = pressCtrl(t, pressCtrl(t, m, 'l'), 'q') // c again clears it
	if _, ok := m.highlighted["repo/c"]; ok {
		t.Fatalf("a second press should clear c: %v", m.highlighted)
	}
	m = pressCtrl(t, m, 'h')
	m = pressCtrl(t, pressCtrl(t, m, 'h'), 'q') // a takes the colour c freed
	if got := m.highlighted["repo/a"]; got != 1 {
		t.Fatalf("a should take c's freed colour 1, got %d", got)
	}
}

func TestAgentStripShowsFlagColours(t *testing.T) {
	m := stripModel(t, 120, "alpha", "beta", "gamma") // gamma is current
	violet := "38;2;187;128;179"                      // the first default flag colour
	paleBlue := "38;2;178;204;214"                    // the second
	blue := "38;2;130;170;255"                        // cAccent
	m.highlighted["repo/alpha"] = 0
	m.highlighted["repo/gamma"] = 1
	raw, _ := m.agentStripLayout()

	if st := stripStyleOf(t, raw, "alpha"); !strings.Contains(st, violet) {
		t.Fatalf("a flagged worktree should show its colour: %q", st)
	}
	if st := stripStyleOf(t, raw, "beta"); strings.Contains(st, violet) || strings.Contains(st, paleBlue) {
		t.Fatalf("an unflagged worktree should have no flag colour: %q", st)
	}
	st := stripStyleOf(t, raw, "gamma")
	if !strings.Contains(st, paleBlue) || strings.Contains(st, blue) || !strings.HasPrefix(st, "\x1b[4;") {
		t.Fatalf("the flagged current worktree should be underlined in its colour: %q", st)
	}
}

func TestAgentStripStatusWinsOverFlag(t *testing.T) {
	m := stripModel(t, 120, "alpha", "beta")
	ws, _ := m.mgr.Workspace("repo/alpha")
	if len(ws.Agents) == 0 {
		t.Skip("workspace started without an agent")
	}
	m.highlighted["repo/alpha"] = 0
	m.agentStatus = map[int]AgentStatus{ws.Agents[0].Pid(): {Status: "waiting"}}
	raw, _ := m.agentStripLayout()

	if row := ansi.Strip(raw); !strings.Contains(row, "! alpha") {
		t.Fatalf("a waiting flagged worktree should show \"! alpha\": %q", row)
	}
	if st := stripStyleOf(t, raw, "!"); strings.Contains(st, "38;2;187;128;179") {
		t.Fatalf("waiting red should win over the flag colour: %q", st)
	}
}

func TestAgentStripOverflow(t *testing.T) {
	names := []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}
	m := stripModel(t, 40, names...)
	row := barStripRow(m)
	if !strings.Contains(row, "+") {
		t.Fatalf("a strip too wide for the bar should end with +N: %q", row)
	}
	if got := ansi.StringWidth(row); got > m.width {
		t.Fatalf("bar row width %d > %d: %q", got, m.width, row)
	}
}

func TestAgentStripClickOpensWorktree(t *testing.T) {
	m := stripModel(t, 120, "alpha", "beta")
	_, items := m.agentStripLayout()
	var target stripItem
	for _, it := range items {
		if it.group.key == "repo/alpha" {
			target = it
		}
	}
	if target.end == 0 {
		t.Fatal("strip has no alpha item")
	}
	mm, _ := m.handleMouseClick(tea.MouseClickMsg{X: target.start, Y: stripRow, Button: tea.MouseLeft})
	m = mm.(Model)
	if m.current == nil || m.current.key != "repo/alpha" {
		t.Fatalf("clicking alpha should open it, current = %v", m.current)
	}
}

func pressCtrl(t *testing.T, m Model, key rune) Model {
	t.Helper()
	mm, _ := m.handleKey(tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl})
	return mm.(Model)
}

func TestWorktreeKeysMoveLikeTabsAndWrap(t *testing.T) {
	m := stripModel(t, 120, "alpha", "beta", "gamma") // gamma is current

	want := []struct {
		key  rune
		name string
	}{
		{'l', "alpha"}, // wraps past the last
		{'l', "beta"},
		{'h', "alpha"},
		{'h', "gamma"}, // wraps past the first
	}
	for i, w := range want {
		m = pressCtrl(t, m, w.key)
		if m.current == nil || m.current.worktree != w.name {
			t.Fatalf("press %d: current = %v, want %s", i, m.current, w.name)
		}
	}
}

func TestWorktreeKeysReachWorktreesHiddenFromTheBar(t *testing.T) {
	m := stripModel(t, 40, "alpha-long-worktree", "beta-long-worktree", "gamma-long-worktree", "delta-long-worktree")
	_, items := m.agentStripLayout()
	if len(items) >= 4 {
		t.Fatalf("test needs a bar too narrow for every worktree, shows %d", len(items))
	}

	seen := map[string]bool{}
	for range 4 {
		m = pressCtrl(t, m, 'l')
		seen[m.current.worktree] = true
	}
	if len(seen) != 4 {
		t.Fatalf("four presses should visit all four worktrees, saw %v", seen)
	}
}

func TestWorktreeKeysWithoutCurrentWorktree(t *testing.T) {
	m := stripModel(t, 120, "alpha", "beta", "gamma")
	m.current, m.screen = nil, screenPicker
	if got := pressCtrl(t, m, 'l'); got.current == nil || got.current.worktree != "alpha" {
		t.Fatalf("ctrl+l should open the first worktree, current = %v", got.current)
	}
	if got := pressCtrl(t, m, 'h'); got.current == nil || got.current.worktree != "gamma" {
		t.Fatalf("ctrl+h should open the last worktree, current = %v", got.current)
	}
}

func TestWorktreeKeysLeavePromptsAlone(t *testing.T) {
	m := stripModel(t, 120, "alpha", "beta")
	m.screen = screenPicker
	m.mode = modeCreateName
	if got := pressCtrl(t, m, 'h'); got.current.worktree != "beta" || got.mode != modeCreateName {
		t.Fatalf("ctrl+h in the name input must not switch: %s, mode %v", got.current.worktree, got.mode)
	}

	m.screen = screenEditor
	m.mode = modeConfirmTermClose
	if got := pressCtrl(t, m, 'l'); got.current.worktree != "beta" {
		t.Fatalf("ctrl+l in a confirm prompt must not switch: %s", got.current.worktree)
	}
}

func TestWorktreeKeysFireThroughHelp(t *testing.T) {
	m := stripModel(t, 120, "alpha", "beta")
	m.helpOpen = true
	got := pressCtrl(t, m, 'l')
	if got.helpOpen || got.current.worktree != "alpha" {
		t.Fatalf("ctrl+l should close help and move, help %v, current %s", got.helpOpen, got.current.worktree)
	}
}

func TestAgentStripOff(t *testing.T) {
	m := stripModel(t, 120, "alpha")
	m.agentStrip = false
	if s, _ := m.agentStripLayout(); s != "" {
		t.Fatalf("strip should be empty when off: %q", s)
	}
}

func TestAgentStripGroupsByRepo(t *testing.T) {
	m := stripModelKeys(t, 140, "front/zeta", "back/alpha", "front/beta")
	row := barStripRow(m)
	want := "front: beta · zeta │ back: alpha"
	if !strings.Contains(row, want) {
		t.Fatalf("strip should group worktrees under their repo, want %q in %q", want, row)
	}

	// One repo needs no repo name.
	m = stripModel(t, 140, "alpha", "beta")
	if row := barStripRow(m); strings.Contains(row, "repo:") {
		t.Fatalf("a single repo should not be named: %q", row)
	}
}

func TestAgentStripKeepsRepoNamesLongest(t *testing.T) {
	m := stripModelKeys(t, 140, "front/zeta", "back/alpha", "front/beta")
	row := barStripRow(m)
	if !strings.Contains(row, "front: beta · zeta │ back: alpha") {
		t.Fatalf("with room, every repo shows its name: %q", row)
	}

	// Narrow the bar until something has to go: worktrees go before repo names.
	for !strings.Contains(row, "+") && m.width > minViableWidth {
		m.width--
		row = barStripRow(m)
	}
	if !strings.HasPrefix(row, "  front: ") || !strings.Contains(row, "+") {
		t.Fatalf("items should be dropped while the repo name stays: %q", row)
	}
}

// TestAgentStripGroupsByClaudeAccount checks that an extra account's worktrees
// come after the default account's, under their own repo name.
func TestAgentStripGroupsByClaudeAccount(t *testing.T) {
	m := stripModelKeys(t, 140, "front/zeta", "home/alpha", "back/beta")
	var homePath string
	for _, it := range m.active {
		if it.repo.Name == "home" {
			homePath = it.view.WT.Path
		}
	}
	m.ctrl.cfg.ClaudeAccounts = map[string]config.ClaudeAccount{
		"private": {ConfigDir: t.TempDir(), Folders: []string{homePath}},
	}

	if row, want := barStripRow(m), "front: zeta │ back: beta │ home: alpha"; !strings.Contains(row, want) {
		t.Fatalf("the private worktree should come last, under its account, want %q in %q", want, row)
	}
}

// stackStripModel is stripModel with branches a, b, c and d in one gh stack, in
// that order, and "beta" and "zed" outside it. "beta" is current.
func stackStripModel(t *testing.T) Model {
	t.Helper()
	m := stripModel(t, 140, "d", "a", "c", "b", "zed", "beta")
	m.stacksExpanded = false
	for i := range m.active {
		m.active[i].view.WT.Branch = m.active[i].view.WT.Name
	}
	stack := ghstack.Stacks{}
	for i, name := range []string{"a", "b", "c", "d"} {
		stack[name] = ghstack.Position{Stack: 4, Index: i + 1, Total: 4, Bottom: "a"}
	}
	m.ghStacks = map[string]ghstack.Stacks{"repo": stack}
	return m
}

func TestStripCollapsesStackYouAreNotIn(t *testing.T) {
	m := stackStripModel(t)
	if row, want := barStripRow(m), "⛁ #4 · beta · zed"; !strings.Contains(row, want) {
		t.Fatalf("want %q in %q", want, row)
	}
}

func TestStripExpandsTheCurrentStackInStackOrder(t *testing.T) {
	m := stackStripModel(t)
	mm, _ := m.activate("repo", "c", m.active[2].view.WT.Path)
	m = mm.(Model)
	if row, want := barStripRow(m), "⛁ #4: a · b · c · d · beta · zed"; !strings.Contains(row, want) {
		t.Fatalf("want %q in %q", want, row)
	}
}

func TestStripCollapsedStackShowsMostUrgentState(t *testing.T) {
	m := stackStripModel(t)
	ws, _ := m.mgr.Workspace("repo/b")
	if len(ws.Agents) == 0 {
		t.Skip("workspace started without an agent")
	}
	m.agentStatus = map[int]AgentStatus{ws.Agents[0].Pid(): {Status: "waiting"}}
	if row := barStripRow(m); !strings.Contains(row, "! ⛁ #4") {
		t.Fatalf("a waiting worktree should mark its collapsed stack: %q", row)
	}
}

func TestStripUnsubmittedStackUsesFirstBranch(t *testing.T) {
	m := stackStripModel(t)
	stack := m.ghStacks["repo"]
	for name, pos := range stack {
		pos.Stack = 0
		stack[name] = pos
	}
	if row := barStripRow(m); !strings.Contains(row, "⛁ a ·") {
		t.Fatalf("an unsubmitted stack should show its first branch: %q", row)
	}
}

func TestStripStackWithOneOpenWorktreeIsPlain(t *testing.T) {
	m := stripModel(t, 140, "a", "beta")
	m.stacksExpanded = false
	m.active[0].view.WT.Branch = "a"
	m.ghStacks = map[string]ghstack.Stacks{"repo": {"a": {Stack: 4, Index: 1, Total: 2, Bottom: "a"}}}
	if row := barStripRow(m); strings.Contains(row, "⛁") || !strings.Contains(row, "a · beta") {
		t.Fatalf("one open worktree needs no stack: %q", row)
	}
}

func TestToggleStacksShowsEveryStackAndIsSaved(t *testing.T) {
	m := stackStripModel(t)
	m = pressCtrl(t, m, 'y')
	if row, want := barStripRow(m), "⛁ #4: a · b · c · d · beta · zed"; !strings.Contains(row, want) {
		t.Fatalf("want %q in %q", want, row)
	}
	if !m.state.StacksExpanded {
		t.Fatal("the choice should be kept in the state")
	}

	m = pressCtrl(t, m, 'y')
	if row := barStripRow(m); !strings.Contains(row, "⛁ #4 · beta") {
		t.Fatalf("a second press should collapse again: %q", row)
	}
}

func TestWorktreeKeysTreatCollapsedStackAsOneStop(t *testing.T) {
	m := stackStripModel(t) // beta is current
	for _, name := range []string{"a", "b", "c", "d"} {
		m.state.LastOpened["repo/"+name] = 100
	}
	m.state.LastOpened["repo/c"] = 200

	want := []string{
		"zed",  // next after beta
		"c",    // wraps onto the collapsed stack: the worktree used last
		"d",    // now inside, so it goes through the stack
		"beta", // and out
	}
	for i, name := range want {
		m = pressCtrl(t, m, 'l')
		if m.current == nil || m.current.worktree != name {
			t.Fatalf("press %d: current = %v, want %s", i, m.current, name)
		}
		// Opening touches the state with the real time; keep c the last used.
		m.state.LastOpened["repo/c"] = 1 << 40
	}
}

func TestClickOnCollapsedStackOpensLastUsed(t *testing.T) {
	m := stackStripModel(t)
	for _, name := range []string{"a", "b", "c", "d"} {
		m.state.LastOpened["repo/"+name] = 100
	}
	m.state.LastOpened["repo/b"] = 200

	_, items := m.agentStripLayout()
	mm, _ := m.handleMouseClick(tea.MouseClickMsg{X: items[0].start, Y: stripRow, Button: tea.MouseLeft})
	m = mm.(Model)
	if m.current == nil || m.current.worktree != "b" {
		t.Fatalf("clicking the stack should open b, current = %v", m.current)
	}
}

// TestStripStackSitsOnItsOwnBackground checks that the stack's tint covers the
// stack from its name to its last worktree, and stops before the next one.
func TestStripStackSitsOnItsOwnBackground(t *testing.T) {
	m := stackStripModel(t)
	mm, _ := m.activate("repo", "c", m.active[2].view.WT.Path)
	m = mm.(Model)

	raw := strings.Split(m.renderBar(), "\n")[stripRow]
	tint := "48;2;26;28;37" // cStackBg as a truecolor background
	first, last := strings.Index(raw, tint), strings.LastIndex(raw, tint)
	if first < 0 {
		t.Fatalf("no stack background in %q", raw)
	}
	if before := ansi.Strip(raw[:first]); strings.Contains(before, "⛁") {
		t.Fatalf("the background should start at the stack's name, before it: %q", before)
	}
	tinted := ansi.Strip(raw[first:last])
	if !strings.Contains(tinted, "a · b · c") || strings.Contains(tinted, "beta") {
		t.Fatalf("the background should cover a to d and stop before beta: %q", tinted)
	}

	m = pressCtrl(t, m, 'l')
	m = pressCtrl(t, m, 'l') // to beta, so the stack collapses
	raw = strings.Split(m.renderBar(), "\n")[stripRow]
	if at := strings.Index(raw, tint); at < 0 || !strings.Contains(ansi.Strip(raw[at:]), "⛁ #4") {
		t.Fatalf("a collapsed stack keeps its background: %q", raw)
	}
}

func TestAgentStripHasItsOwnRow(t *testing.T) {
	m := stripModel(t, 90, "alpha", "beta", "a-very-long-worktree-name-for-the-label")

	if row := barFirstRow(m); strings.Contains(row, "alpha") || !strings.Contains(row, "repo / a-very-long-worktree-name-for-the-label") {
		t.Fatalf("the first row should keep the full label and no strip: %q", row)
	}
	rows := strings.Split(ansi.Strip(m.renderBar()), "\n")
	if len(rows) != 4 || rows[1] != "" || rows[2] != "  a-very-long-worktree-name-for-t… · alpha · beta" {
		t.Fatalf("the strip should have a plain row, after a blank one, before the line: %q", rows)
	}
	if rows[3] != strings.Repeat("─", m.width) {
		t.Fatalf("the last row should be the separator line: %q", rows[3])
	}
}

func TestStripRowShortensSessionsAndShiftsClicks(t *testing.T) {
	m := stripModel(t, 140, "alpha")
	m.screen = screenTerminal
	if m.barHeight() != 4 {
		t.Fatalf("bar height = %d, want 4 with the strip shown", m.barHeight())
	}
	if _, h := m.sessionSize(); h != m.height-4-m.sessionFooterH() {
		t.Fatalf("session height = %d, want %d", h, m.height-4-m.sessionFooterH())
	}

	w, h := m.sessionSize()
	if _, err := m.mgr.SplitTermPane("repo/alpha", t.TempDir(), m.ctrl.TermSpec(), session.SplitH, w, h); err != nil {
		t.Fatal(err)
	}
	ws := m.current.ws
	// The top pane's first row is screen row 4, under the icons, the blank row,
	// the strip and the line.
	m.handleMouseClick(tea.MouseClickMsg{X: 5, Y: 4, Button: tea.MouseLeft})
	if ws.ActiveTerm != 0 {
		t.Fatalf("a click on the first row under the bar should focus the top pane, active=%d", ws.ActiveTerm)
	}
}
