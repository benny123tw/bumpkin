package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/fang"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benny123tw/bumpkin/internal/config"
	"github.com/benny123tw/bumpkin/internal/gittest"
	"github.com/benny123tw/bumpkin/internal/hooks"
	"github.com/benny123tw/bumpkin/internal/tui"
)

var testInfo = BuildInfo{GoVersion: "go1.25", Version: "1.0.0", Commit: "abc", Date: "today"}

// execute runs a command and returns all that it and its hooks print.
func execute(t *testing.T, cmd *cobra.Command, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	dir := t.TempDir()
	capture := func(file **os.File, name string) func() string {
		original := *file
		replacement, err := os.Create(filepath.Join(dir, name))
		require.NoError(t, err)
		*file = replacement
		return func() string {
			*file = original
			require.NoError(t, replacement.Close())
			content, err := os.ReadFile(replacement.Name())
			require.NoError(t, err)
			return string(content)
		}
	}
	readStdout, readStderr := capture(&os.Stdout, "stdout"), capture(&os.Stderr, "stderr")
	cmd.SetArgs(append([]string{}, args...)) // Cobra reads os.Args instead of nil
	err = cmd.ExecuteContext(t.Context())
	return readStdout(), readStderr(), err
}

// bumpkin runs the CLI in the working directory.
func bumpkin(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return execute(t, newRootCommand(testInfo), args...)
}

// setup changes to a new repository with a stable tag and a commit after it.
func setup(t *testing.T) *gittest.Repo {
	t.Helper()
	repo := gittest.New(t, "feat: a", "fix: b")
	repo.Git("tag", "v1.2.3", "HEAD~1")
	t.Chdir(repo.Dir)
	return repo
}

// TestEverySetOfBumpFlags runs all combinations of the flags that choose the version.
func TestEverySetOfBumpFlags(t *testing.T) {
	repo := gittest.New(t, "a", "feat: b")
	repo.Git("tag", "v1.2.3-beta.1", "HEAD~1")
	t.Chdir(repo.Dir)
	flags := []struct{ flag, want string }{
		{"--patch", "1.2.4"},
		{"--minor", "1.3.0"},
		{"--major", "2.0.0"},
		{"--alpha", "1.2.3-alpha.0"},
		{"--beta", "1.2.3-beta.2"},
		{"--rc", "1.2.3-rc.0"},
		{"--release", "1.2.3"},
		{"--set-version=7", "7.0.0"},
		{"--conventional", "1.3.0"},
	}
	for set := 1; set < 1<<len(flags); set++ {
		args, want := []string{"--dry-run"}, ""
		for i, f := range flags {
			if set>>i&1 == 1 {
				args, want = append(args, f.flag), f.want
			}
		}
		stdout, _, err := bumpkin(t, args...)
		if len(args) > 2 {
			require.EqualError(t, err, "only one bump type flag can be specified", args)
			require.Equal(t, ExitInvalidArgs, exitCode(err))
			continue
		}
		require.NoError(t, err)
		assert.Contains(t, stdout, "Version: 1.2.3-beta.1 → "+want+"\nTag: v"+want+"\n", args)
	}
}

// TestFlagsBeatConfigBeatsDefaults covers 0748ca0. An explicit flag wins even if it has
// the default value.
func TestFlagsBeatConfigBeatsDefaults(t *testing.T) {
	repo := setup(t)
	values := map[string][]string{"prefix": {"", "v", "rel-"}, "remote": {"", "origin", "upstream"}}
	for i := range 81 {
		content := "hooks: {pre-tag: ['echo \"[$BUMPKIN_PREFIX|$BUMPKIN_REMOTE]\"; exit 1']}\n"
		args, want := []string{
			"--patch",
			"--yes",
		}, map[string]string{
			"prefix": "v",
			"remote": "origin",
		}
		for j, name := range []string{"prefix", "remote"} {
			choice := []int{i % 9, i / 9}[j]
			if configured := values[name][choice%3]; configured != "" {
				content += fmt.Sprintf("%s: %s\n", name, configured)
				want[name] = configured
			}
			if flag := values[name][choice/3]; flag != "" {
				args = append(args, "--"+name, flag)
				want[name] = flag
			}
		}
		repo.Write(".bumpkin.yaml", content)
		stdout, _, err := bumpkin(t, args...)
		require.ErrorContains(t, err, "pre-tag hook failed")
		assert.Equal(
			t,
			fmt.Sprintf("[%s|%s]\n", want["prefix"], want["remote"]),
			stdout,
			"%s%v",
			content,
			args,
		)
	}
}

