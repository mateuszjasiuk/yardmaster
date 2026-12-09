package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/config"
	"github.com/mateuszjasiuk/yardmaster/internal/ghstack"
	"github.com/mateuszjasiuk/yardmaster/internal/session"
	"github.com/mateuszjasiuk/yardmaster/internal/stack"
)

// sidePanelModel is a model with one open workspace on the terminal screen.
func sidePanelModel(t *testing.T, width int) (Model, *Controller, *session.Manager) {
	t.Helper()
	ctrl := &Controller{cfg: config.Config{
		Editor: "cat", Agent: "cat", Shell: "sh", Keys: chordKeys(),
		Display: config.Display{PaneBoxes: true},
	}}
	mgr := session.NewManager()
	t.Cleanup(mgr.CloseAll)

	m := New(ctrl, mgr)
	m.sidePanel, m.sideBySide = false, false
	mm, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	m = mm.(Model)
	mm, _ = m.activate("repo", "wt", t.TempDir())
	m = mm.(Model)
	m.screen = screenTerminal
	return m, ctrl, mgr
}

func pressSidePanel(t *testing.T, m Model) Model {
	t.Helper()
	mm, _ := m.handleKey(tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})
	return mm.(Model)
}

func TestSidePanelNarrowsSessionsAndIsSaved(t *testing.T) {
	m, _, _ := sidePanelModel(t, 120)

	m = pressSidePanel(t, m)
	if w, _ := m.sessionSize(); w != 120-sidePanelWidth-1 {
		t.Fatalf("session width with the panel = %d, want %d", w, 120-sidePanelWidth-1)
	}
	if !m.state.SidePanel {
		t.Fatal("the choice should be kept in the state")
	}
	if cols, _ := m.current.ws.Terms[0].Size(); cols != 120-sidePanelWidth-1 {
		t.Fatalf("terminal width = %d, want it resized to %d", cols, 120-sidePanelWidth-1)
	}
	lines := strings.Split(m.View().Content, "\n")
	if row := ansi.Strip(lines[m.barHeight()+1]); !strings.HasPrefix(row, "  repo ") || ansi.StringWidth(row) > 120 {
		t.Fatalf("the second body row should start with the panel and fit the screen: %q", row)
	}

	m = pressSidePanel(t, m)
	if w, _ := m.sessionSize(); w != 120 {
		t.Fatalf("closing the panel should give the full width back, got %d", w)
	}
}

func TestSidePanelHidesInANarrowTerminal(t *testing.T) {
	m, _, _ := sidePanelModel(t, 80)

	m = pressSidePanel(t, m)
	if w, _ := m.sessionSize(); w != 80 {
		t.Fatalf("an 80-column terminal has no room for the panel, got session width %d", w)
	}
	if !m.sidePanel {
		t.Fatal("the panel should stay on, to show again when the terminal is wider")
	}
}

func TestSidePanelShiftsClicksIntoPanes(t *testing.T) {
	m, ctrl, mgr := sidePanelModel(t, 120)
	m = pressSidePanel(t, m)
	w, h := m.sessionSize()
	if _, err := mgr.SplitTermPane("repo/wt", t.TempDir(), ctrl.TermSpec(), session.SplitV, w, h); err != nil {
		t.Fatal(err)
	}
	ws := m.current.ws

	// A click on the panel stays out of the panes.
	m.handleMouseClick(tea.MouseClickMsg{X: 5, Y: m.barHeight() + 3, Button: tea.MouseLeft})
	if ws.ActiveTerm != 1 {
		t.Fatalf("a click on the panel should not move pane focus, active=%d", ws.ActiveTerm)
	}

	m.handleMouseClick(tea.MouseClickMsg{X: m.sidePanelW() + 5, Y: m.barHeight() + 3, Button: tea.MouseLeft})
	if ws.ActiveTerm != 0 {
		t.Fatalf("a click just right of the panel should focus the left pane, active=%d", ws.ActiveTerm)
	}
}

// panelRows is the panel's rows as plain text, without the padding.
func panelRows(m Model) []string {
	var rows []string
	for _, r := range m.sidePanelRows() {
		rows = append(rows, strings.TrimRight(ansi.Strip(r.text), " "))
	}
	return rows
}

