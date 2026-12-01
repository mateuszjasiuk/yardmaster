package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/agent"
	"github.com/mateuszjasiuk/yardmaster/internal/config"
	"github.com/mateuszjasiuk/yardmaster/internal/repo"
	"github.com/mateuszjasiuk/yardmaster/internal/session"
	"github.com/mateuszjasiuk/yardmaster/internal/state"
)

func sampleModel() Model {
	groups := []Group{
		{Repo: repo.Repo{Name: "yardmaster"}, Worktrees: []WorktreeView{
			{WT: repo.Worktree{Repo: "yardmaster", Name: "(main)", Branch: "main", IsMain: true}},
			{WT: repo.Worktree{Repo: "yardmaster", Name: "feat-login", Branch: "feat-login"}, Live: true, Dirty: true},
			{WT: repo.Worktree{Repo: "yardmaster", Name: "bugfix", Branch: "bugfix"}, Live: false},
		}},
		{Repo: repo.Repo{Name: "api"}, Worktrees: []WorktreeView{
			{WT: repo.Worktree{Repo: "api", Name: "(main)", Branch: "main", IsMain: true}},
			{WT: repo.Worktree{Repo: "api", Name: "spike", Branch: "spike"}, Live: true},
		}},
	}
	m := New(&Controller{cfg: config.Config{Keys: config.Default().Keys}}, session.NewManager())
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
	m = mm.(Model)
	m.groups = groups
	m.groupsLoaded = true
	m.recomputeMatches()
	m.recomputeActive()
	return m
}

func renderAllHelp(m Model) string {
	var pages []string
	previous := ""
	for offset := 0; offset < 100; offset++ {
		m.helpOffset = offset
		page := m.renderHelp(m.height - m.barHeight())
		if page == previous {
			break
		}
		pages = append(pages, page)
		previous = page
	}
	return strings.Join(pages, "\n")
}

func TestRenderLayout(t *testing.T) {
	m := sampleModel()
	out := m.renderDeck(m.height - m.barHeight())
	for _, want := range []string{"NEW", "ACTIVE", "yardmaster", "feat-login", "bugfix", "spike"} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q", want)
		}
	}
	if len(m.active) != 5 { // each repo's (main), feat-login, bugfix, spike
		t.Fatalf("active should hold 5 worktrees, got %d", len(m.active))
	}
	if testing.Verbose() {
		m.focus = focusActive
		t.Logf("\n%s", m.renderDeck(m.height-m.barHeight()))
	}
}

// TestActiveGrouping checks that each repo header appears once and worktree rows
// don't repeat the repo name (they're grouped under the header).
func TestActiveGrouping(t *testing.T) {
	m := sampleModel()
	m.focus = focusActive
	lines := m.renderActive(m.width-4, 50)
	joined := strings.Join(lines, "\n")
	// Worktree rows show only the worktree name, not "repo · name".
	if strings.Contains(joined, "·") {
		t.Errorf("active rows should not contain the 'repo · name' separator:\n%s", joined)
	}
}

func TestSelectionBarFillsWidth(t *testing.T) {
	m := sampleModel()
	m.focus = focusActive
	innerW := m.width - 4
	bar := m.activeRow(m.active[0], nil, true, innerW, 0)
	if w := lipgloss.Width(bar); w != innerW {
		t.Fatalf("selected row width = %d, want %d", w, innerW)
	}
}

func TestSelectionBarPreservesSemanticColors(t *testing.T) {
	for name, semantic := range map[string]string{
		"waiting": boldRed.Render("waiting · permission"),
		"ready":   boldGreen.Render("ready · new output"),
		"working": accentStyle.Render("working · 41s"),
	} {
		t.Run(name, func(t *testing.T) {
			selected := selBar("agent  "+semantic, 48)
			if !strings.Contains(ansi.Strip(selected), ansi.Strip(semantic)) {
				t.Fatalf("selection bar replaced %s semantic text:\n%s", name, selected)
			}
			// Every nested reset must immediately restore the selection style;
			// only selBar's final outer reset is allowed to leave it off.
			resets := strings.Count(selected, ansi.ResetStyle)
			restored := strings.Count(selected, ansi.ResetStyle+selANSI)
			if restored != resets-1 {
				t.Fatalf("selection background restored after %d/%d nested resets", restored, resets-1)
			}
			if w := lipgloss.Width(selected); w != 48 {
				t.Fatalf("selected row width = %d, want 48", w)
			}
		})
	}
}

