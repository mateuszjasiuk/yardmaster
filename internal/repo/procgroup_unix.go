//go:build !windows

package repo

import (
	"os/exec"
	"syscall"
)

// startInOwnGroup starts cmd in a new session, which is also a new process
// group, and on cancel kills the whole group. Killing only git leaves its
// children running: `git worktree add` checks files out in a child `git reset
// --hard`, and fetch runs ssh. Those children would keep the worktree lock and
// the output pipes.
//
// The new session has no terminal, so a git or ssh prompt (a password, a
// passphrase, a host key) fails at once instead of waiting on /dev/tty, where
// a process outside the terminal's foreground group would be stopped until the
// time limit.
func startInOwnGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
