package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/questions"
	"github.com/mateuszjasiuk/yardmaster/internal/session"
)

// overviewModel is featureModel on worktree a's overview, with notes whose
// decisions.md has one open question.
func overviewModel(t *testing.T) (Model, string) {
	t.Helper()
	m := featureModel(t)
	notes := t.TempDir()
	m.state.Features["r/f"].Notes = notes
	writeDecisions(t, notes, "## Open questions for the user\n- R14: ask Tali whether pending leave counts\n")
	m.current = &workspaceRef{repo: "r", worktree: "a", key: "r/a", path: "/r/.worktrees/a"}
	m.screen = screenOverview

	return m, notes
}

func writeDecisions(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, questions.File), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readOverviewNotes runs one check of the notes, as the tick would.
func readOverviewNotes(t *testing.T, m Model) Model {
	t.Helper()
	msg := m.readOverviewNotesCmd()().(overviewNotesMsg)
	mm, _ := m.handleOverviewNotes(msg)

	return mm.(Model)
}

func TestOverviewShowsTheSessionsAndTheOpenQuestions(t *testing.T) {
	m, _ := overviewModel(t)
	m = readOverviewNotes(t, m)

	got := ansi.Strip(m.renderOverview(100, 20))

	for _, want := range []string{"─Sessions · ⚑ f · 2 sessions", "─Open questions · 1 open question", "2 R14: ask Tali whether pending leave counts"} {
		if !strings.Contains(got, want) {
			t.Errorf("overview should show %q:\n%s", want, got)
		}
	}
	if !regexp.MustCompile(`(?m)– +closed +a +#11 *│$`).MatchString(got) {
		t.Errorf("a has no agent, so its row should say closed, with its PR:\n%s", got)
	}
	if lines := strings.Split(got, "\n"); len(lines) != 20 {
		t.Errorf("the overview should fill its 20 rows, got %d", len(lines))
	}
}

func TestOverviewSaysWhyThereAreNoQuestions(t *testing.T) {
	m, notes := overviewModel(t)
	if err := os.Remove(filepath.Join(notes, questions.File)); err != nil {
		t.Fatal(err)
	}

	got := ansi.Strip(m.renderOverview(100, 20))
	if !strings.Contains(got, "reading…") {
		t.Errorf("before the first read, the overview should say it is reading:\n%s", got)
	}

	m = readOverviewNotes(t, m)
	got = ansi.Strip(m.renderOverview(300, 20))
	if !strings.Contains(got, "no decisions.md in "+notes) {
		t.Errorf("the overview should say decisions.md is missing:\n%s", got)
	}
}

func TestOverviewQuestionsScrollToTheirLastLine(t *testing.T) {
	m, notes := overviewModel(t)
	writeDecisions(t, notes, "## Open questions for the user\n- one\n- two\n- three\n- four\n- five\n")
	m = readOverviewNotes(t, m)
	// Room for two question lines: 4 boxes take 8 rows of border, the keys 1.
	m.width, m.height = 100, 15+m.barHeight()+m.sessionFooterH()
	w, h := m.sessionSize()

	got := ansi.Strip(m.renderOverview(w, h))
	if !strings.Contains(got, "one") || strings.Contains(got, "five") || !strings.Contains(got, "of 5 ─") {
		t.Fatalf("the first questions should show, and the bottom border say how many lines there are:\n%s", got)
	}

	m.overviewFocus = overviewQuestions
	for range 10 {
		mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
		m = mm.(Model)
	}
	got = ansi.Strip(m.renderOverview(w, h))
	if !strings.Contains(got, "five") || strings.Contains(got, " one") {
		t.Fatalf("j should scroll down to the last question:\n%s", got)
	}
	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: 'k', Text: "k"})
	if got := ansi.Strip(mm.(Model).renderOverview(w, h)); strings.Contains(got, "five") {
		t.Errorf("one k after the end should scroll up at once:\n%s", got)
	}
}

