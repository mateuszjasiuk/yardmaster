package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mateuszjasiuk/yardmaster/internal/ctl"
	"github.com/mateuszjasiuk/yardmaster/internal/questions"
	"github.com/mateuszjasiuk/yardmaster/internal/tracker"
)

func TestParseCtlArgs(t *testing.T) {
	t.Setenv("YM_AGENT", "")
	cases := []struct {
		args    []string
		want    ctl.Request
		json    bool
		wantErr bool
	}{
		{args: []string{"list", "--json"}, want: ctl.Request{Op: ctl.OpList}, json: true},
		{args: []string{"summary", "r/a", "-n", "5"}, want: ctl.Request{Op: ctl.OpSummary, Worktree: "r/a", Lines: 5}},
		{args: []string{"summary", "a"}, wantErr: true},
		{args: []string{"spawn", "r", "fix-it", "--prompt", "do it", "--base", "main", "--provider", "codex"},
			want: ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "fix-it", Text: "do it", Base: "main", Provider: "codex"}},
		{args: []string{"spawn", "r", "fix-it", "do", "it"}, want: ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "fix-it", Text: "do it"}},
		{args: []string{"spawn", "r", "x", "--model", "haiku", "go"}, want: ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "x", Model: "haiku", Text: "go"}},
		{args: []string{"spawn", "r", "x", "--model"}, wantErr: true},
		{args: []string{"spawn", "r", "x", "--model", ""}, wantErr: true},
		{args: []string{"send", "r/a", "hi", "--model", "haiku"}, wantErr: true},
		{args: []string{"spawn", "r"}, wantErr: true},
		{args: []string{"send", "r/a", "run", "the", "tests"}, want: ctl.Request{Op: ctl.OpSend, Worktree: "r/a", Text: "run the tests"}},
		{args: []string{"send", "r/a"}, wantErr: true},
		{args: []string{"stop", "r/a", "--force"}, want: ctl.Request{Op: ctl.OpStop, Worktree: "r/a", Force: true}},
		{args: []string{"open", "r/a"}, want: ctl.Request{Op: ctl.OpOpen, Worktree: "r/a"}},
		{args: []string{"reopen", "r/a", "--force"}, want: ctl.Request{Op: ctl.OpReopen, Worktree: "r/a", Force: true}},
		{args: []string{"interrupt", "r/a"}, want: ctl.Request{Op: ctl.OpInterrupt, Worktree: "r/a"}},
		{args: []string{"remove", "r/a"}, want: ctl.Request{Op: ctl.OpRemove, Worktree: "r/a"}},
		{args: []string{"remove", "r/a", "r/b"}, wantErr: true},
		{args: []string{"list", "--bogus"}, wantErr: true},
		{args: []string{"list", "--feature", "r/f"}, want: ctl.Request{Op: ctl.OpList, Feature: "r/f"}},
		{args: []string{"list", "--feature", "f"}, wantErr: true},
		{args: []string{"spawn", "r", "x", "--feature", "f", "go"}, want: ctl.Request{Op: ctl.OpSpawn, Repo: "r", Name: "x", Feature: "f", Text: "go"}},
		{args: []string{"feature", "new", "r", "f", "--manager", "r/main", "--notes", "~/n"},
			want: ctl.Request{Op: ctl.OpFeatureNew, Feature: "r/f", Manager: "r/main", Notes: "~/n"}},
		{args: []string{"feature", "new", "r", "f"}, wantErr: true},
		{args: []string{"feature", "add", "r/f", "r/a"}, want: ctl.Request{Op: ctl.OpFeatureAdd, Feature: "r/f", Worktree: "r/a"}},
		{args: []string{"feature", "add", "r/f"}, wantErr: true},
		{args: []string{"feature", "list"}, want: ctl.Request{Op: ctl.OpFeatureList}},
		{args: []string{"feature", "drop", "r/f"}, want: ctl.Request{Op: ctl.OpFeatureDrop, Feature: "r/f"}},
		{args: []string{"feature", "drop", "f"}, wantErr: true},
		{args: []string{"feature", "show", "r/f"}, want: ctl.Request{Op: ctl.OpFeatureShow, Feature: "r/f"}},
		{args: []string{"feature", "show", "f"}, wantErr: true},
		{args: []string{"feature", "show"}, wantErr: true},
		{args: []string{"feature", "rename"}, wantErr: true},
		{args: []string{"feature"}, wantErr: true},
		{args: []string{"dance"}, wantErr: true},
	}
	for _, tc := range cases {
		got, asJSON, err := parseCtlArgs(tc.args)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%v: expected an error, got %+v", tc.args, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%v: %v", tc.args, err)
			continue
		}
		if got != tc.want || asJSON != tc.json {
			t.Errorf("%v: got %+v json=%v, want %+v json=%v", tc.args, got, asJSON, tc.want, tc.json)
		}
	}
}

