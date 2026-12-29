package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// The MCP bridge — the whole "give the agent these tools" story is two small
// functions (mcpToolDefs advertises, mcpDispatcher executes), exactly as
// agentkit's demo shows. dun runs it over every server at once.

// mcpToolDefs bridges discovered MCP tools into the OpenAI tool format. The MCP
// InputSchema is already a JSON Schema, so it drops straight into Parameters.
func mcpToolDefs(tools []mcpmgr.MCPTool) []llm.ToolDef {
	out := make([]llm.ToolDef, 0, len(tools))
	for _, t := range tools {
		var td llm.ToolDef
		td.Type = "function"
		td.Function.Name = modelToolName(t)
		td.Function.Description = t.Description
		td.Function.Parameters = t.InputSchema
		out = append(out, td)
	}
	return out
}

// raglitSearchTool is raglit's search tool; docsSearchName is what the model
// calls it.
const (
	raglitSearchTool = "search"
	docsSearchName   = "docs_search"
)

// modelToolName is the name the model calls a tool by. The built-in servers'
// tools keep their own names — prompts, tool docs and policy refer to them.
// Any other server's are "<server>__<tool>": two servers that both have a
// "search" would otherwise collide, and the last one listed would silently
// take every call.
//
// raglit's search (its search role, extension.json) is docs_search: `search`
// is dund's, over this project's code and docs, in every session (USER
// 2026-11-17: "dund default, raglit add-on").
func modelToolName(t mcpmgr.MCPTool) string {
	if t.ServerID == mcpserver.ServerDocs && t.Name == raglitSearchTool {
		return docsSearchName
	}
	if t.ServerID == "" || mcpserver.IsBuiltin(t.ServerID) {
		return t.Name
	}
	name := t.ServerID + "__" + t.Name
	if len(name) > 64 { // the OpenAI limit on a function name
		name = name[:64]
	}
	return name
}

// mcpDispatcher routes a model tool call to the owning MCP server (by tool name).
// Errors meant for the model (unknown tool, bad args, tool failure) are formatted
// INTO the result so the loop stays alive.
//
// regain, when set, is asked about a failed call: retry means the server was
// started again (a shared one the gateway no longer had), and the call is
// made once more; a reply is what the model reads instead of the error (a
// local server that exited, restarted but not called again: the call may
// be what killed it).
func mcpDispatcher(mgr toolCaller, tools []mcpmgr.MCPTool, onCall func(tool string, args map[string]any, result string),
	regain func(ctx context.Context, serverID string, err error) (retry bool, reply string)) agent.ToolDispatcher {
	type route struct{ server, tool string }
	routes := make(map[string]route, len(tools))
	for _, t := range tools {
		routes[modelToolName(t)] = route{t.ServerID, t.Name}
	}
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		r, ok := routes[tc.Function.Name]
		serverID := r.server
		if !ok {
			return llm.TextResult(fmt.Sprintf("ERROR: unknown tool %q", tc.Function.Name)), nil
		}
		var args map[string]any
		if s := strings.TrimSpace(tc.Function.Arguments); s != "" && s != "null" {
			if err := json.Unmarshal([]byte(s), &args); err != nil {
				// Name TRUNCATION explicitly when that is what it is. "bad
				// arguments: unexpected end of JSON input" reads like the model
				// wrote malformed JSON; in practice the far more common cause is
				// the provider cutting the stream mid-write, and the model's
				// correct response is different — retry SMALLER, not "fix your
				// syntax". A valid prefix that simply ends is the signature.
				if isTruncatedJSON(s) {
					return llm.TextResult(fmt.Sprintf("ERROR: malformed json — truncation detected: the arguments "+
						"were cut off after %d characters and this call was NOT executed. "+
						"Retry with a smaller call (split large writes into successive edits).",
						len(s))), nil
				}
				return llm.TextResult(fmt.Sprintf("ERROR: malformed json: %v", err)), nil
			}
		}
		res, err := mgr.CallTool(ctx, serverID, r.tool, args)
		if err != nil && regain != nil {
			switch retry, reply := regain(ctx, serverID, err); {
			case retry:
				res, err = mgr.CallTool(ctx, serverID, r.tool, args)
			case reply != "":
				res, err = reply, nil
			}
		}
		if err != nil {
			res = fmt.Sprintf("ERROR: %v", err)
		}
		if onCall != nil {
			onCall(tc.Function.Name, args, res)
		}
		return llm.TextResult(res), nil
	}
}

// toolCaller calls one server's tool: a manager, or a child's two
// (childCaller).
type toolCaller interface {
	CallTool(ctx context.Context, serverID, toolName string, args map[string]any) (string, error)
}

// childCaller routes a child's call to its own instance or its parent's.
type childCaller struct{ h *Harness }

func (c childCaller) CallTool(ctx context.Context, serverID, toolName string, args map[string]any) (string, error) {
	return c.h.mgrFor(serverID).CallTool(ctx, serverID, toolName, args)
}

// isTruncatedJSON reports whether s looks CUT OFF rather than mis-written: a
// valid prefix that simply ends. json.Decoder distinguishes the two — a
// truncated document yields io.ErrUnexpectedEOF, while genuinely bad syntax
// (a stray comma, an unquoted key) yields a SyntaxError at the offending byte.
//
// The distinction changes the advice given to the model, so it is worth making
// rather than reporting every parse failure identically.
func isTruncatedJSON(s string) bool {
	var v json.RawMessage
	err := json.NewDecoder(strings.NewReader(s)).Decode(&v)
	if err == nil {
		return false // a complete value; whatever failed, it was not truncation
	}
	// Mis-written JSON fails AT a byte with a SyntaxError. Truncated JSON runs
	// out of input: mid-string gives ErrUnexpectedEOF, and ending on a clean
	// token boundary ({"a": or {) gives EOF. Both mean "cut off".
	var se *json.SyntaxError
	if errors.As(err, &se) {
		return false
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF)
}
