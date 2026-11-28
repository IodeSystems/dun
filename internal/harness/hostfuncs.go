package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/agent"
	filetools "github.com/iodesystems/agentkit/files"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/update"
	"golang.org/x/mod/semver"
)

// Host functions: built-in tools moved from the tool list into mcpshell's
// eval, where a script calls them as Host.<name>(args) and keeps going
// (mcpshell docs/design.md "Host functions"). DUN_HOST_TOOLS names them
// (Config.HostTools); empty, nothing here runs and the tool list, the
// shell's flags and initialize are as before.
//
// dun declares each function in initialize under
// capabilities.experimental["mcpshell/host"], with the tool's own input
// schema and a short description, and passes --host-functions. Each call
// arrives as the request mcpshell/host/call {name, arguments}; dun runs it
// as a tool call with its own id (host-<run>-N) through the session's whole
// dispatch chain, so events, edits, guards and the ledger see it, and
// answers {output, failed}. A failed command is a value; a call that could
// not run is a JSON-RPC error, which eval throws.
//
// The shell is the root session's, shared by its sub-agents (a child in
// its own tree runs its own): a call is run by the session whose shell
// call is in flight (hostEvals), never by the shell's owner by default.

// shellHostFunctionsMin is the first mcpshell release with --host-functions,
// mcp --limits, --commands and evalRequestId on host calls (v0.17.0). A
// build from main after it (v0.17.1-0.<date>-<hash>, as `go build` stamps
// it) passes; one from before the tag does not.
const shellHostFunctionsMin = "v0.17.0"

const (
	hostFunctionsFlag = "--host-functions"
	hostCapability    = "mcpshell/host"
	hostCallMethod    = "mcpshell/host/call"
)

// hostLimitArgs raise the eval's time limit for a host call that runs a
// build: the default 30 s is short, and exec waits up to execGraceMax.
var hostLimitArgs = []string{"--max-limits", "timeout=20m", "--limits", "timeout=10m"}

// hostable is a built-in tool that can be a host function.
type hostable struct {
	// desc is the function's description in eval's: short, it is in every
	// request.
	desc string
	// def is the tool's definition (its input schema), false when the
	// session does not have the tool.
	def func(h *Harness) (llm.ToolDef, bool)
	// timeoutMs is the function's declared timeout, 0 for none (the
	// eval's time limit).
	timeoutMs int64
}

// hostExecDesc is Host.exec's description.
const hostExecDesc = "Run a shell command (build, test, git, …) in the project dir. Returns {output, failed}: " +
	"stdout and stderr together, failed true on a non-zero exit (shown as [exit: …]). A command still running " +
	"after `timeout` (30s) becomes background job #N; the jobs tool watches it."

// hostables are the tools DUN_HOST_TOOLS may name. agent, recap, eval and
// the like are not, and cannot be: a host call runs inside an eval, inside
// a turn.
var hostables = map[string]hostable{
	"exec": {desc: hostExecDesc, def: func(h *Harness) (llm.ToolDef, bool) {
		if h.cfg.Exec == nil {
			return llm.ToolDef{}, false
		}
		return execToolDef(false, h.cfg.Exec), true
	}},
}

// ParseHostTools reads DUN_HOST_TOOLS, a comma list of tool names: those
// that can be host functions in order, once each, and the rest.
func ParseHostTools(v string) (names, refused []string) {
	for _, n := range strings.Split(v, ",") {
		n = strings.TrimSpace(n)
		switch {
		case n == "" || slices.Contains(names, n):
		case hostables[n].def == nil:
			refused = append(refused, n)
		default:
			names = append(names, n)
		}
	}
	return names, refused
}

// hostFunction is one function declared to mcpshell.
type hostFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	TimeoutMs   int64          `json:"timeoutMs,omitempty"`
}

// hostFunctions are this session's: each configured tool it has.
func (h *Harness) hostFunctions() []hostFunction {
	var out []hostFunction
	for _, n := range h.cfg.HostTools {
		hb, ok := hostables[n]
		if !ok {
			continue
		}
		td, ok := hb.def(h)
		if !ok {
			continue
		}
		schema, _ := td.Function.Parameters.(map[string]any)
		out = append(out, hostFunction{Name: n, Description: hb.desc, InputSchema: schema, TimeoutMs: hb.timeoutMs})
	}
	return out
}