func TestOverviewBoxHeightsGiveTheRestToOneBox(t *testing.T) {
	got := overviewBoxHeights(40, []int{3, 2, 50, 7}, overviewIssues)
	if !slices.Equal(got, []int{3, 2, 20, 7}) {
		t.Errorf("heights = %v, want the small boxes whole and the issues the other 20", got)
	}
	got = overviewBoxHeights(40, []int{3, 40, 50, 40}, overviewTimeline)
	if !slices.Equal(got, []int{3, 8, 8, 13}) {
		t.Errorf("heights = %v, want the others at a quarter of the room and the timeline the rest", got)
	}
}

func TestOverviewGridNeighbours(t *testing.T) {
	grid := [][]int{{overviewSessions, overviewIssues}, {overviewQuestions, overviewTimeline}}
	cases := []struct {
		from int
		dir  session.FocusDir
		want int
	}{
		{overviewSessions, session.FocusRight, overviewQuestions},
		{overviewSessions, session.FocusDown, overviewIssues},
		{overviewIssues, session.FocusRight, overviewTimeline},
		{overviewTimeline, session.FocusUp, overviewQuestions},
		{overviewTimeline, session.FocusLeft, overviewIssues},
		{overviewSessions, session.FocusLeft, overviewSessions},
		{overviewIssues, session.FocusDown, overviewIssues},
	}
	for _, move := range cases {
		if got := overviewNeighbour(grid, move.from, move.dir); got != move.want {
			t.Errorf("from %s going %v: %s, want %s", overviewBoxNames[move.from], move.dir, overviewBoxNames[got], overviewBoxNames[move.want])
		}
	}

	stacked := [][]int{{overviewSessions, overviewQuestions, overviewIssues, overviewTimeline}}
	if got := overviewNeighbour(stacked, overviewQuestions, session.FocusDown); got != overviewIssues {
		t.Errorf("stacked, down from the questions: %s", overviewBoxNames[got])
	}
}

func TestOverviewDrawsTwoColumnsOnAWideScreen(t *testing.T) {
	m, _ := overviewModel(t)
	m = readOverviewNotes(t, m)

	lines := strings.Split(ansi.Strip(m.renderOverview(160, 30)), "\n")
	if !strings.Contains(lines[0], "─Sessions") || !strings.Contains(lines[0], "─Open questions") {
		t.Errorf("the first row should hold Sessions and Open questions side by side:\n%s", strings.Join(lines, "\n"))
	}
	narrow := ansi.Strip(m.renderOverview(100, 30))
	if strings.Contains(strings.Split(narrow, "\n")[0], "Open questions") {
		t.Errorf("a narrow overview should stack the boxes:\n%s", narrow)
	}
}

func TestOverviewWrapsLongQuestions(t *testing.T) {
	long := strings.Repeat("word ", 30)
	lines := overviewQuestionLines(notesReading{questions: []questions.Question{{Line: 7, Text: long}}}, true, 60)

	if len(lines) < 3 {
		t.Fatalf("a 150-letter question in 60 columns should take 3 lines or more: %q", lines)
	}
	for _, line := range lines {
		if width := ansi.StringWidth(line); width > 59 {
			t.Errorf("line %q is %d wide, more than 59", ansi.Strip(line), width)
		}
	}
	if !strings.HasPrefix(ansi.Strip(lines[1]), "      word") {
		t.Errorf("the next lines should start under the text: %q", ansi.Strip(lines[1]))
	}

	link := "https://example.com/" + strings.Repeat("a", 80) + "/end"
	wrapped := ansi.Strip(strings.Join(wrapQuestion(questions.Question{Line: 9, Text: link}, 60), ""))
	if !strings.Contains(wrapped, "/end") {
		t.Errorf("a link longer than the line should be broken, not cut: %q", wrapped)
	}
}

func TestOverviewOutsideAFeatureListsTheFeatures(t *testing.T) {
	m, _ := overviewModel(t)
	m.current = &workspaceRef{repo: "r", worktree: "b", key: "r/b", path: "/r/.worktrees/b"}

	got := ansi.Strip(m.renderOverview(100, 20))
	if !strings.Contains(got, "Pick one") || !strings.Contains(got, "⚑ r/f  2 sessions") {
		t.Fatalf("outside a feature the overview should list the features:\n%s", got)
	}

	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = mm.(Model)
	got = ansi.Strip(m.renderOverview(100, 20))
	if m.overviewPick != "r/f" || !strings.Contains(got, "⚑ f · 2 sessions") {
		t.Fatalf("enter should show the picked feature, pick %q:\n%s", m.overviewPick, got)
	}
}

