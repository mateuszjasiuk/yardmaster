package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestQueriesNeverAskForPeople(t *testing.T) {
	queries := map[string]string{
		"linear":     linearProjectQuery,
		"issues":     linearIssuesQuery,
		"sub-issues": subIssuesQuery,
		"prs":        prDetailsQuery([]int{2783}),
		"pr files":   prFilesFilter,
	}
	people := []string{"author", "authors", "assignee", "assignees", "login", "creator", "user", "users", "email", "participants"}
	field := regexp.MustCompile(`\w+`)
	for name, query := range queries {
		for _, word := range field.FindAllString(query, -1) {
			if slices.Contains(people, strings.ToLower(word)) {
				t.Errorf("%s query asks for %q: %s", name, word, query)
			}
		}
	}
}

const linearProjectFixture = `{"data":{"projects":{"nodes":[{"id":"p1","name":"TOIL","url":"https://linear.app/x/project/toil",
"projectMilestones":{"nodes":[{"name":"V2","sortOrder":2},{"name":"V1","sortOrder":1}]}}]}}}`

const linearIssuesFixture = `{"data":{"project":{"issues":{"pageInfo":{"hasNextPage":false,"endCursor":"c1"},"nodes":[
 {"identifier":"SCH-1106","title":"api TOIL module","url":"https://linear.app/x/issue/SCH-1106","branchName":"sch-1106-api-toil-module","startedAt":"2026-12-09T08:30:00.000Z","state":{"name":"In Review","type":"started"},
  "projectMilestone":{"name":"V1"},"attachments":{"nodes":[
   {"url":"https://github.com/ButterSolutions/allgravy/pull/3083"},
   {"url":"https://github.com/buttersolutions/allgravy/pull/3083#issuecomment-1"},
   {"url":"https://docs.example.com/spec"}]}},
 {"identifier":"SCH-1117","title":"later","url":"u","state":{"name":"Todo","type":"unstarted"},"projectMilestone":null,"attachments":{"nodes":[]}}
]}}}}`

func TestLinearProjectReadsMilestonesAndIssues(t *testing.T) {
	linear, _ := fakeLinear(t, http.StatusOK)
	board, err := linear.Project(context.Background(), "TOIL")
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(board.Milestones, []string{"V1", "V2"}) {
		t.Errorf("milestones = %v, want Linear's sort order V1, V2", board.Milestones)
	}
	first := board.Issues[0]
	want := []PRRef{{Repo: "buttersolutions/allgravy", Number: 3083}}
	if first.Kind != KindReview || first.Milestone != "V1" || first.Branch != "sch-1106-api-toil-module" || first.Started.Day() != 9 || !first.Completed.IsZero() || !slices.Equal(first.PRs, want) {
		t.Errorf("SCH-1106 = %+v; want review, V1 and one PR (the same PR linked twice)", first)
	}
	if board.Issues[1].Milestone != "" || board.Issues[1].Kind != KindTodo {
		t.Errorf("SCH-1117 = %+v", board.Issues[1])
	}
}

func TestLinearProjectReadsEveryPageOfIssues(t *testing.T) {
	firstPage := `{"data":{"project":{"issues":{"pageInfo":{"hasNextPage":true,"endCursor":"c1"},"nodes":[
 {"identifier":"SCH-1","title":"a","url":"u","state":{"name":"Todo","type":"unstarted"},"attachments":{"nodes":[]}}]}}}}`
	var cursors []any
	linear := &Linear{KeyCommand: "echo secret-key"}
	linear.post = func(_ context.Context, _ string, body []byte) (*http.Response, error) {
		var request struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			t.Fatal(err)
		}
		answer := linearProjectFixture
		if request.Query == linearIssuesQuery {
			cursors = append(cursors, request.Variables["after"])
			answer = firstPage
			if len(cursors) > 1 {
				answer = linearIssuesFixture
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(answer))}, nil
	}

	board, err := linear.Project(context.Background(), "TOIL")
	if err != nil {
		t.Fatal(err)
	}
	if len(board.Issues) != 3 || !slices.Equal(cursors, []any{nil, "c1"}) {
		t.Fatalf("issues = %d, cursors = %v; want 3 issues over two pages", len(board.Issues), cursors)
	}
}

