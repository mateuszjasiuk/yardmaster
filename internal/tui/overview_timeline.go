package tui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mateuszjasiuk/yardmaster/internal/config"
	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/gantt"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

// timelineFile is the timeline's name in the notes folder, when the feature
// names no file of its own.
const timelineFile = "timeline.md"

// timelineReading is what the overview last read from a timeline file: the
// chart, or why there is none. modTime lets the next check skip a file that
// hasn't changed.
type timelineReading struct {
	modTime time.Time
	chart   gantt.Chart
	problem string
}

// overviewTimelinePath is the shown feature's timeline file: the one set with
// `feature set --timeline`, else timeline.md in its notes. "" when neither.
func (m Model) overviewTimelinePath() string {
	key := m.overviewFeature()
	if key == "" {
		return ""
	}
	feature := m.state.Features[key]
	switch {
	case feature.Timeline != "":
		return feature.Timeline
	case feature.Notes != "":
		return filepath.Join(feature.Notes, timelineFile)
	}

	return ""
}

// readTimeline reads the chart in path, or says why there is none. A file that
// hasn't changed since last keeps last's reading. It reads a file, so it runs
// off the UI loop.
func readTimeline(path string, last timelineReading) timelineReading {
	if path == "" {
		return timelineReading{problem: "no timeline: set one with `ym ctl feature set <repo/name> --timeline <file>`, or a notes folder with " + timelineFile}
	}
	expanded, err := config.ExpandTilde(path)
	if err != nil {
		return timelineReading{problem: err.Error()}
	}

	info, err := os.Stat(expanded)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return timelineReading{problem: "no timeline: the file doesn't exist: " + path}
	case err != nil:
		return timelineReading{problem: err.Error()}
	case info.ModTime().Equal(last.modTime) && last.problem == "":
		return last
	}

	data, err := os.ReadFile(expanded)
	if err != nil {
		return timelineReading{problem: err.Error()}
	}
	chart, err := gantt.Parse(string(data))
	if err != nil {
		return timelineReading{problem: path + ": " + err.Error()}
	}

	return timelineReading{modTime: info.ModTime(), chart: chart}
}

// The Timeline view's label column, at most this wide and at most a third of
// the screen.
const timelineLabelW = 34

// overviewTimelineLines draws the Timeline view of feature key in w×h: a
// legend, the day axis, and per section one bar per task, scrolled by
// overviewTimelineScroll.
func (m Model) overviewTimelineLines(key string, w, h int) []string {
	footer := []string{"", "  " + helpStyle.Render("↑↓ scroll · r fetch now · tab view")}
	reading, read := m.overviewTimelines[m.overviewTimelinePath()]
	switch {
	case !read:
		return append([]string{"  " + dimStyle.Render("reading…")}, footer...)
	case reading.problem != "":
		return append([]string{"  " + dimStyle.Render(truncateTo(reading.problem, w-2))}, footer...)
	}

	chart := reading.chart
	days := chart.Days()
	labelW := min(timelineLabelW, w/3)
	dayW := 1
	if len(days) > 0 {
		dayW = max(1, min(4, (w-2-labelW-1)/len(days)))
	}
	today := time.Now().Format("2006-01-02")
	kinds := issueKinds(m.featureBoards[key].board)

	head := []string{"  " + timelineLegend()}
	if note := m.timelineColourNote(key); note != "" {
		head = append(head, "  "+dimStyle.Render(truncateTo(note, w-2)))
	}
	for _, problem := range chart.Problems {
		head = append(head, "  "+errStyle.Render(truncateTo(problem, w-2)))
	}
	head = append(head, "", "  "+strings.Repeat(" ", labelW+1)+timelineAxis(days, dayW, today))

	var body []string
	for _, section := range chart.Sections {
		if section.Name != "" {
			body = append(body, "", "  "+headerStyle.Render(truncateTo(section.Name, w-2)))
		}
		for _, task := range section.Tasks {
			label := padLine(timelineLabelStyle(task, kinds).Render(truncateTo(task.Label, labelW)), labelW)
			body = append(body, "  "+label+" "+timelineBar(task, days, dayW, today, timelineStyle(task, kinds)))
		}
	}

	room := max(1, h-len(head)-len(footer))
	start := min(m.overviewTimelineScroll, max(0, len(body)-room))
	shown := body[start:min(len(body), start+room)]
	lines := append(head, shown...)
	for len(lines) < len(head)+room {
		lines = append(lines, "")
	}

	return append(lines, footer...)
}

