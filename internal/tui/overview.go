package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

// overviewNotesMsg carries a reading of the notes folder dir, and of the
// timeline file timelinePath.
type overviewNotesMsg struct {
	dir          string
	reading      notesReading
	timelinePath string
	timeline     timelineReading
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
		return notesReading{problem: "no notes folder: set one with `ym ctl feature set <repo/name> --notes <folder>`"}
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
// else the one picked from the list in this worktree. "" means neither, so it
// lists the features.
func (m Model) overviewFeature() string {
	if m.state == nil || m.current == nil {
		return ""
	}
	if key, ok := m.state.FeatureOf(m.current.key); ok {
		return key
	}

	return m.overviewPicked()
}

// overviewPicked is the feature picked from the list in the current worktree,
// or "" when none was, it has since been dropped, or the worktree has since
// joined a feature of its own.
func (m Model) overviewPicked() string {
	if m.overviewPickIn != m.current.key {
		return ""
	}
	if _, inFeature := m.state.FeatureOf(m.current.key); inFeature {
		return ""
	}
	if _, ok := m.state.Features[m.overviewPick]; !ok {
		return ""
	}

	return m.overviewPick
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
	timelinePath := m.overviewTimelinePath()
	lastTimeline := m.overviewTimelines[timelinePath]

	return func() tea.Msg {
		return overviewNotesMsg{
			dir: dir, reading: readNotes(dir, last),
			timelinePath: timelinePath, timeline: readTimeline(timelinePath, lastTimeline),
		}
	}
}

// handleOverviewNotes keeps a reading and arms the next check.
func (m Model) handleOverviewNotes(msg overviewNotesMsg) (tea.Model, tea.Cmd) {
	if m.overviewNotes == nil {
		m.overviewNotes = map[string]notesReading{}
	}
	m.overviewNotes[msg.dir] = msg.reading
	if m.overviewTimelines == nil {
		m.overviewTimelines = map[string]timelineReading{}
	}
	m.overviewTimelines[msg.timelinePath] = msg.timeline
	fetch := m.featureFetchCmd(false, false)

	return m, tea.Batch(fetch, tea.Tick(overviewNotesEvery, func(time.Time) tea.Msg { return overviewTickMsg{} }))
}

// handleOverviewTick checks the notes again while the overview is on screen.
// Off screen the checks stop, and Update starts them again when it comes back,
// so at most one check is ever pending.
func (m Model) handleOverviewTick() (tea.Model, tea.Cmd) {
	if m.screen != screenOverview {
		m.overviewTicking = false
		return m, nil
	}
	m, reads := m.startSessionReads(time.Now(), false)

	return m, tea.Batch(m.readOverviewNotesCmd(), reads)
}

// handleOverviewKey moves the selection with ↑/↓ (or k/j) and opens the
// selected row with enter: a session's agent, or a feature from the list. esc
// goes back from a picked feature to the list. Other keys do nothing here.
func (m Model) handleOverviewKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.current == nil {
		return m, nil
	}
	if msg.String() == "esc" && m.overviewPicked() != "" {
		m.overviewPick, m.overviewPickIn = "", ""
		return m, nil
	}
	if feature := m.overviewFeature(); feature != "" {
		focused, moved := m.handleOverviewFocusKey(msg.String())
		if moved {
			return focused, nil
		}
		switch msg.String() {
		case "r":
			fetch := m.featureFetchCmd(false, true)
			m, reads := m.startSessionReads(time.Now(), true)
			return m, tea.Batch(fetch, reads)
		}
		switch m.overviewFocus {
		case overviewQuestions:
			return m.handleQuestionsKey(msg.String())
		case overviewIssues:
			return m.handleIssuesKey(feature, msg.String())
		case overviewTimeline:
			return m.handleTimelineKey(msg.String())
		}
	}
	rows := m.overviewRows()
	if len(rows) == 0 {
		return m, nil
	}
	selected := overviewSelectedIndex(rows, m.overviewSelected)

	switch msg.String() {
	case "up", "k":
		m.overviewSelected = rows[max(0, selected-1)].key
	case "down", "j":
		m.overviewSelected = rows[min(len(rows)-1, selected+1)].key
	case "enter":
		return m.openOverviewRow(rows[selected])
	}

	return m, nil
}

// handleQuestionsKey scrolls the open questions.
func (m Model) handleQuestionsKey(pressed string) (tea.Model, tea.Cmd) {
	switch pressed {
	case "up", "k":
		// The screen may have grown since the last scroll down.
		scroll := min(m.overviewQuestionsScroll, m.overviewMaxScroll(overviewQuestions))
		m.overviewQuestionsScroll = max(0, scroll-1)
	case "down", "j":
		m.overviewQuestionsScroll = min(m.overviewQuestionsScroll+1, m.overviewMaxScroll(overviewQuestions))
	}

	return m, nil
}

