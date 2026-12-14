package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/session"
)

// The feature overview's boxes, numbered as they read in the grid: sessions
// and questions on top, issues and the timeline below. tab, shift+tab, the
// box's number and ym mode's hjkl move the focus; the arrows act in the
// focused box.
const (
	overviewSessions = iota
	overviewQuestions
	overviewIssues
	overviewTimeline
	overviewBoxCount
)

// overviewBoxNames are the boxes' names in their top border, by box.
var overviewBoxNames = []string{"Sessions", "Open questions", "Issues", "Timeline"}

// overviewGridMinW is the narrowest overview drawn as two columns; a
// narrower one stacks the four boxes.
const overviewGridMinW = 120

// overviewBox is one box's content. head stays at the top while lines
// scroll. A box with a cursor keeps its selected line in view; the others
// start at scroll.
type overviewBox struct {
	detail   string
	head     []string
	lines    []string
	selected int
	scroll   int
}

// renderFeatureBoxes draws feature key in w×h: the boxes in their columns,
// the focused one with a lit border, and the focused box's keys on the last
// line.
func (m Model) renderFeatureBoxes(key string, w, h int) string {
	layout := m.overviewLayout(key, w, h)

	var columns []string
	for _, column := range layout.columns {
		var parts []string
		for _, box := range column {
			border := barSep
			if box == m.overviewFocus {
				border = accentStyle
			}
			title := overviewBoxNames[box]
			if layout.boxes[box].detail != "" {
				title += " · " + layout.boxes[box].detail
			}
			size := layout.sizes[box]
			parts = append(parts, renderOverviewBox(layout.boxes[box], title, size.w, size.h, border))
		}
		columns = append(columns, strings.Join(parts, "\n"))
	}
	grid := lipgloss.JoinHorizontal(lipgloss.Top, columns...)
	hint := " " + helpStyle.Render(truncateTo(m.overviewHint(), w-1))

	return fitLines(strings.Split(grid+"\n"+hint, "\n"), w, h)
}

// overviewLayout is where the overview's boxes go: the box ids per column,
// left to right and top to bottom, each box's content, and the size of its
// content inside the border.
type overviewLayout struct {
	columns [][]int
	boxes   []overviewBox
	sizes   []boxSize
}

// boxSize is a box's content size, inside its border.
type boxSize struct{ w, h int }

// overviewLayout lays feature key out in an overview w×h: two columns, the
// left one a little wider for the issues' long lines, or one column on a
// narrow screen. In each column the focused box takes the rows left over, so
// focusing a box shows more of it; otherwise the issues or the timeline take
// them.
func (m Model) overviewLayout(key string, w, h int) overviewLayout {
	layout := overviewLayout{
		columns: [][]int{{overviewSessions, overviewQuestions, overviewIssues, overviewTimeline}},
		boxes:   make([]overviewBox, overviewBoxCount),
		sizes:   make([]boxSize, overviewBoxCount),
	}
	widths := []int{w}
	if w >= overviewGridMinW {
		layout.columns = [][]int{{overviewSessions, overviewIssues}, {overviewQuestions, overviewTimeline}}
		left := w * 11 / 20
		widths = []int{left, w - left}
	}

	for i, column := range layout.columns {
		inner := max(1, widths[i]-2)
		wants := make([]int, len(column))
		for row, box := range column {
			layout.boxes[box] = m.overviewBoxContent(key, box, inner)
			wants[row] = max(1, len(layout.boxes[box].head)+len(layout.boxes[box].lines))
		}
		// The last row holds the keys.
		heights := overviewBoxHeights(h-1, wants, overviewGrowingRow(column, m.overviewFocus))
		for row, box := range column {
			layout.sizes[box] = boxSize{w: inner, h: heights[row]}
		}
	}

	return layout
}

// overviewBoxContent is box's content, w wide.
func (m Model) overviewBoxContent(key string, box, w int) overviewBox {
	switch box {
	case overviewSessions:
		return m.overviewSessionsBox(key, w)
	case overviewQuestions:
		return m.overviewQuestionsBox(w)
	case overviewIssues:
		return m.overviewIssuesBox(key, w)
	}

	return m.overviewTimelineBox(key, w)
}

// overviewGrowingRow is the row of column that takes the rows left over: the
// focused box when it is in the column (but not the sessions, which are
// short), else the issues, else the last box.
func overviewGrowingRow(column []int, focus int) int {
	focused := slices.Index(column, focus)
	if focused >= 0 && focus != overviewSessions {
		return focused
	}
	issues := slices.Index(column, overviewIssues)
	if issues >= 0 {
		return issues
	}

	return len(column) - 1
}

// overviewSize is the overview's size: the room for sessions, and the side
// panel's width too, since the panel shows only next to a session.
func (m Model) overviewSize() (int, int) {
	w, h := m.sessionSize()
	if !m.sidePanelShown() {
		w += m.sidePanelW()
	}

	return w, h
}

