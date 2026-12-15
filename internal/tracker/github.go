package tracker

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mateuszjasiuk/yardmaster/internal/stack"
)

// subIssuesQuery asks for a parent issue's sub-issues, each with its milestone
// and the PRs that close it. Never people.
const subIssuesQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){issue(number:$number){` +
	`subIssues(first:100){nodes{number title url state stateReason milestone{title number dueOn} ` +
	`closedByPullRequestsReferences(first:10,includeClosedPrs:true){nodes{number repository{nameWithOwner}}}}}}}}`

// prsPerQuery is how many PRs one details query asks for.
const prsPerQuery = 20

// prFields is what the overview shows of a PR. Files and commits are capped
// at 100: a bigger PR shows "100+".
const prFields = `fragment pr on PullRequest{number url title state isDraft reviewDecision headRefName headRefOid additions deletions ` +
	`files(first:100){totalCount nodes{viewerViewedState}} ` +
	`commits(last:100){totalCount nodes{commit{oid authoredDate additions deletions}}}}`

// GitHubSubIssues fetches the sub-issues of issue number in dir's repo. It runs
// gh, so it must stay off the UI goroutine.
func GitHubSubIssues(dir string, number int) (Board, error) {
	out, err := stack.RepoGraphQL(dir, subIssuesQuery, map[string]int{"number": number})
	if err != nil {
		return Board{}, err
	}

	return decodeSubIssues([]byte(out), number)
}

type githubIssue struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	State       string `json:"state"`
	StateReason string `json:"stateReason"`
	Milestone   *struct {
		Title  string     `json:"title"`
		Number int        `json:"number"`
		DueOn  *time.Time `json:"dueOn"`
	} `json:"milestone"`
	ClosedBy struct {
		Nodes []struct {
			Number     int `json:"number"`
			Repository struct {
				NameWithOwner string `json:"nameWithOwner"`
			} `json:"repository"`
		} `json:"nodes"`
	} `json:"closedByPullRequestsReferences"`
}

// decodeSubIssues turns the answer into a Board. Milestones sort by due date,
// those without one after, then by number.
func decodeSubIssues(data []byte, number int) (Board, error) {
	var answer struct {
		Data struct {
			Repository struct {
				Issue *struct {
					SubIssues struct {
						Nodes []githubIssue `json:"nodes"`
					} `json:"subIssues"`
				} `json:"issue"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return Board{}, fmt.Errorf("GitHub's answer: %w", err)
	}
	parent := answer.Data.Repository.Issue
	if parent == nil {
		return Board{}, fmt.Errorf("no issue #%d", number)
	}

	type milestone struct {
		title  string
		number int
		due    *time.Time
	}
	var milestones []milestone
	var board Board
	for _, issue := range parent.SubIssues.Nodes {
		board.Issues = append(board.Issues, githubBoardIssue(issue))
		if issue.Milestone == nil {
			continue
		}
		seen := slices.ContainsFunc(milestones, func(known milestone) bool { return known.number == issue.Milestone.Number })
		if !seen {
			milestones = append(milestones, milestone{issue.Milestone.Title, issue.Milestone.Number, issue.Milestone.DueOn})
		}
	}
	slices.SortFunc(milestones, func(first, second milestone) int {
		if byDue := compareDue(first.due, second.due); byDue != 0 {
			return byDue
		}
		return cmp.Compare(first.number, second.number)
	})
	for _, milestone := range milestones {
		board.Milestones = append(board.Milestones, milestone.title)
	}

	return board, nil
}

// githubBoardIssue is one sub-issue on the board. GitHub has only open and
// closed; closed as not planned counts as canceled.
func githubBoardIssue(issue githubIssue) Issue {
	out := Issue{ID: "#" + strconv.Itoa(issue.Number), Title: issue.Title, URL: issue.URL}
	switch {
	case issue.State == "OPEN":
		out.Status, out.Kind = "open", KindTodo
	case issue.StateReason == "NOT_PLANNED":
		out.Status, out.Kind = "not planned", KindCanceled
	default:
		out.Status, out.Kind = "closed", KindDone
	}
	if issue.Milestone != nil {
		out.Milestone = issue.Milestone.Title
	}
	for _, pr := range issue.ClosedBy.Nodes {
		ref := PRRef{Repo: strings.ToLower(pr.Repository.NameWithOwner), Number: pr.Number}
		if !slices.Contains(out.PRs, ref) {
			out.PRs = append(out.PRs, ref)
		}
	}

	return out
}

// compareDue sorts a due date before none, and earlier dates first.
func compareDue(first, second *time.Time) int {
	switch {
	case first == nil && second == nil:
		return 0
	case first == nil:
		return 1
	case second == nil:
		return -1
	}

	return first.Compare(*second)
}

// PR is what the overview shows of one PR. FilesViewed counts the files the
// user ticked "Viewed" on GitHub; Commits are the newest 100, oldest first.
type PR struct {
	Number      int      `json:"number"`
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	State       string   `json:"state"`
	Draft       bool     `json:"draft,omitempty"`
	Review      string   `json:"review,omitempty"`
	Branch      string   `json:"branch"`
	Head        string   `json:"head"`
	Additions   int      `json:"additions"`
	Deletions   int      `json:"deletions"`
	Files       int      `json:"files"`
	FilesViewed int      `json:"files_viewed"`
	CommitCount int      `json:"commit_count"`
	Commits     []Commit `json:"commits,omitempty"`
}