// TestActiveRowStateCluster checks the right-aligned work-state cluster: ↑N
// when ahead, ↓M when behind, both when diverged, and a dim — when there is no
// base to compare against or the branch is level with it. Selected and
// unselected rows stay the same width so the cluster's column never shifts.
func TestActiveRowStateCluster(t *testing.T) {
	m := sampleModel()
	innerW := m.width - 4

	cases := []struct {
		name  string
		view  WorktreeView
		wants []string // each glyph is styled on its own, so match them separately
	}{
		{"ahead only", WorktreeView{WT: repo.Worktree{Name: "wt"}, HasBase: true, Ahead: 5}, []string{"↑5"}},
		{"behind only", WorktreeView{WT: repo.Worktree{Name: "wt"}, HasBase: true, Behind: 3}, []string{"↓3"}},
		{"diverged", WorktreeView{WT: repo.Worktree{Name: "wt"}, HasBase: true, Ahead: 5, Behind: 3}, []string{"↑5", "↓3"}},
		{"no base", WorktreeView{WT: repo.Worktree{Name: "wt"}}, []string{"—"}},
		{"level with main", WorktreeView{WT: repo.Worktree{Name: "wt"}, HasBase: true}, []string{"—"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			it := activeItem{repo: repo.Repo{Name: "r"}, view: tc.view}
			row := m.activeRow(it, nil, false, innerW, 0)
			sel := m.activeRow(it, nil, true, innerW, 0)
			for _, want := range tc.wants {
				if !strings.Contains(row, want) {
					t.Errorf("row missing cluster %q:\n%s", want, row)
				}
				if !strings.Contains(sel, want) {
					t.Errorf("selected row missing cluster %q:\n%s", want, sel)
				}
			}
			if w := lipgloss.Width(row); w != innerW {
				t.Errorf("unselected row width = %d, want %d", w, innerW)
			}
			if w := lipgloss.Width(sel); w != innerW {
				t.Errorf("selected row width = %d, want %d", w, innerW)
			}
		})
	}

	// A diverged row must not also show the — placeholder.
	it := activeItem{repo: repo.Repo{Name: "r"}, view: cases[2].view}
	if row := m.activeRow(it, nil, false, innerW, 0); strings.Contains(row, "—") {
		t.Errorf("diverged row should not show the — placeholder:\n%s", row)
	}
}

// TestActiveRowNarrowWidth drives the row and detail line through very narrow
// widths: the name truncates to keep the cluster on the row, and nothing panics.
func TestActiveRowNarrowWidth(t *testing.T) {
	m := sampleModel()
	it := activeItem{repo: repo.Repo{Name: "r"}, view: WorktreeView{
		WT:      repo.Worktree{Name: "a-very-long-worktree-name-indeed"},
		HasBase: true, Ahead: 12, Behind: 34, Dirty: true, Add: 100, Del: 200,
		Subject: "A long subject line that cannot possibly fit", CommitTime: 1,
	}}
	for _, innerW := range []int{1, 5, 10, 18, 24, 40} {
		_ = m.activeRow(it, nil, false, innerW, 0)
		_ = m.activeRow(it, nil, true, innerW, 0)
		_ = activeDetail(it.view, "", "", innerW)
	}
	// At a comfortable width the long name still yields a full-width row with
	// the cluster present.
	row := m.activeRow(it, nil, false, 40, 0)
	if !strings.Contains(row, "↑12") || !strings.Contains(row, "↓34") {
		t.Errorf("narrowed row lost its cluster:\n%s", row)
	}
	if w := lipgloss.Width(row); w != 40 {
		t.Errorf("row width = %d, want 40", w)
	}
}