// TestSubdirectoriesUseTheSameConfig checks that hooks run in the directory of the config,
// wherever bumpkin starts.
func TestSubdirectoriesUseTheSameConfig(t *testing.T) {
	repo := setup(t)
	repo.Write("a/b/file", "")
	repo.Write(
		".bumpkin.yaml",
		"prefix: rel-\nhooks: {pre-tag: ['echo \"$BUMPKIN_PREFIX $PWD\"; pwd; exit 1']}",
	)
	for _, dir := range []string{".", "a", "b"} {
		t.Chdir(dir)
		stdout, _, err := bumpkin(t, "--patch", "--yes")
		require.ErrorContains(t, err, "pre-tag hook failed")
		assert.Equal(t, "rel- "+repo.Dir+"\n"+repo.Dir+"\n", stdout)
	}
	// A config file that is named may be outside the repository, so its hooks stay here.
	stdout, _, err := bumpkin(t, "--patch", "--yes", "--config", "../../.bumpkin.yaml")
	require.ErrorContains(t, err, "pre-tag hook failed")
	assert.Contains(t, stdout, repo.Dir+"/a/b\n")

	repo.Write("a/b/.bumpkin.yml", "prefix: b-")
	stdout, _, err = bumpkin(t, "--patch", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, stdout, "Tag: b-0.0.1\n")
}

// TestForeignRepository checks that a config in a parent directory is ignored if git does
// not trust that repository, since anybody could put hooks into it.
func TestForeignRepository(t *testing.T) {
	repo := setup(t)
	repo.Write(".bumpkin.yaml", "hooks: {pre-tag: ['echo hook']}")
	repo.Write("mine/file", "")
	t.Chdir("mine")
	for _, foreign := range []bool{true, false} {
		t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", fmt.Sprint(foreign))
		stdout, stderr, err := bumpkin(t, "--patch", "--yes", "--no-push")
		require.NoError(t, err)
		assert.Equal(t, !foreign, strings.Contains(stdout, "hook"))
		assert.Equal(t, foreign, strings.Contains(stderr, "dubious ownership"), stderr)
	}
}

// TestBrokenConfig covers f1b1c8e: only a file that the user asked for is an error.
func TestBrokenConfig(t *testing.T) {
	repo := setup(t)
	for _, broken := range []string{"prefix: [", "hooks: 1", "\t"} {
		for _, name := range config.FileNames {
			repo.Write(name, broken)
			stdout, stderr, err := bumpkin(t, "--patch", "--dry-run")
			require.NoError(t, err)
			assert.Contains(t, stdout, "Tag: v1.2.4\n")
			assert.Contains(t, stderr, "Warning: failed to load config: ")

			_, _, err = bumpkin(t, "--patch", "--dry-run", "--config", name)
			require.ErrorContains(t, err, fmt.Sprintf("failed to load config file %q: ", name))
			require.NoError(t, os.Remove(name))
		}
	}
}

// TestWorkingDirectoryError covers a547931.
func TestWorkingDirectoryError(t *testing.T) {
	dir := filepath.Join(gittest.TempDir(t), "gone")
	require.NoError(t, os.Mkdir(dir, 0o750))
	t.Chdir(dir)
	require.NoError(t, os.Remove(dir))
	if _, err := os.Getwd(); err == nil {
		t.Skip("this system still names a deleted directory")
	}
	_, _, err := bumpkin(t, "--patch")
	require.ErrorContains(t, err, "failed to get working directory")
}

// TestInit covers 2a0f2c1: init never overwrites a config, whatever its extension.
func TestInit(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range config.FileNames {
		require.NoError(t, os.WriteFile(name, []byte("mine"), 0o600))
		_, _, err := bumpkin(t, "init")
		require.EqualError(t, err, name+" already exists")
		content, err := os.ReadFile(name)
		require.NoError(t, err)
		assert.Equal(t, "mine", string(content))
		require.NoError(t, os.Remove(name))
	}
	stdout, _, err := bumpkin(t, "init")
	require.NoError(t, err)
	assert.Equal(t, "Created .bumpkin.yaml\n", stdout)
	got, err := config.LoadFile(".bumpkin.yaml")
	require.NoError(t, err)
	assert.Equal(t, config.Default(), got, "the template changes nothing")
	_, _, err = bumpkin(t, "init")
	require.EqualError(t, err, ".bumpkin.yaml already exists")
}