func TestLinearProjectStopsWithoutACursor(t *testing.T) {
	noCursor := `{"data":{"project":{"issues":{"pageInfo":{"hasNextPage":true,"endCursor":""},"nodes":[
 {"identifier":"SCH-1","title":"a","url":"u","state":{"name":"Todo","type":"unstarted"},"attachments":{"nodes":[]}}]}}}}`
	linear := &Linear{KeyCommand: "echo secret-key"}
	linear.post = func(_ context.Context, _ string, body []byte) (*http.Response, error) {
		answer := linearProjectFixture
		if strings.Contains(string(body), "pageInfo") {
			answer = noCursor
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(answer))}, nil
	}

	board, err := linear.Project(context.Background(), "TOIL")
	if err != nil || len(board.Issues) != 1 {
		t.Fatalf("issues = %d, err = %v; want the one page once", len(board.Issues), err)
	}
}

func TestLinearIssueEndsWhenDoneElseWhenCanceled(t *testing.T) {
	canceled := linearIssue{Identifier: "SCH-9"}
	canceledAt := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	canceled.CanceledAt = &canceledAt
	if got := linearBoardIssue(canceled).Completed; !got.Equal(canceledAt) {
		t.Errorf("a canceled issue should end when it was canceled, got %v", got)
	}

	completedAt := canceledAt.AddDate(0, 0, 1)
	canceled.CompletedAt = &completedAt
	if got := linearBoardIssue(canceled).Completed; !got.Equal(completedAt) {
		t.Errorf("completedAt should win, got %v", got)
	}
}

func TestDecodePRFiles(t *testing.T) {
	out := "modified\taaa\tapi/a.ts\nremoved\tbbb\tapi/old.ts\nrenamed\tccc\tapi/new name.ts\n"
	got := decodePRFiles(out)
	want := []PRFile{{Path: "api/a.ts", Blob: "aaa"}, {Path: "api/old.ts", Blob: noBlob}, {Path: "api/new name.ts", Blob: "ccc"}}
	if !slices.Equal(got, want) {
		t.Errorf("files = %+v, want %+v", got, want)
	}
}

func TestDecodeLinearProjectRefusesUnclearNames(t *testing.T) {
	none := `{"data":{"projects":{"nodes":[]}}}`
	two := `{"data":{"projects":{"nodes":[{"name":"TOIL","url":"https://a"},{"name":"toil","url":"https://b"}]}}}`
	failed := `{"errors":[{"message":"Query too complex"}]}`

	cases := map[string]string{none: "no Linear project", two: "https://a, https://b", failed: "Query too complex"}
	for answer, want := range cases {
		_, err := decodeLinearProject([]byte(answer), "TOIL")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to contain %q", err, want)
		}
	}
}

func TestLinearKind(t *testing.T) {
	cases := []struct {
		stateType, name string
		want            Kind
	}{
		{"started", "In Progress", KindProgress},
		{"started", "In Review", KindReview},
		{"completed", "Done", KindDone},
		{"canceled", "Duplicate", KindCanceled},
		{"backlog", "Backlog", KindTodo},
		{"triage", "Triage", KindTodo},
	}
	for _, tc := range cases {
		if got := linearKind(tc.stateType, tc.name); got != tc.want {
			t.Errorf("linearKind(%q, %q) = %q, want %q", tc.stateType, tc.name, got, tc.want)
		}
	}
}

// fakeLinear answers each request with the next status, and records the key
// each request was sent with.
func fakeLinear(t *testing.T, statuses ...int) (*Linear, *[]string) {
	return fakeLinearAnswering(t, map[int]string{}, statuses...)
}

// fakeLinearAnswering is fakeLinear with a body per status; the others get
// the fixture of the query asked.
func fakeLinearAnswering(t *testing.T, bodies map[int]string, statuses ...int) (*Linear, *[]string) {
	t.Helper()
	var keysSeen []string
	calls := 0
	linear := &Linear{KeyCommand: "echo secret-key"}
	linear.post = func(_ context.Context, key string, request []byte) (*http.Response, error) {
		keysSeen = append(keysSeen, key)
		status := statuses[min(calls, len(statuses)-1)]
		calls++
		body, ok := bodies[status]
		if !ok {
			body = linearProjectFixture
		}
		if !ok && strings.Contains(string(request), "pageInfo") {
			body = linearIssuesFixture
		}
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(body))}, nil
	}

	return linear, &keysSeen
}

