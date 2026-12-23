//go:build !windows

package tui

import (
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benny123tw/bumpkin/internal/executor"
	"github.com/benny123tw/bumpkin/internal/gittest"
)

// sleepingHook returns a hook that waits for a child, and a check that both have ended.
func sleepingHook(repo *gittest.Repo) (hook string, hasEnded func(t *testing.T)) {
	file := repo.Dir + ".pid"
	return "echo $$ > " + file + "; echo started; sleep 60; true", func(t *testing.T) {
		t.Helper()
		content, err := os.ReadFile(file)
		require.NoError(t, err)
		pid, err := strconv.Atoi(strings.TrimSpace(string(content)))
		require.NoError(t, err)
		assert.Eventually(t, func() bool {
			return syscall.Kill(-pid, 0) != nil
		}, 10*time.Second, 10*time.Millisecond, "the hook still runs")
	}
}

// TestCancel checks that the second ctrl+c kills the hook and stops the release.
func TestCancel(t *testing.T) {
	t.Parallel()
	repo := gittest.New(t, "a")
	hook, hasEnded := sleepingHook(repo)
	u := release(t, repo, executor.Request{PreTagHooks: []string{hook}}, "ctrl+c", "ctrl+c")
	assert.Equal(t, stateError, u.state)
	assert.Contains(t, u.text(), "hook cancelled by user")
	require.ErrorIs(t, u.err, ErrCancelled)
	assert.Empty(t, repo.Git("tag"))
	hasEnded(t)
}

// TestSignals checks that no hook outlives the UI when the terminal is closed or the
// process is told to end. A hook is in its own process group, so it gets no signal itself.
func TestSignals(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			ignored := make(chan os.Signal, 1) // Or else a late signal would end the tests
			signal.Notify(ignored, sig)
			defer signal.Stop(ignored)

			repo := gittest.New(t, "a")
			hook, hasEnded := sleepingHook(repo)
			keyboard, typist := io.Pipe()
			defer typist.Close()
			filter := func(_ tea.Model, msg tea.Msg) tea.Msg {
				switch msg.(type) {
				case repoLoadedMsg:
					go func() { _, _ = typist.Write([]byte("\ry")) }()
				case hookLineMsg:
					assert.NoError(t, syscall.Kill(os.Getpid(), sig))
				}
				return msg
			}
			start := time.Now()
			err := run(
				t.Context(),
				withRepository(t, repo, executor.Request{PreTagHooks: []string{hook}}),
				tea.WithInput(keyboard), tea.WithOutput(io.Discard), tea.WithFilter(filter),
			)
			require.ErrorIs(t, err, ErrCancelled)
			assert.Less(t, time.Since(start), 10*time.Second)
			hasEnded(t)
			assert.Empty(t, repo.Git("tag"))
		})
	}
}
