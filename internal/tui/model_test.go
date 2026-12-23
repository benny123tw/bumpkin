package tui

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benny123tw/bumpkin/internal/executor"
	"github.com/benny123tw/bumpkin/internal/git"
	"github.com/benny123tw/bumpkin/internal/gittest"
	"github.com/benny123tw/bumpkin/internal/hooks"
	"github.com/benny123tw/bumpkin/internal/version"
)

var update = flag.Bool("update", false, "rewrite the golden file")

const remoteName = "origin"

// ui is a model that a test drives by hand. Commands are not run.
type ui struct{ Model }

func newUI(config executor.Request, current string, n, height int) *ui {
	config.Prefix, config.Remote = "v", remoteName
	v, _ := version.Parse(current)
	u := &ui{newModel(config)}
	u.send(tea.WindowSizeMsg{Width: 80, Height: height}, repoLoadedMsg{v, commits(n), true})
	return u
}

// anyRepo returns a repository for hooks, which need the commit of HEAD.
func anyRepo(t *testing.T) *git.Repository {
	t.Helper()
	repo, err := git.Open(gittest.New(t, "a").Dir)
	require.NoError(t, err)
	return repo
}

func (u *ui) send(msgs ...tea.Msg) {
	for _, msg := range msgs {
		model, _ := u.Update(msg)
		u.Model = model.(Model)
	}
}

func (u *ui) press(keys ...string) *ui {
	for _, key := range keys {
		u.send(press(key))
	}
	return u
}

func (u *ui) text() string { return ansi.Strip(u.View()) }

// TestScreens compares every screen with testdata/screens.golden.
func TestScreens(t *testing.T) {
	config := executor.Request{Repository: anyRepo(t), PreTagHooks: []string{"true", "x"}}
	ready := func() *ui { return newUI(config, "1.2.3", 3, 30) }
	confirm := func() *ui { return ready().press("enter") }
	running := confirm().press("y")
	running.send(hookLineMsg{Text: "ok"}, hookLineMsg{Text: "oops", Stderr: true})
	cancelling := confirm().press("y", "ctrl+c")
	dry := func() *ui { return newUI(executor.Request{DryRun: true}, "1.2.3-rc.1", 0, 30) }
	custom := ready().press("down", "down", "down", "down", "enter", "x", "enter")
	tagging := ready()
	tagging.config.PreTagHooks = nil
	tagging.press("enter", "y")
	done := *tagging
	done.send(tagCreatedMsg{strings.Repeat("abcd", 10)})
	pushing := *(&ui{done.Model}).press("ctrl+c")
	pushed := done
	pushed.send(tagPushedMsg{})
	pushed.warnings = []string{"hook 'x' failed: no"}
	failed := *tagging
	failed.send(errorMsg{errors.New("failed to push tag: no")})
	detail := ready()
	detail.commits[0] = &git.Commit{
		Hash: strings.Repeat(
			"abcd",
			10,
		),
		Subject:   "feat!: x",
		Message:   "feat!: x\n\nbody",
		Author:    "Ann",
		Timestamp: time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
	}

	var sb strings.Builder
	for _, screen := range []struct {
		name string
		ui   *ui
	}{
		{"loading", &ui{newModel(config)}},
		{"versions", ready()},
		{"commits", ready().press("tab", "j")},
		{"prerelease, dry run, no commits", dry()},
		{"detail", detail.press("tab", "enter")},
		{"custom", custom},
		{"confirm", confirm()},
		{"confirm dry run", dry().press("enter", "down")},
		{"hooks", running},
		{"cancelling", cancelling},
		{"tagging", tagging},
		{"pushing", &done},
		{"cancelling push", &pushing},
		{"done", &pushed},
		{"failed", &failed},
	} {
		fmt.Fprintf(&sb, "=== %s\n", screen.name)
		for line := range strings.Lines(screen.ui.text()) {
			sb.WriteString(strings.TrimRight(line, " \n") + "\n")
		}
	}
	golden := filepath.Join("testdata", "screens.golden")
	if *update {
		require.NoError(t, os.WriteFile(golden, []byte(sb.String()), 0o600))
	}
	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	assert.Equal(t, string(want), sb.String())
}

func column(line, icon string) int {
	before, _, _ := strings.Cut(line, icon)
	return ansi.StringWidth(before)
}

