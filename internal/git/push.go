package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	gogit "github.com/go-git/go-git/v5"
)

// PushTag pushes a tag to a remote.
//
// It runs the system git because go-git ignores the user's git config: insteadOf
// rewrites, http.sslVerify, http.proxy, credential helpers and SSH keys.
func (r *Repository) PushTag(ctx context.Context, tagName, remoteName string) error {
	refSpec := "refs/tags/" + tagName + ":refs/tags/" + tagName
	cmd := exec.CommandContext(ctx, "git", "push", remoteName, refSpec)
	cmd.Dir = r.Path
	// A credential prompt would hang the TUI, so fail instead of asking.
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to push tag: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// HasRemote reports whether a remote with the given name is configured.
func (r *Repository) HasRemote(name string) (bool, error) {
	_, err := r.repo.Remote(name)
	if errors.Is(err, gogit.ErrRemoteNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to read remote %q: %w", name, err)
	}
	return true, nil
}