func TestOverviewPickBelongsToItsWorktree(t *testing.T) {
	m, _ := overviewModel(t)
	m.current = &workspaceRef{repo: "r", worktree: "b", key: "r/b", path: "/r/.worktrees/b"}
	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = mm.(Model)

	m.current = &workspaceRef{repo: "r", worktree: "x", key: "r/x"}
	if got := ansi.Strip(m.renderOverview(100, 20)); !strings.Contains(got, "Pick one") {
		t.Fatalf("another worktree in no feature should list the features again:\n%s", got)
	}

	m.current = &workspaceRef{repo: "r", worktree: "b", key: "r/b", path: "/r/.worktrees/b"}
	got := ansi.Strip(m.renderOverview(100, 20))
	if !strings.Contains(got, "⚑ f") || !strings.Contains(got, "esc back to the list") {
		t.Fatalf("back in b, the picked feature should show, with the way back:\n%s", got)
	}

	mm, _ = m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = mm.(Model)
	if got := ansi.Strip(m.renderOverview(100, 20)); !strings.Contains(got, "Pick one") {
		t.Fatalf("esc should go back to the list:\n%s", got)
	}
}

func TestOverviewPickStartsNoSecondCheck(t *testing.T) {
	m, _ := overviewModel(t)
	m.current = &workspaceRef{repo: "r", worktree: "b", key: "r/b", path: "/r/.worktrees/b"}

	mm, cmd := m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyEnter})

	if m = mm.(Model); m.overviewPick != "r/f" || cmd != nil {
		t.Fatalf("enter should pick r/f (got %q) and leave the notes to the check that already runs", m.overviewPick)
	}
}

func TestOverviewHidesThePickOnceTheWorktreeJoinsAFeature(t *testing.T) {
	m, _ := overviewModel(t)
	m.current = &workspaceRef{repo: "r", worktree: "b", key: "r/b", path: "/r/.worktrees/b"}
	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = mm.(Model)
	if err := m.state.NewFeature("r/g", "r/b", ""); err != nil {
		t.Fatal(err)
	}

	got := ansi.Strip(m.renderOverview(100, 20))

	if !strings.Contains(got, "⚑ g") || strings.Contains(got, "esc back to the list") {
		t.Fatalf("b now leads g, so the overview shows g without the way back to the list:\n%s", got)
	}
}

func TestOverviewListCountsOnlyExistingWorktrees(t *testing.T) {
	m, _ := overviewModel(t)
	m.current = &workspaceRef{repo: "r", worktree: "b", key: "r/b", path: "/r/.worktrees/b"}
	if err := m.state.AddToFeature("r/f", "r/removed"); err != nil {
		t.Fatal(err)
	}

	got := ansi.Strip(m.renderOverview(100, 20))

	if !strings.Contains(got, "⚑ r/f  2 sessions") {
		t.Fatalf("a removed member should not be counted:\n%s", got)
	}
}

func TestOverviewWithoutFeatures(t *testing.T) {
	m := ctlModel(t)
	m.current = &workspaceRef{repo: "r", worktree: "b", key: "r/b"}

	got := ansi.Strip(m.renderOverview(100, 10))

	if !strings.Contains(got, "No features.") {
		t.Fatalf("with no features the overview should say so:\n%s", got)
	}
}

func TestOverviewSelectionMovesOverTheSessions(t *testing.T) {
	m, _ := overviewModel(t)

	for range 3 {
		mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
		m = mm.(Model)
	}
	if m.overviewSelected != "r/a" {
		t.Fatalf("down should stop on the last session, a, got %q", m.overviewSelected)
	}
	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyUp})
	if m = mm.(Model); m.overviewSelected != "r/(main)" {
		t.Fatalf("up should move to the manager, got %q", m.overviewSelected)
	}
}