// TestOutput compares the text and the JSON of the same release with the repository.
func TestOutput(t *testing.T) {
	const warning = "hook 'exit 3' failed: hook failed: exit status 3"
	for _, c := range []struct {
		name, config string
		args         []string
		created      bool
		pushed       bool
		text         string // The end of the text output
		err          string
	}{
		{name: "pushed", created: true, pushed: true, text: "Tag created: yes\nPushed: yes\n"},
		{
			name: "not pushed", args: []string{"--no-push"}, created: true,
			text: "Tag created: yes\nPushed: no (--no-push)\n",
		},
		{
			name: "dry run", args: []string{"--dry-run"},
			text: "Tag created: no (dry run)\nPushed: no (dry run)\n",
		},
		{ // Covers 7c44f78
			name: "warning", config: "hooks: {post-push: ['exit 3']}", created: true, pushed: true,
			text: "Pushed: yes\n\nPost-push hook warnings:\n  - " + warning + "\n",
		},
		{
			name: "failure", config: "hooks: {pre-tag: ['exit 3']}",
			err: "bump failed: pre-tag hook failed: " + warning,
		},
		{
			name: "push fails", config: "remote: broken", created: true,
			err: "bump failed: failed to push tag: failed to push tag: exit status 128: ",
		},
		{
			name: "post-tag fails", config: "hooks: {post-tag: ['exit 3']}", created: true,
			err: "bump failed: post-tag hook failed (tag already created): " + warning,
		},
	} {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprint(c.name, asJSON), func(t *testing.T) {
				repo := setup(t)
				remote := repo.AddRemote("origin")
				repo.Git("remote", "add", "broken", "/dev/null/none")
				repo.Write(".bumpkin.yaml", c.config)
				args := append([]string{"--patch", "--yes"}, c.args...)
				if asJSON {
					args = append(args, "--json")
				}
				stdout, _, err := bumpkin(t, args...)
				if c.err != "" {
					require.ErrorContains(t, err, c.err)
					isHook := strings.Contains(c.err, "hook")
					assert.Equal(t, isHook, exitCode(err) == ExitHookFailed)
				} else {
					require.NoError(t, err)
				}
				assert.Equal(t, c.created, repo.Git("tag", "-l", "v1.2.4") != "")
				assert.Equal(t, c.pushed, remote.Git("tag") == "v1.2.4")

				head := repo.Git("rev-parse", "HEAD")
				if !asJSON {
					assert.True(t, strings.HasSuffix(stdout, c.text), stdout)
					assert.Equal(t, c.err == "", strings.Contains(stdout,
						"Version: 1.2.3 → 1.2.4\nTag: v1.2.4\nCommit: "+head[:7]+"\n"))
					return
				}
				want := map[string]any{
					"success": c.err == "", "previous_version": "1.2.3", "new_version": "1.2.4",
					"tag_name": "v1.2.4", "commit_hash": head, "tag_created": c.created,
					"pushed": c.pushed, "dry_run": c.name == "dry run",
				}
				if c.name == "warning" {
					want["post_push_warnings"] = []any{warning}
				}
				if c.err != "" {
					want["error"] = err.Error()
				}
				var got map[string]any
				require.NoError(t, json.Unmarshal([]byte(stdout), &got), stdout)
				assert.Equal(t, want, got)
			})
		}
	}
}

func TestConfirmation(t *testing.T) {
	repo := setup(t)
	stdout, _, err := bumpkin(t, "--minor")
	require.EqualError(t, err, "confirmation required: use --yes flag to proceed")
	assert.Contains(t, stdout, "Will bump version: 1.2.3 → 1.3.0\n")
	assert.Equal(t, "v1.2.3", repo.Git("tag"))
}

// TestCancellation covers 7c44f78: a signal cancels the context, which stops the hooks.
func TestCancellation(t *testing.T) {
	repo := setup(t)
	repo.Write(".bumpkin.yaml", "hooks: {pre-tag: ['exec sleep 30']}")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	cmd := newRootCommand(testInfo)
	cmd.SetArgs([]string{"--patch", "--yes"})
	start := time.Now()
	assert.Equal(t, ExitUserCancelled, exitCode(cmd.ExecuteContext(ctx)))
	assert.Less(t, time.Since(start), 20*time.Second)
	assert.Equal(t, "v1.2.3", repo.Git("tag"))
}