// openOverviewRow opens a row: in the feature list it shows that feature, and
// on a session it goes to that worktree's agent.
func (m Model) openOverviewRow(row overviewRow) (tea.Model, tea.Cmd) {
	// The check of the notes that is already running reads the picked
	// feature's notes within overviewNotesEvery; a read here would start a
	// second loop of checks.
	if m.overviewFeature() == "" {
		m.overviewPick, m.overviewPickIn = row.key, m.current.key
		return m, nil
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

	return m.overviewSessionRows(overview)
}

// overviewSessionRows are a feature's sessions as rows, by worktree key.
func (m Model) overviewSessionRows(overview ctl.FeatureOverview) []overviewRow {
	rows := make([]overviewRow, 0, len(overview.Sessions))
	for _, session := range overview.Sessions {
		rows = append(rows, overviewRow{key: m.ctlKey(session.Key)})
	}

	return rows
}

// overviewSelectedIndex is the row whose key is selected, or the first row
// when that key is no longer listed.
func overviewSelectedIndex(rows []overviewRow, selected string) int {
	index := slices.IndexFunc(rows, func(row overviewRow) bool { return row.key == selected })

	return max(0, index)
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
		sessions := m.featureSessionCount(key)
		rows = append(rows, overviewRow{key: key, text: fmt.Sprintf("⚑ %s  %s", key, pluralize(sessions, "session"))})
	}

	return rows
}

// featureSessionCount counts the feature's sessions the way its overview lists
// them: the manager and the members whose worktrees still exist.
func (m Model) featureSessionCount(key string) int {
	info := m.ctlFeature(key)
	count := len(info.Worktrees)
	if info.Manager != "" {
		count++
	}

	return count
}

// renderOverview draws the overview in w×h: the shown feature's boxes, or
// outside a feature the features to pick from.
func (m Model) renderOverview(w, h int) string {
	key := m.overviewFeature()
	if key == "" {
		return fitLines(m.overviewPickLines(w), w, h)
	}

	return m.renderFeatureBoxes(key, w, h)
}

// overviewPickLines lists the features to pick from, or says there are none.
func (m Model) overviewPickLines(w int) []string {
	rows := m.overviewFeatureRows()
	if len(rows) == 0 {
		return []string{"", "  " + dimStyle.Render("No features. Start one with `ym ctl feature new` (see docs/ctl.md).")}
	}

	lines := []string{"", "  " + headerStyle.Render("This worktree is in no feature. Pick one:"), ""}
	selected := overviewSelectedIndex(rows, m.overviewSelected)
	for i, row := range rows {
		lines = append(lines, overviewSelectable(i == selected, nameStyle.Render(truncateTo(row.text, w-3))))
	}
	lines = append(lines, "", "  "+helpStyle.Render("↑↓ move · enter show"))

	return lines
}

// overviewSessionsBox is the feature's sessions, one per line, with the
// feature's name and counts in the title.
func (m Model) overviewSessionsBox(key string, w int) overviewBox {
	overview, err := m.featureOverview(key)
	if err != nil {
		return overviewBox{lines: []string{" " + errStyle.Render(err.Error())}, selected: -1}
	}

	waiting := 0
	for _, session := range overview.Sessions {
		if session.WaitsForUser() {
			waiting++
		}
	}
	detail := "⚑ " + overview.Name + " · " + pluralize(len(overview.Sessions), "session")
	if waiting > 0 {
		detail += " · " + fmt.Sprintf("%d waiting for you", waiting)
	}

	selected := overviewSelectedIndex(m.overviewSessionRows(overview), m.overviewSelected)
	focused := m.overviewFocus == overviewSessions
	box := overviewBox{detail: detail, selected: selected}
	for i, session := range overview.Sessions {
		box.lines = append(box.lines, overviewSelectable(focused && i == selected, m.overviewSessionLine(session, w-3)))
	}
	if len(box.lines) == 0 {
		box.lines = []string{"  " + dimStyle.Render("no sessions")}
	}
	if overview.ReadsProblem != "" {
		box.lines = append(box.lines, "  "+errStyle.Render(truncateTo(overview.ReadsProblem, w-2)))
	}

	return box
}