// boxRows is a box as plain text: the title in the top border, then each row,
// then the blank row after the box.
func boxRows(title string, rows ...string) string {
	w := sidePanelWidth - 1
	out := []string{" ╭─" + title + strings.Repeat("─", w-3-ansi.StringWidth(title)) + "╮"}
	for _, r := range rows {
		out = append(out, " │"+r+strings.Repeat(" ", w-2-ansi.StringWidth(r))+"│")
	}
	out = append(out, " ╰"+strings.Repeat("─", w-2)+"╯", "")
	return strings.Join(out, "\n")
}

// activeBoxRows is boxRows with the heavy border and the accent bar of the
// active session.
func activeBoxRows(title string, rows ...string) string {
	heavy := strings.NewReplacer("╭", "┏", "╮", "┓", "╰", "┗", "╯", "┛", "─", "━", "│", "┃").Replace(boxRows(title, rows...))
	lines := strings.Split(heavy, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = "▌" + strings.TrimPrefix(l, " ")
		}
	}

	return strings.Join(lines, "\n")
}

// joined is a box whose row after it holds the line to the next box of its
// group.
func joined(box string) string { return strings.TrimSuffix(box, "\n") + "\n │" }

// panelLines joins rows of the panel, as plain text, into one string.
func panelLines(parts ...string) string { return strings.Join(parts, "\n") }

// firstPanelRows is the panel's first rows as plain text, as many as want has.
func firstPanelRows(m Model, want string) string {
	return panelLines(panelRows(m)[:strings.Count(want, "\n")+1]...)
}

func TestSidePanelListsSessionsUnderTheirRepo(t *testing.T) {
	m := stripModelKeys(t, 140, "api/zeta", "api/alpha", "web/main")
	m.sidePanel = true
	ws, _ := m.mgr.Workspace("api/zeta")
	if len(ws.Agents) == 0 {
		t.Skip("workspace started without an agent")
	}
	m.agentStatus = map[int]AgentStatus{ws.Agents[0].Pid(): {Status: "waiting"}}

	want := panelLines("", "  api", boxRows("claude", "alpha"), boxRows("! claude", "zeta"), "  web", activeBoxRows("claude", "main"))
	got := firstPanelRows(m, want)
	if got != want {
		t.Fatalf("panel rows:\n%s\nwant:\n%s", got, want)
	}
	rows := m.sidePanelRows()
	if red := " " + lipgloss.NewStyle().Foreground(cRed).Render("╭─"); !strings.HasPrefix(rows[6].text, red) {
		t.Fatalf("a waiting session's border should be red: %q", rows[6].text)
	}
	for _, r := range m.sidePanelRows() {
		if w := ansi.StringWidth(r.text); w != sidePanelWidth {
			t.Fatalf("every row should be %d wide, got %d: %q", sidePanelWidth, w, r.text)
		}
	}
}

func TestSidePanelFollowsTheStackToggle(t *testing.T) {
	m := stackStripModel(t)
	m.sidePanel = true

	want := panelLines("", "  repo", boxRows("⛁ #4", "4 worktrees"), activeBoxRows("claude", "beta"), boxRows("claude", "zed"))
	got := firstPanelRows(m, want)
	if got != want {
		t.Fatalf("a stack you're not in should be one box:\n%s\nwant:\n%s", got, want)
	}

	m = pressCtrl(t, m, 'y')
	want = panelLines("", "  repo", " ⛁ #4", joined(boxRows("claude", "a")), joined(boxRows("claude", "b")), joined(boxRows("claude", "c")), boxRows("claude", "d"))
	got = firstPanelRows(m, want)
	if got != want {
		t.Fatalf("ctrl+y should show the stack in full:\n%s\nwant:\n%s", got, want)
	}
}

// longPanelModel has 30 worktrees with one session each; wt29, the last, is
// current. 22 panel rows fit the top row and 5 boxes, each with its blank row.
func longPanelModel(t *testing.T) Model {
	t.Helper()
	var names []string
	for i := range 30 {
		names = append(names, fmt.Sprintf("wt%02d", i))
	}
	m := stripModel(t, 140, names...)
	// Open the panel with its key, through Update, as the app does.
	mm, _ := m.Update(tea.KeyPressMsg{Code: '\\', Mod: tea.ModCtrl})

	return mm.(Model)
}

