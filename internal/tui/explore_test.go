package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/benny123tw/bumpkin/internal/executor"
	"github.com/benny123tw/bumpkin/internal/git"
	"github.com/benny123tw/bumpkin/internal/gittest"
	"github.com/benny123tw/bumpkin/internal/version"
)

// node is a reachable state of the UI, with the messages that are still on their way.
type node struct {
	model   Model
	pending []tea.Msg
	steps   string // What the release has done: hooks, tag and push
	quit    bool
	path    string // The shortest way to get here
}

// key identifies a state. Everything that Update or View can depend on is in it.
func (n node) key() string {
	m := n.model
	var lines, offset int
	if m.hookPane != nil {
		lines, offset = len(m.hookPane.lines), m.hookPane.offset
	}
	return fmt.Sprint(
		m.state,
		m.err,
		m.width,
		m.height,
		m.customInput.Value(),
		"|",
		m.customInput.Position(),
		m.selectedOption,
		m.selectedConfirm,
		m.commitsPane,
		m.commitsFocused,
		m.selectedCommit,
		m.showingDetail,
		m.waitingForG,
		m.tagName,
		m.pushed,
		len(m.warnings),
		m.phase,
		m.commandIndex,
		lines,
		offset,
		m.cancelArmed(),
		n.pending,
		n.steps,
		n.quit,
	)
}

// clone copies what Update changes in place, so that branches do not affect each other.
func clone(m Model) Model {
	if m.hookPane != nil {
		pane := *m.hookPane
		pane.lines = slices.Clone(pane.lines)
		m.hookPane = &pane
	}
	m.customInput.SetValue(m.customInput.Value())
	m.warnings = slices.Clone(m.warnings)
	return m
}

// messages runs a command and returns the messages that matter to the release.
func messages(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		var all []tea.Msg
		for _, c := range msg {
			all = append(all, messages(c)...)
		}
		return all
	case hookDoneMsg, tagCreatedMsg, tagPushedMsg, tea.QuitMsg:
		return []tea.Msg{msg}
	}
	return nil
}

func (n node) send(name string, msg tea.Msg) node {
	model, cmd := clone(n.model).Update(msg)
	n.model = model.(Model)
	n.path += " " + name
	n.pending = slices.Clone(n.pending)
	for _, msg := range messages(cmd) {
		switch msg.(type) {
		case tea.QuitMsg:
			n.quit = true
			continue
		case hookDoneMsg:
			n.steps += fmt.Sprintf("%s-%d ", n.model.phase, n.model.commandIndex)
		case tagCreatedMsg:
			n.steps += "tag "
		case tagPushedMsg:
			n.steps += "push "
		}
		n.pending = append(n.pending, msg)
	}
	return n
}

