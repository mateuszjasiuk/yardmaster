package stack

import (
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
)

// RepoGraphQL runs a GraphQL document against dir's GitHub repo and returns
// gh's raw answer. The document gets $owner and $name, plus ints as more Int
// variables: RepoGraphQL(dir, doc, map[string]int{"number": 12}). Every failure
// is a *LookupError. It runs gh, so it must stay off the UI goroutine.
func RepoGraphQL(dir, doc string, ints map[string]int) (string, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return "", &LookupError{Kind: FailNoGH, Err: errors.New("gh CLI not found on PATH")}
	}
	slug, err := resolveGHRepo(dir)
	if err != nil {
		return "", &LookupError{Kind: classifyLookup(err.Error(), ""), Err: err}
	}

	args := ghGraphQLArgs(slug, doc)
	for _, name := range slices.Sorted(maps.Keys(ints)) {
		args = append(args, "-F", fmt.Sprintf("%s=%d", name, ints[name]))
	}
	out, err := runGHRetry(dir, args...)
	if err != nil {
		return "", &LookupError{Kind: classifyLookup(err.Error(), slug.Host), Err: err}
	}

	return out, nil
}

// RepoREST reads every page of a REST path of dir's GitHub repo through gh,
// each page cut down by the jq filter: RepoREST(dir, "pulls/12/files", ".[] |
// .filename") asks for repos/<owner>/<name>/pulls/12/files. Every failure is a
// *LookupError. It runs gh, so it must stay off the UI goroutine.
func RepoREST(dir, path, jq string) (string, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return "", &LookupError{Kind: FailNoGH, Err: errors.New("gh CLI not found on PATH")}
	}
	slug, err := resolveGHRepo(dir)
	if err != nil {
		return "", &LookupError{Kind: classifyLookup(err.Error(), ""), Err: err}
	}

	args := []string{"api"}
	if slug.Host != "" && slug.Host != "github.com" {
		args = append(args, "--hostname", slug.Host)
	}
	endpoint := fmt.Sprintf("repos/%s/%s/%s", slug.Owner, slug.Name, path)
	args = append(args, endpoint, "--paginate", "--jq", jq)
	out, err := runGHRetry(dir, args...)
	if err != nil {
		return "", &LookupError{Kind: classifyLookup(err.Error(), slug.Host), Err: err}
	}

	return out, nil
}

// RepoNameWithOwner is dir's GitHub repo as "owner/name", in lower case so it
// compares with any spelling of the same repo.
func RepoNameWithOwner(dir string) (string, error) {
	slug, err := resolveGHRepo(dir)
	if err != nil {
		return "", err
	}

	return strings.ToLower(slug.Owner + "/" + slug.Name), nil
}
