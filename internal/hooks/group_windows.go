package hooks

import "os/exec"

// cancelAsGroup does nothing on Windows, where a cancellation stops only the shell.
func cancelAsGroup(*exec.Cmd, <-chan struct{}) {}
