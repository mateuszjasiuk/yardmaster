package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/config"
	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/questions"
)

// overviewNotesEvery is how often the overview checks whether decisions.md
// changed while it is on screen.
const overviewNotesEvery = 2 * time.Second

// notesReading is what the overview last read from a feature's notes: the open
// questions, or why there are none to read. modTime lets the next check skip a
// file that hasn't changed.
type notesReading struct {
	modTime   time.Time
	questions []questions.Question
	problem   string
}

// overviewTickMsg asks for the next check of the notes.
type overviewTickMsg struct{}

// overviewNotesMsg carries a reading of the notes folder dir.
type overviewNotesMsg struct {
	dir     string
	reading notesReading
}

// overviewRow is one selectable row of the overview: a session (its worktree's
// key) or, outside a feature, a feature to show (its key).
type overviewRow struct {
	key  string
	text string
}

// readNotes reads the open questions in the notes folder dir, or says why there
// are none. A decisions.md that hasn't changed since last keeps last's reading.
// It reads files, so it runs off the UI loop.
func readNotes(dir string, last notesReading) notesReading {
	if dir == "" {
		return notesReading{problem: "no notes folder (ym ctl feature new … --notes)"}
	}
	expanded, err := config.ExpandTilde(dir)
	if err != nil {
		return notesReading{problem: err.Error()}
	}

	info, err := os.Stat(filepath.Join(expanded, questions.File))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return notesReading{problem: "no " + questions.File + " in " + dir}
	case err != nil:
		return notesReading{problem: err.Error()}
	case info.ModTime().Equal(last.modTime) && last.problem == "":
		return last
	}

	found, err := questions.Read(expanded)
	if err != nil {
		return notesReading{problem: err.Error()}
	}

	return notesReading{modTime: info.ModTime(), questions: found}
}

// overviewFeature is the feature the overview shows: the current worktree's,
// else the one picked from the list. "" means neither, so it lists the features.
func (m Model) overviewFeature() string {
	if m.state == nil {
		return ""
	}
	if m.current != nil {
		if key, ok := m.state.FeatureOf(m.current.key); ok {
			return key
		}
	}
	if _, ok := m.state.Features[m.overviewPick]; ok {
		return m.overviewPick
	}

	return ""
}

// overviewNotesDir is the notes folder of the feature on the overview.
func (m Model) overviewNotesDir() string {
	key := m.overviewFeature()
	if key == "" {
		return ""
	}

	return m.state.Features[key].Notes
}

// readOverviewNotesCmd checks the shown feature's notes off the UI loop.
func (m Model) readOverviewNotesCmd() tea.Cmd {
	dir := m.overviewNotesDir()
	last := m.overviewNotes[dir]

	return func() tea.Msg {
		return overviewNotesMsg{dir: dir, reading: readNotes(dir, last)}
	}
}

// handleOverviewNotes keeps a reading and arms the next check.
func (m Model) handleOverviewNotes(msg overviewNotesMsg) (tea.Model, tea.Cmd) {
	if m.overviewNotes == nil {
		m.overviewNotes = map[string]notesReading{}
	}
	m.overviewNotes[msg.dir] = msg.reading

	return m, tea.Tick(overviewNotesEvery, func(time.Time) tea.Msg { return overviewTickMsg{} })
}

// handleOverviewTick checks the notes again while the overview is on screen.
// Off screen the checks stop, and Update starts them again when it comes back,
// so at most one check is ever pending.
func (m Model) handleOverviewTick() (tea.Model, tea.Cmd) {
	if m.screen != screenOverview {
		m.overviewTicking = false
		return m, nil
	}

	return m, m.readOverviewNotesCmd()
}

// handleOverviewKey moves the selection with ↑/↓ (or k/j) and opens the
// selected row with enter: a session's agent, or a feature from the list.
// Other keys do nothing here.
func (m Model) handleOverviewKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	rows := m.overviewRows()
	switch msg.String() {
	case "up", "k":
		m.overviewCursor = max(0, min(m.overviewCursor, len(rows)-1)-1)
	case "down", "j":
		m.overviewCursor = min(len(rows)-1, m.overviewCursor+1)
	case "enter":
		return m.openOverviewRow(rows)
	}

	return m, nil
}

