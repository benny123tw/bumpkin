// Package gittest builds git repositories for tests with the git command, which makes
// git the oracle for code that uses go-git.
package gittest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Ignore the configuration of whoever runs the tests. In a git hook, GIT_DIR and others even
// point to their repository, which the tests would overwrite.
func init() {
	for _, variable := range os.Environ() {
		if name, _, _ := strings.Cut(variable, "="); strings.HasPrefix(name, "GIT_") {
			_ = os.Unsetenv(name)
		}
	}
	for name, value := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "HOME": os.DevNull,
		"GIT_AUTHOR_NAME": "Ann", "GIT_AUTHOR_EMAIL": "ann@example.com",
		"GIT_COMMITTER_NAME": "Ann", "GIT_COMMITTER_EMAIL": "ann@example.com",
	} {
		_ = os.Setenv(name, value)
	}
}

// Repo is a git repository in a temporary directory.
type Repo struct {
	t   testing.TB
	Dir string
}

// New creates a repository with an empty commit for each message.
func New(t testing.TB, messages ...string) *Repo {
	t.Helper()
	r := &Repo{t, filepath.Join(TempDir(t), "repo")}
	require.NoError(t, os.Mkdir(r.Dir, 0o750))
	r.Git("init", "-q", "-b", "main")
	for _, message := range messages {
		r.Git("commit", "-q", "--allow-empty", "--cleanup=verbatim", "-m", message)
	}
	return r
}

// TempDir returns a temporary directory without symlinks in its path.
func TempDir(t testing.TB) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return dir
}

// Git runs git and returns its trimmed output.
func (r *Repo) Git(args ...string) string {
	r.t.Helper()
	return r.run("", args...)
}

func (r *Repo) run(stdin string, args ...string) string {
	r.t.Helper()
	cmd := exec.CommandContext(r.t.Context(), "git", args...)
	cmd.Dir, cmd.Stdin = r.Dir, strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	require.NoError(r.t, err, "git %v: %s", args, out)
	return strings.TrimSpace(string(out))
}

// Lines runs git and returns its output lines.
func (r *Repo) Lines(args ...string) []string {
	r.t.Helper()
	return strings.Fields(r.Git(args...))
}

// Write writes a file in the worktree.
func (r *Repo) Write(name, content string) {
	r.t.Helper()
	path := filepath.Join(r.Dir, name)
	require.NoError(r.t, os.MkdirAll(filepath.Dir(path), 0o750))
	err := os.WriteFile(path, []byte(content), 0o700) //nolint:gosec // Git hooks must be executable
	require.NoError(r.t, err)
}

// AddRemote creates an empty bare repository, adds it as a remote and returns it.
func (r *Repo) AddRemote(name string) *Repo {
	r.t.Helper()
	remote := &Repo{r.t, r.Dir + "-" + name}
	r.Git("init", "-q", "--bare", remote.Dir)
	r.Git("remote", "add", name, remote.Dir)
	return remote
}

// Commit is a commit for Import. Parents are earlier indexes.
type Commit struct {
	Message string
	Time    int
	Parents []int
	Tag     string // Optional lightweight tag
}

// Import creates the commits, all at once, and checks out the last one.
func (r *Repo) Import(commits []Commit) {
	r.t.Helper()
	var sb strings.Builder
	for i, c := range commits {
		fmt.Fprintf(
			&sb,
			"commit refs/import/%d\nmark :%d\ncommitter Ann <ann@example.com> %d +0000\n"+
				"data %d\n%s\n",
			i,
			i+1,
			1_700_000_000+c.Time,
			len(c.Message),
			c.Message,
		)
		for j, parent := range c.Parents {
			fmt.Fprintf(&sb, "%s :%d\n", [...]string{"from", "merge"}[min(j, 1)], parent+1)
		}
		if c.Tag != "" {
			fmt.Fprintf(&sb, "\nreset refs/tags/%s\nfrom :%d\n", c.Tag, i+1)
		}
		sb.WriteString("\n")
	}
	fmt.Fprintf(&sb, "reset refs/heads/main\nfrom :%d\n", len(commits))
	r.run(sb.String(), "fast-import", "--quiet", "--force")
}
