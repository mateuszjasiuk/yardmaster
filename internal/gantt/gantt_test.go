package gantt

import (
	"strings"
	"testing"
	"time"
)

const timeline = "# Plan\n\nSome text.\n\n```mermaid\n" +
	`%%{init: {"theme": "dark"}}%%
gantt
    dateFormat YYYY-MM-DD
    axisFormat %a %d
    excludes weekends
    todayMarker stroke-width:3px

    section Api
    ABC-10 api model (#40, merged)   :done, a1, 2026-12-07, 2026-12-08
    ABC-11 api reads                 :active, crit, a2, 2026-12-10, 2026-12-14
    ABC-12 api writes                :crit, a3, 2026-12-15, 2d

    section Web
    Design pass                      :w1, 2026-12-09, 2026-12-09
    ABC-13 web tab                   :w2, after a2, 2d
    V1                               :milestone, crit, v1, 2026-12-18, 0d
` + "```\n"

func day(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }

func TestParseReadsSectionsTasksAndTags(t *testing.T) {
	chart, err := Parse(timeline)
	if err != nil {
		t.Fatal(err)
	}

	if !chart.ExcludeWeekends || len(chart.Sections) != 2 || chart.Sections[1].Name != "Web" {
		t.Fatalf("chart = %+v", chart)
	}
	api := chart.Sections[0].Tasks
	if api[0].Ticket != "ABC-10" || !api[0].Has("done") || !api[0].Start.Equal(day(7)) || !api[0].End.Equal(day(8)) {
		t.Errorf("first task = %+v", api[0])
	}
	if !api[1].Has("active") || !api[1].Has("crit") {
		t.Errorf("tags of ABC-11 = %v", api[1].Tags)
	}
	if !api[2].End.Equal(day(16)) {
		t.Errorf("a 2d task from the 15th should end on the 16th, got %v", api[2].End)
	}

	web := chart.Sections[1].Tasks
	if len(web) != 2 || web[0].Ticket != "" || !web[1].Milestone || !web[1].Start.Equal(day(18)) {
		t.Errorf("web = %+v", web)
	}
	if len(chart.Problems) != 1 || !strings.Contains(chart.Problems[0], "'after' is not understood") {
		t.Errorf("problems = %v, want the 'after' task named", chart.Problems)
	}
}

func TestDaysLeaveOutWeekends(t *testing.T) {
	chart, err := Parse(timeline)
	if err != nil {
		t.Fatal(err)
	}

	days := chart.Days()
	// 7 to 18 December 2026 is two working weeks: Monday to Friday twice.
	if len(days) != 10 || !days[0].Equal(day(7)) || !days[5].Equal(day(14)) {
		t.Errorf("days = %v", days)
	}
}

func TestParseRefusesWhatItCannotRead(t *testing.T) {
	cases := map[string]string{
		"no chart":         "# Notes\njust text\n",
		"other format":     "gantt\ndateFormat DD-MM-YYYY\n",
		"mermaid no gantt": "```mermaid\nflowchart TD\n  a --> b\n```\n",
	}
	for name, text := range cases {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
