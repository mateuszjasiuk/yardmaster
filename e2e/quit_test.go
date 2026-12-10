//go:build e2e

package e2e

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// When ym quits, it stops what it started. Neovim's server (nvim --embed) can
// get stuck while exiting and ignore SIGHUP, so ym kills an editor's children
// that outlive it. These tests check that this also happens when ym is told to
// quit by a signal.

// Closing the terminal window hangs up ym's terminal: ym gets SIGHUP.
func TestClosingTheTerminalStopsTheEditorServer(t *testing.T) {
	term, server := openEditorWithServer(t)

	term.pty.Close()

	term.waitExit()
	waitProcessGone(t, server)
}

func TestSIGTERMStopsTheEditorServer(t *testing.T) {
	term, server := openEditorWithServer(t)

	_ = term.cmd.Process.Signal(syscall.SIGTERM)

	term.waitExit()
	waitProcessGone(t, server)
}

// openEditorWithServer runs ym with an editor that, like nvim, starts a server
// child that ignores SIGHUP. It opens a worktree, so the editor starts, and
// returns the server's pid.
func openEditorWithServer(t *testing.T) (*Term, int) {
	t.Helper()
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "server.pid")
	editor := filepath.Join(dir, "editor")
	writeFile(t, editor, `#!/bin/sh
sh -c 'trap "" HUP; echo $$ > `+pidFile+`; exec sleep 600' &
exec /bin/sh
`, 0o755)

	term := StartWithEditor(t, editor)
	term.Spawn("e2e")
	term.Press("tab", "1")
	term.WaitFor("nvim")

	var server int
	term.WaitUntil("the editor's server starts", func() bool {
		data, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		server, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	})
	// A server left behind by a failing test must not outlive it.
	t.Cleanup(func() { _ = syscall.Kill(server, syscall.SIGKILL) })

	return term, server
}

// waitExit waits until ym has exited.
func (term *Term) waitExit() {
	term.t.Helper()
	done := make(chan error, 1)
	go func() { done <- term.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(waitTimeout):
		term.t.Fatalf("ym is still running %s after it was told to quit\n%s", waitTimeout, term.report())
	}
}

// waitProcessGone waits until no process has the pid.
func waitProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the editor's server (pid %d) is still running %s after ym exited", pid, waitTimeout)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
