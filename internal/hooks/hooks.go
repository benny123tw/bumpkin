// Package hooks runs the shell commands configured for each release phase.
package hooks

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Phase is the point of a release at which a hook runs.
type Phase string

// The hook phases.
const (
	PreTag   Phase = "pre-tag"
	PostTag  Phase = "post-tag"
	PostPush Phase = "post-push" // Fail-open: a failure is only a warning
)

// ErrFailed is in the chain of the error of a hook that failed or could not be started.
var ErrFailed = errors.New("hook failed")

// Context is the release information that hooks receive as environment variables, and how
// they run.
type Context struct {
	Version         string
	PreviousVersion string
	TagName         string
	Prefix          string
	Remote          string
	CommitHash      string
	DryRun          bool

	Dir    string   // Where the hooks run. Empty means the working directory.
	Stdout *os.File // Where Run and RunFailOpen send the output. Nil means os.Stdout.
}

func (c Context) env() []string {
	return []string{
		"BUMPKIN_VERSION=" + c.Version,
		"BUMPKIN_PREVIOUS_VERSION=" + c.PreviousVersion,
		"BUMPKIN_TAG=" + c.TagName,
		"BUMPKIN_PREFIX=" + c.Prefix,
		"BUMPKIN_REMOTE=" + c.Remote,
		"BUMPKIN_COMMIT=" + c.CommitHash,
		"BUMPKIN_DRY_RUN=" + strconv.FormatBool(c.DryRun),
		"VERSION=" + c.Version,
		"TAG=" + c.TagName,
	}
}

// shell returns the command that runs a hook, or nil if the hook is blank.
func shell(ctx context.Context, command string, hookCtx Context) *exec.Cmd {
	if strings.TrimSpace(command) == "" {
		return nil
	}
	name, flag := "sh", "-c"
	if runtime.GOOS == "windows" {
		name, flag = "cmd", "/C"
	}
	cmd := exec.CommandContext(ctx, name, flag, command)
	cmd.Dir = hookCtx.Dir
	cmd.Env = append(cmd.Environ(), hookCtx.env()...)
	return cmd
}

func run(ctx context.Context, command string, hookCtx Context) error {
	cmd := shell(ctx, command, hookCtx)
	if cmd == nil {
		return nil
	}
	cmd.Stdout, cmd.Stderr = cmp.Or(hookCtx.Stdout, os.Stdout), os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("hook '%s' failed: %w: %w", command, ErrFailed, err)
	}
	return nil
}

// Run runs commands in order on this process's stdout and stderr, stopping at the first failure.
func Run(ctx context.Context, commands []string, hookCtx Context) error {
	for _, command := range commands {
		if err := run(ctx, command, hookCtx); err != nil {
			return err
		}
	}
	return nil
}

// RunFailOpen runs every command in order and returns a warning for each failure.
func RunFailOpen(ctx context.Context, commands []string, hookCtx Context) (warnings []string) {
	for _, command := range commands {
		if err := run(ctx, command, hookCtx); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	return warnings
}

// OutputLine is one line of hook output, without its newline.
type OutputLine struct {
	Text   string
	Stderr bool
}

// Stream starts a command and returns its output lines and its result. Unlike with Run,
// a cancellation also ends the processes that the command has started.
//
// The result arrives after the last line has been sent, and both channels are then
// closed. The caller must keep receiving lines: a full channel blocks the hook.
func Stream(
	ctx context.Context, command string, hookCtx Context,
) (<-chan OutputLine, <-chan error) {
	lines := make(chan OutputLine, 100)
	done := make(chan error, 1)
	go func() {
		defer close(lines)
		defer close(done)
		done <- stream(shell(ctx, command, hookCtx), lines)
	}()
	return lines, done
}

func stream(cmd *exec.Cmd, lines chan<- OutputLine) error {
	if cmd == nil {
		return nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to create stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("failed to create stderr pipe: %w", err)
	}
	ended := make(chan struct{})
	setGroup(cmd)
	cmd.Cancel = func() error {
		err := kill(cmd)
		// On macOS, a process that is just being started can miss the signal, so repeat it.
		for range 100 {
			select {
			case <-ended:
				_ = kill(cmd)
				return err
			case <-time.After(10 * time.Millisecond):
				_ = kill(cmd)
			}
		}
		// A process that has left the group keeps the output open. Do not wait for it.
		_, _ = stdout.Close(), stderr.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%w: %w", ErrFailed, err)
	}

	var readers sync.WaitGroup
	readers.Go(func() { sendLines(stdout, false, lines) })
	readers.Go(func() { sendLines(stderr, true, lines) })
	readers.Wait()
	close(ended)

	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("%w: %w", ErrFailed, err)
	}
	return nil
}

func sendLines(pipe io.Reader, stderr bool, lines chan<- OutputLine) {
	scanner := bufio.NewScanner(pipe)
	scanner.Split(splitLines)
	for scanner.Scan() {
		lines <- OutputLine{Text: scanner.Text(), Stderr: stderr}
	}
	if err := scanner.Err(); err != nil {
		lines <- OutputLine{Text: fmt.Sprintf("[scanner error: %v]", err), Stderr: true}
	}
}

// splitLines is bufio.ScanLines, but breaks lines that do not fit in the scanner's buffer.
// The scanner would stop at such a line, and a hook blocks when nobody reads its output.
func splitLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	advance, token, err = bufio.ScanLines(data, atEOF)
	if advance == 0 && len(data) >= bufio.MaxScanTokenSize {
		return len(data), data, nil
	}
	return advance, token, err
}
