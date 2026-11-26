package stack

import "testing"

func TestNewestPerBranchKeepsTheFirstPROfEachBranch(t *testing.T) {
	prs := []ghPR{
		{Number: 12, HeadRefName: "b", State: "OPEN", IsDraft: true, ReviewDecision: "CHANGES_REQUESTED"},
		{Number: 11, HeadRefName: "a", State: "MERGED", ReviewDecision: "APPROVED"},
		{Number: 5, HeadRefName: "b", State: "CLOSED"},
	}

	got := newestPerBranch(prs)

	if len(got) != 2 {
		t.Fatalf("want one PR per branch, got %+v", got)
	}
	if b := got["b"]; b.Number != 12 || !b.Draft || b.Review != "CHANGES_REQUESTED" || b.Checks.Summary != "none" {
		t.Fatalf("b should be the newest PR, #12: %+v", b)
	}
	if a := got["a"]; a.Number != 11 || a.State != "MERGED" {
		t.Fatalf("a = %+v", a)
	}
}

func TestPickBranchPRs(t *testing.T) {
	own := map[string]bool{"me/app": true}
	pr := func(n int, branch, state, owner string) ghPR {
		p := ghPR{Number: n, HeadRefName: branch, State: state, HeadRefOid: "oid" + itoa(n)}
		p.HeadRepository.NameWithOwner = owner
		return p
	}
	prs := []ghPR{
		pr(9, "a", "CLOSED", "me/app"),     // a newer closed PR doesn't hide the open one
		pr(7, "a", "OPEN", "me/app"),       //
		pr(8, "b", "OPEN", "stranger/app"), // a fork's PR with the same branch name
		pr(3, "b", "MERGED", "Me/App"),     // owner case doesn't matter
		pr(6, "c", "MERGED", "me/app"),     // the local branch moved past it
		pr(5, "c", "MERGED", "me/app"),
		pr(4, "d", "CLOSED", "me/app"),
	}
	within := func(branch, oid string) bool { return oid == "oid3" || oid == "oid5" }

	got := pickBranchPRs(prs, own, within)

	want := map[string]int{"a": 7, "b": 3, "c": 5}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want numbers %v", got, want)
	}
	for branch, n := range want {
		if got[branch].Number != n {
			t.Errorf("%s: got #%d, want #%d", branch, got[branch].Number, n)
		}
	}
}

func TestClassifyLookup(t *testing.T) {
	cases := []struct {
		msg, host string
		want      LookupFailure
	}{
		{"gh repo view: no git remotes found", "", FailNotGitHub},
		{"gh api graphql: GraphQL: Could not resolve to a Repository with the name 'me/app'.", "github.com", FailNotGitHub},
		{"gh api graphql: HTTP 401: Bad credentials", "github.com", FailAuth},
		{"gh api graphql: HTTP 401: Bad credentials", "ghe.example.com", FailAuth},
		{"gh api graphql: To get started with GitHub CLI, please run:  gh auth login", "gitlab.com", FailNotGitHub},
		{"gh api graphql: error connecting to api.github.com", "github.com", FailOffline},
		{"gh api graphql: signal: killed", "github.com", FailOffline},
		{"gh api graphql: HTTP 502: Bad Gateway", "github.com", FailOffline},
		{"gh api graphql: API rate limit exceeded", "github.com", FailOther},
	}
	for _, c := range cases {
		if got := classifyLookup(c.msg, c.host); got != c.want {
			t.Errorf("classifyLookup(%q, %q) = %s, want %s", c.msg, c.host, got, c.want)
		}
	}
}