// overviewMaxScroll is how far box can scroll before its last line is at its
// bottom, at the overview's size now.
func (m Model) overviewMaxScroll(box int) int {
	key := m.overviewFeature()
	if key == "" {
		return 0
	}
	w, h := m.overviewSize()
	layout := m.overviewLayout(key, w, h)
	scrolled := layout.boxes[box]
	// A head taller than the box leaves no room for lines.
	room := max(0, layout.sizes[box].h-len(scrolled.head))

	return max(0, len(scrolled.lines)-room)
}

// overviewBoxHeights splits h rows between boxes stacked in one column that
// would use wants lines each, box rest first in line. Every box gets up to a
// fair share, then up to a quarter of the room. Then rest grows to what it
// wants, then the others top to bottom, and rows nobody wants go to rest.
// Each box takes two rows of border. For example, h 40, wants 3, 2, 50, 7 and
// rest 2: 32 lines of room and a fair share of 8, so the boxes get 3, 2, 20
// and 7.
func overviewBoxHeights(h int, wants []int, rest int) []int {
	room := max(len(wants), h-2*len(wants))
	fair := room / len(wants)
	share := max(fair, room/4)

	heights := make([]int, len(wants))
	left := room
	grow := func(box, to int) {
		more := max(0, min(to-heights[box], left))
		heights[box] += more
		left -= more
	}
	for box := range wants {
		grow(box, min(wants[box], fair))
	}
	for box := range wants {
		grow(box, min(wants[box], share))
	}
	grow(rest, wants[rest])
	for box := range wants {
		grow(box, wants[box])
	}
	heights[rest] += left

	return heights
}

// renderOverviewBox draws box in a rounded border with title on top, its
// content w×h. When not every line fits, the bottom border says which lines
// are shown, e.g. "lines 4–9 of 20".
func renderOverviewBox(box overviewBox, title string, w, h int, border lipgloss.Style) string {
	room := max(0, h-len(box.head))
	start := box.scroll
	if box.selected >= 0 {
		start = scrollToShow(box.selected, room)
	}
	start = max(0, min(start, len(box.lines)-room))
	end := min(len(box.lines), start+room)

	content := append(append([]string{}, box.head...), box.lines[start:end]...)
	foot := ""
	if len(box.lines) > room && room > 0 {
		foot = border.Render(fmt.Sprintf(" lines %d–%d of %d ", start+1, end, len(box.lines)))
	}

	return renderPaneBox(strings.Join(content, "\n"), title, "", "", foot, w, h, border)
}

// scrollToShow is the first line to show so that line selected is in room.
func scrollToShow(selected, room int) int {
	if selected < room {
		return 0
	}

	return selected - room + 1
}

// overviewHint lists the focused box's keys, then the ones every box has.
func (m Model) overviewHint() string {
	var hint string
	switch m.overviewFocus {
	case overviewSessions:
		hint = "↑↓ move · enter open the session"
	case overviewIssues:
		hint = "↑↓ move · enter open the session · o open in the browser · m mark the PR read"
	default:
		hint = "↑↓ scroll"
	}
	hint += " · tab or ym hjkl box · r fetch now"
	if m.overviewPicked() != "" {
		hint += " · esc back to the list"
	}

	return hint
}

// handleOverviewFocusKey moves the focus between the boxes; false when the
// key isn't one that does.
func (m Model) handleOverviewFocusKey(pressed string) (Model, bool) {
	switch pressed {
	case "tab":
		m.overviewFocus = (m.overviewFocus + 1) % overviewBoxCount
	case "shift+tab":
		m.overviewFocus = (m.overviewFocus + overviewBoxCount - 1) % overviewBoxCount
	case "1", "2", "3", "4":
		m.overviewFocus = int(pressed[0] - '1')
	default:
		return m, false
	}

	return m, true
}

// overviewNeighbour is the box next to box in dir within columns, or box
// itself at the edge. Moving sideways keeps the row, or takes the last row
// of a shorter column.
func overviewNeighbour(columns [][]int, box int, dir session.FocusDir) int {
	column, row := overviewPlace(columns, box)
	if column < 0 {
		return box
	}

	switch dir {
	case session.FocusUp:
		row--
	case session.FocusDown:
		row++
	case session.FocusLeft:
		column--
	case session.FocusRight:
		column++
	}
	if column < 0 || column >= len(columns) || row < 0 {
		return box
	}
	target := columns[column]
	sideways := dir == session.FocusLeft || dir == session.FocusRight
	if sideways {
		row = min(row, len(target)-1)
	}
	if row >= len(target) {
		return box
	}

	return target[row]
}

// overviewPlace is the column and row of box in columns, or -1, -1.
func overviewPlace(columns [][]int, box int) (int, int) {
	for column, boxes := range columns {
		row := slices.Index(boxes, box)
		if row >= 0 {
			return column, row
		}
	}

	return -1, -1
}
