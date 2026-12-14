// Package tracker fetches a feature's issues (from a Linear project, or a
// GitHub issue's sub-issues) and the details of their PRs. It never asks for
// people: no authors, assignees or logins, so its answers can be printed to
// any agent session.
package tracker

import (
	"regexp"
	"strconv"
	"strings"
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
