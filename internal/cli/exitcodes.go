package cli

import (
	"errors"

	"github.com/benny123tw/bumpkin/internal/hooks"
	"github.com/benny123tw/bumpkin/internal/tui"
)

// Exit codes. The first contract also had 4 for no new commits, but such a release is allowed.
const (
	ExitGeneralError  = 1
	ExitInvalidArgs   = 2
	ExitNotGitRepo    = 3
	ExitUserCancelled = 5
	ExitHookFailed    = 6
)

// ExitError is an error with an exit code.
type ExitError struct {
	Code    int
	Message string
	Err     error // Optional
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *ExitError) Unwrap() error { return e.Err }

func exitCode(err error) int {
	exitErr := (*ExitError)(nil)
	switch {
	case errors.As(err, &exitErr):
		return exitErr.Code
	case errors.Is(err, tui.ErrCancelled):
		return ExitUserCancelled
	case errors.Is(err, hooks.ErrFailed):
		return ExitHookFailed
	}
	return ExitGeneralError
}
