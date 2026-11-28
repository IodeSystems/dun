package render

import (
	"errors"
	"fmt"
)

// Exit codes of the mcpx CLI.
const (
	ExitOK         = 0
	ExitFailure    = 1 // tool isError, or the call failed
	ExitUsage      = 2 // usage or invalid arguments
	ExitNeedsLogin = 3 // server needs login
	ExitNoSocket   = 4 // no daemon socket
)

var (
	ErrUsage      = errors.New("usage")
	ErrNeedsLogin = errors.New("needs login")
	ErrNoSocket   = errors.New("no socket")
	// ErrToolError marks a result with isError set.
	ErrToolError = errors.New("tool error")
)

// Usagef wraps a usage / invalid-argument error (exit 2).
func Usagef(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, a...))
}

// ExitCode maps an error to the CLI exit code. nil is 0; an unrecognised
// error is 1.
func ExitCode(err error) int {
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, ErrUsage):
		return ExitUsage
	case errors.Is(err, ErrNeedsLogin):
		return ExitNeedsLogin
	case errors.Is(err, ErrNoSocket):
		return ExitNoSocket
	default:
		return ExitFailure
	}
}