func TestOutsideARepository(t *testing.T) {
	t.Chdir(t.TempDir())
	_, _, err := bumpkin(t, "--patch")
	require.ErrorContains(t, err, "not a git repository")
	assert.Equal(t, ExitNotGitRepo, exitCode(fmt.Errorf("wrapped: %w", err)))
	_, _, err = bumpkin(t, "current")
	require.ErrorContains(t, err, "not a git repository")
	assert.Equal(t, ExitNotGitRepo, exitCode(err))

	// A script that skips other directories must not skip a broken repository.
	repo := setup(t)
	repo.Write(".git/config", "[core")
	for _, arg := range []string{"--patch", "current"} {
		_, _, err = bumpkin(t, arg)
		require.ErrorContains(t, err, "failed to open repository: ")
		assert.Equal(t, ExitGeneralError, exitCode(err))
	}
}

// TestCurrent checks that current reads the same config as a release, also in subdirectories.
func TestCurrent(t *testing.T) {
	repo := setup(t)
	repo.Git("tag", "v1.10.0")
	repo.Git("tag", "rel-0.1.0")
	repo.Write("sub/.keep", "")
	for _, c := range []struct{ config, flags, want string }{
		{"", "", "v1.10.0"},
		{"", "-p rel-", "rel-0.1.0"},
		{"", "-p x-", "No version tags found"},
		{"prefix: rel-", "", "rel-0.1.0"},
		{"prefix: rel-", "-p v", "v1.10.0"},
		{"prefix: [", "", "v1.10.0"},
	} {
		repo.Write(".bumpkin.yaml", c.config)
		for _, dir := range []string{repo.Dir, filepath.Join(repo.Dir, "sub")} {
			t.Chdir(dir)
			stdout, _, err := bumpkin(t, append([]string{"current"}, strings.Fields(c.flags)...)...)
			require.NoError(t, err)
			assert.Equal(t, c.want+"\n", stdout, "%+v", c)
		}
	}
}

func TestVersion(t *testing.T) {
	for _, arg := range []string{"version", "--show-version"} {
		stdout, _, err := bumpkin(t, arg)
		require.NoError(t, err)
		assert.Equal(t, "bumpkin 1.0.0 built with go1.25 from abc on today\n", stdout)
	}
}

func TestHelpListsEveryCommandAndFlag(t *testing.T) {
	stdout, _, err := bumpkin(t, "--help")
	require.NoError(t, err)
	for _, name := range []string{
		"current", "init", "update", "version", "--patch", "--minor", "--major", "--alpha", "--beta",
		"--rc", "--release", "--set-version", "--conventional", "--prefix", "--remote", "--config",
		"--dry-run", "--no-push", "--no-hooks", "--yes", "--json", "--show-version",
	} {
		assert.Contains(t, stdout, name)
	}
}

// TestDocumentedVariables checks that hooks get every variable that the README and the
// config template name.
func TestDocumentedVariables(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	require.NoError(t, err)
	names := regexp.MustCompile(`BUMPKIN_[A-Z_]+`).FindAllString(string(readme)+configTemplate, -1)
	require.Contains(t, names, "BUMPKIN_COMMIT")
	repo := setup(t)
	repo.Write(
		".bumpkin.yaml",
		"hooks: {pre-tag: ['printenv "+strings.Join(names, " && printenv ")+"']}",
	)
	stdout, _, err := bumpkin(t, "--patch", "--yes", "--no-push")
	require.NoError(t, err, stdout)
}

