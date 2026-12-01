//go:build !windows

package repo

import (
	"os/exec"
	"syscall"
)

// startInOwnGroup makes cmd the leader of a new process group and, on cancel,
// kills the whole group. Killing only git leaves its children running: `git
// worktree add` checks files out in a child `git reset --hard`, and fetch runs
// ssh. Those children would keep the worktree lock and the output pipes.
func startInOwnGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