// hostedTools is the set of tool names that are host functions, nil for
// none. It is decided once, at the first build that lists the shell's eval
// (the first shell start): this session's tools that the shell was told
// of. An mcpshell too old for them, at that start, leaves every tool in the
// list. After that it does not change, so the tool list and the prompt stay
// fixed for the prompt cache: a shell that is down or restarted without
// them makes Host calls fail, as any eval fails then.
func (h *Harness) hostedTools(tools []mcpmgr.MCPTool) map[string]bool {
	if len(h.cfg.HostTools) == 0 {
		return nil
	}
	h.hostMu.Lock()
	fixed, set := h.hostFixed, h.hostSet
	h.hostMu.Unlock()
	if fixed {
		return set
	}
	if !slices.ContainsFunc(tools, func(t mcpmgr.MCPTool) bool {
		return t.ServerID == mcpserver.ServerShell && t.Name == "eval"
	}) {
		return nil
	}
	o := h.restartOwner(mcpserver.ServerShell)
	o.hostMu.Lock()
	declared := slices.Clone(o.hostDeclared)
	o.hostMu.Unlock()
	for _, f := range h.hostFunctions() {
		if slices.Contains(declared, f.Name) {
			if set == nil {
				set = map[string]bool{}
			}
			set[f.Name] = true
		}
	}
	h.hostMu.Lock()
	h.hostFixed, h.hostSet = true, set
	h.hostMu.Unlock()
	return set
}

// hostFunctionsVersion reports whether an mcpshell of version v takes
// --host-functions and mcp --limits. Not semver ("(devel)", ""): no.
func hostFunctionsVersion(v string) bool {
	return semver.IsValid(v) && semver.Compare(v, shellHostFunctionsMin) >= 0
}

// hostFunctionsBinary is hostFunctionsVersion for the binary at path. A
// var for tests.
var hostFunctionsBinary = func(path string) bool {
	if p, err := mcpserver.FindCommand(path); err == nil {
		path = p
	}
	o, err := update.OfFile(path)
	return err == nil && hostFunctionsVersion(o.Version)
}

// withHostFunctions is mcpshell's args with --host-functions and the time
// limits, when fns is not empty and the binary at command takes them; the
// functions returned are those to declare (nil: none). Limits the args set
// already are left as they are. commands, when not "", is the session's
// declared commands (DUN_SHELL_COMMANDS), passed as --commands.
func withHostFunctions(s mcpserver.Server, command string, args []string, fns []hostFunction, commands string) ([]string, []hostFunction) {
	if len(fns) == 0 || filepath.Base(s.Command) != "mcpshell" || !hostFunctionsBinary(command) {
		return args, nil
	}
	out := slices.Clone(args)
	if !hasFlag(out, hostFunctionsFlag) {
		out = append(out, hostFunctionsFlag)
	}
	if !hasFlag(out, "--max-limits") && !hasFlag(out, "--limits") {
		out = append(out, hostLimitArgs...)
	}
	if commands != "" {
		out = append(out, "--commands", commands)
	}
	return out, fns
}