func TestParseCtlArgsFeatureSetAndRename(t *testing.T) {
	req, _, err := parseCtlArgs([]string{"feature", "set", "r/f", "--linear-project", "TOIL", "--notes", ""})
	if err != nil {
		t.Fatal(err)
	}
	change := req.Change
	if req.Op != ctl.OpFeatureSet || change == nil || *change.LinearProject != "TOIL" || change.Notes == nil || *change.Notes != "" || change.GitHubIssue != nil {
		t.Fatalf("set: %+v change=%+v", req, change)
	}

	req, _, err = parseCtlArgs([]string{"feature", "new", "r", "f", "--manager", "r/m", "--github-issue", "#12"})
	if err != nil || req.Change == nil || *req.Change.GitHubIssue != 12 {
		t.Fatalf("new with an issue: %+v %v", req, err)
	}

	req, _, err = parseCtlArgs([]string{"feature", "rename", "r/f", "toil-v1"})
	if err != nil || req.Op != ctl.OpFeatureRename || req.Feature != "r/f" || req.NewName != "toil-v1" {
		t.Fatalf("rename: %+v %v", req, err)
	}

	refused := [][]string{
		{"feature", "set", "r/f"},
		{"feature", "set", "r/f", "--github-issue", "twelve"},
		{"feature", "rename", "r/f", "r/g"},
		{"list", "--linear-project", "TOIL"},
	}
	for _, args := range refused {
		if _, _, err := parseCtlArgs(args); err == nil {
			t.Errorf("%v: expected an error", args)
		}
	}
}

func TestParseCtlArgsPR(t *testing.T) {
	req, _, err := parseCtlArgs([]string{"pr", "read", "allgravy", "#3083", "--sha", "abc123"})
	if err != nil || req.Op != ctl.OpPRRead || req.Repo != "allgravy" || req.Number != 3083 || req.SHA != "abc123" {
		t.Fatalf("read: %+v %v", req, err)
	}
	req, _, err = parseCtlArgs([]string{"pr", "unread", "allgravy", "3083"})
	if err != nil || req.Op != ctl.OpPRUnread || req.Number != 3083 {
		t.Fatalf("unread: %+v %v", req, err)
	}
	for _, args := range [][]string{{"pr", "read", "allgravy"}, {"pr", "skim", "r", "1"}, {"pr", "read", "r", "x"}, {"pr", "unread", "r", "1", "--sha", "a"}} {
		if _, _, err := parseCtlArgs(args); err == nil {
			t.Errorf("%v: expected an error", args)
		}
	}
}

func TestParseCtlArgsStage(t *testing.T) {
	t.Setenv("YM_AGENT", "tok")
	cases := []struct {
		args    []string
		want    ctl.Request
		wantErr bool
	}{
		{args: []string{"stage", "review"}, want: ctl.Request{Op: ctl.OpStage, AgentToken: "tok", Text: "review"}},
		{args: []string{"stage", "step", "2"}, want: ctl.Request{Op: ctl.OpStage, AgentToken: "tok", Text: "step 2"}},
		{args: []string{"stage", "2/3", "done"}, want: ctl.Request{Op: ctl.OpStage, AgentToken: "tok", Text: "2/3 done"}},
		{args: []string{"stage", "in", "review", "--worktree", "r/a"}, want: ctl.Request{Op: ctl.OpStage, Worktree: "r/a", Text: "in review"}},
		{args: []string{"stage", "--clear"}, want: ctl.Request{Op: ctl.OpStage, AgentToken: "tok", Clear: true}},
		{args: []string{"stage", "--clear", "--worktree", "r/a"}, want: ctl.Request{Op: ctl.OpStage, Worktree: "r/a", Clear: true}},
		{args: []string{"stage"}, wantErr: true},
		{args: []string{"stage", "review", "--worktree", "a"}, wantErr: true},
		{args: []string{"send", "r/a", "hi", "--worktree", "r/b"}, wantErr: true},
		{args: []string{"describe", "Overtime", "report"}, want: ctl.Request{Op: ctl.OpDescribe, AgentToken: "tok", Text: "Overtime report"}},
		{args: []string{"describe", "--clear", "--worktree", "r/a"}, want: ctl.Request{Op: ctl.OpDescribe, Worktree: "r/a", Clear: true}},
		{args: []string{"describe"}, wantErr: true},
		{args: []string{"remove", "r/b"}, want: ctl.Request{Op: ctl.OpRemove, Worktree: "r/b", AgentToken: "tok"}},
	}
	for _, tc := range cases {
		got, _, err := parseCtlArgs(tc.args)
		if (err != nil) != tc.wantErr {
			t.Errorf("%v: err = %v, wantErr %v", tc.args, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("%v: got %+v, want %+v", tc.args, got, tc.want)
		}
	}

	t.Setenv("YM_AGENT", "")
	if _, _, err := parseCtlArgs([]string{"stage", "review"}); err == nil {
		t.Error("outside an agent session, stage without --worktree should fail")
	}
}

// TestParseCtlArgsStdin checks that both "-" and "--prompt -" read the text
// from stdin, not take "-" as the text.
func TestParseCtlArgsStdin(t *testing.T) {
	for _, args := range [][]string{
		{"spawn", "r", "fix-it", "--prompt", "-"},
		{"spawn", "r", "fix-it", "-"},
	} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.WriteString("review the diff\n")
		w.Close()
		old := os.Stdin
		os.Stdin = r
		got, _, err := parseCtlArgs(args)
		os.Stdin = old
		r.Close()
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if got.Text != "review the diff" {
			t.Errorf("%v: text = %q, want %q", args, got.Text, "review the diff")
		}
	}
}