// TestVersionOptions covers ea05085 (aligned arrows) and d297c3e (no italics), and checks
// that each option on offer increases the version.
func TestVersionOptions(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI256)
	defer lipgloss.SetColorProfile(termenv.Ascii)
	for from, labels := range map[string]string{
		"1.2.3":         "patch minor major alpha custom",
		"1.2.3-alpha.1": "patch minor major alpha beta release custom",
		"1.2.3-beta.1":  "patch minor major beta rc release custom",
		"1.2.3-rc.1":    "patch minor major rc release custom",
		"1.2.3-dev":     "patch minor major release custom",
	} {
		current, err := version.Parse(from)
		require.NoError(t, err)
		for _, recommended := range []version.BumpType{version.BumpPatch, version.BumpMinor, version.BumpMajor} {
			var got []string
			for _, option := range versionOptions(current, "v", recommended) {
				got = append(got, option.label)
				assert.Equal(t, option.bump == recommended, option.recommended)
				for _, selected := range []bool{true, false} {
					view := option.view(selected)
					assert.Equal(t, 27, column(ansi.Strip(view), iconArrow), view)
					assert.NotRegexp(t, `\x1b\[(\d+;)*3[;m]`, view, "italic")
				}
				if option.bump != version.BumpCustom {
					next, err := version.Parse(option.newVersion)
					require.NoError(t, err)
					assert.True(t, current.LessThan(next), "%s -> %s", from, option.newVersion)
				}
			}
			assert.Equal(t, labels, strings.Join(got, " "))
		}
	}
}

// TestTyping covers 4863854: every printable character reaches the version input.
func TestTyping(t *testing.T) {
	for r := ' ' + 1; r < 127; r++ {
		if r == 'q' {
			continue // See TestCounterexample_TypingQQuits
		}
		u := newUI(
			executor.Request{},
			"1.2.3",
			1,
			30,
		).press("up", "up", "down", "down", "down", "down", "down", "enter")
		require.Equal(t, stateCustomInput, u.state)
		assert.Equal(t, string(r), u.press(string(r)).customInput.Value())
	}
}

// TestCommitSelection covers af6726c with random keys and terminal sizes, against a
// reference that always scrolls as little as possible.
func TestCommitSelection(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible test data
	for range 60 {
		n := 1 + r.IntN(30)
		u := newUI(executor.Request{}, "1.2.3", n, 7+r.IntN(80)).press("tab")
		selected, offset, g := 0, 0, false
		for range 60 {
			key := []string{"j", "j", "k", "down", "up", "G", "g", "x"}[r.IntN(8)]
			second := g && key == "g"
			g = key == "g" && !second
			switch key {
			case "j", "down":
				selected = min(selected+1, n-1)
			case "k", "up":
				selected = max(selected-1, 0)
			case "G":
				selected = n - 1
			}
			if second {
				selected = 0
			}
			height := u.commitsPane.height
			offset = min(max(offset, selected-height+1), selected)

			u.press(key)
			require.Equal(t, selected, u.selectedCommit)
			require.Equal(t, offset, u.commitsPane.offset)
			require.Contains(t, u.text(), fmt.Sprintf("Commits [%d/%d]", selected+1, n))
			require.Contains(t, u.text(), fmt.Sprintf("▸ 0000000  fix : %d ", selected))
		}
	}
}

// TestHookPaneSize covers fe02812.
func TestHookPaneSize(t *testing.T) {
	for height := range 100 {
		for width := range 120 {
			m := Model{width: width, height: height}
			w, h := m.hookPaneSize()
			assert.Equal(t, max(width-4, 40), w)
			assert.True(t, h >= 10 && h <= 20, h)
		}
	}
}

// TestHookPaneShowsTheLatestLines compares the pane with the tail of the output.
func TestHookPaneShowsTheLatestLines(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible test data
	p := newHookPane(40, 12)
	require.Contains(t, p.view(), "Waiting for output...")
	for total := 1; total <= maxHookLines+500; total++ {
		p.add(hooks.OutputLine{Text: fmt.Sprintf("line %d.", total)})
		if total > 50 && r.IntN(200) > 0 {
			continue
		}
		lines := strings.Split(ansi.Strip(p.view()), "\n")
		require.Len(t, lines, 13) // The borders, the header and 10 lines
		for i := range min(10, total) {
			require.Contains(t, lines[2+i], fmt.Sprintf("[stdout] line %d.", max(total-9, 1)+i))
		}
	}
	require.Len(t, p.lines, maxHookLines)

	// Scrolling moves the window and stops at both ends.
	bottom := p.offset
	for key, want := range map[string]int{"up": bottom - 1, "k": bottom - 1, "ctrl+u": bottom - 5, "down": bottom, "j": bottom, "ctrl+d": bottom} {
		p.offset = bottom
		p.scroll(key)
		assert.Equal(t, want, p.offset, key)
	}
	for key, want := range map[string]int{"up": 0, "ctrl+u": 0, "j": 1, "ctrl+d": 5, "g": 0} {
		p.offset = 0
		p.scroll(key)
		assert.Equal(t, want, p.offset, key)
	}
	p.clear()
	require.Contains(t, p.view(), "Waiting for output...")
}