// Commit is one commit of a PR, for counting what came after a read mark.
type Commit struct {
	SHA       string    `json:"sha"`
	Authored  time.Time `json:"authored"`
	Additions int       `json:"additions"`
	Deletions int       `json:"deletions"`
}

// PRDetails fetches the PRs numbers of dir's repo, prsPerQuery at a time. It
// runs gh, so it must stay off the UI goroutine.
func PRDetails(dir string, numbers []int) (map[int]PR, error) {
	out := map[int]PR{}
	for start := 0; start < len(numbers); start += prsPerQuery {
		chunk := numbers[start:min(start+prsPerQuery, len(numbers))]
		answer, err := stack.RepoGraphQL(dir, prDetailsQuery(chunk), nil)
		if err != nil {
			return nil, err
		}
		prs, err := decodePRDetails([]byte(answer))
		if err != nil {
			return nil, err
		}
		for _, pr := range prs {
			out[pr.Number] = pr
		}
	}

	return out, nil
}

// prDetailsQuery asks for each PR under its own alias: p2783:pullRequest(…).
func prDetailsQuery(numbers []int) string {
	var b strings.Builder
	b.WriteString("query($owner:String!,$name:String!){repository(owner:$owner,name:$name){")
	for _, number := range numbers {
		fmt.Fprintf(&b, "p%d:pullRequest(number:%d){...pr} ", number, number)
	}
	b.WriteString("}}")
	b.WriteString(prFields)

	return b.String()
}

type githubPR struct {
	Number         int    `json:"number"`
	URL            string `json:"url"`
	Title          string `json:"title"`
	State          string `json:"state"`
	IsDraft        bool   `json:"isDraft"`
	ReviewDecision string `json:"reviewDecision"`
	HeadRefName    string `json:"headRefName"`
	HeadRefOid     string `json:"headRefOid"`
	Additions      int    `json:"additions"`
	Deletions      int    `json:"deletions"`
	Files          struct {
		TotalCount int `json:"totalCount"`
		Nodes      []struct {
			ViewerViewedState string `json:"viewerViewedState"`
		} `json:"nodes"`
	} `json:"files"`
	Commits struct {
		TotalCount int `json:"totalCount"`
		Nodes      []struct {
			Commit struct {
				Oid          string    `json:"oid"`
				AuthoredDate time.Time `json:"authoredDate"`
				Additions    int       `json:"additions"`
				Deletions    int       `json:"deletions"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

// decodePRDetails reads every aliased PR from the answer. A PR GitHub doesn't
// know comes back null and is left out.
func decodePRDetails(data []byte) ([]PR, error) {
	var answer struct {
		Data struct {
			Repository map[string]*githubPR `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return nil, fmt.Errorf("GitHub's answer: %w", err)
	}

	var prs []PR
	for _, raw := range answer.Data.Repository {
		if raw == nil {
			continue
		}
		prs = append(prs, prFromGitHub(*raw))
	}

	return prs, nil
}

func prFromGitHub(raw githubPR) PR {
	pr := PR{
		Number: raw.Number, URL: raw.URL, Title: raw.Title, State: raw.State,
		Draft: raw.IsDraft, Review: raw.ReviewDecision,
		Branch: raw.HeadRefName, Head: raw.HeadRefOid,
		Additions: raw.Additions, Deletions: raw.Deletions,
		Files: raw.Files.TotalCount, CommitCount: raw.Commits.TotalCount,
	}
	for _, file := range raw.Files.Nodes {
		if file.ViewerViewedState == "VIEWED" {
			pr.FilesViewed++
		}
	}
	for _, node := range raw.Commits.Nodes {
		commit := node.Commit
		pr.Commits = append(pr.Commits, Commit{SHA: commit.Oid, Authored: commit.AuthoredDate, Additions: commit.Additions, Deletions: commit.Deletions})
	}

	return pr
}

// PRFile is one file a PR changes: its path from the repo root (the new path
// of a renamed file) and the id of its content at the PR's head, as git
// names it (a blob id). A removed file has git's empty id, 40 zeros.
type PRFile struct {
	Path string `json:"path"`
	Blob string `json:"blob"`
}

// noBlob is git's id for a file that isn't there, as `git diff --raw` shows a
// removed file's new side.
const noBlob = "0000000000000000000000000000000000000000"

// prFilesFilter turns each file of GitHub's answer into "status<tab>sha<tab>path".
const prFilesFilter = `.[] | "\(.status)\t\(.sha)\t\(.filename)"`

// PRFiles fetches the files PR number of dir's repo changes, with their
// content ids at its head. GitHub lists at most 3,000 files of a PR.
func PRFiles(dir string, number int) ([]PRFile, error) {
	out, err := stack.RepoREST(dir, fmt.Sprintf("pulls/%d/files?per_page=100", number), prFilesFilter)
	if err != nil {
		return nil, err
	}

	return decodePRFiles(out), nil
}

// decodePRFiles reads prFilesFilter's lines, e.g. "modified\t3f2a…\tapi/a.ts".
func decodePRFiles(out string) []PRFile {
	var files []PRFile
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		status, rest, found := strings.Cut(line, "\t")
		if !found {
			continue
		}
		blob, path, found := strings.Cut(rest, "\t")
		if !found {
			continue
		}
		// GitHub gives a removed file its old content's id; nvim's review
		// ticks it with git's empty id.
		if status == "removed" {
			blob = noBlob
		}
		files = append(files, PRFile{Path: path, Blob: blob})
	}

	return files
}
