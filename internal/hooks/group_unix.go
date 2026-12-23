//go:build !windows

package hooks

import (
	"os/exec"
	"syscall"
)

// setGroup gives the command its own process group. The terminal sends no signals to it, and
// it cannot read from the terminal.
func setGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// kill ends the process group of the command.
func kill(cmd *exec.Cmd) error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