// wheel turns the mouse wheel once over the side panel.
func wheel(t *testing.T, m Model, button tea.MouseButton) Model {
	t.Helper()
	mm, _ := m.Update(tea.MouseWheelMsg{X: 4, Y: m.barHeight() + 5, Button: button})

	return mm.(Model)
}

func TestSidePanelScrollsToTheActiveSession(t *testing.T) {
	m := longPanelModel(t)

	rows := panelRows(m)
	if len(rows) != m.height-m.barHeight() {
		t.Fatalf("the panel should fill the height: %d rows, want %d", len(rows), m.height-m.barHeight())
	}
	// The repo's header is above the window, so its name stays on the top row.
	if want := "  repo             ↑ 25 more"; rows[0] != want {
		t.Fatalf("top row = %q, want %q", rows[0], want)
	}
	if want := activeBoxRows("claude", "wt29"); panelLines(rows[17:21]...) != want {
		t.Fatalf("the active session's box should be the last one shown:\n%s", panelLines(rows...))
	}
}

func TestSidePanelWheelScrollsUntilTheActiveSessionChanges(t *testing.T) {
	m := longPanelModel(t)

	m = wheel(t, m, tea.MouseWheelUp)
	rows := panelRows(m)
	if rows[1] != " ╭─claude──────────────────╮" || rows[2] != " │wt24                     │" {
		t.Fatalf("one wheel turn up should show one box more above:\n%s", panelLines(rows...))
	}
	// The "↓" row takes a row, so wt29 is below now.
	if rows[21] != "  ↓ 1 more" {
		t.Fatalf("the boxes below the window should be counted:\n%s", panelLines(rows...))
	}

	// A click on "↓ 1 more" scrolls a page down, here back to the end.
	mm, _ := m.handleMouseClick(tea.MouseClickMsg{X: 4, Y: m.barHeight() + 21, Button: tea.MouseLeft})
	if got := panelRows(mm.(Model))[0]; !strings.HasSuffix(got, "↑ 25 more") {
		t.Fatalf("a click on the ↓ row should scroll down, top row = %q", got)
	}

	// A status change redraws the panel; it stays where you scrolled.
	ws, _ := m.mgr.Workspace("repo/wt05")
	m.agentStatus = map[int]AgentStatus{ws.Agents[0].Pid(): {Status: "waiting"}}
	if got := panelRows(m); got[2] != rows[2] {
		t.Fatalf("a redraw should keep the scroll, got:\n%s", panelLines(got...))
	}
	if got := panelRows(m)[0]; !strings.HasSuffix(got, "↑ 24 more !1") {
		t.Fatalf("a hidden waiting session should be counted on the top row: %q", got)
	}

	// Switching sessions brings the new active one into view.
	mm, _ = m.Update(tea.KeyPressMsg{Code: 'h', Mod: tea.ModCtrl}) // previous worktree
	m = mm.(Model)
	if !strings.Contains(panelLines(panelRows(m)...), "▌┃wt28") {
		t.Fatalf("the panel should follow the active session:\n%s", panelLines(panelRows(m)...))
	}
}

func TestSidePanelClickOpensTheSession(t *testing.T) {
	m := stripModel(t, 140, "alpha", "beta", "gamma") // gamma is current
	m.sidePanel = true
	click := func(m Model, row int) Model {
		mm, _ := m.handleMouseClick(tea.MouseClickMsg{X: 4, Y: m.barHeight() + row, Button: tea.MouseLeft})
		return mm.(Model)
	}

	// Rows: blank, "repo", alpha, beta, gamma.
	if m = click(m, 1); m.current.worktree != "gamma" {
		t.Fatalf("a click on the repo's row should do nothing, current = %q", m.current.worktree)
	}
	if m = click(m, 2); m.current.worktree != "alpha" {
		t.Fatalf("a click on alpha's row should open it, current = %q", m.current.worktree)
	}

	m.helpOpen = true
	if m = click(m, 3); m.current.worktree != "alpha" {
		t.Fatalf("the panel isn't drawn under help, so a click should do nothing, current = %q", m.current.worktree)
	}
}

