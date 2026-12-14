// Package tracker fetches a feature's issues (from a Linear project, or a
// GitHub issue's sub-issues) and the details of their PRs. It never asks for
// people: no authors, assignees or logins, so its answers can be printed to
// any agent session.
package tracker

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Kind is an issue's status in the few groups the overview sorts and colours by.
type Kind string

const (
	KindProgress Kind = "progress"
	KindReview   Kind = "review"
	KindTodo     Kind = "todo"
	KindDone     Kind = "done"
	KindCanceled Kind = "canceled"
)

// Order is where the kind sorts within a milestone: work in progress first,
// canceled last.
func (k Kind) Order() int {
	switch k {
	case KindProgress:
		return 0
	case KindReview:
		return 1
	case KindTodo:
		return 2
	case KindDone:
		return 3
	}

	return 4
}

// Board is a feature's issues and the milestones that group them, in the
// tracker's order. An issue without a milestone has Milestone "".
type Board struct {
	Milestones []string `json:"milestones,omitempty"`
	Issues     []Issue  `json:"issues,omitempty"`
}

// Issue is one tracked issue. ID is "SCH-1106" in Linear and "#31" on GitHub;
// Status is the tracker's own word for it ("In Review", "open").
type Issue struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	URL       string  `json:"url,omitempty"`
	Status    string  `json:"status"`
	Kind      Kind    `json:"kind"`
	Milestone string  `json:"milestone,omitempty"`
	PRs       []PRRef `json:"prs,omitempty"`
	// Branch is the git branch the tracker suggests for the issue
	// ("sch-1102-core-toil-month-calculation"); "" when it has none.
	Branch string `json:"branch,omitempty"`
	// Started and Completed are when work on the issue really began and
	// ended (done or canceled); zero when it hasn't, or the tracker doesn't
	// say. Only Linear says.
	Started   time.Time `json:"started,omitzero"`
	Completed time.Time `json:"completed,omitzero"`
}

// PRRef is a PR an issue links to. Repo is "owner/name" in lower case.
type PRRef struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
}

// pullURL matches a GitHub PR link: https://github.com/owner/name/pull/2783,
// with anything after the number.
var pullURL = regexp.MustCompile(`^https://github\.com/([^/]+/[^/]+)/pull/(\d+)`)

// prFromURL reads a PR link, or says it is none.
func prFromURL(url string) (PRRef, bool) {
	match := pullURL.FindStringSubmatch(url)
	if match == nil {
		return PRRef{}, false
	}
	number, err := strconv.Atoi(match[2])
	if err != nil {
		return PRRef{}, false
	}

	return PRRef{Repo: strings.ToLower(match[1]), Number: number}, true
}

// Group is one milestone's issues, in the order the overview shows them.
type Group struct {
	Milestone string  `json:"milestone"`
	Issues    []Issue `json:"issues"`
}

// Name is the milestone's name, or "No milestone".
func (g Group) Name() string {
	if g.Milestone == "" {
		return "No milestone"
	}

	return g.Milestone
}

// Groups puts the issues under their milestones, in the board's milestone
// order and "" (no milestone) last; within a milestone by kind (in progress
// first, canceled last), then by id. A milestone without issues is left out.
func (b Board) Groups() []Group {
	order := append(slices.Clone(b.Milestones), "")
	var groups []Group
	for _, milestone := range order {
		var issues []Issue
		for _, issue := range b.Issues {
			if issue.Milestone == milestone {
				issues = append(issues, issue)
			}
		}
		if len(issues) == 0 {
			continue
		}
		slices.SortStableFunc(issues, compareIssues)
		groups = append(groups, Group{Milestone: milestone, Issues: issues})
	}

	return groups
}

// compareIssues sorts by kind, then by id: SCH-998 before SCH-1100, by number.
func compareIssues(first, second Issue) int {
	if byKind := cmp.Compare(first.Kind.Order(), second.Kind.Order()); byKind != 0 {
		return byKind
	}
	if byLength := cmp.Compare(len(first.ID), len(second.ID)); byLength != 0 {
		return byLength
	}

	return cmp.Compare(first.ID, second.ID)
}

// Summary is the PR in a few words: "draft · +410/−22 · 2/5 files viewed",
// with "approved" or "changes requested" when a review decided.
func (pr PR) Summary() string {
	parts := []string{pr.StateWord(), fmt.Sprintf("+%d/−%d", pr.Additions, pr.Deletions)}
	if pr.Files > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d files viewed", pr.FilesViewed, pr.Files))
	}
	switch pr.Review {
	case "APPROVED":
		parts = append(parts, "approved")
	case "CHANGES_REQUESTED":
		parts = append(parts, "changes requested")
	}

	return strings.Join(parts, " · ")
}

// StateWord is "draft", "open", "merged" or "closed".
func (pr PR) StateWord() string {
	if pr.State == "OPEN" && pr.Draft {
		return "draft"
	}

	return strings.ToLower(pr.State)
}

// Since is what came into a PR after a read mark: how many commits and their
// lines. ByDate: the marked commit is gone (a rebase or a re-sign), so commits
// authored after the mark count. AtLeast: the PR has more commits than were
// fetched, so there may be more.
type Since struct {
	Commits   int  `json:"commits"`
	Additions int  `json:"additions"`
	Deletions int  `json:"deletions"`
	ByDate    bool `json:"by_date,omitempty"`
	AtLeast   bool `json:"at_least,omitempty"`
}

// Since counts the commits after the read mark sha, authored at authored. For
// a mark at abc whose PR is [a1, abc, d4, e5], that is d4 and e5. When abc is
// gone after a rebase, it is the commits authored after authored.
func (pr PR) Since(sha string, authored time.Time) Since {
	index := slices.IndexFunc(pr.Commits, func(commit Commit) bool { return commit.SHA == sha })
	if index >= 0 {
		return sumCommits(pr.Commits[index+1:], Since{})
	}

	var after []Commit
	for _, commit := range pr.Commits {
		if commit.Authored.After(authored) {
			after = append(after, commit)
		}
	}
	since := Since{ByDate: true}
	cutOff := pr.CommitCount > len(pr.Commits)
	if cutOff && len(pr.Commits) > 0 && pr.Commits[0].Authored.After(authored) {
		since.AtLeast = true
	}

	return sumCommits(after, since)
}

// sumCommits adds commits' count and lines to since.
func sumCommits(commits []Commit, since Since) Since {
	for _, commit := range commits {
		since.Commits++
		since.Additions += commit.Additions
		since.Deletions += commit.Deletions
	}

	return since
}

// HeadAuthored is when the PR's head commit was authored, or zero when it
// isn't among the fetched commits.
func (pr PR) HeadAuthored() time.Time {
	for _, commit := range pr.Commits {
		if commit.SHA == pr.Head {
			return commit.Authored
		}
	}

	return time.Time{}
}
