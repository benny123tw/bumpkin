package hooks

import "os/exec"

func setGroup(*exec.Cmd) {}

// kill ends only the shell. What it has started goes on.
func kill(cmd *exec.Cmd) error { return cmd.Process.Kill() }
