package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/config"
)

var (
	// ymSignStyle is cyan, the hue of the ym seedling on the bar: the keys go
	// to ym, not to the program.
	ymSignStyle = lipgloss.NewStyle().Bold(true).Foreground(cInk).Background(cCyan)
)

// ymSign is the bar's mark while ym mode is on, or "" when it is off.
func (m Model) ymSign() string {
	if !m.ymMode {
		return ""
	}

	return ymSignStyle.Render(" YM ")
}

// withYMLetterBox draws the letter box over the bottom of body, above its last
// below rows (the footer and the pane's bottom border). It takes no rows of
// its own, so the panes keep their size.
func (m Model) withYMLetterBox(body string, below int) string {
	if !m.ymLetterBox {
		return body
	}

	lines := splitLines(body)
	width := lipgloss.Width(body)
	box := splitLines(m.renderYMLetterBox(width - 4))
	top := len(lines) - below - len(box)
	if top < 0 {
		return body
	}
	for i, row := range box {
		lines[top+i] = overlayLine(lines[top+i], row, 2)
	}

	return strings.Join(lines, "\n")
}

// renderYMLetterBox is the box listing the ym mode letters, the ones that keep ym
// mode open ("move") apart from the ones that leave it ("open"), wrapped to
// fit width.
func (m Model) renderYMLetterBox(width int) string {
	var move, open []string
	for _, a := range ymActions {
		letter := m.leader.Letters[a.name]
		if letter == "" {
			continue
		}
		entry := helpKeyStyle.Render(letter) + helpStyle.Render(" "+a.title)
		if a.stays {
			move = append(move, entry)
		} else {
			open = append(open, entry)
		}
	}

	inner := max(10, width-4)
	var rows []string
	rows = append(rows, wrapHints("move", move, inner)...)
	rows = append(rows, wrapHints("open", open, inner)...)
	leader := keyLabel(m.leader.Key)
	leave := keyhint("esc", "leave ym mode")
	if letter := m.leader.Letters[config.TypeInPane]; letter != "" {
		leave = keyhint(letter, "type in the pane")
	}
	rows = append(rows, leave+"  "+keyhint(m.leader.Key, "send "+leader+" to the pane"))

	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cCyan).
		Padding(0, 1).
		Render(strings.Join(rows, "\n"))
}

// wrapHints lays out entries after a label, as many on a line as fit width.
func wrapHints(label string, entries []string, width int) []string {
	if len(entries) == 0 {
		return nil
	}

	head := placeStyle.Render(label) + "  "
	indent := strings.Repeat(" ", lipgloss.Width(head))
	var rows []string
	line := head
	for i, e := range entries {
		tooWide := lipgloss.Width(line)+2+lipgloss.Width(e) > width
		if i > 0 && tooWide {
			rows = append(rows, line)
			line = indent + e
			continue
		}
		if i > 0 {
			line += "  "
		}
		line += e
	}

	return append(rows, line)
}

// overlayLine draws over on line from column x, keeping what line has left
// and right of it.
func overlayLine(line, over string, x int) string {
	left := padLine(ansi.Truncate(line, x, ""), x)
	right := ansi.TruncateLeft(line, x+lipgloss.Width(over), "")

	return left + "\x1b[m" + over + "\x1b[m" + right
}

// ymLetterBoxBelow is how many of the body's last rows the letter box stays above:
// on a session screen the footer, and the pane's bottom border when panes
// have boxes.
func (m Model) ymLetterBoxBelow() int {
	if m.screen == screenPicker {
		return 1
	}
	below := m.sessionFooterH()
	if m.paneBoxes && m.screen != screenTerminal {
		below++
	}

	return below
}
