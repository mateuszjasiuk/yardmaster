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
	"github.com/charmbracelet/x/ansi"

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

// overviewTimelineBox is the timeline of feature key, w wide: a legend and
// the day axis that stay at the top, and per section one bar per task, which
// scroll by overviewTimelineScroll.
func (m Model) overviewTimelineBox(key string, w int) overviewBox {
	path := m.overviewTimelinePath()
	box := overviewBox{detail: path, selected: -1, scroll: m.overviewTimelineScroll}
	reading, read := m.overviewTimelines[path]
	switch {
	case !read:
		box.lines = []string{"  " + dimStyle.Render("reading…")}
		return box
	case reading.problem != "":
		box.lines = []string{"  " + dimStyle.Render(truncateTo(reading.problem, w-2))}
		return box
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
	spans := issueSpans(m.featureBoards[key].board, time.Now())

	box.head = wrapHints("", timelineLegend(), w)
	if note := m.timelineColourNote(key); note != "" {
		for _, line := range strings.Split(ansi.Wrap(note, max(10, w-2), ""), "\n") {
			box.head = append(box.head, "  "+dimStyle.Render(line))
		}
	}
	for _, problem := range chart.Problems {
		box.head = append(box.head, "  "+errStyle.Render(truncateTo(problem, w-2)))
	}
	box.head = append(box.head, "  "+strings.Repeat(" ", labelW+1)+timelineAxis(days, dayW, today))

	for _, section := range chart.Sections {
		if section.Name != "" {
			name := padLine(headerStyle.Render(truncateTo(section.Name, labelW)), labelW)
			box.lines = append(box.lines, "  "+name+" "+timelineTodayRow(days, dayW, today))
		}
		for _, task := range section.Tasks {
			label := padLine(timelineLabelStyle(task, kinds).Render(truncateTo(task.Label, labelW)), labelW)
			actual := taskSpan(task, spans)
			bar := timelineBar(task, days, dayW, today, timelineStyle(task, kinds), actual)
			box.lines = append(box.lines, "  "+label+" "+bar)
		}
	}

	return box
}

// timelineColourNote says when the bars' colours don't come from live
// statuses, and why; "" when they do.
func (m Model) timelineColourNote(key string) string {
	entry := m.featureBoards[key]
	switch {
	case trackerName(m.state.Features[key]) == "":
		return "Colours come from the chart's tags: the feature has no tracker."
	case entry.issuesAt.IsZero() && entry.issuesErr != "":
		return "Colours come from the chart's tags; the issues couldn't be fetched: " + entry.issuesErr
	case entry.issuesAt.IsZero():
		return "Colours come from the chart's tags until the issues are fetched."
	case entry.issuesErr != "":
		return "Colours are from the issues fetched " + ctl.Ago(entry.issuesAt, time.Now()) + "; the last fetch failed: " + entry.issuesErr
	}

	return ""
}

// handleTimelineKey scrolls the timeline, at most to its last line.
func (m Model) handleTimelineKey(pressed string) (tea.Model, tea.Cmd) {
	switch pressed {
	case "up", "k":
		// The screen may have grown since the last scroll down.
		scroll := min(m.overviewTimelineScroll, m.overviewMaxScroll(overviewTimeline))
		m.overviewTimelineScroll = max(0, scroll-1)
	case "down", "j":
		m.overviewTimelineScroll = min(m.overviewTimelineScroll+1, m.overviewMaxScroll(overviewTimeline))
	}

	return m, nil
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
// its days, a diamond for a milestone, and a dotted line on today. A task
// with an actual span splits the row: the plan in white in the top half of
// each cell, the days it really took in the bottom half in style's colour.
func timelineBar(task gantt.Task, days []time.Time, dayW int, today string, style lipgloss.Style, actual *timelineSpan) string {
	var b strings.Builder
	for _, day := range days {
		inPlan := !day.Before(task.Start) && !day.After(task.End)
		inActual := actual != nil && !day.Before(actual.start) && !day.After(actual.end)
		switch {
		case task.Milestone && inPlan:
			b.WriteString(style.Render(padLine("◆", dayW)))
		case actual == nil && inPlan:
			b.WriteString(style.Render(strings.Repeat("█", dayW)))
		case inPlan && inActual:
			b.WriteString(planStyle.Background(style.GetForeground()).Render(strings.Repeat("▀", dayW)))
		case inPlan:
			b.WriteString(planStyle.Render(strings.Repeat("▀", dayW)))
		case inActual:
			b.WriteString(style.Render(strings.Repeat("▄", dayW)))
		case day.Format("2006-01-02") == today:
			b.WriteString(accentStyle.Render(padLine(timelineTodayLine, dayW)))
		default:
			b.WriteString(strings.Repeat(" ", dayW))
		}
	}

	return b.String()
}

// planStyle draws the plan's half of a task that has started.
var planStyle = lipgloss.NewStyle().Foreground(cFg)

// timelineSpan is the days work on an issue really took, both included, as
// the chart's days (midnight UTC).
type timelineSpan struct{ start, end time.Time }

// issueSpans is each started issue's span by its id: from the day it started
// to the day it was done or canceled, or to today while it runs. An issue to
// do has none. For example,
// started Wed 9 Dec 18:00 and done Fri 11 Dec 10:00 is 9–11 Dec.
func issueSpans(board tracker.Board, now time.Time) map[string]timelineSpan {
	spans := map[string]timelineSpan{}
	for _, issue := range board.Issues {
		if issue.Started.IsZero() {
			continue
		}
		// An issue sent back to the backlog may keep its old start date.
		if issue.Kind == tracker.KindTodo {
			continue
		}
		end := now
		if !issue.Completed.IsZero() {
			end = issue.Completed
		}
		spans[issue.ID] = timelineSpan{start: chartDay(issue.Started), end: chartDay(end)}
	}

	return spans
}

// taskSpan is the actual span of the task's ticket, or nil when there is
// none: no ticket, not started yet, or a milestone.
func taskSpan(task gantt.Task, spans map[string]timelineSpan) *timelineSpan {
	if task.Milestone || task.Ticket == "" {
		return nil
	}
	span, found := spans[task.Ticket]
	if !found {
		return nil
	}

	return &span
}

// chartDay is the day of instant at on this machine's clock, kept as the
// chart keeps its days: midnight UTC.
func chartDay(at time.Time) time.Time {
	local := at.Local()

	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
}

// timelineTodayLine marks today's column on every row that has room for it.
const timelineTodayLine = "│"

// timelineTodayRow is a row of day cells with nothing but today's line, for a
// section's name, so the line runs down the whole chart.
func timelineTodayRow(days []time.Time, dayW int, today string) string {
	var b strings.Builder
	for _, day := range days {
		if day.Format("2006-01-02") == today {
			b.WriteString(accentStyle.Render(padLine(timelineTodayLine, dayW)))
			continue
		}
		b.WriteString(strings.Repeat(" ", dayW))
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

// timelineLegend names the bar colours, one entry per colour and one for
// today's line.
func timelineLegend() []string {
	items := []struct {
		style lipgloss.Style
		name  string
	}{
		{liveStyle, "done"}, {identityStyle, "in review"}, {accentStyle, "in progress"},
		{dimStyle, "to do"}, {errStyle, "critical, not started"},
	}
	var entries []string
	for _, item := range items {
		entries = append(entries, item.style.Render("█")+" "+countStyle.Render(item.name))
	}

	entries = append(entries, planStyle.Render("▀")+" "+countStyle.Render("plan"), countStyle.Render("▄")+" "+countStyle.Render("actual, in its status colour"))

	return append(entries, accentStyle.Render(timelineTodayLine)+" "+countStyle.Render("today"))
}
