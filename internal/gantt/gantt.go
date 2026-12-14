// Package gantt reads a plan timeline written as a Mermaid Gantt chart, the
// way a feature's coordinator keeps it in timeline.md.
package gantt

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Chart is a timeline: its sections in file order, and whether weekends are
// left out of the axis. Problems name the lines it could not read; the rest
// of the chart is still there.
type Chart struct {
	Sections        []Section
	ExcludeWeekends bool
	Problems        []string
}

// Section is a named group of tasks.
type Section struct {
	Name  string
	Tasks []Task
}

// Task is one bar, or a milestone (a diamond on its Start day). Start and End
// are days, End included: "2026-12-07, 2026-12-08" is two days. Ticket is the
// label's first word when it is a ticket id ("SCH-1106", "#31").
type Task struct {
	Label     string
	Ticket    string
	Tags      []string
	Start     time.Time
	End       time.Time
	Milestone bool
}

// Has reports whether the task carries tag ("done", "active", "crit").
func (t Task) Has(tag string) bool {
	return slices.Contains(t.Tags, tag)
}

const dayLayout = "2006-01-02"

var (
	ticketID = regexp.MustCompile(`^([A-Z][A-Z0-9]*-\d+|#\d+)$`)
	duration = regexp.MustCompile(`^(\d+)d$`)
	tags     = []string{"done", "active", "crit", "milestone"}
)

// Parse reads the first ```mermaid block with a gantt chart in text, or the
// whole text when it has no such block. It understands dateFormat
// YYYY-MM-DD, `excludes weekends`, sections, and tasks with tags, an id, a
// start date and an end date or a length in days.
func Parse(text string) (Chart, error) {
	lines, err := ganttLines(text)
	if err != nil {
		return Chart{}, err
	}

	var chart Chart
	for _, numbered := range lines {
		line := strings.TrimSpace(numbered.text)
		switch {
		case line == "" || strings.HasPrefix(line, "%%") || line == "gantt":
			continue
		case strings.HasPrefix(line, "dateFormat"):
			if format := strings.TrimSpace(strings.TrimPrefix(line, "dateFormat")); format != "YYYY-MM-DD" {
				return Chart{}, fmt.Errorf("line %d: only dateFormat YYYY-MM-DD is understood, not %s", numbered.number, format)
			}
		case strings.HasPrefix(line, "excludes"):
			chart.ExcludeWeekends = strings.Contains(line, "weekends")
		case strings.HasPrefix(line, "section "):
			chart.Sections = append(chart.Sections, Section{Name: strings.TrimSpace(strings.TrimPrefix(line, "section "))})
		case isSetting(line):
			continue
		default:
			task, err := parseTask(line)
			if err != nil {
				chart.Problems = append(chart.Problems, fmt.Sprintf("line %d: %v", numbered.number, err))
				continue
			}
			if len(chart.Sections) == 0 {
				chart.Sections = append(chart.Sections, Section{})
			}
			last := &chart.Sections[len(chart.Sections)-1]
			last.Tasks = append(last.Tasks, task)
		}
	}

	return chart, nil
}

// Days are the chart's days from its first start to its last end, without
// weekends when it leaves them out.
func (c Chart) Days() []time.Time {
	var first, last time.Time
	for _, section := range c.Sections {
		for _, task := range section.Tasks {
			if first.IsZero() || task.Start.Before(first) {
				first = task.Start
			}
			if task.End.After(last) {
				last = task.End
			}
		}
	}
	if first.IsZero() {
		return nil
	}

	var days []time.Time
	for day := first; !day.After(last); day = day.AddDate(0, 0, 1) {
		if c.ExcludeWeekends && isWeekend(day) {
			continue
		}
		days = append(days, day)
	}

	return days
}

type numberedLine struct {
	number int
	text   string
}

// ganttLines are the chart's lines with their line numbers in text.
func ganttLines(text string) ([]numberedLine, error) {
	all := strings.Split(text, "\n")
	inBlock, sawBlock := false, false
	var block []numberedLine
	for i, line := range all {
		trimmed := strings.TrimSpace(line)
		switch {
		case !inBlock && strings.HasPrefix(trimmed, "```mermaid"):
			inBlock, block = true, nil
		case inBlock && strings.HasPrefix(trimmed, "```"):
			inBlock = false
			if containsGantt(block) {
				return block, nil
			}
		case inBlock:
			sawBlock = true
			block = append(block, numberedLine{i + 1, line})
		}
	}
	if sawBlock {
		return nil, fmt.Errorf("no gantt chart in the mermaid blocks")
	}

	whole := make([]numberedLine, 0, len(all))
	for i, line := range all {
		whole = append(whole, numberedLine{i + 1, line})
	}
	if !containsGantt(whole) {
		return nil, fmt.Errorf("no gantt chart")
	}

	return whole, nil
}

func containsGantt(lines []numberedLine) bool {
	return slices.ContainsFunc(lines, func(line numberedLine) bool { return strings.TrimSpace(line.text) == "gantt" })
}

// isSetting reports a chart line that only changes how Mermaid draws it.
func isSetting(line string) bool {
	for _, setting := range []string{"title", "axisFormat", "todayMarker", "tickInterval", "weekday", "includes", "inclusiveEndDates", "topAxis", "displayMode"} {
		if strings.HasPrefix(line, setting) {
			return true
		}
	}

	return false
}

// parseTask reads "label :tags, id, start, end": tags first, then an optional
// id, a start date, and an end date or a length ("3d").
func parseTask(line string) (Task, error) {
	label, spec, ok := strings.Cut(line, ":")
	if !ok {
		return Task{}, fmt.Errorf("not a task (no ':')")
	}
	task := Task{Label: strings.TrimSpace(label)}
	if first, _, _ := strings.Cut(task.Label, " "); ticketID.MatchString(first) {
		task.Ticket = first
	}

	var dates []time.Time
	length := -1
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if slices.Contains(tags, part) {
			task.Tags = append(task.Tags, part)
			continue
		}
		if day, err := time.Parse(dayLayout, part); err == nil {
			dates = append(dates, day)
			continue
		}
		if match := duration.FindStringSubmatch(part); match != nil {
			length, _ = strconv.Atoi(match[1])
			continue
		}
		if strings.HasPrefix(part, "after ") {
			return Task{}, fmt.Errorf("%q: 'after' is not understood; give a start date", task.Label)
		}
	}
	task.Milestone = task.Has("milestone")

	switch {
	case len(dates) == 2:
		task.Start, task.End = dates[0], dates[1]
	case len(dates) == 1 && length >= 0:
		task.Start = dates[0]
		task.End = dates[0].AddDate(0, 0, max(0, length-1))
	default:
		return Task{}, fmt.Errorf("%q: needs a start date and an end date or a length", task.Label)
	}
	if task.End.Before(task.Start) {
		return Task{}, fmt.Errorf("%q ends before it starts", task.Label)
	}

	return task, nil
}

func isWeekend(day time.Time) bool {
	return day.Weekday() == time.Saturday || day.Weekday() == time.Sunday
}
