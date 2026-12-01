package repo

import (
	"errors"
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