// openOverviewRow opens the selected row: in the feature list it shows that
// feature, and on a session it goes to that worktree's agent.
func (m Model) openOverviewRow(rows []overviewRow) (tea.Model, tea.Cmd) {
	if len(rows) == 0 {
		return m, nil
	}
	row := rows[min(m.overviewCursor, len(rows)-1)]

	if m.overviewFeature() == "" {
		m.overviewPick = row.key
		m.overviewCursor = 0
		return m, m.readOverviewNotesCmd()
	}

	it, err := m.ctlLookup(row.key)
	if err != nil {
		return m, m.flashCmd(err.Error())
	}
	mm, cmd := m.activate(it.repo.Name, it.view.WT.Name, it.view.WT.Path)
	opened := mm.(Model)
	if opened.current != nil && opened.current.ws != nil && len(opened.current.ws.Agents) > 0 {
		opened.screen = screenAgent
		opened.clearWorkspaceAttention()
	}

	return opened, cmd
}

// overviewRows are the rows the cursor moves over: the shown feature's
// sessions, or the features to pick from.
func (m Model) overviewRows() []overviewRow {
	key := m.overviewFeature()
	if key == "" {
		return m.overviewFeatureRows()
	}

	overview, err := m.featureOverview(key)
	if err != nil {
		return nil
	}
	var rows []overviewRow
	for _, session := range overview.Sessions {
		rows = append(rows, overviewRow{key: m.ctlKey(session.Key)})
	}

	return rows
}

