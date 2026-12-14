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

// linearProjectQuery asks for a project's milestones and issues, each issue
// with its status, milestone and links. Never people.
const linearProjectQuery = `query($name:String!){projects(filter:{name:{eqIgnoreCase:$name}}){nodes{name url ` +
	`projectMilestones{nodes{name sortOrder}} ` +
	`issues(first:250){nodes{identifier title url state{name type} projectMilestone{name} attachments{nodes{url}}}}}}}`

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
	body, err := json.Marshal(map[string]any{"query": linearProjectQuery, "variables": map[string]string{"name": name}})
	if err != nil {
		return Board{}, err
	}

	data, err := l.request(ctx, body)
	if errors.Is(err, errUnauthorized) {
		l.forgetKey()
		data, err = l.request(ctx, body)
		if errors.Is(err, errUnauthorized) {
			return Board{}, ErrLinearKey
		}
	}
	if err != nil {
		return Board{}, err
	}

	return decodeLinearProject(data, name)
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

// linearAnswer is the part of the project query's answer ym reads.
type linearAnswer struct {
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
	Data struct {
		Projects struct {
			Nodes []linearProject `json:"nodes"`
		} `json:"projects"`
	} `json:"data"`
}

type linearProject struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Milestones struct {
		Nodes []linearMilestone `json:"nodes"`
	} `json:"projectMilestones"`
	Issues struct {
		Nodes []linearIssue `json:"nodes"`
	} `json:"issues"`
}

type linearMilestone struct {
	Name      string  `json:"name"`
	SortOrder float64 `json:"sortOrder"`
}

type linearIssue struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	State      struct {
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

// decodeLinearProject turns the answer into a Board: milestones by Linear's
// sort order, and per issue its kind and the GitHub PRs it links to.
func decodeLinearProject(data []byte, name string) (Board, error) {
	var answer linearAnswer
	if err := json.Unmarshal(data, &answer); err != nil {
		return Board{}, fmt.Errorf("Linear's answer: %w", err)
	}
	if len(answer.Errors) > 0 {
		return Board{}, fmt.Errorf("Linear: %s", answer.Errors[0].Message)
	}
	projects := answer.Data.Projects.Nodes
	switch {
	case len(projects) == 0:
		return Board{}, fmt.Errorf("no Linear project named %q", name)
	case len(projects) > 1:
		var urls []string
		for _, project := range projects {
			urls = append(urls, project.URL)
		}
		return Board{}, fmt.Errorf("%d Linear projects are named %q: %s", len(projects), name, strings.Join(urls, ", "))
	}
	project := projects[0]

	milestones := project.Milestones.Nodes
	slices.SortStableFunc(milestones, func(first, second linearMilestone) int {
		return cmp.Compare(first.SortOrder, second.SortOrder)
	})
	var board Board
	for _, milestone := range milestones {
		board.Milestones = append(board.Milestones, milestone.Name)
	}
	for _, issue := range project.Issues.Nodes {
		board.Issues = append(board.Issues, linearBoardIssue(issue))
	}

	return board, nil
}

// linearBoardIssue is one Linear issue on the board.
func linearBoardIssue(issue linearIssue) Issue {
	out := Issue{
		ID:     issue.Identifier,
		Title:  issue.Title,
		URL:    issue.URL,
		Status: issue.State.Name,
		Kind:   linearKind(issue.State.Type, issue.State.Name),
	}
	if issue.Milestone != nil {
		out.Milestone = issue.Milestone.Name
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
