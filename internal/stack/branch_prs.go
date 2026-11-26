package stack

import (
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"github.com/mateuszjasiuk/yardmaster/internal/repo"
)

// BranchPR is the newest pull request whose head is a given branch, as the gh
// stack popup shows it.
type BranchPR struct {
	Number int
	URL    string
	State  string // OPEN, CLOSED, MERGED
	Draft  bool
	Review string // reviewDecision: APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED or ""
	Checks Checks
}

// BranchPRs fetches the newest PR of each branch in one batched GraphQL query
// (more only past ghRefsPerQuery branches). A branch without a PR is left out of
// the map. It runs gh, so it must stay off the UI goroutine.
func BranchPRs(dir string, branches []string) (map[string]BranchPR, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI not found on PATH")
	}
	slug, err := resolveGHRepo(dir)
	if err != nil {
		return nil, err
	}

	refs := make([]ghRef, len(branches))
	for i, b := range branches {
		refs[i] = ghRef{Branch: b, Tracked: true}
	}
	prs, err := queryStackPRs(dir, slug, refs)
	if err != nil {
		return nil, errors.New(describeGHFailure(err))
	}
	return newestPerBranch(prs), nil
}

// newestPerBranch keeps the first PR of each head branch; queryStackPRs returns
// them newest first.
func newestPerBranch(prs []ghPR) map[string]BranchPR {
	out := map[string]BranchPR{}
	for _, p := range prs {
		if _, seen := out[p.HeadRefName]; seen {
			continue
		}
		out[p.HeadRefName] = BranchPR{
			Number: p.Number, URL: p.URL, State: p.State, Draft: p.IsDraft,
			Review: p.ReviewDecision, Checks: summarizeChecks(p.checks()),
		}
	}
	return out
}

// PRSummary is the PR a worktree's branch shows in the side panel and in `ym ctl
// list`: only what those need, so the query stays light.
type PRSummary struct {
	Number int
	URL    string
	State  string // OPEN or MERGED; a closed PR counts as no PR
	Draft  bool
}

// StateWord is the PR's state as the side panel and `ym ctl list` tell it
// apart: "merged", "draft", or "" when open.
func (p PRSummary) StateWord() string {
	switch {
	case p.State == "MERGED":
		return "merged"
	case p.Draft:
		return "draft"
	}

	return ""
}

// LookupFailure is why BranchPRSummaries has no answer, in the few kinds a caller
// acts on.
type LookupFailure string

const (
	// FailNoGH: gh is not installed. Asking again won't help until ym restarts.
	FailNoGH LookupFailure = "nogh"
	// FailNotGitHub: the repo has no GitHub remote, or its host is one gh has no
	// login for. Asking again won't help either.
	FailNotGitHub LookupFailure = "notgithub"
	// FailOffline: GitHub could not be reached, or it timed out.
	FailOffline LookupFailure = "offline"
	// FailAuth: gh is not logged in, or its token was refused.
	FailAuth LookupFailure = "auth"
	// FailOther: anything else, such as a rate limit or output gh changed.
	FailOther LookupFailure = "error"
)

// Final reports whether asking again can't help until ym restarts.
func (f LookupFailure) Final() bool { return f == FailNoGH || f == FailNotGitHub }

// LookupError is a failed BranchPRSummaries call: its kind and gh's own message.
type LookupError struct {
	Kind LookupFailure
	Err  error
}

func (e *LookupError) Error() string { return string(e.Kind) + ": " + e.Err.Error() }

func (e *LookupError) Unwrap() error { return e.Err }

// BranchPRSummaries finds the PR of each branch in one light GraphQL query per 25
// branches. A branch counts its own PRs only: one whose head is in a repo this
// checkout has as a remote, not a stranger's fork with the same branch name. Of a
// branch's newest PRs an open one wins; a merged one counts only while the local
// branch has nothing past the merged commit, so a reused branch name doesn't pick
// up an old PR. A branch without a PR is left out of the map. Every failure is a
// *LookupError. It runs gh and git, so it must stay off the UI goroutine.
func BranchPRSummaries(dir string, branches []string) (map[string]PRSummary, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, &LookupError{Kind: FailNoGH, Err: errors.New("gh CLI not found on PATH")}
	}
	slug, err := resolveGHRepo(dir)
	if err != nil {
		return nil, &LookupError{Kind: classifyLookup(err.Error(), ""), Err: err}
	}
	if len(branches) == 0 {
		return map[string]PRSummary{}, nil
	}

	var prs []ghPR
	for start := 0; start < len(branches); start += ghRefsPerQuery {
		chunk := branches[start:min(start+ghRefsPerQuery, len(branches))]
		out, err := runGHRetry(dir, ghSummaryQueryArgs(slug, chunk)...)
		if err != nil {
			return nil, &LookupError{Kind: classifyLookup(err.Error(), slug.Host), Err: err}
		}
		got, err := decodeGHPRs([]byte(out))
		if err != nil {
			return nil, &LookupError{Kind: FailOther, Err: err}
		}
		prs = append(prs, got...)
	}

	return pickBranchPRs(prs, ownRepos(dir), func(branch, oid string) bool {
		return branchWithin(dir, branch, oid)
	}), nil
}