// TestCostDoesNotDependOnTheLength keeps the UI fast. Rendering every line, as it once
// did, made one line of hook output cost 30 ms.
func TestCostDoesNotDependOnTheLength(t *testing.T) {
	cost := func(n int) (line, key float64) {
		p := newHookPane(80, 20)
		for range n {
			p.add(hooks.OutputLine{Text: "text"})
		}
		u := newUI(executor.Request{}, "1.2.3", n, 40).press("tab")
		return testing.AllocsPerRun(50, func() {
				p.add(hooks.OutputLine{Text: "text"})
				_ = p.view()
			}), testing.AllocsPerRun(50, func() {
				_ = u.press("j").View()
			})
	}
	line1, key1 := cost(200)
	line2, key2 := cost(maxHookLines)
	assert.InDelta(t, line1, line2, 5)
	assert.InDelta(t, key1, key2, 5)
}

// release runs the real program on a repository and confirms the recommended version.
// It presses keys when a line of hook output arrives and when the push starts.
func release(t *testing.T, repo *gittest.Repo, config executor.Request, keys ...string) *ui {
	t.Helper()
	config = withRepository(t, repo, config)
	var program *tea.Program
	send := func(keys ...string) {
		go func() {
			for _, key := range keys {
				program.Send(press(key))
			}
		}()
	}
	pushing := false
	program = tea.NewProgram(newModel(config), tea.WithInput(nil), tea.WithOutput(io.Discard),
		tea.WithContext(t.Context()), tea.WithFilter(func(model tea.Model, msg tea.Msg) tea.Msg {
			if state := model.(Model).state; state == stateDone || state == stateError {
				return tea.QuitMsg{}
			} else if state == statePushing && !pushing {
				pushing = true
				send(keys...)
			}
			switch msg.(type) {
			case repoLoadedMsg:
				send("enter", "y")
			case hookLineMsg:
				send(keys...)
			}
			return msg
		}))
	model, err := program.Run()
	require.NoError(t, err)
	return &ui{model.(Model)}
}

func withRepository(
	t *testing.T, repo *gittest.Repo, config executor.Request,
) executor.Request {
	t.Helper()
	r, err := git.Open(repo.Dir)
	require.NoError(t, err)
	config.Repository, config.Prefix, config.Remote = r, "v", remoteName
	return config
}

// TestRelease covers 717abc0 and 7c44f78 with real hooks and repositories. The state
// explorer covers the order in general. This shows that each step does what it says.
func TestRelease(t *testing.T) {
	for _, c := range []struct {
		name   string
		config executor.Request
		trace  string
		screen string
	}{
		{"all", executor.Request{}, "pre:false:false post:true:false push:true:true ", "Pushed to:   origin"},
		{"no push", executor.Request{NoPush: true}, "pre:false:false post:true:false ", "Push:        skipped"},
		{"no hooks", executor.Request{NoHooks: true}, "", "Pushed to:   origin"},
		{"pre fails", executor.Request{PreTagHooks: []string{"exit 3"}}, "", "hook failed: exit status 3"},
		{
			"post fails",
			executor.Request{PostTagHooks: []string{"exit 3"}},
			"pre:false:false ",
			"hook failed: exit status 3",
		},
		{
			"push fails",
			executor.Request{PostPushHooks: []string{"exit 3"}},
			"pre:false:false post:true:false ", "✗ hook 'exit 3' failed: hook failed: exit status 3",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			repo := gittest.New(t, "feat: a", "fix: b")
			remote, log := repo.AddRemote(remoteName), repo.Dir+".log"
			repo.Git("tag", "v1.0.0", "HEAD~1")
			hook := func(phase string) []string {
				return []string{
					fmt.Sprintf(
						`[ "$(pwd)" = %[2]s ] || exit 9; has() { test -f "$1/refs/tags/$TAG" && printf :true || printf :false; }
					(printf %[1]s; has %[2]s/.git; has %[3]s; printf " ") >> %[4]s`,
						phase,
						repo.Dir,
						remote.Dir,
						log,
					),
				}
			}
			for phase, list := range map[string]*[]string{
				"pre": &c.config.PreTagHooks, "post": &c.config.PostTagHooks, "push": &c.config.PostPushHooks,
			} {
				if *list == nil {
					*list = hook(phase)
				}
			}
			c.config.HookDir = repo.Dir
			u := release(t, repo, c.config)
			trace, _ := os.ReadFile(log)
			assert.Equal(t, c.trace, string(trace))
			assert.Contains(t, u.text(), c.screen)
			assert.Equal(t, u.pushed, remote.Git("tag") == "v1.0.1")
			if u.state == stateDone {
				assert.Contains(t, u.text(), repo.Git("rev-parse", "--short=7", "v1.0.1^{commit}"))
			}
		})
	}
}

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
			t.Log(err)
			assert.Less(t, time.Since(start), 10*time.Second)
			hasEnded(t)
			assert.Empty(t, repo.Git("tag"))
		})
	}
}

