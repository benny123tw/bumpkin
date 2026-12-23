// Package tui is the interactive release UI.
package tui

import (
	"context"
	"errors"
	"fmt"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/benny123tw/bumpkin/internal/conventional"
	"github.com/benny123tw/bumpkin/internal/executor"
	"github.com/benny123tw/bumpkin/internal/git"
	"github.com/benny123tw/bumpkin/internal/hooks"
	"github.com/benny123tw/bumpkin/internal/version"
)

const (
	keyUp    = "up"
	keyDown  = "down"
	keyEnter = "enter"
)

type state int

const (
	stateLoading state = iota
	stateVersionSelect
	stateCustomInput
	stateConfirm
	stateExecuting
	stateExecutingHooks
	statePushing
	stateDone
	stateError
)

type (
	repoLoadedMsg struct {
		current   version.Version
		commits   []*git.Commit
		hasRemote bool
	}
	errorMsg      struct{ err error }
	hookLineMsg   hooks.OutputLine
	hookDoneMsg   struct{ err error }
	tagCreatedMsg struct{ commitHash string }
	tagPushedMsg  struct{}
)

// Model is the main TUI model.
type Model struct {
	config executor.Request // The version fields are unused: the user picks the version
	state  state
	err    error
	width  int
	height int

	spinner     spinner.Model
	customInput textinput.Model

	current   version.Version
	commits   []*git.Commit // Newest first
	hasRemote bool

	// Version selection
	options         []versionOption
	selectedOption  int
	selectedConfirm int // 0 is yes, 1 is no
	commitsPane     window
	commitsFocused  bool // The commits pane has the focus, not the version pane
	selectedCommit  int
	showingDetail   bool // The selected commit is shown in full
	waitingForG     bool // The first g of gg was pressed

	// Execution
	tagName       string // Includes the prefix
	commitHash    string
	pushed        bool
	warnings      []string // Failed post-push hooks
	hookPane      *hookPane
	phase         hooks.Phase // The last phase that had hooks
	commands      []string    // Hooks of phase
	commandIndex  int
	hookLines     <-chan hooks.OutputLine
	hookResult    <-chan error
	cancel        context.CancelFunc // Of the running hook or push
	cancelPressed time.Time          // First ctrl+c of the running hook or push
}

// ErrCancelled is in the chain of the error if the user ended the UI before the release was done.
var ErrCancelled = errors.New("cancelled by user")

// ReleaseError is a failed release. The UI has already shown it.
type ReleaseError struct{ Err error }

func (e ReleaseError) Error() string { return e.Err.Error() }

// Unwrap returns the reason.
func (e ReleaseError) Unwrap() error { return e.Err }

// Run starts the TUI. It ignores the version fields of config. It returns an error unless
// the release is done.
func Run(config executor.Request) error {
	return run(context.Background(), config)
}

func run(ctx context.Context, config executor.Request, options ...tea.ProgramOption) error {
	// Hooks do not notice that the terminal was closed, so end them.
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer stop()
	options = append(options, tea.WithContext(ctx))
	model, err := tea.NewProgram(newModel(config), options...).Run()
	m, ok := model.(Model)
	if !ok { // It has panicked
		return fmt.Errorf("the UI has failed: %w", err)
	}
	if m.hookLines != nil {
		m.cancel()
		for range m.hookLines { // Until the hook has ended
		}
	}
	switch {
	case m.state == stateDone:
		return nil
	case m.state == stateError:
		return ReleaseError{m.err}
	case err == nil, errors.Is(err, tea.ErrInterrupted), ctx.Err() != nil:
		return ReleaseError{ErrCancelled}
	}
	return fmt.Errorf("the UI has failed: %w", err)
}

func newModel(config executor.Request) Model {
	input := textinput.New()
	input.Placeholder = "e.g., 2.0.0"
	input.CharLimit = 50
	input.Width = 30
	if config.DryRun {
		config.NoHooks = true
	}
	return Model{
		config: config,
		spinner: spinner.New(
			spinner.WithSpinner(spinner.Dot),
			spinner.WithStyle(foreground(primaryColor)),
		),
		customInput: input,
	}
}