// ghSummaryPRsPerRef is how many PRs the light query reads per branch name. It
// is more than the heavy query's ghPRsPerRef: forks' PRs with the same branch
// name count here and are dropped afterwards, and with no checks per PR the
// extra nodes cost little.
const ghSummaryPRsPerRef = 10

// ghSummaryQueryArgs builds the argv for one light query: per branch its newest
// PRs, with only the fields a PRSummary and its checks need.
func ghSummaryQueryArgs(slug ghRepo, branches []string) []string {
	var b strings.Builder
	b.WriteString("query($owner:String!,$name:String!){repository(owner:$owner,name:$name){")
	for i, branch := range branches {
		fmt.Fprintf(&b, "r%d:pullRequests(headRefName:%s,first:%d,orderBy:{field:CREATED_AT,direction:DESC}){nodes{...pr}}",
			i, strconv.Quote(branch), ghSummaryPRsPerRef)
	}
	b.WriteString("}}fragment pr on PullRequest{number url state isDraft headRefName headRefOid headRepository{nameWithOwner}}")

	return ghGraphQLArgs(slug, b.String())
}

// pickBranchPRs chooses each branch's PR from the query's answer (newest first per
// branch). own holds the lower-case owner/name of this checkout's remotes; within
// reports whether the local branch has nothing past the given commit.
func pickBranchPRs(prs []ghPR, own map[string]bool, within func(branch, oid string) bool) map[string]PRSummary {
	sort.SliceStable(prs, func(i, j int) bool { return prs[i].Number > prs[j].Number })

	var ownPRs []ghPR
	for _, p := range prs {
		if own[strings.ToLower(p.HeadRepository.NameWithOwner)] {
			ownPRs = append(ownPRs, p)
		}
	}

	picked := map[string]PRSummary{}
	for _, p := range ownPRs {
		if _, seen := picked[p.HeadRefName]; !seen && p.State == "OPEN" {
			picked[p.HeadRefName] = prSummary(p)
		}
	}
	// Only now the merged ones, so git runs only for branches with no open PR.
	for _, p := range ownPRs {
		if _, seen := picked[p.HeadRefName]; !seen && p.State == "MERGED" && within(p.HeadRefName, p.HeadRefOid) {
			picked[p.HeadRefName] = prSummary(p)
		}
	}

	return picked
}

func prSummary(p ghPR) PRSummary {
	return PRSummary{Number: p.Number, URL: p.URL, State: p.State, Draft: p.IsDraft}
}

// ownRepos is the lower-case owner/name of every remote of the checkout at dir. A
// remote whose URL doesn't parse is left out.
func ownRepos(dir string) map[string]bool {
	own := map[string]bool{}
	out, err := repo.Git(dir, "config", "--get-regexp", `^remote\..*\.url$`)
	if err != nil {
		return own
	}
	for _, line := range strings.Split(out, "\n") {
		_, url, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		if r, ok := parseRemoteURL(url); ok {
			own[strings.ToLower(r.Owner+"/"+r.Name)] = true
		}
	}

	return own
}

// branchWithin reports whether the local branch's last commit is oid or an
// ancestor of it. A commit git doesn't have reads as false.
func branchWithin(dir, branch, oid string) bool {
	if oid == "" {
		return false
	}
	_, err := repo.Git(dir, "merge-base", "--is-ancestor", "refs/heads/"+branch, oid)

	return err == nil
}

// classifyLookup sorts a gh or resolve failure into a LookupFailure by gh's
// message. host is the repo's host, "" when it isn't known yet.
func classifyLookup(msg, host string) LookupFailure {
	switch {
	case containsAny(msg, "no git remotes found", "Could not resolve to a Repository", "HTTP 404",
		"none of the git remotes configured for this repository point to a known GitHub host"):
		return FailNotGitHub
	case containsAny(msg, "HTTP 401", "Bad credentials"):
		return FailAuth
	case containsAny(msg, "gh auth login", "authentication"):
		// gh has no login for this host: on a host that isn't github.com it is
		// most likely not GitHub at all.
		if host != "" && host != "github.com" {
			return FailNotGitHub
		}
		return FailAuth
	case transientGHFailure(msg), containsAny(msg, "error connecting to", "dial tcp", "network is unreachable",
		"signal: killed"):
		return FailOffline
	default:
		return FailOther
	}
}
