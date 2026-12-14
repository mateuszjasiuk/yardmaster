package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

// The feature overview's boxes, top to bottom. tab, shift+tab and the box's
// number move the focus; the arrows act in the focused box.
const (
	overviewSessions = iota
	overviewQuestions
	overviewIssues
	overviewTimeline
	overviewBoxCount
)

// overviewBoxNames are the boxes' names in their top border, by box.
var overviewBoxNames = []string{"Sessions", "Open questions", "Issues", "Timeline"}

// overviewBoxGrowOrder is who gets the rows left over once every box has its
// fair share and the focused box what it wants.
var overviewBoxGrowOrder = []int{overviewIssues, overviewTimeline, overviewQuestions, overviewSessions}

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

// renderFeatureBoxes draws feature key in w×h: the four boxes, the focused
// one with a lit border, and the focused box's keys on the last line.
func (m Model) renderFeatureBoxes(key string, w, h int) string {
	inner := max(1, w-2)
	boxes, heights := m.overviewLayout(key, inner, h)

	var parts []string
	for i, box := range boxes {
		border := barSep
		if i == m.overviewFocus {
			border = accentStyle
		}
		title := fmt.Sprintf("[%d] %s", i+1, overviewBoxNames[i])
		if box.detail != "" {
			title += " · " + box.detail
		}
		parts = append(parts, renderOverviewBox(box, title, inner, heights[i], border))
	}
	parts = append(parts, " "+helpStyle.Render(truncateTo(m.overviewHint(), w-1)))

	return fitLines(strings.Split(strings.Join(parts, "\n"), "\n"), w, h)
}

// overviewLayout is the boxes of feature key with content w wide, and the
// lines each gets in an overview h rows high.
func (m Model) overviewLayout(key string, w, h int) ([]overviewBox, []int) {
	boxes := []overviewBox{
		overviewSessions:  m.overviewSessionsBox(key, w),
		overviewQuestions: m.overviewQuestionsBox(w),
		overviewIssues:    m.overviewIssuesBox(key, w),
		overviewTimeline:  m.overviewTimelineBox(key, w),
	}

	wants := make([]int, len(boxes))
	for i, box := range boxes {
		wants[i] = max(1, len(box.head)+len(box.lines))
	}
	// The last row holds the keys. The focused box takes the rows left over,
	// so focusing a box shows more of it; with the sessions focused, the
	// issues take them.
	rest := m.overviewFocus
	if rest == overviewSessions {
		rest = overviewIssues
	}
	heights := overviewBoxHeights(h-1, wants, rest)

	return boxes, heights
}

// overviewMaxScroll is how far box can scroll before its last line is at its
// bottom, at the overview's size now.
func (m Model) overviewMaxScroll(box int) int {
	key := m.overviewFeature()
	if key == "" {
		return 0
	}
	w, h := m.sessionSize()
	boxes, heights := m.overviewLayout(key, max(1, w-2), h)
	scrolled := boxes[box]
	room := heights[box] - len(scrolled.head)

	return max(0, len(scrolled.lines)-room)
}

// overviewBoxHeights splits h rows between boxes that would use wants lines
// each, box rest first in line. Every box gets up to a fair share, then up
// to a quarter of the room. Then rest grows to what it wants, then the others
// in overviewBoxGrowOrder, and rows nobody wants go to rest. Each box takes
// two rows of border. For example, h 40, wants 3, 2, 50, 7 and rest the
// issues: 32 lines of room and a fair share of 8, so sessions get 3,
// questions 2, the timeline 7, and the issues the other 20.
func overviewBoxHeights(h int, wants []int, rest int) []int {
	room := max(len(wants), h-2*len(wants))
	share := max(room/len(wants), room/4)

	heights := make([]int, len(wants))
	left := room
	grow := func(box, to int) {
		more := max(0, min(to-heights[box], left))
		heights[box] += more
		left -= more
	}
	for box := range wants {
		grow(box, min(wants[box], room/len(wants)))
	}
	for box := range wants {
		grow(box, min(wants[box], share))
	}
	grow(rest, wants[rest])
	for _, box := range overviewBoxGrowOrder {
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
	hint += " · tab or 1–4 box · r fetch now"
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
