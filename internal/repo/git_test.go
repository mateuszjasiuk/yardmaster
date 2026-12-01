package repo

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

// TestGitTimeoutKillsChildren runs a git alias whose shell child sleeps while
// holding git's output pipes. Past the limit the whole process group must die,
// so the call returns right away instead of waiting for the child.
func TestGitTimeoutKillsChildren(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if runtime.GOOS == "windows" {
		t.Skip("no process groups on Windows")
	}

	start := time.Now()
	_, err := gitWithLimit(t.TempDir(), -1, 300*time.Millisecond, "-c", "alias.slow=!sleep 20", "slow")
	elapsed := time.Since(start)

	if !errors.Is(err, errTimedOut) {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if elapsed > time.Second {
		t.Fatalf("returned after %s; the sleeping child was not killed", elapsed)
	}
}

// TestGitHasNoTerminal checks that git and its children can't open the
// terminal, so a prompt fails at once instead of stopping git until its limit.
func TestGitHasNoTerminal(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/tty on Windows")
	}
	tty, err := os.Open("/dev/tty")
	if err != nil {
		t.Skip("the test itself has no terminal, so it can't show git losing one")
	}
	tty.Close()

	_, err = gitWithLimit(t.TempDir(), -1, 5*time.Second, "-c", "alias.tty=!: </dev/tty", "tty")
	if err == nil {
		t.Fatal("git's child opened /dev/tty; git should run without a terminal")
	}
	if errors.Is(err, errTimedOut) {
		t.Fatalf("err = %v, want a quick failure", err)
	}
}

// TestGitSucceedsWhenAChildKeepsThePipes runs a git alias that exits 0 while a
// background child still holds its output. WaitDelay then cuts the pipes, and
// the call must still count as a success.
func TestGitSucceedsWhenAChildKeepsThePipes(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}

	out, err := gitWithLimit(t.TempDir(), -1, 30*time.Second, "-c", "alias.linger=!echo done; sleep 5 &", "linger")

	if err != nil {
		t.Fatalf("err = %v, want success", err)
	}
	if out != "done\n" {
		t.Errorf("out = %q, want %q", out, "done\n")
	}
}

func TestFormatLimit(t *testing.T) {
	for d, want := range map[time.Duration]string{
		10 * time.Minute:        "10m",
		90 * time.Second:        "1m30s",
		10 * time.Second:        "10s",
		500 * time.Millisecond:  "500ms",
		time.Hour + time.Minute: "1h1m",
	} {
		if got := formatLimit(d); got != want {
			t.Errorf("formatLimit(%s) = %q, want %q", d, got, want)
		}
	}
}