func TestOverviewSelectionFollowsTheSessionWhenTheOrderChanges(t *testing.T) {
	rows := []overviewRow{{key: "r/c"}, {key: "r/a"}, {key: "r/b"}}

	if got := overviewSelectedIndex(rows, "r/a"); got != 1 {
		t.Fatalf("a moved to row 1, the selection should follow it, got %d", got)
	}
	if got := overviewSelectedIndex(rows, "r/gone"); got != 0 {
		t.Fatalf("a session no longer listed should select the first row, got %d", got)
	}
}

func TestOverviewEnterWithNoFeaturesDoesNothing(t *testing.T) {
	m := ctlModel(t)
	m.current = &workspaceRef{repo: "r", worktree: "b", key: "r/b"}
	m.screen = screenOverview

	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyDown}, {Code: tea.KeyEnter}} {
		mm, _ := m.handleOverviewKey(key)
		m = mm.(Model)
	}
	if m.overviewPick != "" || m.overviewSelected != "" {
		t.Fatalf("with no features nothing should be picked or selected: pick %q, selected %q", m.overviewPick, m.overviewSelected)
	}

	if err := m.state.NewFeature("r/f", "r/a", ""); err != nil {
		t.Fatal(err)
	}
	mm, _ := m.handleOverviewKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m = mm.(Model); m.overviewPick != "r/f" {
		t.Fatalf("enter should pick the feature added later, pick %q", m.overviewPick)
	}
}

func TestReadNotesSkipsAnUnchangedFile(t *testing.T) {
	dir := t.TempDir()
	writeDecisions(t, dir, "## Open questions for the user\n- first\n")

	first := readNotes(dir, notesReading{})
	if len(first.questions) != 1 || first.problem != "" {
		t.Fatalf("first read = %+v", first)
	}

	writeDecisions(t, dir, "## Open questions for the user\n- first\n- second\n")
	if err := os.Chtimes(filepath.Join(dir, questions.File), first.modTime, first.modTime); err != nil {
		t.Fatal(err)
	}
	if same := readNotes(dir, first); len(same.questions) != 1 {
		t.Fatalf("a file with the same change time should not be read again: %+v", same)
	}

	later := first.modTime.Add(time.Second)
	if err := os.Chtimes(filepath.Join(dir, questions.File), later, later); err != nil {
		t.Fatal(err)
	}
	if changed := readNotes(dir, first); len(changed.questions) != 2 {
		t.Fatalf("a changed file should be read again: %+v", changed)
	}
}

func TestOverviewChecksStopOffScreen(t *testing.T) {
	m, _ := overviewModel(t)

	mm, _ := m.Update(struct{}{})
	m = mm.(Model)
	if !m.overviewTicking {
		t.Fatal("on the overview, Update should start the checks of the notes")
	}

	m.screen = screenEditor
	mm, cmd := m.handleOverviewTick()
	if m = mm.(Model); m.overviewTicking || cmd != nil {
		t.Fatal("off the overview, the checks should stop")
	}
}

func TestYMModeHJKLMovesBetweenTheOverviewBoxes(t *testing.T) {
	m, _ := overviewModel(t)
	m.screen = screenOverview
	m.width, m.height = 160, 40

	mm, _ := m.ymFocus(session.FocusRight)
	if focus := mm.(Model).overviewFocus; focus != overviewQuestions {
		t.Fatalf("l from Sessions should focus the open questions, got %s", overviewBoxNames[focus])
	}
	mm, _ = mm.(Model).ymFocus(session.FocusDown)
	if focus := mm.(Model).overviewFocus; focus != overviewTimeline {
		t.Fatalf("j from the open questions should focus the timeline, got %s", overviewBoxNames[focus])
	}
}

func TestOverviewUsesTheSidePanelsWidthWhenThePanelIsHidden(t *testing.T) {
	m, _ := overviewModel(t)
	m.screen = screenOverview
	m.width, m.height = 200, 40
	m.sidePanel = true

	w, _ := m.overviewSize()
	if m.sidePanelShown() || w != m.width {
		t.Fatalf("the overview shows no side panel, so it should get all %d columns, got %d", m.width, w)
	}
}
