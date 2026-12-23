package hooks

import (
	"bufio"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// collect runs a hook with Stream and returns its stdout and stderr lines.
func collect(t *testing.T, command string, hookCtx Context) (stdout, stderr []string, err error) {
	t.Helper()
	lines, done := Stream(t.Context(), command, hookCtx)
	for line := range lines {
		if line.Stderr {
			stderr = append(stderr, line.Text)
		} else {
			stdout = append(stdout, line.Text)
		}
	}
	return stdout, stderr, <-done
}

// TestEnvironment covers 4f8e412: hooks get every value under its documented name, on
// each way to run them.
func TestEnvironment(t *testing.T) {
	c := Context{"1.3.0", "1.2.3", "v1.3.0", "v", "up stream", "abc'\"$x", true}
	want := []string{
		"VERSION=1.3.0", "TAG=v1.3.0", "BUMPKIN_VERSION=1.3.0", "BUMPKIN_PREVIOUS_VERSION=1.2.3",
		"BUMPKIN_TAG=v1.3.0", "BUMPKIN_PREFIX=v", "BUMPKIN_REMOTE=up stream",
		"BUMPKIN_COMMIT=abc'\"$x", "BUMPKIN_DRY_RUN=true",
	}
	t.Setenv("INHERITED", "yes")
	t.Setenv("VERSION", "from the caller")

	env, _, err := collect(t, "env", c)
	require.NoError(t, err)
	assert.Subset(t, env, append(want, "INHERITED=yes"))

	file := filepath.Join(t.TempDir(), "env")
	require.NoError(t, Run(t.Context(), []string{"env > " + file}, c))
	content, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Subset(t, strings.Split(string(content), "\n"), append(want, "INHERITED=yes"))
}

// TestStreamDeliversEveryLine writes random text to both streams.
func TestStreamDeliversEveryLine(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible test data
	dir := t.TempDir()
	for i := range 20 {
		var want [2][]string
		script := ""
		for range r.IntN(300) {
			stream, line := r.IntN(
				2,
			), strings.Repeat(
				[]string{"x", " ", "日", "\t"}[r.IntN(4)],
				r.IntN(200),
			)
			want[stream] = append(want[stream], line)
			script += fmt.Sprintf("echo '%s' >&%d\n", line, stream+1)
		}
		file := filepath.Join(dir, fmt.Sprint(i))
		require.NoError(t, os.WriteFile(file, []byte(script), 0o600))
		stdout, stderr, err := collect(t, "sh "+file, Context{})
		require.NoError(t, err)
		assert.Equal(t, want, [2][]string{stdout, stderr})
	}
}

func TestLastLineNeedsNoNewline(t *testing.T) {
	stdout, _, err := collect(t, `printf 'a\r\n\nb'`, Context{})
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "", "b"}, stdout)
}

func TestBlankHooksAreSkipped(t *testing.T) {
	for _, blank := range []string{"", " ", "\n\t"} {
		_, _, err := collect(t, blank, Context{})
		require.NoError(t, err)
		require.NoError(t, Run(t.Context(), []string{blank}, Context{}))
	}
}

// TestFailures checks every sequence of three hooks that succeed or fail.
func TestFailures(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	for bits := range 8 {
		var commands, all, untilFailure, warnings []string
		for i := range 3 {
			code, name := (bits>>i&1)*(i+3), fmt.Sprint(i)
			commands = append(commands, fmt.Sprintf("echo %s >> %s; exit %d", name, log, code))
			all = append(all, name)
			if len(warnings) == 0 {
				untilFailure = append(untilFailure, name)
			}
			if code != 0 {
				warnings = append(warnings,
					fmt.Sprintf("hook '%s' failed: hook failed: exit status %d", commands[i], code))
			}
		}
		ran := func() []string {
			content, err := os.ReadFile(log)
			require.NoError(t, err)
			require.NoError(t, os.Remove(log))
			return strings.Fields(string(content))
		}

		err := Run(t.Context(), commands, Context{})
		if len(warnings) == 0 {
			require.NoError(t, err)
		} else {
			require.EqualError(t, err, warnings[0])
		}
		assert.Equal(t, untilFailure, ran())

		assert.Equal(t, warnings, RunFailOpen(t.Context(), commands, Context{}))
		assert.Equal(t, all, ran())
	}
}

// TestCancellation covers 7c44f78, 659f2cd and 1342797.
func TestCancellation(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, Run(cancelled, []string{"exit 0"}, Context{}), context.Canceled)

	ctx, cancel := context.WithCancel(t.Context())
	start := time.Now()
	lines, done := Stream(ctx, "echo started; exec sleep 30", Context{})
	assert.Equal(t, "started", (<-lines).Text)
	cancel()
	require.EqualError(t, <-done, "hook failed: signal: killed")
	assert.Less(t, time.Since(start), 10*time.Second)
}

// The tests below document invariants that do not hold. Each passes while the bug exists.

// The scanner error itself is reported (f8f34ad), but then nobody reads the pipe, so the
// hook blocks forever once the pipe is full.
func TestCounterexample_LongLineHangsTheHook(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	command := fmt.Sprintf("exec head -c %d /dev/zero", 4*bufio.MaxScanTokenSize)
	lines, done := Stream(ctx, command, Context{})
	select {
	case line := <-lines:
		assert.Equal(t, OutputLine{"[scanner error: bufio.Scanner: token too long]", true}, line)
	case <-time.After(10 * time.Second):
		t.Fatal("the error is not reported")
	}
	select {
	case err := <-done:
		t.Errorf("the hook finished: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	cancel()
	require.Error(t, <-done)
}

func TestCounterexample_CancellingLeavesChildrenRunning(t *testing.T) {
	file := filepath.Join(t.TempDir(), "survivor")
	ctx, cancel := context.WithCancel(t.Context())
	lines, done := Stream(ctx, "(echo started; sleep 0.3; touch "+file+"); true", Context{})
	assert.Equal(t, "started", (<-lines).Text)
	cancel()
	require.Error(t, <-done)
	assert.FileExists(t, file)
}
