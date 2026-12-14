package tracker

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	linearEndpoint = "https://api.linear.app/graphql"
	linearTimeout  = 20 * time.Second
	keyTimeout     = 30 * time.Second
)

// ErrLinearKey means Linear refused the key twice, the second time after it was
// read again. Asking again won't help until the user fixes the key.
var ErrLinearKey = errors.New("Linear refused the API key (read again once); fix it, then press r on the feature overview")

// Linear limits how costly one query may be, and the cost multiplies the page
// sizes of nested lists. So every list names its page size, and the issues
// come in pages of their own: linearProjectQuery finds the project and its
// milestones, linearIssuesQuery reads its issues page by page. Never people.
const (
	linearProjectQuery = `query($name:String!){projects(first:2,filter:{name:{eqIgnoreCase:$name}}){nodes{id name url ` +
		`projectMilestones(first:50){nodes{name sortOrder}}}}}`
	linearIssuesQuery = `query($id:String!,$after:String){project(id:$id){issues(first:100,after:$after){` +
		`pageInfo{hasNextPage endCursor} ` +
		`nodes{identifier title url branchName startedAt completedAt canceledAt state{name type} projectMilestone{name} attachments(first:10){nodes{url}}}}}}`
	// linearIssuePages caps a project at 1,000 issues.
	linearIssuePages = 10
)

// Linear reads issues from Linear's API with a personal key. The key comes from
// KeyCommand (run through sh, such as `op read …`) the first time it is needed,
// and lives only in memory.
type Linear struct {
	KeyCommand string

	mu  sync.Mutex
	key string
	// post sends one request; tests replace it.
	post func(ctx context.Context, key string, body []byte) (*http.Response, error)
}

// Project fetches the issues of the Linear project named name. A name that
// matches no project, or more than one, is an error that says so. When Linear
// refuses the key, the key is read again once; a second refusal is ErrLinearKey.
func (l *Linear) Project(ctx context.Context, name string) (Board, error) {
	data, err := l.query(ctx, linearProjectQuery, map[string]any{"name": name})
	if err != nil {
		return Board{}, err
	}
	project, err := decodeLinearProject(data, name)
	if err != nil {
		return Board{}, err
	}

	board := Board{Milestones: project.milestones}
	after := ""
	for range linearIssuePages {
		variables := map[string]any{"id": project.id}
		if after != "" {
			variables["after"] = after
		}
		data, err := l.query(ctx, linearIssuesQuery, variables)
		if err != nil {
			return Board{}, err
		}
		page, err := decodeLinearIssues(data)
		if err != nil {
			return Board{}, err
		}
		for _, issue := range page.issues {
			board.Issues = append(board.Issues, linearBoardIssue(issue))
		}
		// Without a cursor the next request would read the first page again.
		if !page.more || page.cursor == "" {
			break
		}
		after = page.cursor
	}

	return board, nil
}

// query sends one query and returns the answer's body. When Linear refuses
// the key, it reads the key again once; a second refusal is ErrLinearKey.
func (l *Linear) query(ctx context.Context, query string, variables map[string]any) ([]byte, error) {
	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return nil, err
	}

	data, err := l.request(ctx, body)
	if errors.Is(err, errUnauthorized) {
		l.forgetKey()
		data, err = l.request(ctx, body)
		if errors.Is(err, errUnauthorized) {
			return nil, ErrLinearKey
		}
	}

	return data, err
}

var errUnauthorized = errors.New("unauthorized")

// request sends one query with the key and returns the answer's body.
func (l *Linear) request(ctx context.Context, body []byte) ([]byte, error) {
	key, err := l.readKey(ctx)
	if err != nil {
		return nil, err
	}
	post := l.post
	if post == nil {
		post = postLinear
	}

	ctx, cancel := context.WithTimeout(ctx, linearTimeout)
	defer cancel()
	resp, err := post(ctx, key, body)
	if err != nil {
		return nil, fmt.Errorf("Linear: %w", err)
	}
	defer resp.Body.Close()

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return nil, fmt.Errorf("Linear: %w", err)
	}
	refused := linearRefusal(buf.Bytes())
	if resp.StatusCode == http.StatusUnauthorized || refused.code == "AUTHENTICATION_ERROR" {
		return nil, errUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		if refused.message != "" {
			return nil, fmt.Errorf("Linear answered %s: %s", resp.Status, refused.message)
		}
		return nil, fmt.Errorf("Linear answered %s", resp.Status)
	}

	return buf.Bytes(), nil
}

type refusal struct{ code, message string }

// linearRefusal is the first error in a Linear answer: its code (Linear sends
// a refused key as AUTHENTICATION_ERROR, not always with HTTP 401) and its
// message. Zero when the body has none.
func linearRefusal(body []byte) refusal {
	var answer struct {
		Errors []struct {
			Message    string `json:"message"`
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	err := json.Unmarshal(body, &answer)
	if err != nil || len(answer.Errors) == 0 {
		return refusal{}
	}
	first := answer.Errors[0]

	return refusal{code: first.Extensions.Code, message: first.Message}
}

// postLinear sends body to Linear's GraphQL endpoint. A personal key goes in
// the Authorization header as it is, without "Bearer".
func postLinear(ctx context.Context, key string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, linearEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", key)

	return http.DefaultClient.Do(req)
}

// readKey returns the key, running KeyCommand when none is held. Its errors
// never contain what the command printed, since that may be the key.
func (l *Linear) readKey(ctx context.Context) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.key != "" {
		return l.key, nil
	}
	if strings.TrimSpace(l.KeyCommand) == "" {
		return "", errors.New("no key_command under [repos.<repo>.linear] in the ym config")
	}

	ctx, cancel := context.WithTimeout(ctx, keyTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", l.KeyCommand)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("the Linear key_command failed: %v", err)
	}
	key := strings.TrimSpace(string(out))
	if key == "" {
		return "", errors.New("the Linear key_command printed nothing")
	}
	l.key = key

	return key, nil
}

// forgetKey drops the held key, so the next request reads it again.
func (l *Linear) forgetKey() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.key = ""
}