func TestFormatWorktree(t *testing.T) {
	wt := ctl.WorktreeInfo{
		Key: "r/a", Name: "a", Branch: "a", Open: true, Base: "main", Ahead: 2, Dirty: true, Added: 3, Deleted: 1,
		Agents: []ctl.AgentInfo{{Provider: "claude", Label: "calm-fox", Status: "waiting", WaitingFor: "permission prompt"}},
		Queued: 1, Wait: "prompt", Subject: "Add thing",
	}
	got := formatWorktree(wt)
	want := `r/a  open  claude:calm-fox=waiting(permission prompt)  queued=1  prompt  ahead=2 behind=0 (main)  dirty(+3/-1 lines)  "Add thing"`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestFormatWorktreeShowsTheContextHint(t *testing.T) {
	wt := ctl.WorktreeInfo{
		Key: "r/a", Name: "a", Open: true,
		Agents: []ctl.AgentInfo{{Provider: "claude", Label: "Pikachu", Status: "idle", ContextHint: "cold", ContextTokens: 212345}},
	}
	want := `r/a  open  claude:Pikachu=idle context=212k(cold)`
	if got := formatWorktree(wt); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestSessionStartedRequest(t *testing.T) {
	hook := `{"session_id":"abc-123","transcript_path":"/x/abc-123.jsonl","hook_event_name":"SessionStart","source":"clear"}`

	req, ok := sessionStartedRequest(strings.NewReader(hook), "tok")
	if !ok || req.Op != ctl.OpSessionStarted || req.AgentToken != "tok" || req.SessionID != "abc-123" {
		t.Fatalf("request = %+v (ok %v)", req, ok)
	}
	if _, ok := sessionStartedRequest(strings.NewReader(hook), ""); ok {
		t.Fatal("a claude started outside ym (no YM_AGENT) should send nothing")
	}
	if _, ok := sessionStartedRequest(strings.NewReader("not json"), "tok"); ok {
		t.Fatal("bad hook JSON should send nothing")
	}
}

func TestFormatWorktreeShowsGhStack(t *testing.T) {
	got := formatWorktree(ctl.WorktreeInfo{Key: "r/a", Stack: 7, StackIndex: 4, StackTotal: 5, PR: 11})
	if !strings.Contains(got, "stack=#7 4/5  pr=#11") {
		t.Errorf("submitted: %q", got)
	}

	got = formatWorktree(ctl.WorktreeInfo{Key: "r/a", StackIndex: 4, StackTotal: 5})
	if !strings.Contains(got, "stack=4/5") || strings.Contains(got, "pr=") {
		t.Errorf("not submitted: %q", got)
	}

	got = formatWorktree(ctl.WorktreeInfo{Key: "r/a"})
	if strings.Contains(got, "stack=") {
		t.Errorf("outside a stack: %q", got)
	}
}

func TestFormatFeatureAndMembership(t *testing.T) {
	line := formatFeature(ctl.FeatureInfo{Key: "r/f", Worktrees: []string{"r/a", "r/b"}, Stacks: []string{"#4"}, Notes: "~/n", LinearProject: "TOIL"})
	if want := `r/f  manager=(gone)  worktrees=r/a,r/b  stacks=#4  notes=~/n  linear="TOIL"`; line != want {
		t.Fatalf("got  %q\nwant %q", line, want)
	}

	line = formatWorktree(ctl.WorktreeInfo{Key: "r/main", Name: "(main)", Feature: "r/f", Manager: true})
	if !strings.Contains(line, "  feature=f manager") {
		t.Fatalf("the manager should be marked: %q", line)
	}
}

func TestFormatOverview(t *testing.T) {
	overview := ctl.FeatureOverview{
		FeatureInfo: ctl.FeatureInfo{Key: "r/f", Manager: "r/lead", Notes: "~/n"},
		Sessions: []ctl.WorktreeInfo{
			{Key: "r/a", Open: true, Agents: []ctl.AgentInfo{{Provider: "Claude", Label: "Ditto", Stage: "ready"}}},
			{Key: "r/lead", Open: true, Agents: []ctl.AgentInfo{{Provider: "Claude", Label: "Ekans", Status: "busy"}}},
		},
		Questions: []questions.Question{{Line: 12, Text: "R14: ask Tali"}},
	}

	got := formatOverview(overview)

	want := "r/f  manager=r/lead  notes=~/n\n" +
		"sessions (1 waiting for you):\n" +
		"  ! r/a  open  Claude:Ditto [ready]\n" +
		"    r/lead  open  Claude:Ekans=busy\n" +
		"issues: no tracker (feature set --linear-project or --github-issue) and no PRs\n" +
		"open questions (1, in decisions.md):\n" +
		"  12: R14: ask Tali\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatOverviewSaysWhyNoQuestions(t *testing.T) {
	overview := ctl.FeatureOverview{FeatureInfo: ctl.FeatureInfo{Key: "r/f"}, NotesProblem: "no notes folder"}

	got := formatOverview(overview)

	if !strings.HasSuffix(got, "open questions: no notes folder\n") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestFormatWorktreeShowsThePR(t *testing.T) {
	cases := map[string]ctl.WorktreeInfo{
		"  pr=#142  ":        {Key: "r/a", PR: 142},
		"  pr=#142 draft  ":  {Key: "r/a", PR: 142, PRState: "draft"},
		"  pr=#142 merged  ": {Key: "r/a", PR: 142, PRState: "merged"},
		"  pr=?offline  ":    {Key: "r/a", PRUnknown: "offline"},
	}
	for want, wt := range cases {
		if got := formatWorktree(wt) + "  "; !strings.Contains(got, want) {
			t.Errorf("want %q in %q", want, got)
		}
	}

	if got := formatWorktree(ctl.WorktreeInfo{Key: "r/a"}); strings.Contains(got, "pr=") {
		t.Errorf("no PR should print no pr= field: %q", got)
	}
}

func TestFormatIssues(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	issues := ctl.FeatureIssues{
		Tracker:  `Linear "TOIL"`,
		Repo:     "o/r",
		IssuesAt: now.Add(-3 * time.Minute),
		PRsAt:    now.Add(-10 * time.Second),
		Groups: []tracker.Group{{Milestone: "V1", Issues: []tracker.Issue{
			{ID: "SCH-1106", Status: "In Review", Title: "api TOIL module", PRs: []tracker.PRRef{{Repo: "o/r", Number: 3083}, {Repo: "x/y", Number: 5}}},
		}}},
		PRs:        []tracker.PR{{Number: 3083, State: "OPEN", Draft: true, Additions: 410, Deletions: 22}, {Number: 3090, State: "OPEN", Title: "side fix"}},
		OtherPRs:   []int{3090},
		PRsProblem: "offline: no network",
		Reads: []ctl.PRRead{{Number: 3083, SHA: "abc", At: time.Date(2026, 12, 11, 15, 0, 0, 0, time.Local),
			Since: tracker.Since{Commits: 2, Additions: 14, Deletions: 3}}},
	}

	want := `issues (Linear "TOIL"; issues fetched 3 min ago, PRs just now):
  failed: offline: no network
  V1
    SCH-1106  In Review  api TOIL module
      #3083  draft · +410/−22 · read 11 Dec · 2 commits +14/−3 since
      #5 in x/y (not fetched)
  other PRs (the feature's branches, on no issue)
    #3090  open · +0/−0 · not read  side fix
`
	if got := formatIssues(issues, now); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