// Init loads the repository.
func (m Model) Init() tea.Cmd { return tea.Batch(m.spinner.Tick, m.loadRepository) }

func (m Model) loadRepository() tea.Msg {
	repo := m.config.Repository
	current, tag, err := repo.LatestVersion(m.config.Prefix)
	if err != nil {
		return errorMsg{err}
	}
	commits, err := repo.CommitsSince(tag)
	if err != nil {
		return errorMsg{err}
	}
	hasRemote, _ := repo.HasRemote(m.config.Remote)
	return repoLoadedMsg{current, commits, hasRemote}
}

// Update handles a message.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKeys(msg)
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
	case spinner.TickMsg:
		m.spinner, cmd = m.spinner.Update(msg)
	case repoLoadedMsg:
		m.showRepository(msg)
	case errorMsg:
		m.err, m.state = msg.err, stateError
	case hookLineMsg:
		m.hookPane.add(hooks.OutputLine(msg))
		cmd = m.waitForHook()
	case hookDoneMsg:
		// A hook that was cancelled still reports its result.
		if m.state == stateExecutingHooks {
			cmd = m.finishHook(msg.err)
		}
	case tagCreatedMsg:
		m.commitHash = msg.commitHash
		cmd = m.startPhase(hooks.PostTag)
	case tagPushedMsg:
		m.pushed = true
		cmd = m.startPhase(hooks.PostPush)
	default:
		if m.state == stateCustomInput {
			m.customInput, cmd = m.customInput.Update(msg)
		}
	}
	return m, cmd
}

func (m *Model) resize(width, height int) {
	m.width, m.height = width, height
	if available := m.availableHeight(); available > 0 {
		m.commitsPane.width = width - 2
		m.commitsPane.height = max(available*30/100, 3) - 2
	}
	if m.hookPane != nil {
		m.hookPane.resize(m.hookPaneSize())
	}
}

// availableHeight is the terminal height without the title and the help text.
func (m Model) availableHeight() int { return m.height - 6 }

func (m Model) hookPaneSize() (width, height int) {
	return max(m.width-4, 40), min(max(m.availableHeight()*60/100, 10), 20)
}

func (m *Model) showRepository(msg repoLoadedMsg) {
	m.current, m.commits, m.hasRemote = msg.current, msg.commits, msg.hasRemote

	messages := make([]string, len(m.commits))
	for i, commit := range m.commits {
		messages[i] = commit.Message
	}
	m.options = versionOptions(m.current, m.config.Prefix, conventional.RecommendBump(messages))
	for i, option := range m.options {
		if option.recommended {
			m.selectedOption = i
		}
	}
	m.state = stateVersionSelect
}

// handleKeys splits characters that were typed so fast that they arrive as one message. A
// key that quits or starts the release is the last one.
func (m Model) handleKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Paste || len(msg.Runes) < 2 || m.state == stateCustomInput {
		return m.handleKey(msg)
	}
	var model tea.Model = m
	var cmd tea.Cmd
	for _, r := range msg.Runes {
		key := tea.KeyMsg{Type: msg.Type, Runes: []rune{r}, Alt: msg.Alt}
		if model, cmd = model.(Model).handleKey(key); cmd != nil {
			break
		}
	}
	return model, cmd
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "ctrl+c":
		return m.handleCtrlC()
	case "q":
		if m.state == stateExecuting || m.state == stateExecutingHooks || m.state == statePushing {
			return m, nil
		}
		return m, tea.Quit
	case "esc":
		switch {
		case m.showingDetail:
			m.showingDetail = false
		case m.state == stateCustomInput:
			m.state = stateVersionSelect
			m.customInput.Reset()
		case m.state == stateConfirm:
			m.state = stateVersionSelect
		}
		return m, nil
	}

	switch m.state {
	case stateVersionSelect:
		return m.handleSelectKey(key)
	case stateCustomInput:
		return m.handleInputKey(msg)
	case stateConfirm:
		return m.handleConfirmKey(key)
	case stateExecutingHooks:
		m.hookPane.scroll(key)
	case stateDone, stateError:
		return m, tea.Quit
	case stateLoading, stateExecuting, statePushing:
	}
	return m, nil
}

