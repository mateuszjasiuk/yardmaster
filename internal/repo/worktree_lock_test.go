package repo

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// slowCheckoutRepo builds a repo whose one file goes through a smudge filter
// that sleeps, so `git worktree add` stays in its checkout (and keeps git's
// "initializing" lock) far longer than the limit the test sets.
func slowCheckoutRepo(t *testing.T) Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the smudge filter needs a POSIX shell")
	}

	dir := filepath.Join(t.TempDir(), "demo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		if _, err := Git(dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "t@t.t")
	run("config", "user.name", "t")
	run("config", "filter.slow.clean", "cat")
	run("config", "filter.slow.smudge", "sleep 20; cat")
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.slow filter=slow\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data.slow"), []byte("payload\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "init")

	return Repo{Name: "demo", Path: dir}
}

// shortenWorktreeAddLimit sets the `git worktree add` limit for one test.
func shortenWorktreeAddLimit(t *testing.T, limit time.Duration) {
	t.Helper()
	old := worktreeAddTimeout
	worktreeAddTimeout = limit
	t.Cleanup(func() { worktreeAddTimeout = old })
}

func branchExists(t *testing.T, r Repo, branch string) bool {
	t.Helper()
	_, err := Git(r.Path, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)

	return err == nil
}

// TestCreateWorktreeTimeoutRemovesUnfinished checks that a create killed at its
// limit returns soon after the limit and leaves no lock, no folder and no
// branch it made. A branch that existed before the create is kept.
func TestCreateWorktreeTimeoutRemovesUnfinished(t *testing.T) {
	for _, tc := range []struct {
		name          string
		branchExisted bool
	}{
		{name: "new branch", branchExisted: false},
		{name: "existing branch", branchExisted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := slowCheckoutRepo(t)
			if tc.branchExisted {
				if _, err := Git(r.Path, "branch", "feat"); err != nil {
					t.Fatal(err)
				}
			}
			shortenWorktreeAddLimit(t, time.Second)

			start := time.Now()
			_, err := CreateWorktree(r, ".worktrees/feat", "feat", "")
			elapsed := time.Since(start)

			want := "creating feat timed out after 1s; ym removed the unfinished worktree"
			if err == nil || err.Error() != want {
				t.Errorf("err = %v, want %q", err, want)
			}
			if elapsed > 3*time.Second {
				t.Errorf("returned after %s, want soon after the 1s limit", elapsed)
			}
			if _, err := os.Stat(filepath.Join(r.Path, ".worktrees", "feat")); !os.IsNotExist(err) {
				t.Errorf("worktree folder should be gone, stat err = %v", err)
			}
			if _, err := os.Stat(filepath.Join(r.Path, ".git", "worktrees", "feat")); !os.IsNotExist(err) {
				t.Errorf("git's record of the worktree (and its lock) should be gone, stat err = %v", err)
			}
			if wts, _ := ListWorktrees(r); len(wts) != 1 {
				t.Errorf("only the main worktree should be listed, got %+v", wts)
			}
			if got := branchExists(t, r, "feat"); got != tc.branchExisted {
				t.Errorf("branch feat exists = %v, want %v", got, tc.branchExisted)
			}
		})
	}
}