// overviewFeatureRows lists every feature, by key, for the overview to pick
// one when the current worktree is in none.
func (m Model) overviewFeatureRows() []overviewRow {
	if m.state == nil {
		return nil
	}
	keys := make([]string, 0, len(m.state.Features))
	for key := range m.state.Features {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	rows := make([]overviewRow, 0, len(keys))
	for _, key := range keys {
		f := m.state.Features[key]
		sessions := 1 + len(f.Worktrees)
		rows = append(rows, overviewRow{key: key, text: fmt.Sprintf("⚑ %s  %s", key, pluralize(sessions, "session"))})
	}

	return rows
}

// renderOverview draws the overview in w×h cells: the feature's sessions, those
// waiting for the user first, then the open questions from its notes. Outside
// a feature it lists the features to pick from.
func (m Model) renderOverview(w, h int) string {
	var lines []string
	key := m.overviewFeature()
	if key == "" {
		lines = m.overviewPickLines(w)
	} else {
		lines = m.overviewFeatureLines(key, w, h)
	}

	return fitLines(lines, w, h)
}

// overviewPickLines lists the features to pick from, or says there are none.
func (m Model) overviewPickLines(w int) []string {
	rows := m.overviewFeatureRows()
	if len(rows) == 0 {
		return []string{"", "  " + dimStyle.Render("No features. Start one with `ym ctl feature new` (see docs/ctl.md).")}
	}

	lines := []string{"", "  " + headerStyle.Render("This worktree is in no feature. Pick one:"), ""}
	cursor := min(m.overviewCursor, len(rows)-1)
	for i, row := range rows {
		lines = append(lines, overviewSelectable(i == cursor, nameStyle.Render(truncateTo(row.text, w-3))))
	}
	lines = append(lines, "", "  "+helpStyle.Render("↑↓ move · enter show"))

	return lines
}

// overviewFeatureLines draws one feature: a header with the counts, a row per
// session, and as many open questions as fit in the rest of h.
func (m Model) overviewFeatureLines(key string, w, h int) []string {
	overview, err := m.featureOverview(key)
	if err != nil {
		return []string{"", "  " + errStyle.Render(err.Error())}
	}
	reading, read := m.overviewNotes[overview.Notes]

	waiting := 0
	for _, session := range overview.Sessions {
		if session.WaitsForUser() {
			waiting++
		}
	}
	header := "⚑ " + overview.Name
	counts := " · " + pluralize(len(overview.Sessions), "session")
	if waiting > 0 {
		counts += " · " + fmt.Sprintf("%d waiting for you", waiting)
	}
	if read && reading.problem == "" {
		counts += " · " + pluralize(len(reading.questions), "open question")
	}
	lines := []string{"", "  " + headerStyle.Render(header) + countStyle.Render(counts), ""}

	cursor := min(m.overviewCursor, len(overview.Sessions)-1)
	for i, session := range overview.Sessions {
		lines = append(lines, overviewSelectable(i == cursor, m.overviewSessionLine(session, w-3)))
	}

	lines = append(lines, "", "  "+headerStyle.Render("Open questions")+countStyle.Render(" · "+questions.File))
	footer := []string{"", "  " + helpStyle.Render("↑↓ move · enter open the session")}
	room := h - len(lines) - len(footer)
	lines = append(lines, overviewQuestionLines(reading, read, w, room)...)

	return append(lines, footer...)
}

// overviewSessionLine is one session in w columns: its sign, name, stage,
// description and PR. A session waiting for the user has its name in bold, and
// a "›" when it waits by its stage only. A worktree without an agent shows its
// own name, dim, and "closed" or "no agent".
func (m Model) overviewSessionLine(session ctl.WorktreeInfo, w int) string {
	pr := overviewPR(session)
	prW := lipgloss.Width(pr)

	if len(session.Agents) == 0 {
		state := "closed"
		if session.Open {
			state = "no agent"
		}
		name := padTo(dimStyle.Render("–"), 14)
		stage := padTo(dimStyle.Render(state), 14)
		rest := truncateTo(session.Name, max(0, w-2-14-1-14-1-prW-1))
		return "  " + name + " " + stage + " " + dimStyle.Render(rest) + overviewRight(pr, w, 2+14+1+14+1+lipgloss.Width(rest))
	}

	agent := session.Agents[0]
	for _, a := range session.Agents {
		if a.Active {
			agent = a
		}
	}
	sign, signStyle := overviewSign(agent)
	nameStyled := identityStyle
	if session.WaitsForUser() {
		nameStyled = boldPurple
	}
	name := truncateTo(agent.Label, 12)
	if session.Manager {
		name += " ★"
	}
	stage := truncateTo(agent.Stage, 14)
	used := 2 + 14 + 1 + 14 + 1
	description := truncateTo(agent.Description, max(0, w-used-prW-1))

	line := signStyle.Render(padTo(sign, 1)) + " " +
		padTo(nameStyled.Render(name), 14) + " " +
		padTo(stageStyle(stage).Render(stage), 14) + " " +
		nameStyle.Render(description)

	return line + overviewRight(pr, w, used+lipgloss.Width(description))
}

// overviewSign is an agent's sign on the overview: "!" on a prompt, "✓" for a
// turn not read yet, "●" while working, "›" when its stage hands over to the
// user, else none.
func overviewSign(agent ctl.AgentInfo) (string, lipgloss.Style) {
	switch {
	case agent.Status == "waiting":
		return "!", boldRed
	case agent.Unread:
		return "✓", boldGreen
	case agent.Status == "busy":
		return "●", dirtyStyle
	case agent.WaitsForUser():
		return "›", boldPurple
	}

	return " ", nameStyle
}

// overviewPR is a session's PR as the session list shows it: "#142", "#142
// draft" or "#142 merged", or "" for none.
func overviewPR(session ctl.WorktreeInfo) string {
	if session.PR == 0 {
		return ""
	}
	text := fmt.Sprintf("#%d", session.PR)
	switch session.PRState {
	case "draft":
		return dimStyle.Render(text + " draft")
	case "merged":
		return liveStyle.Render(text + " merged")
	}

	return accentStyle.Render(text)
}

// overviewRight puts right at the end of a w-column line whose left part is
// used columns wide.
func overviewRight(right string, w, used int) string {
	if right == "" {
		return ""
	}

	return strings.Repeat(" ", max(1, w-used-lipgloss.Width(right))) + right
}

// overviewQuestionLines lists the open questions in room lines, each cut to
// w, with the line it starts on in decisions.md. What doesn't fit is counted
// on the last line.
func overviewQuestionLines(reading notesReading, read bool, w, room int) []string {
	switch {
	case !read:
		return []string{"  " + dimStyle.Render("reading…")}
	case reading.problem != "":
		return []string{"  " + dimStyle.Render(reading.problem)}
	case len(reading.questions) == 0:
		return []string{"  " + dimStyle.Render("nothing open")}
	}

	shown := reading.questions
	more := 0
	if len(shown) > room {
		more = len(shown) - max(0, room-1)
		shown = shown[:max(0, room-1)]
	}
	var lines []string
	for _, question := range shown {
		number := fmt.Sprintf("%5d ", question.Line)
		lines = append(lines, dimStyle.Render(number)+nameStyle.Render(truncateTo(question.Text, w-len(number)-1)))
	}
	if more > 0 {
		lines = append(lines, "  "+dimStyle.Render(fmt.Sprintf("… %d more (ym ctl feature show)", more)))
	}

	return lines
}

// overviewSelectable marks the selected row with the accent bar on its left.
func overviewSelectable(selected bool, line string) string {
	if selected {
		return accentStyle.Render("▌") + " " + line
	}

	return "  " + line
}

// padTo pads a rendered string with spaces to w columns.
func padTo(s string, w int) string {
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

// fitLines makes lines exactly h rows, each cut and padded to w columns.
func fitLines(lines []string, w, h int) string {
	out := make([]string, h)
	for i := range out {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		if lipgloss.Width(line) > w {
			line = ansi.Truncate(line, w, "")
		}
		out[i] = padTo(line, w)
	}

	return strings.Join(out, "\n")
}
