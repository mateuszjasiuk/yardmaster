package repo

import "os/exec"

// startInOwnGroup does nothing on Windows: there is no process group to kill,
// so a timeout kills only git, and WaitDelay stops the wait for its children.
func startInOwnGroup(cmd *exec.Cmd) {}