// TestActiveDetailSegments checks that the └ line adds context not already
// visible in the row: the uncommitted diffstat, quoted subject, and age. Branch
// divergence stays exclusively in the row's ↑N/↓N cluster.
func TestActiveDetailSegments(t *testing.T) {
	now := time.Now().Add(-2 * time.Hour).Unix()
	cases := []struct {
		name    string
		view    WorktreeView
		want    []string
		notWant []string
	}{
		{
			"full",
			WorktreeView{HasBase: true, Ahead: 2, Dirty: true, Add: 614, Del: 12,
				Subject: "Add plasma panel", CommitTime: now},
			[]string{"└", "+614 −12 uncommitted", `"Add plasma panel"`, "2h00m"},
			[]string{"ahead", "behind"},
		},
		{
			"divergence omitted",
			WorktreeView{HasBase: true, Ahead: 2, Behind: 3},
			nil,
			[]string{"ahead", "behind"},
		},
		{
			"no base omits divergence entirely",
			WorktreeView{Subject: "init", CommitTime: now},
			[]string{`"init"`},
			[]string{"ahead", "behind", "no commits yet"},
		},
		{
			"clean tree omits diffstat",
			WorktreeView{HasBase: true, Ahead: 1, Dirty: false, Add: 9, Del: 9},
			nil,
			[]string{"ahead", "uncommitted"},
		},
		{
			"dirty with zero lines omits diffstat",
			WorktreeView{HasBase: true, Ahead: 1, Dirty: true},
			nil,
			[]string{"ahead", "uncommitted"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := activeDetail(tc.view, "", "", 80)
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("detail missing %q:\n%s", want, out)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(out, notWant) {
					t.Errorf("detail should not contain %q:\n%s", notWant, out)
				}
			}
		})
	}

	// Every segment empty → no line at all.
	if out := activeDetail(WorktreeView{}, "", "", 68); out != "" {
		t.Errorf("empty view should yield no detail line, got:\n%s", out)
	}

	// A long subject flexes: it is the truncated segment, the age survives.
	long := WorktreeView{HasBase: true, Ahead: 2, CommitTime: now,
		Subject: strings.Repeat("wide subject ", 20)}
	out := activeDetail(long, "", "", 48)
	if w := lipgloss.Width(out); w > 48 {
		t.Errorf("detail with long subject overflows: width %d", w)
	}
	if !strings.Contains(out, "…") || !strings.Contains(out, "2h") {
		t.Errorf("long subject should truncate with … and keep the age:\n%s", out)
	}
}

// TestActiveDisplayDetailLine checks the structural rule: the └ line appears
// only beneath the focused cursor row, and its rowItem entry is -1 so the
// click hit-test and windowing treat it like a repo header.
func TestActiveDisplayDetailLine(t *testing.T) {
	m := sampleModel()
	innerW := m.width - 4
	// Give the cursor row (feat-login, active index 1) some work-state so the
	// detail line has content.
	m.active[1].view.HasBase = true
	m.active[1].view.Ahead = 2
	m.active[1].view.Subject = "Add login flow"

	// Focus elsewhere: no detail line anywhere.
	m.focus = focusNew
	_, rowItem := m.activeDisplay(innerW)
	base := len(rowItem)
	// rowItem = [-1 yardmaster, 0 (main), 1 feat-login, 2 bugfix, -1 api, 3 (main), 4 spike].
	if base != 7 {
		t.Fatalf("unfocused display should have 7 lines, got %d", base)
	}

	// Focused on feat-login: exactly one extra line, directly beneath the
	// cursor row, mapped to -1.
	m.focus = focusActive
	m.activeCursor = 1
	display, rowItem := m.activeDisplay(innerW)
	if len(rowItem) != base+1 {
		t.Fatalf("focused display should add one detail line: got %d, want %d", len(rowItem), base+1)
	}
	if rowItem[2] != 1 || rowItem[3] != -1 {
		t.Fatalf("detail line should follow the cursor row with rowItem -1, got %v", rowItem)
	}
	if !strings.Contains(display[3], "└") || !strings.Contains(display[3], `"Add login flow"`) || strings.Contains(display[3], "ahead") {
		t.Errorf("detail line content wrong:\n%s", display[3])
	}
	// No second detail line anywhere else.
	for i, ln := range display {
		if i != 3 && strings.Contains(ln, "└") {
			t.Errorf("unexpected extra detail line at display index %d:\n%s", i, ln)
		}
	}

	// Moving the cursor to a worktree with no state at all drops the line.
	m.activeCursor = 2 // bugfix: zero work-state
	_, rowItem = m.activeDisplay(innerW)
	if len(rowItem) != base {
		t.Errorf("cursor on a stateless worktree should add no detail line, got %d lines", len(rowItem))
	}
}