// ReadShellCommands reads DUN_SHELL_COMMANDS's file, mcpshell's declared
// commands ({"commands": {…}}; mcpshell docs "Declared commands"), as
// compact JSON: passed inline as --commands, so the set is the one read at
// start for the whole session, whatever the file becomes. mcpshell checks
// the schema when it starts.
func ReadShellCommands(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var v struct {
		Commands map[string]json.RawMessage `json:"commands"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return "", fmt.Errorf("%s: %v", path, err)
	}
	if len(v.Commands) == 0 {
		return "", fmt.Errorf("%s: no commands", path)
	}
	var c bytes.Buffer
	if err := json.Compact(&c, b); err != nil {
		return "", err
	}
	return c.String(), nil
}

// shellCapabilities is what dun declares in initialize to the shell: roots
// when it asks for them, host functions when there are any; nil for
// neither (agentkit sends {}).
func shellCapabilities(roots bool, fns []hostFunction) map[string]any {
	if !roots && len(fns) == 0 {
		return nil
	}
	caps := map[string]any{}
	if roots {
		caps = rootsCapabilities()
	}
	if len(fns) > 0 {
		caps["experimental"] = map[string]any{hostCapability: map[string]any{"functions": fns}}
	}
	return caps
}

// setShellHost records the functions the running shell was told of.
func (h *Harness) setShellHost(fns []hostFunction) {
	names := make([]string, len(fns))
	for i, f := range fns {
		names[i] = f.Name
	}
	h.hostMu.Lock()
	h.hostDeclared = names
	h.hostMu.Unlock()
}

// hostEval is one shell call in flight: the session that made it and its
// ctx, which a host call it makes runs under.
type hostEval struct {
	h   *Harness
	ctx context.Context
}

// hostEvalBegin records a shell call of h's on the harness that runs the
// shell; the func removes it.
func (o *Harness) hostEvalBegin(h *Harness, ctx context.Context) func() {
	ev := &hostEval{h: h, ctx: ctx}
	o.hostMu.Lock()
	o.hostEvals = append(o.hostEvals, ev)
	o.hostMu.Unlock()
	return func() {
		o.hostMu.Lock()
		o.hostEvals = slices.DeleteFunc(o.hostEvals, func(e *hostEval) bool { return e == ev })
		o.hostMu.Unlock()
	}
}

// hostEvalNow is the shell call a host call comes from: the latest in
// flight. Calls from two sessions at once are refused: mcpshell does not
// say which eval asks.
func (o *Harness) hostEvalNow() (*hostEval, error) {
	o.hostMu.Lock()
	defer o.hostMu.Unlock()
	if len(o.hostEvals) == 0 {
		return nil, errors.New("no eval is running")
	}
	last := o.hostEvals[len(o.hostEvals)-1]
	for _, e := range o.hostEvals {
		if e.h != last.h {
			return nil, errors.New("evals of two sessions are running in this shell at once; run the command again when one ends")
		}
	}
	return last, nil
}

// hostRun makes host call ids unique across processes: the edits sidecar
// is keyed by call id, and a resumed session counts from 1 again.
var hostRun = strconv.FormatInt(time.Now().UnixNano(), 36)

// hostCallKey marks a ctx as a host call's.
type hostCallKey struct{}

func isHostCall(ctx context.Context) bool { return ctx.Value(hostCallKey{}) != nil }

// answerHostCall runs one mcpshell/host/call. ctx is the request's (the
// shell's connection).
func (o *Harness) answerHostCall(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &mcpmgr.RequestError{Code: -32602, Message: "bad params: " + err.Error()}
	}
	o.hostMu.Lock()
	declared := slices.Contains(o.hostDeclared, p.Name)
	o.hostMu.Unlock()
	if !declared {
		return nil, &mcpmgr.RequestError{Code: -32602, Message: fmt.Sprintf("Host.%s is not a function dun declared", p.Name)}
	}
	ev, err := o.hostEvalNow()
	if err != nil {
		return nil, err
	}
	disp := ev.h.hostDispatch.Load()
	if disp == nil {
		return nil, fmt.Errorf("Host.%s: the session has no tools yet", p.Name)
	}
	args := string(p.Arguments)
	if args == "" || args == "null" {
		args = "{}"
	}
	tc := llm.ToolCall{ID: fmt.Sprintf("host-%s-%d", hostRun, o.hostSeq.Add(1)), Type: "function"}
	tc.Function.Name, tc.Function.Arguments = p.Name, args

	// Under the eval's ctx (an interrupt of the turn ends it), and ended
	// with the request's: agentkit (v0.43.1) cancels that on mcpshell's
	// notifications/cancelled for this request (its timeoutMs, the eval's
	// time limit, an eval cancel) and when the connection closes.
	reqID, _ := mcpmgr.RequestID(ctx)
	cctx, cancel := context.WithCancel(context.WithValue(ev.ctx, hostCallKey{}, true))
	defer cancel()
	defer context.AfterFunc(ctx, func() {
		log.Printf("dun: host call %s (Host.%s, request %s) cancelled: %v", tc.ID, p.Name, reqID, context.Cause(ctx))
		cancel()
	})()
	if ms := hostables[p.Name].timeoutMs; ms > 0 {
		var c2 context.CancelFunc
		cctx, c2 = context.WithTimeout(cctx, time.Duration(ms)*time.Millisecond)
		defer c2()
	}
	out, err := (*disp)(cctx, tc)
	if err != nil {
		return nil, fmt.Errorf("Host.%s: %v", p.Name, err)
	}
	return map[string]any{"output": out.Text, "failed": ToolFailed(p.Name, out.Text)}, nil
}

// answerOwnServerRequest answers a child's own shell (one in the child's
// tree): host calls only, as dun answered nothing there before.
func (h *Harness) answerOwnServerRequest(ctx context.Context, serverID, method string, params json.RawMessage) (any, error) {
	if method == hostCallMethod && serverID == mcpserver.ServerShell {
		return h.answerHostCall(ctx, params)
	}
	return nil, mcpmgr.ErrMethodNotFound
}

// withHostCalls is the session's dispatch with host functions: a hosted
// tool called as a tool (not from eval) is refused, and every shell call is
// recorded while it runs (hostEvals). Outermost, so the ctx recorded is the
// one the turn gave the call.
func withHostCalls(inner agent.ToolDispatcher, h *Harness, serverOf map[string]string) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if serverOf[tc.Function.Name] == mcpserver.ServerShell {
			defer h.restartOwner(mcpserver.ServerShell).hostEvalBegin(h, ctx)()
		}
		return inner(ctx, tc)
	}
}

// withHostRefuse refuses a hosted tool called as a tool: it is not in the
// tool list. A host call (isHostCall) passes.
func withHostRefuse(inner agent.ToolDispatcher, hosted map[string]bool) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		n := tc.Function.Name
		if hosted[n] && !isHostCall(ctx) {
			return llm.TextResult(fmt.Sprintf("ERROR: %s is not a tool here: call Host.%s({…}) inside eval.", n, n)), nil
		}
		return inner(ctx, tc)
	}
}

// withoutHosted is defs less the hosted tools, in a new slice.
func withoutHosted(defs []llm.ToolDef, hosted map[string]bool) []llm.ToolDef {
	out := make([]llm.ToolDef, 0, len(defs))
	for _, d := range defs {
		if !hosted[d.Function.Name] {
			out = append(out, d)
		}
	}
	return out
}

// hostEvalAddendum is eval's addendum (toolDocs["eval"]) with host
// functions: chaining first (pilot, Qwen 27B with exec hosted: 240
// Host.exec in 255 evals, requests per trial 24.9 to 33.3, and half the eval
// errors were multi-line shell in a command string literal). Not repeated
// from mcpshell's own eval description: data in vars, raw strings (its
// ToolDescription), and Host.exec's first sentence (its Host line; the
// rest of hostExecDesc is only in Host.help()). writeTool is the file
// write tool's name, "" without one. Content through vars, files through
// the write tool: measured on Qwen 27B, plain JSON content 92% byte-exact,
// vars 85%, JS string literals 68%.
func hostEvalAddendum(hosted map[string]bool, writeTool string) string {
	jobs := "the jobs tool"
	if hosted["jobs"] {
		jobs = "Host.jobs"
	}
	write := ""
	if writeTool != "" {
		write = " Write files with " + writeTool + ", not from eval."
	}
	return "\n\nEach eval is a full model request: do dependent steps in ONE eval (run, check, fix, check again), " +
		"never one Host.exec per eval when the next step needs its result. The value is the last expression (console.log is not):\n" +
		"  let t = Host.exec({command: \"go test ./...\"})   // {output, failed}: a failed command is a value, not a throw\n" +
		"  t.failed ? t.output.split(\"\\n\").filter(l => l.includes(\"FAIL\")) : \"ok\"\n" +
		"  let b = Host.exec({command: \"make\"}); b.failed ? b.output : Host.exec({command: \"./app --check\"}).output\n" +
		"A command with quotes, newlines or a heredoc goes in vars (vars {\"cmd\": \"…\"}, then Host.exec({command: cmd})); " +
		"never multi-line shell in a JS string literal.\n" +
		"A command still running after its timeout (default 30s) becomes background job #N: check it with " + jobs + "." + write + "\n" +
		"JS subset: a top-level name can't reuse a builtin or command (all, keys, sum, max…); no import, generators, Symbol or Proxy; " +
		"== compares plain objects by structure; an error mcpshell raises itself is a string in catch; xs.sort() mutates, sort(xs) copies.\n" +
		"`dun` is bound in every eval (reserved): dun.harness, dun.harness_version, dun.model_id, dun.effort, dun.provider."
}

// hostEvalDocs replaces eval's addendum with hostEvalAddendum, when exec is
// hosted; otherwise defs are left as they are.
func hostEvalDocs(defs []llm.ToolDef, hosted map[string]bool, writeTool string) {
	if !hosted["exec"] {
		return
	}
	for i := range defs {
		d := &defs[i].Function
		if base, ok := strings.CutSuffix(d.Description, toolDocs["eval"]); d.Name == "eval" && ok {
			d.Description = base + hostEvalAddendum(hosted, writeTool)
		}
	}
}

// hostWriteTool is the file write tool's name, "" without one.
func hostWriteTool(ft *filetools.Toolset) string {
	if ft == nil || !ft.Handles(ft.Name(filetools.Write)) {
		return ""
	}
	return ft.Name(filetools.Write)
}

// systemFilesFor is systemFiles, naming Host.exec when exec is hosted.
func systemFilesFor(ft *filetools.Toolset, hostExec bool) string {
	s := systemFiles(ft)
	if hostExec {
		s = strings.Replace(s, "in an exec call of their own", "with Host.exec, apart from edits", 1)
	}
	return s
}