// timelineColourNote says when the bars' colours don't come from live
// statuses, and why; "" when they do.
func (m Model) timelineColourNote(key string) string {
	entry := m.featureBoards[key]
	switch {
	case trackerName(m.state.Features[key]) == "":
		return "Colours come from the chart's tags: the feature has no tracker."
	case entry.issuesAt.IsZero() && entry.issuesErr != "":
		return "Colours come from the chart's tags: the issues couldn't be fetched (" + entry.issuesErr + ")."
	case entry.issuesAt.IsZero():
		return "Colours come from the chart's tags until the issues are fetched."
	case entry.issuesErr != "":
		return "Colours are from the issues fetched " + ctl.Ago(entry.issuesAt, time.Now()) + "; the last fetch failed: " + entry.issuesErr
	}

	return ""
}

// handleTimelineKey scrolls the Timeline view.
func (m Model) handleTimelineKey(pressed string) (tea.Model, tea.Cmd) {
	switch pressed {
	case "up", "k":
		m.overviewTimelineScroll = max(0, m.overviewTimelineScroll-1)
	case "down", "j":
		chart := m.overviewTimelines[m.overviewTimelinePath()].chart
		m.overviewTimelineScroll = min(m.overviewTimelineScroll+1, timelineBodyLines(chart))
	}

	return m, nil
}

// timelineBodyLines counts the lines below the axis: per section a blank
// line, its name, and its tasks.
func timelineBodyLines(chart gantt.Chart) int {
	count := 0
	for _, section := range chart.Sections {
		count += 2 + len(section.Tasks)
	}

	return count
}

// issueKinds is each issue's kind by its id, to colour the bars by live status.
func issueKinds(board tracker.Board) map[string]tracker.Kind {
	kinds := map[string]tracker.Kind{}
	for _, issue := range board.Issues {
		kinds[issue.ID] = issue.Kind
	}

	return kinds
}

// timelineStyle colours a task's bar: by its issue's status when the tracker
// knows its ticket, else by the chart's own tags. Work not started on the
// critical path is red either way.
func timelineStyle(task gantt.Task, kinds map[string]tracker.Kind) lipgloss.Style {
	kind := taskKind(task, kinds)
	if kind == tracker.KindTodo && task.Has("crit") {
		return errStyle
	}
	if kind == tracker.KindTodo {
		return dimStyle
	}

	return kindStyle(kind)
}

// taskKind is a task's status: its issue's when the tracker knows its ticket,
// else from the chart's tags alone (done, active, or to do).
func taskKind(task gantt.Task, kinds map[string]tracker.Kind) tracker.Kind {
	if kind, known := kinds[task.Ticket]; known {
		return kind
	}

	switch {
	case task.Has("done"):
		return tracker.KindDone
	case task.Has("active"):
		return tracker.KindProgress
	}

	return tracker.KindTodo
}

// timelineLabelStyle dims the label of finished and canceled work.
func timelineLabelStyle(task gantt.Task, kinds map[string]tracker.Kind) lipgloss.Style {
	kind := taskKind(task, kinds)
	if kind == tracker.KindDone || kind == tracker.KindCanceled {
		return dimStyle
	}

	return nameStyle
}

// timelineBar is one task's row of day cells, dayW columns each: the bar on
// its days, a diamond for a milestone, and a dotted line on today.
func timelineBar(task gantt.Task, days []time.Time, dayW int, today string, style lipgloss.Style) string {
	var b strings.Builder
	for _, day := range days {
		inTask := !day.Before(task.Start) && !day.After(task.End)
		switch {
		case task.Milestone && inTask:
			b.WriteString(style.Render(padLine("◆", dayW)))
		case inTask:
			b.WriteString(style.Render(strings.Repeat("█", dayW)))
		case day.Format("2006-01-02") == today:
			b.WriteString(accentStyle.Render(padLine("┊", dayW)))
		default:
			b.WriteString(strings.Repeat(" ", dayW))
		}
	}

	return b.String()
}

// timelineAxis labels the days: the day of the month when a cell has room
// for it, else the weekday's first letter. Today is bright.
func timelineAxis(days []time.Time, dayW int, today string) string {
	var b strings.Builder
	for _, day := range days {
		label := day.Weekday().String()[:1]
		if dayW >= 3 {
			label = strconv.Itoa(day.Day())
		}
		style := dimStyle
		if day.Format("2006-01-02") == today {
			style = boldAccent
		}
		b.WriteString(style.Render(padLine(truncateTo(label, dayW), dayW)))
	}

	return b.String()
}

// timelineLegend names the bar colours.
func timelineLegend() string {
	items := []struct {
		style lipgloss.Style
		name  string
	}{
		{liveStyle, "done"}, {identityStyle, "in review"}, {accentStyle, "in progress"},
		{dimStyle, "to do"}, {errStyle, "critical, not started"},
	}
	var parts []string
	for _, item := range items {
		parts = append(parts, item.style.Render("█")+" "+countStyle.Render(item.name))
	}

	return strings.Join(parts, "  ") + "  " + accentStyle.Render("┊") + " " + countStyle.Render("today")
}
