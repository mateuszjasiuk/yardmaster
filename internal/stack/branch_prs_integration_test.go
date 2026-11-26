package stack

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mateuszjasiuk/yardmaster/internal/repo"
)

// TestBranchPRSummaries runs the lookup against a real repo and a fake gh that
// answers with canned JSON, so the remote parsing, the fork filter and the merged
// check run against real git.
func TestBranchPRSummaries(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	dir := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		out, err := repo.Git(dir, args...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(out)
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "t@t.t")
	runGit("config", "user.name", "t")
	runGit("remote", "add", "origin", "git@github.com:me/app.git")
	runGit("commit", "--allow-empty", "-m", "base")
	runGit("checkout", "-b", "done")
	runGit("commit", "--allow-empty", "-m", "merged work")
	doneTip := runGit("rev-parse", "HEAD")
	runGit("checkout", "-b", "reused", "main")
	runGit("commit", "--allow-empty", "-m", "new work on an old name")
	runGit("checkout", "main")

	answer := `{"data":{"repository":{
		"r0":{"nodes":[{"number":12,"url":"u12","state":"MERGED","headRefName":"done","headRefOid":"` + doneTip + `","headRepository":{"nameWithOwner":"me/app"}}]},
		"r1":{"nodes":[{"number":4,"url":"u4","state":"MERGED","headRefName":"reused","headRefOid":"` + doneTip + `","headRepository":{"nameWithOwner":"me/app"}}]},
		"r2":{"nodes":[{"number":30,"url":"u30","state":"OPEN","isDraft":true,"headRefName":"feat","headRefOid":"x","headRepository":{"nameWithOwner":"me/app"}},
		              {"number":29,"url":"u29","state":"OPEN","headRefName":"feat","headRefOid":"y","headRepository":{"nameWithOwner":"stranger/app"}}]}
	}}}`
	argsFile := fakeGH(t, answer, 0)

	got, err := BranchPRSummaries(dir, []string{"done", "reused", "feat"})
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]PRSummary{
		"done": {Number: 12, URL: "u12", State: "MERGED"},
		"feat": {Number: 30, URL: "u30", State: "OPEN", Draft: true},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for branch, w := range want {
		if got[branch] != w {
			t.Errorf("%s: got %+v, want %+v", branch, got[branch], w)
		}
	}
	args, _ := os.ReadFile(argsFile)
	for _, part := range []string{"owner=me", "name=app", `headRefName:"reused",first:10`, "headRepository{nameWithOwner}"} {
		if !strings.Contains(string(args), part) {
			t.Errorf("gh args miss %q: %s", part, args)
		}
	}
}

// TestBranchPRSummariesFailures checks the failure kinds a caller acts on.
func TestBranchPRSummariesFailures(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}

	dir := t.TempDir()
	if _, err := repo.Git(dir, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Git(dir, "remote", "add", "origin", "https://github.com/me/app.git"); err != nil {
		t.Fatal(err)
	}

	fakeGH(t, "HTTP 401: Bad credentials", 1)
	_, err := BranchPRSummaries(dir, []string{"feat"})
	var lookup *LookupError
	if !errors.As(err, &lookup) || lookup.Kind != FailAuth {
		t.Fatalf("want an auth failure, got %v", err)
	}

	t.Setenv("PATH", t.TempDir())
	_, err = BranchPRSummaries(dir, []string{"feat"})
	if !errors.As(err, &lookup) || lookup.Kind != FailNoGH || !lookup.Kind.Final() {
		t.Fatalf("want a final no-gh failure, got %v", err)
	}
}

// fakeGH puts a gh first on PATH that writes its arguments to the returned file
// and prints out, on stdout when code is 0 and on stderr otherwise.
func fakeGH(t *testing.T, out string, code int) string {
	t.Helper()
	bin := t.TempDir()
	argsFile := filepath.Join(bin, "args")
	outFile := filepath.Join(bin, "out")
	if err := os.WriteFile(outFile, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	stream := ""
	if code != 0 {
		stream = " >&2"
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\ncat " + outFile + stream + "\nexit " + itoa(code) + "\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	return argsFile
}

// TestRunGHKeepsASuccessWhoseChildHoldsStdout checks that gh exiting 0 while a
// child of it still holds stdout open counts as a success, not a failure.
func TestRunGHKeepsASuccessWhoseChildHoldsStdout(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\necho ok\nsleep 3 &\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	out, err := runGH(t.TempDir(), "api", "graphql")

	if err != nil || strings.TrimSpace(out) != "ok" {
		t.Fatalf("want ok, got %q, %v", out, err)
	}
}
