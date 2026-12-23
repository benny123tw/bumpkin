package tui

import (
	"errors"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benny123tw/bumpkin/internal/executor"
	"github.com/benny123tw/bumpkin/internal/git"
	"github.com/benny123tw/bumpkin/internal/gittest"
	"github.com/benny123tw/bumpkin/internal/hooks"
)

// These tests document invariants that do not hold. Each passes while the bug exists.
// TestEveryReachableState finds two more.

func typeVersion(keys ...string) *ui {
	return newUI(
		executor.Request{},
		"1.2.3",
		1,
		30,
	).press("down", "down", "down", "down", "enter").
		press(keys...)
}

func TestCounterexample_TypingQQuits(t *testing.T) {
	_, cmd := typeVersion("1", ".", "0", ".", "0", "-").Update(press("q"))
	require.NotNil(t, cmd, "so 1.0.0-qa.1 cannot be entered")
	assert.Equal(t, tea.QuitMsg{}, cmd())
}

// Bubble Tea merges characters that arrive in one read into one key.
func TestCounterexample_FastKeysAreDropped(t *testing.T) {
	u := newUI(executor.Request{}, "1.2.3", 1, 30)
	u.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("jj")})
	assert.Equal(t, "v1.2.4", u.press("enter").tagName, "two steps down lead to v2.0.0")
}

func TestCounterexample_CustomVersionIsNotNormalized(t *testing.T) {
	u := typeVersion("2", "enter")
	assert.Equal(t, "v2", u.tagName, "the CLI makes v2.0.0 of the same input")
}

func TestCounterexample_InputErrorOutlivesTheInput(t *testing.T) {
	u := typeVersion("x", "enter", "backspace", "2", "enter", "esc")
	assert.Contains(t, u.press("enter").text(), "invalid version: x")
}

func TestCounterexample_BreakingChangesAreNotMarked(t *testing.T) {
	assert.Contains(t, commitLine(&git.Commit{Subject: "feat(api)!: x"}, false), "feat(api)!: x",
		"the type is not recognized")
	u := newUI(executor.Request{}, "1.2.3", 1, 60)
	u.commits[0] = &git.Commit{Subject: "fix: x", Message: "fix: x\n\nBREAKING CHANGE: y"}
	assert.Equal(
		t,
		1,
		strings.Count(u.press("tab", "enter").text(), "BREAKING"),
		"only in the message",
	)
}

func TestCounterexample_CancellationTurnsIntoAFailure(t *testing.T) {
	u := newUI(executor.Request{PreTagHooks: []string{"true"}}, "1.2.3", 1, 30)
	u.press("enter", "y", "ctrl+c", "ctrl+c")
	assert.Contains(t, u.text(), "hook cancelled by user")
	u.send(hookDoneMsg{errors.New("hook failed: signal: killed")}) // What the killed hook reports
	assert.NotContains(t, u.text(), "hook cancelled by user")
}

func TestCounterexample_OutputUndoesScrolling(t *testing.T) {
	p := newHookPane(40, 12)
	for range 30 {
		p.add(hooks.OutputLine{})
	}
	p.scroll("ctrl+u")
	p.add(hooks.OutputLine{})
	assert.Equal(t, 21, p.offset)
}

func TestCounterexample_CommitIsMissingFromHooks(t *testing.T) {
	repo := gittest.New(t, "a")
	log := repo.Dir + ".log"
	release(
		t,
		repo,
		executor.Request{
			NoPush:       true,
			PostTagHooks: []string{`printf "[$BUMPKIN_COMMIT]" > ` + log},
		},
	)
	content, err := os.ReadFile(log)
	require.NoError(t, err)
	assert.Equal(t, "[]", string(content))
}

func TestCounterexample_DryRunRunsHooks(t *testing.T) {
	repo := gittest.New(t, "a")
	u := release(
		t,
		repo,
		executor.Request{DryRun: true, PreTagHooks: []string{"touch " + repo.Dir + ".log"}},
	)
	assert.FileExists(t, repo.Dir+".log", "the CLI skips hooks on a dry run")
	assert.Contains(t, u.text(), "Created tag: v0.0.1")
	assert.Empty(t, repo.Git("tag"))
}

// The lines and the result of a hook arrive on different channels. If the result comes
// first, the UI listens to the next hook and the lines that are left are lost.
func TestCounterexample_LastLinesOfAHookCanBeLost(t *testing.T) {
	u := newUI(
		executor.Request{PreTagHooks: []string{"echo a; echo b", " "}},
		"1.2.3",
		1,
		30,
	).press("enter")
	model, cmd := u.Update(press("y"))
	u.Model = model.(Model)
	first := u.hookLines
	var result tea.Msg
	for _, c := range cmd().(tea.BatchMsg)[2:] {
		result = c()
	}
	u.send(result)
	assert.NotEqual(t, first, u.hookLines)
	assert.Len(t, first, 2, "nobody reads these")
}