// TestNoLineIsLost runs the UI by hand, with hooks that print more than the channel holds.
func TestNoLineIsLost(t *testing.T) {
	u := newUI(executor.Request{
		Repository: anyRepo(t), PreTagHooks: []string{"seq 1 3", " ", "seq 4 300", "printf 301"},
	}, "1.2.3", 1, 30).press("enter")
	model, cmd := u.Update(press("y"))
	for model.(Model).state == stateExecutingHooks {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			require.Len(t, batch, 2, "the spinner and one that waits for the hook")
			msg = batch[1]()
		}
		model, cmd = model.Update(msg)
	}
	var got, want []string
	for _, line := range model.(Model).hookPane.lines {
		got = append(got, line.Text)
	}
	for i := range 301 {
		want = append(want, strconv.Itoa(i+1))
	}
	assert.Equal(t, want, got)
}

// TestHooksGetTheCommit is the same as in the executor, for hooks that commit.
func TestHooksGetTheCommit(t *testing.T) {
	repo := gittest.New(t, "a")
	repo.AddRemote(remoteName)
	pre := `[ "$BUMPKIN_COMMIT" = "$(git rev-parse HEAD)" ] && git commit -q --allow-empty -m bump`
	later := `[ "$BUMPKIN_COMMIT" = "$(git rev-parse "$TAG^{commit}")" ] && git commit -q --allow-empty -m next`
	u := release(t, repo, executor.Request{
		HookDir: repo.Dir, PreTagHooks: []string{pre, pre},
		PostTagHooks: []string{later, later}, PostPushHooks: []string{later, later},
	})
	require.NoError(t, u.err)
	assert.Empty(t, u.warnings)
	assert.Equal(t, repo.Git("rev-parse", "HEAD~4"), u.commitHash)
	assert.Equal(t, u.commitHash, repo.Git("rev-parse", "v0.0.1^{commit}"))
}

// TestCancelPush checks that a push that hangs can be left, and that the result is true.
func TestCancelPush(t *testing.T) {
	t.Parallel()
	repo := gittest.New(t, "a")
	remote := repo.AddRemote(remoteName)
	repo.Write(".git/hooks/pre-push", "#!/bin/sh\nexec sleep 20\n")
	start := time.Now()
	u := release(t, repo, executor.Request{}, "ctrl+c", "ctrl+c")
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.Equal(t, stateError, u.state)
	assert.Contains(t, u.text(), "push cancelled by user, but the tag v0.0.1 exists locally")
	assert.Equal(t, "v0.0.1", repo.Git("tag"))
	assert.Empty(t, remote.Git("tag"))
}

// TestCancelledHookHasNoSayAnyMore lets a hook report its result after the cancellation,
// which happens if it ends at the same moment. No phase goes on, and the message stays.
func TestCancelledHookHasNoSayAnyMore(t *testing.T) {
	hook, repo := []string{" "}, anyRepo(t)
	for i, next := range []tea.Msg{nil, tagCreatedMsg{}, tagPushedMsg{}} {
		for _, result := range []error{nil, errors.New("hook failed: signal: killed")} {
			u := newUI(
				executor.Request{
					Repository: repo, PreTagHooks: hook, PostTagHooks: hook, PostPushHooks: hook,
				},
				"1.2.3",
				1,
				30,
			)
			u.press("enter", "y")
			for _, msg := range []tea.Msg{tagCreatedMsg{}, tagPushedMsg{}}[:i] {
				u.send(hookDoneMsg{}, msg)
			}
			require.Equal(t, stateExecutingHooks, u.state, next)
			u.press("ctrl+c", "ctrl+c")
			model, cmd := u.Update(hookDoneMsg{result})
			assert.Nil(t, cmd, "nothing else runs")
			assert.Contains(t, ansi.Strip(model.View()), "hook cancelled by user")
		}
	}
}

