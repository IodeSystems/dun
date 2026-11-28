// Package protocol is the mcpx wire protocol v1 (docs/mcpx-protocol.md):
// the mcp.* methods a client (dunctl mcp, dun mcp, the Python and JS
// runtimes) sends over a ctl socket, their params and results, the error
// codes and the exit code each one maps to, and the tools hash.
//
// The envelope is internal/ctl's; Request, Reply and Error here are a copy
// of it with the mcpx additions (Error.Code, Error.Data), so that a client
// can import this package alone. It imports nothing of dun's.
package protocol

import "encoding/json"

// Version is the envelope version a v1 server puts in every reply ("v").
// Additive changes keep it; a change that breaks a v1 client raises it.
const Version = 1

// The methods.
const (
	MethodServers  = "mcp.servers"
	MethodTools    = "mcp.tools"
	MethodBindings = "mcp.bindings"
	MethodCall     = "mcp.call"
)

// Methods is every method, in the order the spec gives them.
var Methods = []string{MethodServers, MethodTools, MethodBindings, MethodCall}

// MethodScope edits the session's own server switches (docs "mcp.scope"):
// a session socket's, for the command lines (`dun mcp add|remove|enable|
// disable --session`), not the runtimes; not in Methods.
const MethodScope = "mcp.scope"

// Request is one call: one JSON line, one per connection.
type Request struct {
	ID      int64           `json:"id"`
	Method  string          `json:"method"`
	Token   string          `json:"token"`
	Session string          `json:"session,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	// TimeoutMS is how long the client waits; the server ends the handler
	// then, capped by the method's maximum. 0: the method's default.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// Reply is a request's answer: Result, or Error.
type Reply struct {
	V      int             `json:"v"`
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error is a refused or failed call. Code is one of the Code* constants;
// a client that does not know a code treats it as CodeInternal.
type Error struct {
	Message string          `json:"message"`
	Code    string          `json:"code,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// Error codes.
const (
	CodeBadRequest    = "bad_request"    // malformed params, unknown method, unsupported version
	CodeNotAllowed    = "not_allowed"    // the token, the session or the role refuses the call
	CodeUnknownServer = "unknown_server" // no server with that id for this caller
	CodeUnknownTool   = "unknown_tool"   // the server has no tool with that name
	CodeToolOff       = "tool_off"       // the tool, or its whole server, is switched off for the caller
	CodeInvalidArgs   = "invalid_args"   // args do not match the tool's inputSchema
	CodeStale         = "stale"          // hash is old and args do not match the current schema
	CodeNeedsLogin    = "needs_login"    // the server needs the person to log in
	CodeUnavailable   = "unavailable"    // the server is not running and could not be started
	CodeUpstream      = "upstream"       // the MCP server answered with a JSON-RPC error
	CodeTimeout       = "timeout"        // the call's deadline passed
	CodeTooLarge      = "too_large"      // the reply would be over the reply limit
	CodeInternal      = "internal"       // anything else
)

// Codes is every error code.
var Codes = []string{CodeBadRequest, CodeNotAllowed, CodeUnknownServer, CodeUnknownTool,
	CodeToolOff, CodeInvalidArgs, CodeStale, CodeNeedsLogin, CodeUnavailable, CodeUpstream,
	CodeTimeout, CodeTooLarge, CodeInternal}

// Exit codes of every mcpx command line (dunctl mcp, dun mcp).
const (
	ExitOK         = 0 // a result with is_error false
	ExitFailure    = 1 // is_error true, or a failed call
	ExitUsage      = 2 // usage, or args the schema refuses
	ExitNeedsLogin = 3 // the server needs the person to log in
	ExitNoSocket   = 4 // no socket to call (client side only: never on the wire)
)

// ExitForCode is the exit code for an error code.
func ExitForCode(code string) int {
	switch code {
	case CodeBadRequest, CodeUnknownServer, CodeUnknownTool, CodeInvalidArgs, CodeStale:
		return ExitUsage
	case CodeNeedsLogin:
		return ExitNeedsLogin
	}
	return ExitFailure
}

// ExitFor is the exit code a command line returns for rep, the reply to a
// call of method.
func ExitFor(method string, rep Reply) int {
	if rep.Error != nil {
		return ExitForCode(rep.Error.Code)
	}
	if method == MethodCall {
		var r struct {
			IsError bool `json:"is_error"`
		}
		if json.Unmarshal(rep.Result, &r) != nil {
			return ExitFailure
		}
		if r.IsError {
			return ExitFailure
		}
	}
	return ExitOK
}