func TestLinearReadsTheKeyAgainOnceAfterARefusal(t *testing.T) {
	linear, keysSeen := fakeLinear(t, http.StatusUnauthorized, http.StatusOK)
	if _, err := linear.Project(context.Background(), "TOIL"); err != nil {
		t.Fatal(err)
	}
	// The refused project query, the same query again, then the issues query.
	if !slices.Equal(*keysSeen, []string{"secret-key", "secret-key", "secret-key"}) {
		t.Errorf("keys sent = %v, want the refused query sent again once", *keysSeen)
	}

	refused, _ := fakeLinear(t, http.StatusUnauthorized)
	_, err := refused.Project(context.Background(), "TOIL")
	if !errors.Is(err, ErrLinearKey) {
		t.Errorf("two refusals: err = %v, want ErrLinearKey", err)
	}
}

func TestLinearTreatsAnAuthenticationErrorAsARefusedKey(t *testing.T) {
	refused := `{"errors":[{"message":"Authentication required, not authenticated","extensions":{"code":"AUTHENTICATION_ERROR"}}]}`
	linear, keysSeen := fakeLinearAnswering(t, map[int]string{http.StatusBadRequest: refused}, http.StatusBadRequest)
	if _, err := linear.Project(context.Background(), "TOIL"); !errors.Is(err, ErrLinearKey) || len(*keysSeen) != 2 {
		t.Fatalf("err = %v after %d requests; want ErrLinearKey after reading the key again once", err, len(*keysSeen))
	}

	limited := `{"errors":[{"message":"Rate limit exceeded","extensions":{"code":"RATELIMITED"}}]}`
	linear, _ = fakeLinearAnswering(t, map[int]string{http.StatusBadRequest: limited}, http.StatusBadRequest)
	if _, err := linear.Project(context.Background(), "TOIL"); err == nil || !strings.Contains(err.Error(), "Rate limit exceeded") {
		t.Fatalf("err = %v; want Linear's own message", err)
	}
}

func TestLinearKeyCommandErrorsNeverShowItsOutput(t *testing.T) {
	linear := &Linear{KeyCommand: "echo secret-key; exit 3"}
	_, err := linear.Project(context.Background(), "TOIL")
	if err == nil || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("err = %v; want a failure without the command's output", err)
	}

	empty := &Linear{KeyCommand: "true"}
	if _, err := empty.Project(context.Background(), "TOIL"); err == nil || !strings.Contains(err.Error(), "printed nothing") {
		t.Fatalf("empty key: err = %v", err)
	}
}

const subIssuesFixture = `{"data":{"repository":{"issue":{"subIssues":{"nodes":[
 {"number":31,"title":"api","url":"u31","state":"OPEN","stateReason":null,"milestone":{"title":"V2","number":2,"dueOn":null},
  "closedByPullRequestsReferences":{"nodes":[{"number":40,"repository":{"nameWithOwner":"Me/Repo"}}]}},
 {"number":32,"title":"web","url":"u32","state":"CLOSED","stateReason":"NOT_PLANNED","milestone":{"title":"V1","number":1,"dueOn":"2026-12-22T00:00:00Z"},
  "closedByPullRequestsReferences":{"nodes":[]}},
 {"number":33,"title":"docs","url":"u33","state":"CLOSED","stateReason":"COMPLETED","milestone":null,
  "closedByPullRequestsReferences":{"nodes":[]}}
]}}}}}`

func TestDecodeSubIssues(t *testing.T) {
	board, err := decodeSubIssues([]byte(subIssuesFixture), 12)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(board.Milestones, []string{"V1", "V2"}) {
		t.Errorf("milestones = %v, want the one with a due date first", board.Milestones)
	}
	kinds := []Kind{board.Issues[0].Kind, board.Issues[1].Kind, board.Issues[2].Kind}
	if !slices.Equal(kinds, []Kind{KindTodo, KindCanceled, KindDone}) {
		t.Errorf("kinds = %v", kinds)
	}
	if !slices.Equal(board.Issues[0].PRs, []PRRef{{Repo: "me/repo", Number: 40}}) || board.Issues[0].ID != "#31" {
		t.Errorf("#31 = %+v", board.Issues[0])
	}

	if _, err := decodeSubIssues([]byte(`{"data":{"repository":{"issue":null}}}`), 12); err == nil {
		t.Error("a missing parent issue should be an error")
	}
}