func TestRenderHelpKeys(t *testing.T) {
	// The cycle fwd/back and goto rows show; the removed alias rows never do.
	m := sampleModel()
	out := renderAllHelp(m)
	for _, want := range []string{"alt+]", "alt+[", "alt+1", "alt+h", "alt+v", "cycle view"} {
		if !strings.Contains(out, want) {
			t.Errorf("help overlay missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "agent board (alias)") {
		t.Error("removed notif alias row should never appear")
	}
	if strings.Contains(out, "cycle pane focus") {
		t.Error("removed pane-cycle row should never appear")
	}
}

func TestBarNotifZone(t *testing.T) {
	m := sampleModel()
	m.current = &workspaceRef{
		repo: "r", worktree: "w", key: "r/w", path: "/r/w",
		ws: &session.Workspace{Agents: []*session.Session{{}, {}}},
	}
	m.screen = screenAgent

	// No unread: right side shows only the worktree label, no notif zone.
	bar := m.renderBar()
	if !strings.Contains(bar, "r / w") {
		t.Errorf("bar should show worktree label:\n%s", bar)
	}
	if strings.Contains(bar, "!") || strings.Contains(bar, "✓") {
		t.Errorf("bar should not show notif glyphs when nothing is unread:\n%s", bar)
	}

	// A live-waiting agent elsewhere shows "!", a stored unread marker shows "✓".
	// (The waiting agent is in another worktree so it maps via m.active.)
	m.active = []activeItem{
		{repo: repo.Repo{Name: "other"}, view: WorktreeView{WT: repo.Worktree{Name: "wt", Path: "/other/wt"}}},
	}
	m.agentStatus = map[int]AgentStatus{7: {Status: "waiting", Cwd: "/other/wt"}}
	m.attention[8] = attnEntry{level: attnDone, key: "r/w"}
	bar = m.renderBar()
	if !strings.Contains(bar, "!") {
		t.Errorf("bar should show ! for a live-waiting agent:\n%s", bar)
	}
	if !strings.Contains(bar, "✓") {
		t.Errorf("bar should show ✓ for unread output:\n%s", bar)
	}

	// Board header should show the agent count when open.
	m.boardOpen = true
	m.boardCursor = 0
	board := m.renderBoard(m.height - m.barHeight())
	if !strings.Contains(board, "2") {
		t.Errorf("board header should show pool count 2:\n%s", board)
	}
}

// boardBoxRows counts the rows inside the rendered board's border.
func boardBoxRows(out string) int {
	n := 0
	for _, line := range strings.Split(ansi.Strip(out), "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " "), "│") {
			n++
		}
	}
	return n
}

// namedAgentsModel is modelWithAgents with every agent named agent-NN.
func namedAgentsModel(n int) Model {
	m := modelWithAgents(n)
	for i, a := range m.current.ws.Agents {
		a.Title = fmt.Sprintf("agent-%02d", i)
	}
	return m
}

func TestBoardKeepsHeightWhileTyping(t *testing.T) {
	m := namedAgentsModel(4)
	m.width, m.height = 100, 40
	mm, _ := m.openBoard()
	m = mm.(Model)
	h := m.height - m.barHeight()

	want := boardBoxRows(m.renderBoard(h))
	for _, q := range []string{"agent", "agent-02", "zzz"} {
		m.boardInput.SetValue(q)
		if got := boardBoxRows(m.renderBoard(h)); got != want {
			t.Errorf("query %q: board has %d rows, want %d as with an empty query", q, got, want)
		}
	}
}

func TestBoardGroupedListScrollsToSelection(t *testing.T) {
	m := namedAgentsModel(30)
	m.width, m.height = 100, 30
	mm, _ := m.openBoard()
	m = mm.(Model)
	h := m.height - m.barHeight()
	_, nav := m.boardView()
	m.boardCursor = len(nav) - 2 // the last agent, above "+ new agent"

	out := m.renderBoard(h)
	if !strings.Contains(out, "agent-29") {
		t.Fatalf("the selected last agent should be scrolled into view:\n%s", out)
	}
	if strings.Contains(out, "agent-00") {
		t.Fatalf("the first agent should be scrolled out of view:\n%s", out)
	}
	if got, limit := boardBoxRows(out), h-2-2*boardMargin; got > limit {
		t.Fatalf("board has %d rows, want at most %d to keep the margin", got, limit)
	}
}

func TestBoardListIsCappedOnTallTerminal(t *testing.T) {
	m := namedAgentsModel(30)
	m.width, m.height = 100, 80
	mm, _ := m.openBoard()
	m = mm.(Model)

	// 7 rows around the list: title, input, hints and their blank lines.
	if got, want := boardBoxRows(m.renderBoard(m.height-m.barHeight())), 7+boardMaxRows; got != want {
		t.Fatalf("board has %d rows, want %d", got, want)
	}
}

func TestBoardRender(t *testing.T) {
	m := modelWithAgents(2)
	mm, _ := m.openBoard()
	m = mm.(Model)
	out := m.renderBoard(m.height - m.barHeight())
	for _, want := range []string{"AGENTS", "r/w", "claude", "new agent", "open", "current"} {
		if !strings.Contains(out, want) {
			t.Errorf("board missing %q:\n%s", want, out)
		}
	}

	// The form renders the prompt input and the where toggle.
	m = m.openNewAgentForm().(Model)
	out = m.renderBoard(m.height - m.barHeight())
	for _, want := range []string{"NEW AGENT", "What should Claude do?", "current: w", "home", "launch"} {
		if !strings.Contains(out, want) {
			t.Errorf("form missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "prompt") {
		t.Errorf("form should not render a redundant prompt label or placeholder:\n%s", out)
	}
}

// TestBoardShowsFlagColours checks that a flagged worktree's name takes its flag
// colour in the board's headers, in search results, and on idle worktree rows.
func TestBoardShowsFlagColours(t *testing.T) {
	m := modelWithAgents(1)
	m.active = []activeItem{
		{repo: repo.Repo{Name: "r"}, view: WorktreeView{WT: repo.Worktree{Name: "w", Path: "/r/w"}, Live: true}},
		{repo: repo.Repo{Name: "r"}, view: WorktreeView{WT: repo.Worktree{Name: "idle", Path: "/r/idle"}, Live: true}},
	}
	m.highlightColors = highlightColors(config.DefaultHighlightColors())
	m.highlighted = map[string]int{"r/w": 0, "r/idle": 1}
	violet := "38;2;187;128;179m"   // the first default flag colour
	paleBlue := "38;2;178;204;214m" // the second
	mm, _ := m.openBoard()
	m = mm.(Model)
	m.width = 100

	if out := m.renderBoard(30); !strings.Contains(out, violet+"r/w") {
		t.Fatalf("the header of a flagged worktree should show its colour:\n%q", out)
	}
	m.boardInput.SetValue("r/")
	out := m.renderBoard(30)
	if !strings.Contains(out, violet+"r/w") {
		t.Fatalf("an agent row should show its worktree's colour:\n%q", out)
	}
	if !strings.Contains(out, paleBlue+"r/idle") {
		t.Fatalf("an idle worktree row should show its colour:\n%q", out)
	}
}

func TestNewAgentFormIsWideWritingSurface(t *testing.T) {
	m := modelWithAgents(1)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m = mm.(Model).openNewAgentForm().(Model)

	// Width reports the writable content after the border and horizontal
	// padding; SetWidth(80) leaves 76 cells for prompt text.
	if got, want := m.promptInput.Width(), 76; got != want {
		t.Fatalf("prompt content width = %d, want %d", got, want)
	}
	out := m.renderBoard(m.height - m.barHeight())
	if !strings.Contains(ansi.Strip(out), "╭"+strings.Repeat("─", 78)+"╮") {
		t.Fatalf("new-agent prompt should render as a bordered 80-column writing surface:\n%s", out)
	}
}

func TestBoardUsesFullPanelWidth(t *testing.T) {
	m := modelWithAgents(2)
	m.width, m.height = 120, 30
	mm, _ := m.openBoard()
	m = mm.(Model)

	out := m.renderBoard(m.height - m.barHeight())
	lines := strings.Split(out, "\n")
	frameWidth := 0
	for _, line := range lines {
		frameWidth = max(frameWidth, lipgloss.Width(strings.TrimLeft(ansi.Strip(line), " ")))
	}
	// 72 content cells plus two horizontal padding cells and two borders,
	// matching the help overlay's maximum width.
	if want := 76; frameWidth != want {
		t.Fatalf("rendered board frame width = %d, want %d", frameWidth, want)
	}

	rows, nav := m.buildBoard()
	if len(nav) == 0 || rows[nav[0]].kind != rowAgent {
		t.Fatal("test board has no selectable agent row")
	}
	if got, want := lipgloss.Width(m.boardAgentLine(rows[nav[0]], false, 72)), 72; got != want {
		t.Fatalf("agent row width = %d, want full panel width %d", got, want)
	}
}

func TestProviderRowOnlyAppearsForMixedConfig(t *testing.T) {
	claudeOnly := modelWithAgents(1).openNewAgentForm().(Model)
	out := claudeOnly.renderBoard(claudeOnly.height - claudeOnly.barHeight())
	if strings.Contains(out, "provider") || strings.Contains(out, "codex") {
		t.Errorf("single-provider form should hide provider choice:\n%s", out)
	}

	mixed := mixedProviderModel(agent.Codex)
	mixed.width, mixed.height = 72, 24
	mixed = mixed.openNewAgentForm().(Model)
	out = mixed.renderBoard(mixed.height - mixed.barHeight())
	for _, want := range []string{"provider", "claude", "codex"} {
		if !strings.Contains(out, want) {
			t.Errorf("mixed-provider form missing %q:\n%s", want, out)
		}
	}
}

func TestMixedProviderBoardChips(t *testing.T) {
	m := mixedProviderModel(agent.Claude)
	m.width, m.height = 72, 24
	m.current = &workspaceRef{repo: "r", worktree: "w", key: "r/w", path: "/r/w", ws: &session.Workspace{
		Agents: []*session.Session{
			{Provider: agent.Claude, Title: "amber-fox"},
			{Provider: agent.Codex, Title: "jade-otter"},
		},
	}}
	m.boardOpen = true
	out := m.renderBoard(m.height - m.barHeight())
	for _, want := range []string{"claude", "amber-fox", "codex", "jade-otter", "restart"} {
		if !strings.Contains(out, want) {
			t.Errorf("mixed board missing %q:\n%s", want, out)
		}
	}
}

func TestPaletteKeepsHeightWhileTyping(t *testing.T) {
	m := modelWithAgents(1)
	m.width, m.height = 100, 60
	mm, _ := m.openPalette()
	m = mm.(Model)
	h := m.height - m.barHeight()

	want := boardBoxRows(m.renderPalette(h))
	if limit := 4 + boardMaxRows + 2; want > limit { // title, blank, input, blank; the list; blank, keys
		t.Fatalf("palette has %d rows, want at most %d (the list capped at boardMaxRows)", want, limit)
	}
	for _, q := range []string{"go to", "go to editor", "zzz"} {
		m.paletteInput.SetValue(q)
		if got := boardBoxRows(m.renderPalette(h)); got != want {
			t.Errorf("query %q: palette has %d rows, want %d as with an empty query", q, got, want)
		}
	}
}

func TestRenderCommandPalette(t *testing.T) {
	m := modelWithAgents(1) // an active workspace, so view-nav rows show
	mm, _ := m.openPalette()
	m = mm.(Model)
	out := m.renderPalette(40)
	// The long list windows to the visible height, so assert on rows near the top
	// plus the title, input placeholder, and footer legend.
	for _, want := range []string{"COMMANDS", "go to editor", "back to deck", "open agent board", "run", "close"} {
		if !strings.Contains(out, want) {
			t.Errorf("palette render missing %q:\n%s", want, out)
		}
	}

	// Each row shows its live keybinding right-aligned; the "go to editor" row
	// carries the goto-editor key.
	if !strings.Contains(out, m.keys.GotoEditor) {
		t.Errorf("palette should show the goto-editor row's live key %q:\n%s", m.keys.GotoEditor, out)
	}
}

func TestCreateModeInlineInput(t *testing.T) {
	m := sampleModel()
	// Simulate having chosen the first repo to create in.
	m.mode = modeCreateName
	m.pendingRepo = m.repoMatches[0]

	// The name input + "in <repo>" context should render inside the "new" box…
	newLines := strings.Join(m.renderNew(m.width-4, 10), "\n")
	if !strings.Contains(newLines, "in ") || !strings.Contains(newLines, m.pendingRepo.Name) {
		t.Errorf("new box should show the 'in <repo>' create context:\n%s", newLines)
	}
	// …and the footer should not carry an input prompt.
	if strings.Contains(m.renderFooter(), "›") {
		t.Errorf("footer should not contain the input prompt in create mode")
	}
	if testing.Verbose() {
		t.Logf("\n%s", m.renderDeck(m.height-m.barHeight()))
	}
}

// TestActiveRowAgentNames checks the names column: the active agent first with
// a "+N" count, saved names for closed worktrees, worktree names aligned on
// every row, all names on the └ line, and no column when nothing is named.
func TestActiveRowAgentNames(t *testing.T) {
	m := sampleModel()
	innerW := m.width - 4
	if _, err := m.mgr.Activate("yardmaster/feat-login", t.TempDir(), []session.Spec{
		{Kind: session.Agent, Title: "Abra", SessionID: "a", Argv: []string{"cat"}},
		{Kind: session.Agent, Title: "Mew", SessionID: "b", Argv: []string{"cat"}},
	}, session.SameSize(80, 24)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.mgr.CloseAll)
	ws, _ := m.mgr.Workspace("yardmaster/feat-login")
	ws.ActiveAgent = 1
	m.state = &state.State{LastOpened: map[string]int64{}, Workspaces: map[string]*state.WorkspaceState{}}
	m.state.SetAgents("yardmaster/bugfix", []state.AgentState{{SessionID: "s", Label: "Squirtle"}}, 0)

	display, _ := m.activeDisplay(innerW)
	rows := map[string]string{}
	for _, ln := range display {
		plain := ansi.Strip(ln)
		for _, wt := range []string{"feat-login", "bugfix", "spike"} {
			if strings.Contains(plain, wt) {
				rows[wt] = plain
			}
		}
	}
	if !strings.Contains(rows["feat-login"], "Mew +1") {
		t.Errorf("open worktree should show the active agent and a count:\n%s", rows["feat-login"])
	}
	if !strings.Contains(rows["bugfix"], "Squirtle") {
		t.Errorf("closed worktree should show its saved agent:\n%s", rows["bugfix"])
	}
	nameCol := func(row, wt string) int { return lipgloss.Width(row[:strings.Index(row, wt)]) }
	// Squirtle is the widest label, so it sets the column.
	want := activeRowPrefixW + len("Squirtle") + 1
	for _, wt := range []string{"feat-login", "bugfix", "spike"} {
		if got := nameCol(rows[wt], wt); got != want {
			t.Errorf("%s starts at column %d, want %d:\n%s", wt, got, want, rows[wt])
		}
	}

	m.focus = focusActive
	m.selectActiveByKey("yardmaster/feat-login")
	display, rowItem := m.activeDisplay(innerW)
	selLine := slices.Index(rowItem, m.activeCursor)
	if selLine < 0 {
		t.Fatal("feat-login should be on the deck")
	}
	if detail := ansi.Strip(display[selLine+1]); !strings.Contains(detail, "└ Mew, Abra") {
		t.Errorf("the └ line should list every agent, active first:\n%s", detail)
	}
	if w := lipgloss.Width(display[selLine]); w != innerW {
		t.Errorf("selected row width = %d, want %d", w, innerW)
	}

	tooNarrow := activeRowPrefixW + activeRowMinNameW + agentNamesMinW // one column short
	if w := agentNamesColW([][]string{{"Squirtle"}}, tooNarrow); w != 0 {
		t.Errorf("a box too narrow for the column should drop it, got width %d", w)
	}
	if w := agentNamesColW([][]string{nil, {""}}, innerW); w != 0 {
		t.Errorf("no named agents should mean no column, got width %d", w)
	}
}

// TestAgentNamesCellNarrow checks that a narrow names column keeps the name
// and drops the "+N" count, rather than showing a count with no name.
func TestAgentNamesCellNarrow(t *testing.T) {
	names := []string{"Mew", "Abra"}
	cases := []struct {
		w    int
		want string
	}{
		{4, "Mew "},
		{5, "Mew  "},
		{6, "Mew +1"},
		{7, "Mew +1 "},
	}
	for _, tc := range cases {
		if got := ansi.Strip(agentNamesCell(names, tc.w, false)); got != tc.want {
			t.Errorf("width %d: got %q, want %q", tc.w, got, tc.want)
		}
	}
	if got := ansi.Strip(agentNamesCell([]string{"Kangaskhan", "Mew"}, 7, false)); got != "Kan… +1" {
		t.Errorf("a long name should be cut before the count: got %q", got)
	}
}
