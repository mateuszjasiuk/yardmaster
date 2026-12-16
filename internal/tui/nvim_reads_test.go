package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mateuszjasiuk/yardmaster/internal/repo"
	"github.com/mateuszjasiuk/yardmaster/internal/review"
)

// gitIn runs git in dir with a fixed author, failing the test on an error.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)
	out, err := repo.Git(dir, full...)
	if err != nil {
		t.Fatal(err)
	}

	return strings.TrimSpace(out)
}

// branchRepo is a repo whose branch "lane/x" changes a.txt and adds b.txt
// after main, with origin/main as origin's default branch.
func branchRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644)
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "start")
	gitIn(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitIn(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	gitIn(t, dir, "checkout", "-q", "-b", "lane/x")
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("two\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("new\n"), 0o644)
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "work")

	return dir
}

func TestCountBranchComparesTheBranchWithItsTicks(t *testing.T) {
	dir := branchRepo(t)
	stateDir := t.TempDir()
	target := readsTarget{path: dir, branch: "lane/x"}

	counts, err := countBranch(stateDir, target)
	if err != nil || counts != (review.Counts{Files: 2}) {
		t.Fatalf("never opened in nvim: %+v, err %v; want both files to read", counts, err)
	}

	commonDir, _ := gitCommonDir(dir)
	ticksPath := review.TicksFile(stateDir, commonDir, "lane/x")
	blobA := gitIn(t, dir, "rev-parse", "HEAD:a.txt")
	saved := `{"version":1,"files":{"a.txt":{"blob":"` + blobA + `"},"b.txt":{"blob":"old"}}}`
	os.MkdirAll(filepath.Dir(ticksPath), 0o755)
	if err := os.WriteFile(ticksPath, []byte(saved), 0o644); err != nil {
		t.Fatal(err)
	}

	counts, err = countBranch(stateDir, target)
	if err != nil || counts != (review.Counts{Files: 2, Read: 1, Changed: 1}) {
		t.Errorf("counts = %+v, err %v; want a.txt read, b.txt changed since its tick", counts, err)
	}
}

func TestCountBranchUsesTheReviewsBaseFirst(t *testing.T) {
	dir := branchRepo(t)
	gitIn(t, dir, "branch", "lane/base", "HEAD~1")
	os.WriteFile(filepath.Join(dir, "c.txt"), []byte("more\n"), 0o644)
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "more")
	gitIn(t, dir, "branch", "-f", "lane/base", "HEAD~1")
	stateDir := t.TempDir()
	commonDir, _ := gitCommonDir(dir)
	ticksPath := review.TicksFile(stateDir, commonDir, "lane/x")
	os.MkdirAll(filepath.Dir(ticksPath), 0o755)
	if err := os.WriteFile(ticksPath, []byte(`{"version":1,"base":"lane/base","files":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	counts, err := countBranch(stateDir, readsTarget{path: dir, branch: "lane/x", bases: []string{"origin/main"}})
	if err != nil || counts.Files != 1 {
		t.Errorf("counts = %+v, err %v; want only c.txt, the one file after the review's base", counts, err)
	}
}

func TestCountBranchUsesTheGivenBase(t *testing.T) {
	dir := branchRepo(t)
	gitIn(t, dir, "branch", "lane/base", "HEAD")

	counts, err := countBranch(t.TempDir(), readsTarget{path: dir, branch: "lane/x", bases: []string{"origin/gone", "lane/base"}})
	if err != nil || counts.Files != 0 {
		t.Errorf("counts = %+v, err %v; want the gone base skipped and a branch level with lane/base to have nothing to read", counts, err)
	}
}

func TestGitCommonDirIsWhatThePluginHashes(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")

	got, err := gitCommonDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != strings.TrimSpace(got) || !strings.HasSuffix(got, "/.git") || !filepath.IsAbs(got) {
		t.Errorf("common dir = %q; want an absolute path to .git without git's newline", got)
	}
}

// readsModel is issuesModel with session "a" (issue SCH-1's) counted.
func readsModel(t *testing.T, counts review.Counts) Model {
	t.Helper()
	m := issuesModel(t)
	overview, err := m.featureOverview("r/f")
	if err != nil {
		t.Fatal(err)
	}
	m.sessionReads = map[string]review.Counts{}
	for _, session := range overview.Sessions {
		if session.Branch == "a" {
			m.sessionReads[session.Path] = counts
		}
	}

	return m
}

func TestASessionWithCodeToReadIsMarked(t *testing.T) {
	m := readsModel(t, review.Counts{Files: 4, Read: 1, Changed: 1})

	got := plainOverview(m)
	for _, want := range []string{"3 to read (1 changed)", "SCH-1 ● In Review"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

func TestASessionAllReadHasNoDot(t *testing.T) {
	m := readsModel(t, review.Counts{Files: 2, Read: 2})

	got := plainOverview(m)
	if !strings.Contains(got, "all read") || strings.Contains(got, "●") {
		t.Errorf("want \"all read\" and no dot in\n%s", got)
	}
}

func TestReadsProblemShowsInTheSessionsBox(t *testing.T) {
	m := issuesModel(t)
	overview, _ := m.featureOverview("r/f")
	m.sessionReadsProblems = map[string]string{overview.Sessions[0].Path: "nvim reads of a: no merge base"}

	if got := plainOverview(m); !strings.Contains(got, "nvim reads of a: no merge base") {
		t.Errorf("problem missing in\n%s", got)
	}
}

func TestSessionReadsWaitUnlessForcedOrAnotherFeature(t *testing.T) {
	m := issuesModel(t)
	m.screen = screenOverview
	now := time.Now()

	m, first := m.startSessionReads(now, false)
	if first == nil {
		t.Fatal("the first count should start")
	}
	m.sessionReadsRunning = false
	if _, again := m.startSessionReads(now.Add(5*time.Second), false); again != nil {
		t.Error("a count 5 s after the last should wait")
	}
	if _, forced := m.startSessionReads(now.Add(5*time.Second), true); forced == nil {
		t.Error("r should count at once")
	}
	m.sessionReadsFeature = "r/other"
	if _, switched := m.startSessionReads(now.Add(5*time.Second), false); switched == nil {
		t.Error("another feature on screen should count at once")
	}
}
