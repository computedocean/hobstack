//go:build !windows

package web

import (
	"os/exec"
	"syscall"
)

// modProcessGroup starts a mod's command in its own process group, so a timeout kills the
// processes it started too (like the runner does for claude), not only the command itself.
func modProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