// overviewQuestionsBox is the open questions in the feature's notes, each
// wrapped to w, scrolled by overviewQuestionsScroll.
func (m Model) overviewQuestionsBox(w int) overviewBox {
	reading, read := m.overviewNotes[m.overviewNotesDir()]
	box := overviewBox{detail: questions.File, selected: -1, scroll: m.overviewQuestionsScroll}
	if read && reading.problem == "" {
		box.detail = pluralize(len(reading.questions), "open question") + " · " + questions.File
	}
	box.lines = overviewQuestionLines(reading, read, w)

	return box
}

// The overview's session columns: the sign and a space, then the name and the
// stage, each followed by a space. The description takes the rest.
const (
	overviewSignW  = 2
	overviewNameW  = 14
	overviewStageW = 14
	overviewFixedW = overviewSignW + overviewNameW + 1 + overviewStageW + 1
)

// overviewSessionLine is one session in w columns: its sign, name, stage,
// description and PR. A session waiting for the user has its name in bold, and
// a "›" when it waits by its stage only. A worktree without an agent shows its
// own name, dim, and "closed" or "no agent".
func (m Model) overviewSessionLine(session ctl.WorktreeInfo, w int) string {
	mark := m.sessionPRMark(session.Repo, session.Branch)
	pr := ""
	if mark.text != "" {
		pr = mark.st.Render(mark.text)
	}
	if toRead := toReadMark(session); toRead != "" {
		pr = strings.TrimSpace(toRead + "  " + pr)
	}
	room := max(0, w-overviewFixedW-lipgloss.Width(pr)-1)

	if len(session.Agents) == 0 {
		state := "closed"
		if session.Open {
			state = "no agent"
		}
		rest := truncateTo(session.Name, room)
		line := strings.Repeat(" ", overviewSignW) +
			padLine(dimStyle.Render("–"), overviewNameW) + " " +
			padLine(dimStyle.Render(state), overviewStageW) + " " +
			dimStyle.Render(rest)
		return line + overviewRight(pr, w, overviewFixedW+lipgloss.Width(rest))
	}

	agent := activeAgent(session)
	sign, signStyle := overviewSign(agent)
	nameStyled := identityStyle
	if session.WaitsForUser() {
		nameStyled = boldPurple
	}
	name := truncateTo(agent.Label, overviewNameW-2)
	if session.Manager {
		name += " ★"
	}
	stage := truncateTo(agent.Stage, overviewStageW)
	description := truncateTo(agent.Description, room)

	line := padLine(signStyle.Render(sign), overviewSignW) +
		padLine(nameStyled.Render(name), overviewNameW) + " " +
		padLine(stageStyle(stage).Render(stage), overviewStageW) + " " +
		nameStyle.Render(description)

	return line + overviewRight(pr, w, overviewFixedW+lipgloss.Width(description))
}

// activeAgent is the session's active agent, else its first. The session
// must have an agent.
func activeAgent(session ctl.WorktreeInfo) ctl.AgentInfo {
	agent := session.Agents[0]
	for _, candidate := range session.Agents {
		if candidate.Active {
			agent = candidate
		}
	}

	return agent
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

	return "", nameStyle
}

// overviewRight puts right at the end of a w-column line whose left part is
// used columns wide.
func overviewRight(right string, w, used int) string {
	if right == "" {
		return ""
	}

	return strings.Repeat(" ", max(1, w-used-lipgloss.Width(right))) + right
}

// overviewQuestionLines lists the open questions, each with the line it
// starts on in decisions.md and wrapped to w, the next lines under its text.
func overviewQuestionLines(reading notesReading, read bool, w int) []string {
	switch {
	case !read:
		return []string{"  " + dimStyle.Render("reading…")}
	case reading.problem != "":
		return []string{"  " + dimStyle.Render(reading.problem)}
	case len(reading.questions) == 0:
		return []string{"  " + dimStyle.Render("nothing open")}
	}

	var lines []string
	for _, question := range reading.questions {
		lines = append(lines, wrapQuestion(question, w)...)
	}

	return lines
}

// wrapQuestion is one open question in lines of w at most: the line it starts
// on in decisions.md, then its text, and the next lines under the text. A word
// longer than a line is broken, so a long link keeps its end.
func wrapQuestion(question questions.Question, w int) []string {
	number := fmt.Sprintf("%5d ", question.Line)
	textW := max(10, w-len(number)-1)
	wrapped := strings.Split(ansi.Wrap(question.Text, textW, ""), "\n")

	lines := make([]string, 0, len(wrapped))
	for i, part := range wrapped {
		prefix := dimStyle.Render(number)
		if i > 0 {
			prefix = strings.Repeat(" ", len(number))
		}
		lines = append(lines, prefix+nameStyle.Render(part))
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
		out[i] = padLine(line, w)
	}

	return strings.Join(out, "\n")
}
