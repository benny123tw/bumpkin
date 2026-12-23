package hooks

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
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
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	c := Context{"1.3.0", "1.2.3", "v1.3.0", "v", "up stream", "abc'\"$x", true, dir, nil}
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

// TestLinesOfAnyLength checks that long lines are broken up, lose nothing and do not block
// the hook.
func TestLinesOfAnyLength(t *testing.T) {
	const limit = bufio.MaxScanTokenSize
	for _, length := range []int{limit - 2, limit - 1, limit, limit + 1, 2 * limit, 5*limit + 7} {
		script := fmt.Sprintf("head -c %d /dev/zero | tr '\\0' x; echo; echo after", length)
		stdout, stderr, err := collect(t, script, Context{})
		require.NoError(t, err)
		assert.Empty(t, stderr)
		last := len(stdout) - 1
		assert.Equal(t, "after", stdout[last])
		assert.Equal(t, strings.Repeat("x", length), strings.Join(stdout[:last], ""))
		for _, line := range stdout {
			assert.LessOrEqual(t, len(line), limit)
		}
	}
}

// TestReadErrorsAreReported covers f8f34ad.
func TestReadErrorsAreReported(t *testing.T) {
	lines := make(chan OutputLine, 2)
	sendLines(
		io.MultiReader(strings.NewReader("a\n"), iotest.ErrReader(io.ErrClosedPipe)),
		false,
		lines,
	)
	assert.Equal(t, OutputLine{"a", false}, <-lines)
	assert.Equal(t, OutputLine{"[scanner error: io: read/write on closed pipe]", true}, <-lines)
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
			require.ErrorIs(t, err, ErrFailed)
		}
		assert.Equal(t, untilFailure, ran())

		assert.Equal(t, warnings, RunFailOpen(t.Context(), commands, Context{}))
		assert.Equal(t, all, ran())
	}
}

// TestHooksThatCannotStart checks that both ways to run a hook report it as failed.
func TestHooksThatCannotStart(t *testing.T) {
	nowhere := Context{Dir: filepath.Join(t.TempDir(), "gone")}
	_, _, err := collect(t, "true", nowhere)
	require.ErrorIs(t, err, ErrFailed)
	require.ErrorIs(t, Run(t.Context(), []string{"true"}, nowhere), ErrFailed)
}

// TestCancellation covers 7c44f78, 659f2cd and 1342797.
func TestCancellation(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, Run(cancelled, []string{"exit 0"}, Context{}), context.Canceled)

	// The output stays open until the last process has ended, so done waits for all of them.
	// It does not wait for a process that has left the group, like the last one.
	for _, command := range []string{
		"echo started; exec sleep 30",
		"echo started; sleep 30; true",
		"echo started; (sleep 30; true) & wait",
		`perl -MPOSIX -e '$| = 1; setsid; print "started\n"; sleep 30' & wait`,
	} {
		ctx, cancel := context.WithCancel(t.Context())
		start := time.Now()
		lines, done := Stream(ctx, command, Context{})
		assert.Equal(t, "started", (<-lines).Text)
		cancel()
		err := <-done
		require.EqualError(t, err, "hook failed: signal: killed")
		require.ErrorIs(t, err, ErrFailed)
		assert.Less(t, time.Since(start), 10*time.Second, command)
	}
}