func press(key string) tea.KeyMsg {
	special := map[string]tea.KeyType{
		"up":        tea.KeyUp,
		"down":      tea.KeyDown,
		"enter":     tea.KeyEnter,
		"tab":       tea.KeyTab,
		"esc":       tea.KeyEsc,
		"ctrl+c":    tea.KeyCtrlC,
		"ctrl+u":    tea.KeyCtrlU,
		"ctrl+d":    tea.KeyCtrlD,
		"backspace": tea.KeyBackspace,
	}
	if keyType, ok := special[key]; ok {
		return tea.KeyMsg{Type: keyType}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
}

// next returns every state that one event can lead to: a key, a resize, the passing of
// time, or a message on its way, in any order and with either outcome.
func (n node) next() (all []node) {
	for _, key := range []string{
		"up", "down", "enter", "tab", "esc", "y", "n", "g", "G", "q", "ctrl+c", "1", "backspace",
	} {
		if len(key) == 1 && key != "q" && n.model.customInput.Value() != "" {
			continue // One character of input is enough
		}
		all = append(all, n.send(key, press(key)))
	}
	if n.model.state == stateVersionSelect {
		all = append(all, n.send("small", tea.WindowSizeMsg{Width: 30, Height: 12}),
			n.send("large", tea.WindowSizeMsg{Width: 80, Height: 60}))
	}
	if n.model.hookPane != nil && len(n.model.hookPane.lines) == 0 {
		all = append(all, n.send("line", hookLineMsg{Text: "out"}))
	}
	if n.model.cancelArmed() {
		later := n
		later.model.cancelPressed = time.Time{}
		later.path += " wait"
		all = append(all, later)
	}
	for i, msg := range n.pending {
		rest := n
		rest.pending = slices.Delete(slices.Clone(n.pending), i, i+1)
		all = append(all, rest.send("done", msg))
		if _, isHook := msg.(hookDoneMsg); isHook {
			all = append(all, rest.send("fail", hookDoneMsg{errors.New("exit 1")}))
		} else {
			all = append(all, rest.send("fail", errorMsg{errors.New("git failed")}))
		}
	}
	return all
}

// violation returns the invariant that a transition breaks, or "".
func violation(from, to node, steps string) string {
	m := to.model
	ended := from.model.state == stateDone || from.model.state == stateError
	switch {
	case !strings.HasPrefix(steps, to.steps):
		return "the steps run in order and at most once"
	case m.state == stateDone && m.pushed != strings.Contains(to.steps, "push"):
		return "the result says whether the tag was pushed"
	case m.selectedOption < 0 || m.selectedOption >= len(m.options),
		m.selectedConfirm&^1 != 0,
		m.selectedCommit < 0 || m.selectedCommit >= len(m.commits):
		return "selections are in range"
	case m.commitsPane.offset < 0 || m.commitsPane.offset >= len(m.commits):
		return "the commit list is never scrolled past its end"
	case to.quit && !from.quit && (from.model.state == stateExecuting || from.model.state == stateExecutingHooks):
		return "nothing quits a running release"
	case ended && to.steps != from.steps:
		return "nothing runs after an error or a cancellation"
	case ended && m.state != from.model.state:
		return "an ended release stays ended"
	}
	hint := strings.Count(m.View(), "Press any key to exit")
	if (m.state == stateDone || m.state == stateError) != (hint == 1) {
		return "the exit hint is shown exactly once, at the end"
	}
	row := m.selectedCommit - m.commitsPane.offset
	if m.commitsPane.height > 0 && (row < 0 || row >= m.commitsPane.height) {
		return "the selected commit is visible"
	}
	return ""
}

// explore visits every reachable state breadth first. It returns the number of states and
// the shortest path to each broken invariant. It does not go on after a violation, or
// from a state that is not within the part under test.
func explore(
	start node,
	steps string,
	within func(Model) bool,
) (states int, broken map[string]string) {
	broken = map[string]string{}
	seen := map[string]bool{start.key(): true}
	for queue := []node{start}; len(queue) > 0; queue = queue[1:] {
		for _, n := range queue[0].next() {
			key := n.key()
			if seen[key] {
				continue
			}
			seen[key] = true
			if v := violation(queue[0], n, steps); v != "" {
				if _, known := broken[v]; !known {
					broken[v] = strings.TrimSpace(n.path)
				}
				continue
			}
			if !n.quit && within(n.model) {
				queue = append(queue, n)
			}
		}
	}
	return len(seen), broken
}

func startNode(repo *git.Repository, config executor.Request, n int) node {
	config.Repository, config.Prefix, config.Remote, config.DryRun = repo, "v", remoteName, true
	start := node{model: newModel(config)}
	start = start.send("", repoLoadedMsg{version.Version{Major: 1}, commits(n), true})
	return start.send("", tea.WindowSizeMsg{Width: 80, Height: 60})
}

// TestEveryReachableState checks the invariants on every reachable state of small releases.
// The UI has three parts that share no state, so each is explored on its own: the commit
// list, the choice of a version, and the release. The hooks are blank and the release is a
// dry run, so that every step ends at once. The clock of the synctest bubble stands still,
// which makes the ctrl+c timeout deterministic.
func TestEveryReachableState(t *testing.T) {
	repo, err := git.Open(gittest.New(t, "a").Dir)
	require.NoError(t, err)
	list := func(m Model) bool { return m.state == stateVersionSelect && m.commitsFocused }
	choice := func(m Model) bool { return m.state < stateExecuting && !m.commitsFocused }
	release := func(m Model) bool { return m.state >= stateExecuting }
	hook, hooks := []string{" "}, []string{" ", " "}

	for name, c := range map[string]struct {
		commits int
		config  executor.Request
		path    string // To the first state
		within  func(Model) bool
		steps   string
		broken  map[string]string // The known counterexamples
	}{
		"list": {
			commits: 9, path: "tab", within: list,
			broken: map[string]string{"the selected commit is visible": "tab down small"},
		},
		"choice": {commits: 1, within: choice, steps: "tag "},
		"release": {
			commits: 1, path: "enter y", within: release,
			config: executor.Request{PreTagHooks: hooks, PostTagHooks: hook, PostPushHooks: hooks},
			steps:  "pre-tag-0 pre-tag-1 tag post-tag-0 push post-push-0 post-push-1 ",
			broken: map[string]string{
				"nothing runs after an error or a cancellation": "enter y ctrl+c ctrl+c done",
			},
		},
		"release without push": {
			commits: 1, path: "enter y", within: release,
			config: executor.Request{NoPush: true, PostTagHooks: hook, PostPushHooks: hook},
			steps:  "tag post-tag-0 ",
			broken: map[string]string{"an ended release stays ended": "enter y done ctrl+c ctrl+c done"},
		},
		"release without hooks": {
			commits: 1, path: "enter y", within: release,
			config: executor.Request{NoHooks: true, PreTagHooks: hook, PostPushHooks: hook},
			steps:  "tag push ",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				start := startNode(repo, c.config, c.commits)
				for _, key := range strings.Fields(c.path) {
					start = start.send(key, press(key))
				}
				states, broken := explore(start, c.steps, c.within)
				t.Logf("%d states", states)
				if c.broken == nil {
					c.broken = map[string]string{}
				}
				assert.Equal(t, c.broken, broken)
			})
		})
	}
}

func commits(n int) (all []*git.Commit) {
	for i := range n {
		all = append(
			all,
			&git.Commit{Hash: fmt.Sprintf("%040d", i), Subject: fmt.Sprint("fix: ", i)},
		)
	}
	return all
}
