package cli

import "errors"

// Exit codes per the CLI contract. Codes 4 (no commits), 5 (cancelled) and 6 (hook
// failed) are documented there but no command returns them.
const (
	ExitGeneralError = 1
	ExitInvalidArgs  = 2
	ExitNotGitRepo   = 3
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
	if exitErr := (*ExitError)(nil); errors.As(err, &exitErr) {
		return exitErr.Code
	}
	return ExitGeneralError
}
