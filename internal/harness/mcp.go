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
// agentkit's demo shows. dun just runs it over THREE servers at once.

// toolDocs supplements a bridged tool's description with an ultra-short,
// example-FIRST cheat sheet. Rationale (from watching real sessions thrash):
// prescription mostly bounces off small models — so we only PRESCRIBE what is
// UNAVAILABLE (a model can't discover the absence of `new`), and let EXAMPLES
// carry everything else. mcpshell's own eval description buries these; the full
// reference is inlined below. We
// fold the essentials into the definition it always sees. Every example here is
// verified to run against mcpshell.
var toolDocs = map[string]string{
	// node_query's own description teaches the grammar; what it cannot teach is
	// which HABIT from another language will bite you. Across 205 recorded calls
	// in real sessions, 39 distinct selectors failed and the spread was lopsided:
	// 25 were a bare file path written where an id belongs, 8 were a grep pattern
	// quoted a second time out of shell reflex. Everything else was a long tail
	// of one. So the four lines below are those two mistakes, pre-empted, plus
	// the shapes that answer most questions. Every example is verified to run.
	// Markdown headings ARE structured nodes — use them to find sections.
	"node_query": "\n\nA BARE PATH IS NOT A SELECTOR — scope by path= instead (no quotes needed):\n" +
		"  path=cmd/dun/tui.go func                // ✓ what's in a file. NOT `cmd/dun/tui.go` (that parses as a type)\n" +
		"  #Start                                  // find by name anywhere; #'harness.go#Start' pins one\n" +
		"  #'harness.go#Start'::in.call > *        // who calls it (::out.call = what it calls)\n" +
		"  #Start::in.call > * path=cmd/dun/main.go  // …only the callers in one file: a bare attr after a space FILTERS\n" +
		"  path=harness.go ::grep('-E Server|Harness')  // text search. ONE quoted arg — no inner \"quotes\", that matches nothing\n" +
		"  func name~=^Start                       // ~= is the regex op; = ^= $= *= are literal\n" +
		"  path=docs/design.md ::grep('dund')     // find a line in a markdown file\n" +
		"  path=docs/design.md > *                 // the heading tree of a markdown file\n" +
		"Attribute brackets are optional: path=a/b.go ≡ [path=a/b.go]. Types are a fixed set (func method type struct file dir import …) — you cannot invent one.\n" +
		"Markdown headings are structured nodes with full hierarchy in the `in` field — use them to navigate docs, plans, and specs.",
	// node_read: the auto-cap hint is useful but doesn't say when to use what.
	"node_read": "\n\nRead a symbol whole with its address (e.g. #'mcp.go#toolDocs'). For files, startLine/lineLimit browses — but the view may be truncated. To get a complete file in one call, use lineLimit=totalLines. For symbols, there is no truncation — you get the full declaration.",
	// node_edit: rename is the right tool for renaming; oldText/newText for snippets.
	"node_edit": "\n\nRENAMING a symbol? Use the rename op — ONE call renames the declaration AND every usage across the WHOLE workspace, atomically. Do NOT rename by hand-editing files one at a time with oldText/newText: that misses usages and leaves the build broken between edits. For snippets, oldText must occur exactly once WITHIN the node — keep it short. Pass the node's whole text to rewrite it entirely.",
	// With host functions, hostEvalDocs replaces it (hostEvalAddendum).
	"eval": "\n\nmcpshell is a JS subset — do the whole task in ONE eval that ENDS in the value:\n" +
		"  let total = [1,2,3].reduce((a,b) => a + b, 0)\n" +
		"  const c = 1; c = 2                              // error: const is enforced (c++ and c += too); a later eval may redeclare it\n" +
		"  total * 2                                       // the LAST expression is the output (console.log is not the result)\n" +
		"  [3,1,2,1] |> unique()                           // dedup; new Set(xs) also works ([...set] for pipes)\n" +
		"A top-level name can't reuse a builtin or command (all, keys, sum, max…): pick another (let total, not let sum).\n" +
		"class/this/new/instanceof, Map/Set and Error subclasses work as in JS. No import, generators, Symbol or Proxy. " +
		"Unlike JS: == and === compare plain objects by structure; Map/Set keys(), values() and entries() return arrays; " +
		"an error mcpshell raises itself is a string in catch. xs.sort(), xs.reverse() and xs.fill(v) mutate xs in place and return it (JS); " +
		"sort(xs), xs |> sort and xs.toSorted() return copies. Dedup, count, sort etc. are pipe commands. " +
		"On a hosted server's namespace, <ns>.help() or <ns>.help(\"cmd\") lists its commands.\n" +
		"eval runs no shell commands (there is no Shell): run git, ls, builds etc. with the exec tool.\n" +
		"`dun` is bound in every eval (reserved): dun.harness, dun.harness_version, dun.model_id, dun.effort, dun.provider.",
}

// mcpToolDefs bridges discovered MCP tools into the OpenAI tool format. The MCP
// InputSchema is already a JSON Schema, so it drops straight into Parameters.
// Descriptions in toolDocs are appended so the model sees the essentials inline.
func mcpToolDefs(tools []mcpmgr.MCPTool) []llm.ToolDef {
	out := make([]llm.ToolDef, 0, len(tools))
	for _, t := range tools {
		var td llm.ToolDef
		td.Type = "function"
		td.Function.Name = modelToolName(t)
		td.Function.Description = t.Description + toolDocs[t.Name]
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