// handleCtrlC quits, except while a release is running. Then a hook or a push takes two
// presses to cancel, and tagging cannot be interrupted.
func (m Model) handleCtrlC() (tea.Model, tea.Cmd) {
	switch {
	case m.state == stateExecuting:
		return m, nil
	case m.state != stateExecutingHooks && m.state != statePushing:
		return m, tea.Quit
	case m.cancelArmed():
		m.cancel()
		m.cancelPressed = time.Time{}
		if m.state == stateExecutingHooks { // A push may still succeed, so wait for its result
			m.err, m.state = fmt.Errorf("hook %w", ErrCancelled), stateError
		}
	default:
		m.cancelPressed = time.Now()
	}
	return m, nil
}

func (m Model) handleSelectKey(key string) (tea.Model, tea.Cmd) {
	if m.showingDetail {
		m.showingDetail = key != keyEnter
		return m, nil
	}
	switch key {
	case "tab", "shift+tab", "h", "l":
		m.commitsFocused = !m.commitsFocused
		return m, nil
	}
	if m.commitsFocused {
		m.handleCommitsKey(key)
		return m, nil
	}

	switch key {
	case keyUp, "k":
		m.selectedOption = max(m.selectedOption-1, 0)
	case keyDown, "j":
		m.selectedOption = min(m.selectedOption+1, len(m.options)-1)
	case keyEnter, " ":
		option := m.options[m.selectedOption]
		if option.bump == version.BumpCustom {
			m.state = stateCustomInput
			m.customInput.Focus()
			return m, textinput.Blink
		}
		m.confirm(option.newVersion)
	}
	return m, nil
}

func (m *Model) handleCommitsKey(key string) {
	n, pane := len(m.commits), &m.commitsPane
	secondG := m.waitingForG && key == "g"
	m.waitingForG = key == "g" && !secondG
	if n == 0 {
		return
	}
	switch key {
	case keyUp, "k":
		if m.selectedCommit == 0 {
			return
		}
		m.selectedCommit--
		if m.selectedCommit < pane.offset {
			pane.scrollTo(m.selectedCommit, n)
		}
	case keyDown, "j":
		if m.selectedCommit == n-1 {
			return
		}
		m.selectedCommit++
		if m.selectedCommit >= pane.offset+pane.height {
			pane.scrollTo(m.selectedCommit-pane.height+1, n)
		}
	case "g":
		if secondG {
			m.selectedCommit, pane.offset = 0, 0
		}
	case "G":
		m.selectedCommit = n - 1
		pane.scrollTo(n, n)
	case keyEnter:
		m.showingDetail = true
	}
}

func (m Model) handleInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() != keyEnter {
		var cmd tea.Cmd
		m.customInput, cmd = m.customInput.Update(msg)
		return m, cmd
	}
	input := m.customInput.Value()
	if input == "" {
		return m, nil
	}
	if _, err := version.Parse(input); err != nil {
		m.err = fmt.Errorf("invalid version: %s", input)
		return m, nil
	}
	m.confirm(m.config.Prefix + strings.TrimPrefix(input, m.config.Prefix))
	return m, nil
}

func (m *Model) confirm(tagName string) {
	m.tagName, m.selectedConfirm, m.state = tagName, 0, stateConfirm
}

func (m Model) handleConfirmKey(key string) (tea.Model, tea.Cmd) {
	if key == keyEnter || key == " " {
		key = [...]string{"y", "n"}[m.selectedConfirm]
	}
	switch key {
	case keyUp, "k", keyDown, "j", "tab":
		m.selectedConfirm = 1 - m.selectedConfirm
	case "n", "N":
		m.state = stateVersionSelect
	case "y", "Y":
		cmd := m.startPhase(hooks.PreTag)
		return m, cmd
	}
	return m, nil
}