func TestSidePanelBoxOpensItsSession(t *testing.T) {
	m := stripModel(t, 140, "alpha", "beta") // beta is current, on the editor
	m.sidePanel = true

	// Rows: blank, "repo", then the top border and the body of alpha's box.
	mm, _ := m.handleMouseClick(tea.MouseClickMsg{X: 4, Y: m.barHeight() + 3, Button: tea.MouseLeft})
	m = mm.(Model)
	if m.current.worktree != "alpha" || m.screen != screenAgent {
		t.Fatalf("a click inside a session's box should open that session, got %q on screen %v", m.current.worktree, m.screen)
	}
}

func TestSidePanelGivesEachSessionABoxAndMarksTheActiveOne(t *testing.T) {
	m := stripModel(t, 140, "alpha") // alpha is current
	m.sidePanel = true
	second, err := m.mgr.SpawnAgent("repo/alpha", t.TempDir(), session.Spec{Kind: session.Agent, Title: "second", Argv: []string{"sh", "-c", "echo ready; exec cat"}}, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	waitStarted(t, second)
	m.current.ws.ActiveAgent = 0

	want := panelLines("", "  repo", activeBoxRows("claude", "alpha"), boxRows("second", "alpha"))
	if got := firstPanelRows(m, want); got != want {
		t.Fatalf("panel rows:\n%s\nwant:\n%s", got, want)
	}
	rows := m.sidePanelRows()
	accent := accentStyle.Render("▌") + accentStyle.Render("┏━")
	if !strings.HasPrefix(rows[2].text, accent) || strings.HasPrefix(rows[6].text, accent) {
		t.Fatalf("only the active session's box should have the accent bar and heavy border:\n%q\n%q", rows[2].text, rows[6].text)
	}
}

func TestSidePanelShowsTheStageInTheBottomBorder(t *testing.T) {
	m := stripModel(t, 140, "alpha", "beta") // beta is current
	m.sidePanel = true
	ws, _ := m.mgr.Workspace("repo/alpha")
	ws.Agents[0].Stage = "step 2"

	// Rows: the top row, "repo", then alpha's box.
	got := panelRows(m)[4]
	want := " ╰" + strings.Repeat("─", sidePanelWidth-1-5-len("step 2")) + " step 2 ─╯"
	if got != want {
		t.Fatalf("bottom border = %q, want %q", got, want)
	}
	if w := ansi.StringWidth(m.sidePanelRows()[4].text); w != sidePanelWidth {
		t.Fatalf("the row should stay %d wide, got %d", sidePanelWidth, w)
	}
}

func TestSidePanelShowsTheDescriptionUnderTheWorktree(t *testing.T) {
	m := stripModel(t, 140, "alpha", "beta") // beta is current
	m.sidePanel = true
	ws, _ := m.mgr.Workspace("repo/alpha")
	ws.Agents[0].Stage = "step 2"
	ws.Agents[0].Description = "Shows what each session is about in the deck"

	// Rows: the top row, "repo", then alpha's box: top, worktree, description,
	// bottom border with the stage.
	rows := panelRows(m)
	inside := sidePanelWidth - 3
	wantDescription := " │" + truncateTo("Shows what each session is about in the deck", inside) + "│"
	if rows[4] != wantDescription {
		t.Fatalf("description row = %q, want %q", rows[4], wantDescription)
	}
	if !strings.HasSuffix(rows[5], " step 2 ─╯") {
		t.Fatalf("the stage should stay in the bottom border, got %q", rows[5])
	}
	if rows[6] != "" {
		t.Fatalf("a blank row should follow the taller box, got %q", rows[6])
	}
	for i, row := range m.sidePanelRows()[2:6] {
		if w := ansi.StringWidth(row.text); w != sidePanelWidth {
			t.Fatalf("box row %d should stay %d wide, got %d", i, sidePanelWidth, w)
		}
	}
}

func TestStageStyleColoursEachPhase(t *testing.T) {
	cases := []struct {
		stage string
		want  lipgloss.Style
	}{
		{"plan", placeStyle},
		{"design grill", placeStyle},
		{"Plan Review", placeStyle},
		{"step 2", accentStyle},
		{"step 12", accentStyle},
		{"fixes", accentStyle},
		{"review", identityStyle},
		{"grill", identityStyle},
		{"ready", boldPurple},
		{"manual flows", groupStyle},
		{"QA", groupStyle},
		{"planning", placeStyle},
		{"waiting", unknownStageStyle},
		{"done", dimStyle},
		{"Done", dimStyle},
		{"step", unknownStageStyle},
		{"step two", unknownStageStyle},
		{"in review", unknownStageStyle},
		{"shipping", unknownStageStyle},
	}
	for _, tc := range cases {
		got := stageStyle(tc.stage)
		sameLook := got.GetForeground() == tc.want.GetForeground() && got.GetBold() == tc.want.GetBold()
		if !sameLook {
			t.Errorf("stageStyle(%q) = %v bold %v, want %v bold %v", tc.stage, got.GetForeground(), got.GetBold(), tc.want.GetForeground(), tc.want.GetBold())
		}
	}
}

func TestMainThenFeaturesComeFirstWithTheManagerLeading(t *testing.T) {
	stacked := func(index int) ghstack.Position { return ghstack.Position{Bottom: "s1", Index: index} }
	groups := []agentGroup{
		{repo: "r", worktree: "a-plain"},
		{repo: "r", worktree: "b-member", feature: "r/f"},
		{repo: "r", worktree: "c-top", feature: "r/f", stack: stacked(2)},
		{repo: "r", worktree: "d-bottom", feature: "r/f", stack: stacked(1)},
		{repo: "r", worktree: "e-lead", feature: "r/f", manager: true},
		{repo: "r", worktree: "f-plain"},
		{repo: "r", worktree: "(main)", main: true},
		{repo: "s", worktree: "a-other"},
		{repo: "s", worktree: "(main)", main: true, feature: "s/g"},
		{repo: "s", worktree: "b-member", feature: "s/g", manager: true},
	}

	var got []string
	for _, g := range featuresFirst(groups) {
		got = append(got, g.worktree)
		if g.feature != "" && g.stack.Index != 0 {
			t.Errorf("%s should leave its gh stack inside the feature", g.worktree)
		}
	}
	// A main checkout inside a feature stays with its feature.
	want := []string{"(main)", "e-lead", "b-member", "d-bottom", "c-top", "a-plain", "f-plain",
		"b-member", "(main)", "a-other"}
	if !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestSidePanelGroupsAFeatureUnderItsName(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := stripModel(t, 140, "a-other", "lead", "m1") // m1 is current
	m.sidePanel = true
	if err := m.state.NewFeature("repo/sch-1", "repo/lead", ""); err != nil {
		t.Fatal(err)
	}
	if err := m.state.AddToFeature("repo/sch-1", "repo/m1"); err != nil {
		t.Fatal(err)
	}

	want := panelLines("", "  repo", " ⚑ sch-1", joined(boxRows("★ claude", "lead")), activeBoxRows("claude", "m1"),
		boxRows("claude", "a-other"))
	if got := firstPanelRows(m, want); got != want {
		t.Fatalf("panel rows:\n%s\nwant:\n%s", got, want)
	}

	// The strip and ctrl+] follow the same order.
	var keys []string
	for _, g := range m.stripEntries() {
		keys = append(keys, g.worktree)
	}
	if want := []string{"lead", "m1", "a-other"}; !slices.Equal(keys, want) {
		t.Fatalf("strip order = %v, want %v", keys, want)
	}
}

func TestSidePanelColoursEachThingByItsRole(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := stripModel(t, 140, "lead", "m1") // m1 is current
	m.sidePanel = true
	if err := m.state.NewFeature("repo/sch-1", "repo/lead", ""); err != nil {
		t.Fatal(err)
	}
	ws, _ := m.mgr.Workspace("repo/lead")
	if len(ws.Agents) == 0 {
		t.Skip("workspace started without an agent")
	}
	m.agentStatus = map[int]AgentStatus{ws.Agents[0].Pid(): {Status: "waiting"}}

	// Rows: the top row, the repo, the feature header, then lead's box.
	rows := m.sidePanelRows()
	repoInPlaceColour := strings.HasPrefix(rows[1].text, "  "+placeHdrStyle.Render("repo"))
	if !repoInPlaceColour {
		t.Errorf("the repo name should be in the place colour: %q", rows[1].text)
	}
	featureInGroupColour := strings.HasPrefix(rows[2].text, " "+groupStyle.Render(featureIcon+" sch-1"))
	if !featureInGroupColour {
		t.Errorf("the feature header should be in the grouping colour: %q", rows[2].text)
	}
	wantTop := " " + errStyle.Render("╭─") + boldRed.Render("!") + " " + groupStyle.Render(managerIcon) + " " + identityStyle.Render("claude")
	nameKeepsItsColour := strings.HasPrefix(rows[3].text, wantTop)
	if !nameKeepsItsColour {
		t.Errorf("a waiting manager's box: red border and sign, orange mark, purple name:\n%q\nwant prefix\n%q", rows[3].text, wantTop)
	}
}

func TestSidePanelSeenBoxHasABrightBorderUnlessActive(t *testing.T) {
	seen := sidePanelBoxLook{seen: true, signSt: nameStyle, titleSt: identityStyle, bodySt: dimStyle}
	bright := " " + lipgloss.NewStyle().Foreground(cFg).Render("╭─")
	top := seen.render("claude", "wt", "", "", prMark{}, contextMark{}, sidePanelRow{})[0].text
	if !strings.HasPrefix(top, bright) {
		t.Errorf("a seen box should have a bright border: %q", top)
	}

	seen.heavy = true
	top = seen.render("claude", "wt", "", "", prMark{}, contextMark{}, sidePanelRow{})[0].text
	activeKeepsAccent := strings.HasPrefix(top, accentStyle.Render("▌")+accentStyle.Render("┏━"))
	if !activeKeepsAccent {
		t.Errorf("the active box keeps its accent border when seen: %q", top)
	}
}

func TestSidePanelStackBoxShowsItsFlagColour(t *testing.T) {
	flag := lipgloss.Color("#80CBC4")
	g := agentGroup{worktree: "s1", flag: flag, members: []agentGroup{{}, {}}}

	body := Model{}.stackBox(&g).look.render("⛁ s1", "2 worktrees", "", "", prMark{}, contextMark{}, sidePanelRow{})[1].text
	flagOnBody := strings.Contains(body, dimStyle.Foreground(flag).Render("2 worktrees"))
	if !flagOnBody {
		t.Errorf("a flagged stack's box should show the flag colour on its body: %q", body)
	}
}

func TestSidePanelHidesTheAgentStrip(t *testing.T) {
	m := stripModel(t, 140, "alpha", "beta")
	if m.barHeight() != 4 || !strings.Contains(barStripRow(m), "alpha · beta") {
		t.Fatalf("with the panel closed the strip has its own row: %q", m.renderBar())
	}

	m.sidePanel = true
	if m.barHeight() != 2 || strings.Contains(m.renderBar(), "alpha") {
		t.Fatalf("the strip should be gone while the panel lists the sessions: %q", m.renderBar())
	}
	if row := barFirstRow(m); !strings.Contains(row, "repo / beta") {
		t.Fatalf("the bar should keep its other parts: %q", row)
	}
	if _, _, ok := m.stripClick(10, stripRow); ok {
		t.Fatal("a hidden strip should take no clicks")
	}

	// The bar keeps its height under an overlay and on the deck.
	m.helpOpen = true
	if m.barHeight() != 2 || strings.Contains(m.renderBar(), "alpha") {
		t.Fatalf("under an overlay the bar should not change: %q", m.renderBar())
	}
}

func TestStripMoreOpensTheSidePanel(t *testing.T) {
	var names []string
	for i := range 12 {
		names = append(names, fmt.Sprintf("worktree-%02d", i))
	}
	m := stripModel(t, 120, names...)

	_, items := m.agentStripLayout()
	more := items[len(items)-1]
	if !more.more {
		t.Fatalf("the strip's last item should be \"+N\": %+v", more)
	}

	mm, _, ok := m.stripClick(more.start, stripRow)
	m = mm.(Model)
	if !ok || !m.sidePanel {
		t.Fatal(`a click on "+N" should open the side panel`)
	}

	// "+N" can't show the panel on the deck, so it takes no click there.
	m.sidePanel, m.sideBySide = false, false
	m.screen = screenPicker
	_, items = m.agentStripLayout()
	mm, _, ok = m.stripClick(items[len(items)-1].start, 1)
	if m = mm.(Model); ok || m.sidePanel {
		t.Fatal(`on the deck "+N" should do nothing`)
	}
}

func TestSidePanelInATinyTerminalDoesNotCrash(t *testing.T) {
	m := stripModel(t, 140, "alpha", "beta", "gamma")
	m.sidePanel = true
	for _, h := range []int{3, 2, 1} {
		m.height = h
		m.handleMouseClick(tea.MouseClickMsg{X: 4, Y: h - 1, Button: tea.MouseLeft})
	}
}

func TestSidePanelNamesTheAccountInsteadOfABackground(t *testing.T) {
	m := stackStripModel(t)
	m.sidePanel = true
	m.height = 40 // room for every box

	mm, _ := m.activate("repo", "c", m.active[2].view.WT.Path) // inside the stack
	m = mm.(Model)
	var zedPath string
	for _, it := range m.active {
		if it.view.WT.Name == "zed" {
			zedPath = it.view.WT.Path
		}
	}
	m.ctrl.cfg.ClaudeAccounts = map[string]config.ClaudeAccount{
		"private": {ConfigDir: t.TempDir(), Folders: []string{zedPath}},
	}

	want := panelLines("", "  repo", " ⛁ #4", joined(boxRows("claude", "a")), joined(boxRows("claude", "b")), joined(activeBoxRows("claude", "c")), boxRows("claude", "d"),
		boxRows("claude", "beta"), "  repo · private", boxRows("claude", "zed"))
	got := firstPanelRows(m, want)
	if got != want {
		t.Fatalf("panel rows:\n%s\nwant:\n%s", got, want)
	}
	for _, r := range m.sidePanelRows() {
		if strings.Contains(r.text, "48;2;") {
			t.Fatalf("panel rows should have no background: %q", r.text)
		}
	}
}

func TestSidePanelBoxShowsThePRInItsTopBorder(t *testing.T) {
	look := sidePanelBoxLook{signSt: nameStyle, titleSt: identityStyle, bodySt: dimStyle}
	pr := prMark{text: "#142", st: accentStyle, url: "https://github.com/me/app/pull/142"}

	top := look.render("Squirtle", "wt", "", "", pr, contextMark{}, sidePanelRow{})[0]
	plain := ansi.Strip(top.text)

	if lipgloss.Width(top.text) != sidePanelWidth {
		t.Fatalf("the top border should stay %d wide, got %d: %q", sidePanelWidth, lipgloss.Width(top.text), plain)
	}
	if !strings.HasSuffix(plain, "─ #142 ─╮") || !strings.Contains(top.text, accentStyle.Render("#142")) {
		t.Fatalf("the PR should sit near the end, spaced, in its colour: %q", plain)
	}
	runes := []rune(plain)
	if got := string(runes[top.prFrom:top.prTo]); got != "#142" || top.prURL != pr.url {
		t.Fatalf("the click range should cover the number, got %q (%d–%d) url %q", got, top.prFrom, top.prTo, top.prURL)
	}
}

func TestSidePanelBoxDropsThePRBeforeCuttingTheName(t *testing.T) {
	look := sidePanelBoxLook{sign: "!", mark: managerIcon, signSt: nameStyle, titleSt: identityStyle, bodySt: dimStyle}
	pr := prMark{text: "#1366", st: accentStyle, url: "u"}

	top := look.render("Crabominable 22", "wt", "", "", pr, contextMark{}, sidePanelRow{})[0]
	plain := ansi.Strip(top.text)

	if strings.Contains(plain, "#1366") || !strings.Contains(plain, "Crabominable 22") || top.prURL != "" {
		t.Fatalf("a long name should stay whole and the PR go: %q", plain)
	}
	if lipgloss.Width(top.text) != sidePanelWidth {
		t.Fatalf("the top border should stay %d wide: %q", sidePanelWidth, plain)
	}
}

func TestSessionPRMarkLooks(t *testing.T) {
	m := prsModel("a")
	m.sessionPRs = map[string]repoPRs{"a": {fetched: true, prs: map[string]stack.PRSummary{
		"open":   {Number: 1, State: "OPEN", URL: "u1"},
		"draft":  {Number: 2, State: "OPEN", Draft: true},
		"merged": {Number: 3, State: "MERGED"},
	}}}

	cases := map[string]prMark{
		"open":   {text: "#1", st: accentStyle, url: "u1"},
		"draft":  {text: "#2", st: dimStyle},
		"merged": {text: "m#3", st: aheadStyle},
		"none":   {},
	}
	for branch, want := range cases {
		got := m.sessionPRMark("a", branch)
		if got.text != want.text || got.url != want.url || got.st.Render("x") != want.st.Render("x") {
			t.Errorf("%s: got %+v, want %+v", branch, got, want)
		}
	}
}