func TestDecodePRDetails(t *testing.T) {
	answer := `{"data":{"repository":{"p3083":{"number":3083,"url":"u","title":"t","state":"OPEN","isDraft":true,
 "reviewDecision":null,"headRefName":"b","headRefOid":"abc","additions":10,"deletions":2,
 "files":{"totalCount":3,"nodes":[{"viewerViewedState":"VIEWED"},{"viewerViewedState":"UNVIEWED"},{"viewerViewedState":"DISMISSED"}]},
 "commits":{"totalCount":2,"nodes":[{"commit":{"oid":"a1","authoredDate":"2026-12-10T10:00:00Z","additions":5,"deletions":1}},
  {"commit":{"oid":"abc","authoredDate":"2026-12-11T10:00:00Z","additions":5,"deletions":1}}]}},
 "p9":null}}}`

	prs, err := decodePRDetails([]byte(answer))
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 1 {
		t.Fatalf("prs = %+v, want the unknown PR left out", prs)
	}
	pr := prs[0]
	if pr.Files != 3 || pr.FilesViewed != 1 || pr.CommitCount != 2 || pr.Commits[1].SHA != "abc" || !pr.Draft {
		t.Errorf("pr = %+v", pr)
	}
}

func TestPRFromURL(t *testing.T) {
	if _, ok := prFromURL("https://github.com/o/r/issues/5"); ok {
		t.Error("an issue link is not a PR")
	}
	if pr, ok := prFromURL("https://github.com/O/R/pull/5/files"); !ok || pr != (PRRef{"o/r", 5}) {
		t.Errorf("pr = %+v %v", pr, ok)
	}
}

func TestGroupsOrderMilestonesAndKinds(t *testing.T) {
	board := Board{
		Milestones: []string{"V1", "V2", "Empty"},
		Issues: []Issue{
			{ID: "SCH-1100", Kind: KindDone, Milestone: "V1"},
			{ID: "SCH-998", Kind: KindDone, Milestone: "V1"},
			{ID: "SCH-1106", Kind: KindProgress, Milestone: "V1"},
			{ID: "SCH-1200", Kind: KindTodo},
			{ID: "SCH-1117", Kind: KindCanceled, Milestone: "V2"},
		},
	}

	var got []string
	for _, group := range board.Groups() {
		got = append(got, "["+group.Milestone+"]")
		for _, issue := range group.Issues {
			got = append(got, issue.ID)
		}
	}
	want := []string{"[V1]", "SCH-1106", "SCH-998", "SCH-1100", "[V2]", "SCH-1117", "[]", "SCH-1200"}
	if !slices.Equal(got, want) {
		t.Errorf("groups = %v\nwant     %v", got, want)
	}
}

func TestPRSummary(t *testing.T) {
	pr := PR{State: "OPEN", Draft: true, Additions: 410, Deletions: 22, Files: 5, FilesViewed: 2, Review: "APPROVED"}
	if got, want := pr.Summary(), "draft · +410/−22 · 2/5 files viewed · approved"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
}

func TestSinceCountsCommitsAfterTheMark(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 10, 0, 0, 0, time.UTC) }
	pr := PR{CommitCount: 4, Commits: []Commit{
		{SHA: "a1", Authored: day(9), Additions: 100},
		{SHA: "abc", Authored: day(10), Additions: 50},
		{SHA: "d4", Authored: day(11), Additions: 10, Deletions: 2},
		{SHA: "e5", Authored: day(12), Additions: 4, Deletions: 1},
	}}

	if got := pr.Since("abc", day(10)); got != (Since{Commits: 2, Additions: 14, Deletions: 3}) {
		t.Errorf("mark found: %+v", got)
	}
	if got := pr.Since("e5", day(12)); got.Commits != 0 {
		t.Errorf("mark at the head: %+v", got)
	}

	// After a re-sign every SHA is new, but the authored dates stay.
	rebased := pr
	rebased.Commits = slices.Clone(pr.Commits)
	for i := range rebased.Commits {
		rebased.Commits[i].SHA += "-signed"
	}
	if got := rebased.Since("abc", day(10)); got != (Since{Commits: 2, Additions: 14, Deletions: 3, ByDate: true}) {
		t.Errorf("rebased: %+v", got)
	}

	// Only the newest commits were fetched, all after the mark: there may be more.
	cut := PR{CommitCount: 150, Commits: pr.Commits[2:]}
	if got := cut.Since("gone", day(10)); !got.AtLeast || got.Commits != 2 {
		t.Errorf("cut off: %+v", got)
	}
}