// TestDryRunChangesNothing runs a release with hooks in every phase.
func TestDryRunChangesNothing(t *testing.T) {
	repo := gittest.New(t, "a")
	remote, file := repo.AddRemote(remoteName), repo.Dir+".log"
	hook := []string{"touch " + file}
	u := release(t, repo, executor.Request{
		DryRun: true, PreTagHooks: hook, PostTagHooks: hook, PostPushHooks: hook,
	})
	assert.Equal(t, stateDone, u.state)
	assert.NoFileExists(t, file)
	assert.Empty(t, repo.Git("tag"))
	assert.Empty(t, remote.Git("tag"))
}

// TestFastTyping sends the same characters one by one and merged at random, as they arrive
// from a slow terminal. The result is the same.
func TestFastTyping(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible test data
	for range 500 {
		slow := newUI(executor.Request{}, "1.2.3", 9, 30)
		fast := newUI(executor.Request{}, "1.2.3", 9, 30)
		for range 6 {
			var burst []rune
			for range 1 + r.IntN(5) {
				burst = append(burst, []rune("jjkkgGhlny")[r.IntN(10)])
			}
			for _, key := range burst {
				slow.press(string(key))
			}
			fast.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: burst})
			if slow.state == stateVersionSelect && r.IntN(3) == 0 {
				slow.press("enter")
				fast.press("enter")
			}
			require.Equal(t, slow.text(), fast.text(), string(burst))
		}
	}

	// Quitting ends the burst, so the y does not start a release.
	quit := newUI(executor.Request{}, "1.2.3", 1, 30)
	quit.press("enter")
	quit.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("qy")})
	assert.Equal(t, stateConfirm, quit.state)

	// Pasted text is no key press, and the version input takes all characters at once.
	u := newUI(executor.Request{}, "1.2.3", 1, 30)
	u.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("jj"), Paste: true})
	assert.Zero(t, u.selectedOption)
	u.press("down", "down", "down", "down", "enter")
	u.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("2.0.0")})
	assert.Equal(t, "2.0.0", u.customInput.Value())
}

// TestPanes covers keys that the state explorer does not press or compare.
func TestPanes(t *testing.T) {
	u := newUI(executor.Request{}, "1.2.3", 40, 30).press("shift+tab")
	assert.True(t, u.commitsFocused)
	for _, key := range []string{"esc", "enter"} {
		u.press("enter")
		assert.True(t, u.showingDetail)
		u.press(key)
		assert.False(t, u.showingDetail, key)
	}
	u.press("G", "shift+tab")
	assert.False(t, u.commitsFocused)
	before := u.text()
	u.press("enter", "n")
	assert.Equal(t, before, u.text(), "the list keeps its position")
}

// TestFinishedHooksAreReleased covers 1342797: the context of a hook does not outlive it.
func TestFinishedHooksAreReleased(t *testing.T) {
	u := newUI(
		executor.Request{Repository: anyRepo(t), PreTagHooks: []string{" ", " "}},
		"1.2.3",
		1,
		30,
	).press("enter", "y")
	for range 2 {
		released := false
		cancel := u.cancel
		u.cancel = func() { released = true; cancel() }
		u.send(hookDoneMsg{})
		assert.True(t, released)
	}
}

// TestPhasesDoNotShareOutput covers a683806.
func TestPhasesDoNotShareOutput(t *testing.T) {
	hook := []string{" ", " "}
	u := newUI(
		executor.Request{
			Repository: anyRepo(t), PreTagHooks: hook, PostTagHooks: hook, PostPushHooks: hook,
		},
		"1.2.3",
		1,
		30,
	)
	u.press("enter", "y")
	for i, next := range []tea.Msg{tagCreatedMsg{}, tagPushedMsg{}, nil} {
		output := fmt.Sprint("output of phase ", i)
		u.send(hookLineMsg{Text: output}, hookDoneMsg{})
		assert.Contains(t, u.text(), output, "the hooks of one phase share the pane")
		u.send(hookDoneMsg{}, next)
		assert.NotContains(t, u.text(), output)
	}
}

func TestRepositoryErrors(t *testing.T) {
	u := release(t, gittest.New(t), executor.Request{})
	assert.Contains(t, u.text(), "failed to get HEAD")
}