// linearErrors is the errors part of any Linear answer.
type linearErrors struct {
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// failure is the first error in the answer, or nil.
func (answer linearErrors) failure() error {
	if len(answer.Errors) == 0 {
		return nil
	}

	return fmt.Errorf("Linear: %s", answer.Errors[0].Message)
}

type linearMilestone struct {
	Name      string  `json:"name"`
	SortOrder float64 `json:"sortOrder"`
}

type linearIssue struct {
	Identifier  string     `json:"identifier"`
	Title       string     `json:"title"`
	URL         string     `json:"url"`
	BranchName  string     `json:"branchName"`
	StartedAt   *time.Time `json:"startedAt"`
	CompletedAt *time.Time `json:"completedAt"`
	CanceledAt  *time.Time `json:"canceledAt"`
	State       struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"state"`
	Milestone *struct {
		Name string `json:"name"`
	} `json:"projectMilestone"`
	Attachments struct {
		Nodes []struct {
			URL string `json:"url"`
		} `json:"nodes"`
	} `json:"attachments"`
}

// projectFound is the one project a name matched: its id, and its
// milestones' names in Linear's sort order.
type projectFound struct {
	id         string
	milestones []string
}

// decodeLinearProject reads the project query's answer. A name that matches
// no project, or more than one, is an error that says so.
func decodeLinearProject(data []byte, name string) (projectFound, error) {
	var answer struct {
		linearErrors
		Data struct {
			Projects struct {
				Nodes []struct {
					ID         string `json:"id"`
					URL        string `json:"url"`
					Milestones struct {
						Nodes []linearMilestone `json:"nodes"`
					} `json:"projectMilestones"`
				} `json:"nodes"`
			} `json:"projects"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return projectFound{}, fmt.Errorf("Linear's answer: %w", err)
	}
	if err := answer.failure(); err != nil {
		return projectFound{}, err
	}
	projects := answer.Data.Projects.Nodes
	switch {
	case len(projects) == 0:
		return projectFound{}, fmt.Errorf("no Linear project named %q", name)
	case len(projects) > 1:
		var urls []string
		for _, project := range projects {
			urls = append(urls, project.URL)
		}
		return projectFound{}, fmt.Errorf("%d Linear projects are named %q: %s", len(projects), name, strings.Join(urls, ", "))
	}
	project := projects[0]

	milestones := project.Milestones.Nodes
	slices.SortStableFunc(milestones, func(first, second linearMilestone) int {
		return cmp.Compare(first.SortOrder, second.SortOrder)
	})
	found := projectFound{id: project.ID}
	for _, milestone := range milestones {
		found.milestones = append(found.milestones, milestone.Name)
	}

	return found, nil
}

// issuesPage is one page of a project's issues, and the cursor to the next
// one when more is true.
type issuesPage struct {
	issues []linearIssue
	more   bool
	cursor string
}

// decodeLinearIssues reads one page of the issues query's answer.
func decodeLinearIssues(data []byte) (issuesPage, error) {
	var answer struct {
		linearErrors
		Data struct {
			Project *struct {
				Issues struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []linearIssue `json:"nodes"`
				} `json:"issues"`
			} `json:"project"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return issuesPage{}, fmt.Errorf("Linear's answer: %w", err)
	}
	if err := answer.failure(); err != nil {
		return issuesPage{}, err
	}
	project := answer.Data.Project
	if project == nil {
		return issuesPage{}, fmt.Errorf("Linear: the project is gone")
	}
	info := project.Issues.PageInfo

	return issuesPage{issues: project.Issues.Nodes, more: info.HasNextPage, cursor: info.EndCursor}, nil
}

// linearBoardIssue is one Linear issue on the board.
func linearBoardIssue(issue linearIssue) Issue {
	out := Issue{
		ID:     issue.Identifier,
		Title:  issue.Title,
		URL:    issue.URL,
		Branch: issue.BranchName,
		Status: issue.State.Name,
		Kind:   linearKind(issue.State.Type, issue.State.Name),
	}
	if issue.Milestone != nil {
		out.Milestone = issue.Milestone.Name
	}
	if issue.StartedAt != nil {
		out.Started = *issue.StartedAt
	}
	if issue.CompletedAt != nil {
		out.Completed = *issue.CompletedAt
	}
	if issue.CanceledAt != nil && out.Completed.IsZero() {
		out.Completed = *issue.CanceledAt
	}
	for _, attachment := range issue.Attachments.Nodes {
		if pr, ok := prFromURL(attachment.URL); ok && !slices.Contains(out.PRs, pr) {
			out.PRs = append(out.PRs, pr)
		}
	}

	return out
}

// linearKind groups a Linear state. Linear has no "review" type: a team's
// "In Review" is a started state, so it is told apart by its name.
func linearKind(stateType, stateName string) Kind {
	switch stateType {
	case "completed":
		return KindDone
	case "canceled":
		return KindCanceled
	case "started":
		if strings.Contains(strings.ToLower(stateName), "review") {
			return KindReview
		}
		return KindProgress
	}

	return KindTodo
}
