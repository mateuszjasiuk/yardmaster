package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/mateuszjasiuk/yardmaster/internal/gantt"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

const testTimeline = "```mermaid\ngantt\n    dateFormat YYYY-MM-DD\n    excludes weekends\n" +
	"    section Api\n" +
	"    SCH-1 api reads   :done, a1, 2026-12-07, 2026-12-08\n" +
	"    SCH-2 api writes  :crit, a2, 2026-12-09, 2026-12-11\n" +
	"    V1                :milestone, v1, 2026-12-14, 0d\n```\n"

// timelineModel is issuesModel on the Timeline view, with testTimeline in the
// feature's notes, read once as the tick would.
func timelineModel(t *testing.T) Model {
	t.Helper()
	m := issuesModel(t)
	notes := m.state.Features["r/f"].Notes
	if err := os.WriteFile(filepath.Join(notes, timelineFile), []byte(testTimeline), 0o644); err != nil {
		t.Fatal(err)
	}
	m.overviewFocus = overviewTimeline

	return readOverviewNotes(t, m)
}

func TestTimelineViewDrawsSectionsBarsAndTheMilestone(t *testing.T) {
	m := timelineModel(t)
	got := ansi.Strip(m.renderOverview(120, 30))

	for _, want := range []string{"Api", "done", "critical, not started", "SCH-1 api reads", "◆"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	// Six working days at 4 columns each: SCH-1 fills the first two days.
	var reads string
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "SCH-1 api reads") {
			reads = line
		}
	}
	if !strings.Contains(reads, " "+strings.Repeat("█", 8)+" ") {
		t.Errorf("SCH-1's bar should cover two days of 4 columns:\n%q", reads)
	}
}

func TestTimelineSaysWhyThereIsNone(t *testing.T) {
	m := issuesModel(t)
	m.overviewFocus = overviewTimeline
	m = readOverviewNotes(t, m)

	if got := ansi.Strip(m.renderOverview(120, 30)); !strings.Contains(got, "no timeline: the file doesn't exist") {
		t.Errorf("no reason given:\n%s", got)
	}
}

func TestTimelineColoursByLiveStatusFirst(t *testing.T) {
	notStarted := gantt.Task{Ticket: "SCH-2", Tags: []string{"crit"}}
	inReview := map[string]tracker.Kind{"SCH-2": tracker.KindReview}

	if got := timelineStyle(notStarted, inReview).Render("x"); got != identityStyle.Render("x") {
		t.Error("an issue in review should be purple, whatever the chart says")
	}
	if got := timelineStyle(notStarted, nil).Render("x"); got != errStyle.Render("x") {
		t.Error("critical work not started should be red")
	}
	done := gantt.Task{Ticket: "SCH-9", Tags: []string{"done"}}
	if got := timelineStyle(done, nil).Render("x"); got != liveStyle.Render("x") {
		t.Error("a ticket Linear doesn't know keeps the chart's done")
	}
}

func TestTimelineSaysWhenItsColoursAreNotLive(t *testing.T) {
	m := timelineModel(t)
	if got := ansi.Strip(m.renderOverview(140, 30)); strings.Contains(got, "Colours come from") || strings.Contains(got, "Colours are from") {
		t.Fatalf("fresh issues need no note:\n%s", got)
	}

	entry := m.featureBoards["r/f"]
	entry.issuesAt, entry.issuesErr = time.Time{}, "Linear refused the API key"
	m.featureBoards["r/f"] = entry
	want := "Colours come from the chart's tags; the issues couldn't be fetched: Linear refused the API key"
	if got := m.timelineColourNote("r/f"); got != want {
		t.Fatalf("note = %q, want %q", got, want)
	}
	if got := ansi.Strip(m.renderOverview(140, 30)); !strings.Contains(got, "Linear refused the API key") {
		t.Fatalf("the note should show, wrapped in the timeline box:\n%s", got)
	}
}

func TestIssueSpansRunFromStartToDoneOrToday(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local)
	board := tracker.Board{Issues: []tracker.Issue{
		{ID: "SCH-1", Started: time.Date(2026, 12, 9, 18, 0, 0, 0, time.Local), Completed: time.Date(2026, 12, 11, 10, 0, 0, 0, time.Local)},
		{ID: "SCH-2", Kind: tracker.KindProgress, Started: time.Date(2026, 12, 10, 8, 0, 0, 0, time.Local)},
		{ID: "SCH-3"},
		{ID: "SCH-4", Kind: tracker.KindTodo, Started: time.Date(2026, 12, 10, 8, 0, 0, 0, time.Local)},
	}}

	spans := issueSpans(board, now)
	day := func(dayOfMonth int) time.Time { return time.Date(2026, 12, dayOfMonth, 0, 0, 0, 0, time.UTC) }
	if got := spans["SCH-1"]; !got.start.Equal(day(9)) || !got.end.Equal(day(11)) {
		t.Errorf("SCH-1 = %v–%v, want 9–11 Dec", got.start, got.end)
	}
	if got := spans["SCH-2"]; !got.end.Equal(day(14)) {
		t.Errorf("SCH-2 still runs, so it should end today, got %v", got.end)
	}
	if _, found := spans["SCH-3"]; found {
		t.Error("SCH-3 hasn't started, so it has no span")
	}
	if _, found := spans["SCH-4"]; found {
		t.Error("SCH-4 went back to Todo, so its old start draws nothing")
	}
}

func TestTimelineBarSplitsPlanAndActual(t *testing.T) {
	day := func(dayOfMonth int) time.Time { return time.Date(2026, 12, dayOfMonth, 0, 0, 0, 0, time.UTC) }
	days := []time.Time{day(7), day(8), day(9), day(10)}
	task := gantt.Task{Start: day(8), End: day(9)}

	planned := ansi.Strip(timelineBar(task, days, 1, "", liveStyle, nil))
	if planned != " ██ " {
		t.Errorf("without an actual span the plan is a full bar: %q", planned)
	}
	// Planned 8–9, built 9–10: a day late.
	actual := &timelineSpan{start: day(9), end: day(10)}
	split := timelineBar(task, days, 1, "", liveStyle, actual)
	if got := ansi.Strip(split); got != " ▀▀▄" {
		t.Errorf("plan on top, actual below: %q", got)
	}
	both := planStyle.Background(cGreen).Render("▀")
	if strings.Count(split, both) != 1 || !strings.Contains(split, liveStyle.Render("▄")) {
		t.Errorf("the plan should be white and the actual green, both on 9 Dec only: %q", split)
	}
}

func TestTodaysLineRunsThroughSectionRows(t *testing.T) {
	day := func(dayOfMonth int) time.Time { return time.Date(2026, 12, dayOfMonth, 0, 0, 0, 0, time.UTC) }
	days := []time.Time{day(7), day(8), day(9)}

	if got := ansi.Strip(timelineTodayRow(days, 2, "2026-12-08")); got != "  │   " {
		t.Errorf("a section row should carry only today's line: %q", got)
	}
}
