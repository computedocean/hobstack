//go:build windows

package web

import "os/exec"

// modProcessGroup: on Windows the default Cancel (kill the process) is used.
func modProcessGroup(cmd *exec.Cmd) {}
