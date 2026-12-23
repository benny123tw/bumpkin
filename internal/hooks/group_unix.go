//go:build !windows

package hooks

import (
	"os/exec"
	"syscall"
	"time"
)

// cancelAsGroup makes a cancellation stop everything that the command has started, not only
// its shell. A command in its own group gets no signals from the terminal and cannot read
// from it. The caller closes ended when the output has ended, before it calls cmd.Wait.
func cancelAsGroup(cmd *exec.Cmd, ended <-chan struct{}) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		kill := func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		err := kill()
		// On macOS, a process that is just being started can miss the signal. Repeat it.
		for running := true; running; _ = kill() {
			select {
			case <-ended:
				running = false
			case <-time.After(10 * time.Millisecond):
			}
		}
		return err
	}
}