// TestJSON checks that stdout is one JSON object whenever --json is given, and that its error is
// the one that bumpkin returns.
func TestJSON(t *testing.T) {
	repo := setup(t)
	repo.Write(
		".bumpkin.yaml",
		"hooks: {pre-tag: ['echo testing'], post-tag: ['echo tagged; exit 3']}",
	)
	outside := t.TempDir()
	for _, c := range []struct {
		dir, args, version, stderr string
		code                       int
	}{
		{args: "--patch", version: "1.2.4", code: ExitGeneralError},
		{args: "--patch --minor", code: ExitInvalidArgs},
		{args: "", code: ExitInvalidArgs},
		{args: "--set-version x", code: ExitInvalidArgs},
		{args: "--patch --config typo.yaml", code: ExitGeneralError},
		{args: "--patch", dir: outside, code: ExitNotGitRepo},
		{args: "--patch --dry-run", version: "1.2.4"},
		{args: "--patch --yes", version: "1.2.4", stderr: "testing\ntagged\n", code: ExitHookFailed},
	} {
		t.Chdir(cmp.Or(c.dir, repo.Dir))
		stdout, stderr, err := bumpkin(t, append(strings.Fields(c.args), "--json")...)
		var got struct {
			Success bool
			Version string `json:"new_version"`
			Error   string
		}
		require.NoError(t, json.Unmarshal([]byte(stdout), &got), "%s: %s", c.args, stdout)
		assert.Equal(t, c.version, got.Version, c.args)
		assert.Equal(t, c.stderr, stderr, c.args)
		assert.Equal(t, c.code == 0, got.Success, c.args)
		if c.code == 0 {
			require.NoError(t, err)
			continue
		}
		require.EqualError(t, err, got.Error)
		assert.Equal(t, c.code, exitCode(err), c.args)
	}
}

// TestExecute runs the whole program, to check what scripts see of a failure.
func TestExecute(t *testing.T) {
	repo := setup(t)
	repo.Write(".bumpkin.yaml", "hooks: {pre-tag: ['exit 3']}")
	const failed = "bump failed: pre-tag hook failed: hook 'exit 3' failed: hook failed: exit status 3"
	for args, want := range map[string]struct {
		code   int
		stderr string
	}{
		"--patch --dry-run": {0, ""},
		"--nope --json":     {ExitInvalidArgs, "Error: unknown flag: --nope\n"},
		"--json --prefix":   {ExitInvalidArgs, "Error: flag needs an argument: --prefix\n"},
		"current --json":    {ExitInvalidArgs, "Error: unknown flag: --json\n"},
		"--patch --yes":     {ExitHookFailed, "Error: " + failed + "\n"},
		"--patch --major":   {ExitInvalidArgs, "Error: only one bump type flag can be specified\n"},
		"current --nope":    {ExitInvalidArgs, "Error: unknown flag: --nope\n"},
	} {
		//nolint:gosec // This runs the tests themselves, with fixed arguments
		cmd := exec.CommandContext(t.Context(), os.Args[0], strings.Fields(args)...)
		cmd.Env = append(os.Environ(), runMain+"=1")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		stdout, _ := cmd.Output()
		isJSON := strings.Contains(args, "--json") && !strings.HasPrefix(args, "current")
		assert.Equal(t, isJSON, json.Valid(stdout), "%s: %s", args, stdout)
		assert.Equal(t, want.code, cmd.ProcessState.ExitCode(), args)
		assert.Equal(t, want.stderr, stderr.String(), args)
	}
}

const runMain = "BUMPKIN_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMain) != "" {
		Execute(testInfo)
		return
	}
	os.Exit(m.Run())
}

// TestInteractiveErrors checks the exit codes for errors of the UI, which are not printed again.
func TestInteractiveErrors(t *testing.T) {
	for _, c := range []struct {
		err     error
		code    int
		printed string
	}{
		{tui.ReleaseError{Err: tui.ErrCancelled}, ExitUserCancelled, ""},
		{tui.ReleaseError{Err: fmt.Errorf("push %w", tui.ErrCancelled)}, ExitUserCancelled, ""},
		{tui.ReleaseError{Err: fmt.Errorf("%w: exit status 1", hooks.ErrFailed)}, ExitHookFailed, ""},
		{tui.ReleaseError{Err: errors.New("push failed")}, ExitGeneralError, ""},
		{errors.New("no terminal"), ExitGeneralError, "Error: no terminal\n"},
	} {
		assert.Equal(t, c.code, exitCode(c.err))
		var out strings.Builder
		printError(&out, fang.Styles{}, c.err)
		assert.Equal(t, c.printed, out.String())
	}
}

func TestExitError(t *testing.T) {
	cause := errors.New("cause")
	require.EqualError(t, &ExitError{Code: 2, Message: "m", Err: cause}, "m: cause")
	require.ErrorIs(t, &ExitError{Err: cause}, cause)
	require.EqualError(t, &ExitError{Code: 2, Message: "m"}, "m")
}
