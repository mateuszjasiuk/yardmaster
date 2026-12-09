package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/session"
)

// framed is the part of p a session's program draws in: inside its box's
// one-cell border when panes have boxes, else all of p.
func (m Model) framed(p sessionPane) sessionPane {
	if !m.paneBoxes {
		return p
	}
	return sessionPane{s: p.s, x: p.x + 1, y: p.y + 1, w: max(1, p.w-2), h: max(1, p.h-2)}
}

// paneFrame is a pane's screen as drawn: in its box with the border in the
// border style when panes have boxes, else as it is.
func (m Model) paneFrame(screen string, p sessionPane, border lipgloss.Style) string {
	if !m.paneBoxes {
		return screen
	}
	foot := ""
	if p.s == m.activeSession() {
		foot = m.ymSign()
	}

	return renderPaneBox(screen, paneTitle(p.s), p.s.Description, m.heldNote(p.s), foot, p.w, p.h, border)
}

// paneTitle is the name in a pane's top border: "nvim", or the agent's name.
func paneTitle(s *session.Session) string {
	if s.Kind == session.Editor {
		return "nvim"
	}
	return agentTitle(normalizedProvider(s.Provider), s.Title)
}

// renderPaneBox draws a rounded border in the border style around a session's
// screen, which is w×h cells inside the border, with the title in the top
// border after the corner and one line, then the description (if any, what an
// agent says it is about) and the note (if any) in yellow. The note keeps its
// room first: the description gets what is left and is cut with "…", e.g.
// "╭─Golbat · Overtime report API re… ─ 1 queued ─╮". foot (the YM sign, or "")
// sits in the bottom border, as the title sits in the top one.
func renderPaneBox(screen, title, description, note, foot string, w, h int, border lipgloss.Style) string {
	edge := lipgloss.RoundedBorder()
	lines := splitLines(screen)
	left, right := border.Render(edge.Left), border.Render(edge.Right)

	// One line before the title and at least one after it (and after the note).
	title = truncateTo(title, w-2)
	head := border.Render(edge.TopLeft + edge.Top + title)
	used := 2 + lipgloss.Width(title)
	const (
		aroundNote        = 4 // " ─ " before it, " " after it
		aroundDescription = 3 // " · " before it
	)
	noteRoom := 0
	if note != "" {
		noteRoom = aroundNote + lipgloss.Width(note)
	}
	if room := w - used - noteRoom - aroundDescription; description != "" && room > 1 {
		description = truncateTo(description, room)
		head += border.Render(" · " + description)
		used += aroundDescription + lipgloss.Width(description)
	}
	if room := w - used - aroundNote; note != "" && room > 0 {
		note = truncateTo(note, room)
		head += border.Render(" "+edge.Top+" ") + heldStyle.Render(note) + border.Render(" ")
		used += aroundNote + lipgloss.Width(note)
	}
	fill := strings.Repeat(edge.Top, w+1-used)

	rows := make([]string, 0, h+2)
	rows = append(rows, head+border.Render(fill+edge.TopRight))
	for i := range h {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		// Right after a resize the screen can still hold wider lines; cut
		// them so the right border stays put. The reset comes before the
		// padding, so a colour the program left on (a background, say)
		// doesn't fill the gap up to the border.
		line = ansi.Truncate(line, w, "") + "\x1b[m"
		rows = append(rows, left+padLine(line, w)+right)
	}
	if foot == "" || lipgloss.Width(foot) > w-1 {
		rows = append(rows, bottomBorder(edge, border, "", contextMark{}, w+2))
	} else {
		line := strings.Repeat(edge.Bottom, w-1-lipgloss.Width(foot))
		rows = append(rows, border.Render(edge.BottomLeft+edge.Bottom)+foot+border.Render(line+edge.BottomRight))
	}

	return strings.Join(rows, "\n")
}