// startPhase runs the hooks of a phase, or moves on if there are none.
func (m *Model) startPhase(phase hooks.Phase) tea.Cmd {
	commands := map[hooks.Phase][]string{
		hooks.PreTag:   m.config.PreTagHooks,
		hooks.PostTag:  m.config.PostTagHooks,
		hooks.PostPush: m.config.PostPushHooks,
	}[phase]
	if m.config.NoHooks || len(commands) == 0 {
		return m.finishPhase(phase)
	}
	if m.hookPane == nil {
		m.hookPane = newHookPane(m.hookPaneSize())
	}
	m.hookPane.clear()
	m.phase, m.commands, m.commandIndex = phase, commands, 0
	m.state = stateExecutingHooks
	return m.startHook()
}

// finishPhase starts the step that follows a phase.
func (m *Model) finishPhase(phase hooks.Phase) tea.Cmd {
	switch phase {
	case hooks.PreTag:
		m.state = stateExecuting
		return m.createTag
	case hooks.PostTag:
		if !m.config.NoPush && m.hasRemote {
			return m.startPush()
		}
	case hooks.PostPush:
	}
	m.state = stateDone
	return nil
}

func (m *Model) startHook() tea.Cmd {
	if m.phase == hooks.PreTag { // Each time, since the previous hook may have made a commit
		var err error
		if m.commitHash, err = m.config.Repository.GetHEAD(); err != nil {
			m.err, m.state = err, stateError
			return nil
		}
	}
	command := m.commands[m.commandIndex]
	m.hookPane.header = hookHeader(m.phase, m.commandIndex, len(m.commands), command)
	m.cancelPressed = time.Time{}

	var ctx context.Context
	ctx, m.cancel = context.WithCancel(context.Background())
	m.hookLines, m.hookResult = hooks.Stream(ctx, command, hooks.Context{
		Version:         strings.TrimPrefix(m.tagName, m.config.Prefix),
		PreviousVersion: m.current.String(),
		TagName:         m.tagName,
		Prefix:          m.config.Prefix,
		Remote:          m.config.Remote,
		CommitHash:      m.commitHash,
		DryRun:          m.config.DryRun,
		Dir:             m.config.HookDir,
	})
	return tea.Batch(m.spinner.Tick, m.waitForHook())
}

// waitForHook returns the next line of the running hook, and its result after the last one.
func (m Model) waitForHook() tea.Cmd {
	return func() tea.Msg {
		if line, ok := <-m.hookLines; ok {
			return hookLineMsg(line)
		}
		return hookDoneMsg{<-m.hookResult}
	}
}

func (m *Model) finishHook(err error) tea.Cmd {
	m.cancel()
	if err != nil {
		if m.phase != hooks.PostPush {
			m.err, m.state = err, stateError
			return nil
		}
		m.warnings = append(m.warnings,
			fmt.Sprintf("hook '%s' failed: %v", m.commands[m.commandIndex], err))
	}
	m.commandIndex++
	if m.commandIndex < len(m.commands) {
		return m.startHook()
	}
	return m.finishPhase(m.phase)
}

func (m Model) createTag() tea.Msg {
	repo := m.config.Repository
	var commit string
	var err error
	if m.config.DryRun {
		commit, err = repo.GetHEAD()
	} else {
		message := "Release " + strings.TrimPrefix(m.tagName, m.config.Prefix)
		commit, err = repo.CreateTag(m.tagName, message)
	}
	if err != nil {
		return errorMsg{fmt.Errorf("failed to create tag: %w", err)}
	}
	return tagCreatedMsg{commit}
}

func (m *Model) startPush() tea.Cmd {
	m.state, m.cancelPressed = statePushing, time.Time{}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	repo, tag, remote, dryRun := m.config.Repository, m.tagName, m.config.Remote, m.config.DryRun
	return func() tea.Msg {
		defer cancel()
		if dryRun {
			return tagPushedMsg{}
		}
		err := repo.PushTag(ctx, tag, remote)
		switch {
		case errors.Is(err, context.Canceled):
			return errorMsg{
				fmt.Errorf("push %w, but the tag %s exists locally", ErrCancelled, tag),
			}
		case err != nil:
			return errorMsg{fmt.Errorf("failed to push tag: %w", err)}
		}
		return tagPushedMsg{}
	}
}
