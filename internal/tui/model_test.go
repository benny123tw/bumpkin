package tui

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benny123tw/bumpkin/internal/conventional"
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
	dryDone := dry().press("enter", "y")
	dryDone.send(tagCreatedMsg{strings.Repeat("abcd", 10)}, tagPushedMsg{})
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
		{"done dry run", dryDone},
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

// TestCustomVersion checks that the UI and the CLI make the same tag of the same input.
func TestCustomVersion(t *testing.T) {
	repo := anyRepo(t)
	for _, prefix := range []string{"v", "rel-", "x"} {
		for _, input := range []string{
			"2", "v2", "2.1", "2.0.0", "v2.0.0", "1.0.0-qa.1", "3.0.0-rc.1+build", "rel-2.0.0", "xyz", "1.2.3.4",
		} {
			u := newUI(executor.Request{}, "1.2.3", 1, 30)
			u.config.Prefix = prefix
			u.press("up", "down", "down", "down", "down", "enter").
				press(strings.Split(input, "")...)
			require.Equal(t, input, u.customInput.Value())
			u.press("enter")
			result, err := executor.Execute(t.Context(), executor.Request{
				Repository:    repo,
				BumpType:      version.BumpCustom,
				CustomVersion: input,
				Prefix:        prefix,
				DryRun:        true,
			})
			if err != nil {
				assert.Contains(t, u.text(), "invalid version: "+input)
				for _, key := range []string{"1", "backspace"} {
					again := *u
					assert.NotContains(t, again.press(key).text(), "invalid version")
				}
				assert.NotContains(t, u.press("esc", "enter").text(), "invalid version")
				continue
			}
			assert.Equal(t, stateConfirm, u.state)
			assert.Equal(t, result.TagName, u.tagName)
		}
	}
}

// TestBreakingCommitsAreMarked checks that the commits that lead to a major version stand out.
func TestBreakingCommitsAreMarked(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI256) // Escape codes must not move the text
	defer lipgloss.SetColorProfile(termenv.Ascii)
	badge := regexp.MustCompile(`│  (\w+ )?BREAKING  `)
	for message, want := range map[string]string{
		"feat: x": "feat : x", "feat(api): x": "feat : x", "fix: x\n\nbody": "fix : x", "x": "x",
		"feat!: x": "feat! : x", "feat(api)!: x": "feat! : x", "wat!: x": "wat : x",
		"fix: x\n\nBREAKING CHANGE: y": "fix! : x", "x\n\nBREAKING-CHANGE: y": "! : x",
		"feat!(api): x": "feat!(api): x", "docs: BREAKING CHANGE: x": "docs : BREAKING CHANGE: x",
	} {
		subject, _, _ := strings.Cut(message, "\n")
		commit := &git.Commit{Subject: subject, Message: message}
		breaking := conventional.RecommendBump([]string{message}) == version.BumpMajor
		line := ansi.Strip(commitLine(commit, false))
		assert.Contains(t, line, "  "+want, message)
		assert.Equal(t, breaking, strings.Contains(line, "! : "), "%q: %s", message, line)
		u := newUI(executor.Request{}, "1.2.3", 1, 60)
		u.commits[0] = commit
		details := u.press("tab", "enter").text()
		assert.Equal(t, breaking, badge.MatchString(details), "%q", message)
	}
}

// TestHookPaneScrolling adds, scrolls and resizes at random. The pane follows the output at
// its end, and otherwise keeps the first visible line, unless that line had to go.
func TestHookPaneScrolling(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible test data
	for _, start := range []int{0, maxHookLines - 5} {
		p := newHookPane(40, 12)
		n := 0
		add := func() {
			p.add(hooks.OutputLine{Text: strconv.Itoa(n)})
			n++
		}
		for range start {
			add()
		}
		for range 3000 {
			end := func() bool { return p.offset == max(len(p.lines)-p.height, 0) }
			wasAtEnd, first := end(), ""
			if len(p.lines) > 0 {
				first = p.lines[p.offset].Text
			}
			switch action := r.IntN(8); action {
			case 0, 1, 2:
				add()
				if wasAtEnd {
					require.True(t, end())
				} else {
					oldest := p.lines[0].Text
					require.Contains(t, []string{first, oldest}, p.lines[p.offset].Text)
					require.True(t, p.lines[p.offset].Text == first || p.offset == 0)
				}
			case 3:
				p.resize(40, 5+r.IntN(20))
				require.True(t, !wasAtEnd || end())
			default:
				p.scroll([]string{"up", "down", "ctrl+u", "ctrl+d"}[action-4])
			}
			require.GreaterOrEqual(t, p.offset, 0)
			require.LessOrEqual(t, p.offset, max(len(p.lines)-p.height, 0))
		}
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

// TestRunReturnsTheResult checks the error that becomes the exit code.
func TestRunReturnsTheResult(t *testing.T) {
	errGit := errors.New("any other error")
	for _, c := range []struct {
		keys, hook string
		want       error
	}{
		{"q", "", ErrCancelled},
		{"\x03", "", ErrCancelled},
		{"\rq", "", ErrCancelled},
		{"\ry", "", nil},
		{"\ry", "exit 3", hooks.ErrFailed},
		{"\ry", "git tag v0.0.1", errGit},
	} {
		repo := gittest.New(t, "a")
		config := withRepository(t, repo, executor.Request{HookDir: repo.Dir})
		config.PreTagHooks = []string{c.hook}
		keyboard, typist := io.Pipe()
		filter := func(model tea.Model, msg tea.Msg) tea.Msg {
			if state := model.(Model).state; state == stateDone || state == stateError {
				return tea.QuitMsg{}
			}
			if _, loaded := msg.(repoLoadedMsg); loaded {
				go func() { _, _ = typist.Write([]byte(c.keys)) }()
			}
			return msg
		}
		err := run(t.Context(), config,
			tea.WithInput(keyboard), tea.WithOutput(io.Discard), tea.WithFilter(filter))
		require.NoError(t, typist.Close())
		switch c.want {
		case nil:
			require.NoError(t, err)
			continue
		case errGit:
			require.NotErrorIs(t, err, hooks.ErrFailed)
			require.NotErrorIs(t, err, ErrCancelled)
			require.ErrorContains(t, err, "already exists")
		default:
			require.ErrorIs(t, err, c.want, "%+v", c)
		}
		require.ErrorAs(t, err, &ReleaseError{}, "the UI has shown it")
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
	require.ErrorIs(t, u.err, ErrCancelled)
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
	assert.Contains(t, u.text(), "nothing was changed")
	assert.NotContains(t, u.text(), "Created")
	assert.NotContains(t, u.text(), "Pushed")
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
