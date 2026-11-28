package render

import (
	"errors"
	"fmt"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// Exit codes of the mcpx CLI: protocol's (docs/mcpx-protocol.md "Exit codes").
const (
	ExitOK         = protocol.ExitOK
	ExitFailure    = protocol.ExitFailure    // tool isError, or the call failed
	ExitUsage      = protocol.ExitUsage      // usage or invalid arguments
	ExitNeedsLogin = protocol.ExitNeedsLogin // server needs login
	ExitNoSocket   = protocol.ExitNoSocket   // no socket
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

// ExitCode maps an error to the CLI exit code. nil is 0; a wire error
// (*protocol.Error, wrapped or not) exits as its code says
// (protocol.ExitForCode; an unknown code is 1); an unrecognised error is 1.
func ExitCode(err error) int {
	var pe *protocol.Error
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &pe):
		return protocol.ExitForCode(pe.Code)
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
