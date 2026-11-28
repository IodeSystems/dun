package harness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
)

func TestParseHostTools(t *testing.T) {
	names, refused := ParseHostTools(" exec, agent,exec,,recap ")
	if !slices.Equal(names, []string{"exec"}) || !slices.Equal(refused, []string{"agent", "recap"}) {
		t.Errorf("names %v refused %v", names, refused)
	}
	if n, r := ParseHostTools(""); n != nil || r != nil {
		t.Errorf("empty: %v %v", n, r)
	}
}

func TestHostFunctionsVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"v0.17.1-0.20261128000000-abcdef123456+dirty": true, // go build on main after v0.17.0
		"v0.17.0": true,
		"v0.16.1-0.20261127045343-dd4e63dec78e+dirty": false, // main before the tag
		"v0.16.0": false,
		"v0.15.1": false,
		"(devel)": false,
		"":        false,
	} {
		if got := hostFunctionsVersion(v); got != want {
			t.Errorf("hostFunctionsVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

func hostExecFns(t *testing.T) []hostFunction {
	t.Helper()
	h := &Harness{cfg: Config{HostTools: []string{"exec"}, Exec: &HostShell{Dir: t.TempDir()}}}
	fns := h.hostFunctions()
	if len(fns) != 1 || fns[0].Name != "exec" || fns[0].InputSchema["required"] == nil {
		t.Fatalf("fns %+v", fns)
	}
	return fns
}

func TestWithHostFunctions(t *testing.T) {
	old := hostFunctionsBinary
	t.Cleanup(func() { hostFunctionsBinary = old })
	hostFunctionsBinary = func(string) bool { return true }
	shell := mcpserver.Server{ID: mcpserver.ServerShell, Command: "mcpshell"}
	base := []string{"mcp", "--files-dir", "/ws"}
	fns := hostExecFns(t)

	got, decl := withHostFunctions(shell, "/bin/mcpshell", base, fns, "")
	want := append(slices.Clone(base), "--host-functions", "--max-limits", "timeout=20m", "--limits", "timeout=10m")
	if !slices.Equal(got, want) || len(decl) != 1 {
		t.Fatalf("on: %v %v", got, decl)
	}
	if len(base) != 3 {
		t.Error("the spec's args were changed")
	}
	// Declared commands, with host functions only.
	got, _ = withHostFunctions(shell, "/bin/mcpshell", base, fns, `{"commands":{"git":{}}}`)
	if !slices.Equal(got[len(got)-2:], []string{"--commands", `{"commands":{"git":{}}}`}) {
		t.Errorf("commands: %v", got)
	}
	// Limits the config sets stay its own.
	got, _ = withHostFunctions(shell, "/bin/mcpshell", []string{"mcp", "--limits", "timeout=1m"}, fns, "")
	if !slices.Equal(got, []string{"mcp", "--limits", "timeout=1m", "--host-functions"}) {
		t.Errorf("own limits: %v", got)
	}
	// Off: the args are the same slice, nothing declared.
	for name, c := range map[string]struct {
		s   mcpserver.Server
		fns []hostFunction
		bin bool
	}{
		"no host tools": {shell, nil, true},
		"old mcpshell":  {shell, fns, false},
		"not mcpshell":  {mcpserver.Server{ID: mcpserver.ServerShell, Command: "othershell"}, fns, true},
	} {
		hostFunctionsBinary = func(string) bool { return c.bin }
		got, decl := withHostFunctions(c.s, "/bin/x", base, c.fns, `{"commands":{}}`)
		if &got[0] != &base[0] || len(got) != len(base) || decl != nil {
			t.Errorf("%s: %v %v", name, got, decl)
		}
	}
}

func TestShellCapabilities(t *testing.T) {
	if c := shellCapabilities(false, nil); c != nil {
		t.Errorf("neither: %v", c)
	}
	if c := shellCapabilities(true, nil); !reflect.DeepEqual(c, rootsCapabilities()) {
		t.Errorf("roots only changed: %v", c)
	}
	fns := hostExecFns(t)
	b, _ := json.Marshal(shellCapabilities(true, fns))
	var got struct {
		Roots        map[string]any `json:"roots"`
		Experimental map[string]struct {
			Functions []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"functions"`
		} `json:"experimental"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	f := got.Experimental[hostCapability].Functions
	if got.Roots["listChanged"] != true || len(f) != 1 || f[0].Name != "exec" || f[0].InputSchema["type"] != "object" || f[0].Description != hostExecDesc {
		t.Errorf("merged: %s", b)
	}
	if strings.Contains(string(b), "timeoutMs") {
		t.Errorf("exec declares no timeout: %s", b)
	}
	if c := shellCapabilities(false, fns); c["roots"] != nil || c["experimental"] == nil {
		t.Errorf("host only: %v", c)
	}
}

// hostTestHarness is a harness whose shell was declared exec, with a
// dispatch that records the call.
func hostTestHarness(t *testing.T, res string) (*Harness, *[]llm.ToolCall) {
	t.Helper()
	h := newNoteHarness(t)
	h.cfg.HostTools = []string{"exec"}
	h.setShellHost([]hostFunction{{Name: "exec"}})
	var calls []llm.ToolCall
	d := agent.ToolDispatcher(func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if !isHostCall(ctx) {
			t.Error("a host call's ctx is not marked")
		}
		calls = append(calls, tc)
		return llm.TextResult(res), nil
	})
	h.hostDispatch.Store(&d)
	return h, &calls
}

func TestAnswerHostCall(t *testing.T) {
	h, calls := hostTestHarness(t, "hi\n")
	ctx := context.Background()
	params := json.RawMessage(`{"name":"exec","arguments":{"command":"echo hi"}}`)

	if _, err := h.answerServerRequest(ctx, mcpserver.ServerShell, hostCallMethod, params); err == nil || !strings.Contains(err.Error(), "no eval") {
		t.Errorf("no eval running: %v", err)
	}
	done := h.hostEvalBegin(h, ctx)
	res, err := h.answerServerRequest(ctx, mcpserver.ServerShell, hostCallMethod, params)
	if err != nil {
		t.Fatal(err)
	}
	if m := res.(map[string]any); m["output"] != "hi\n" || m["failed"] != false {
		t.Errorf("result %v", m)
	}
	if len(*calls) != 1 || (*calls)[0].Function.Name != "exec" || (*calls)[0].Function.Arguments != `{"command":"echo hi"}` || !strings.HasPrefix((*calls)[0].ID, "host-"+hostRun+"-") {
		t.Errorf("calls %+v", *calls)
	}
	// Each call has its own id.
	_, _ = h.answerHostCall(ctx, params)
	if (*calls)[0].ID == (*calls)[1].ID {
		t.Errorf("ids repeat: %s", (*calls)[0].ID)
	}

	// Not declared: refused, and nothing runs.
	for _, name := range []string{"agent", "recap", "eval", "nope"} {
		_, err := h.answerHostCall(ctx, json.RawMessage(`{"name":"`+name+`","arguments":{}}`))
		var re *mcpmgr.RequestError
		if !errors.As(err, &re) || re.Code != -32602 {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(*calls) != 2 {
		t.Errorf("a refused call ran: %d", len(*calls))
	}

	// Evals of two sessions at once: which one asks is unknown.
	other := newNoteHarness(t)
	done2 := h.hostEvalBegin(other, ctx)
	if _, err := h.answerHostCall(ctx, params); err == nil {
		t.Error("two sessions' evals: the call ran")
	}
	done2()
	done()

	// Off: the method is not dun's, as before.
	h.cfg.HostTools = nil
	if _, err := h.answerServerRequest(ctx, mcpserver.ServerShell, hostCallMethod, params); !errors.Is(err, mcpmgr.ErrMethodNotFound) {
		t.Errorf("off: %v", err)
	}
}

// A failed command is a value; the call runs under the eval's ctx, so the
// session that made the eval runs it.
func TestAnswerHostCallFailedIsValue(t *testing.T) {
	h, _ := hostTestHarness(t, "boom\n[exit: status 2]")
	child := newNoteHarness(t)
	ran := false
	d := agent.ToolDispatcher(func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		ran = true
		return llm.TextResult("boom\n[exit: status 2]"), nil
	})
	child.hostDispatch.Store(&d)
	defer h.hostEvalBegin(child, context.Background())()
	res, err := h.answerHostCall(context.Background(), json.RawMessage(`{"name":"exec","arguments":{"command":"false"}}`))
	if err != nil || res.(map[string]any)["failed"] != true {
		t.Fatalf("%v %v", res, err)
	}
	if !ran {
		t.Error("the eval's session did not run the call")
	}
}

func TestWithHostRefuse(t *testing.T) {
	ran := 0
	inner := func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		ran++
		return llm.TextResult("ok"), nil
	}
	d := withHostRefuse(inner, map[string]bool{"exec": true})
	tc := llm.ToolCall{ID: "c1"}
	tc.Function.Name = "exec"
	out, _ := d(context.Background(), tc)
	if ran != 0 || !strings.Contains(out.Text, "Host.exec") {
		t.Errorf("a top-level exec ran: %q", out.Text)
	}
	if out, _ = d(context.WithValue(context.Background(), hostCallKey{}, true), tc); out.Text != "ok" {
		t.Errorf("a host call was refused: %q", out.Text)
	}
	tc.Function.Name = "file_read"
	if out, _ = d(context.Background(), tc); out.Text != "ok" {
		t.Errorf("another tool was refused: %q", out.Text)
	}
}

// A host call inside an eval has its own tool events, and neither call's
// shown result, sub-agent or edits land on the other's.
func TestToolEventsNested(t *testing.T) {
	h := newNoteHarness(t)
	ends := map[string]ToolEnd{}
	var order []string
	h.cfg.OnToolStart = func(s ToolStart) { order = append(order, "start "+s.CallID) }
	h.cfg.OnToolEnd = func(e ToolEnd) { order = append(order, "end "+e.CallID); ends[e.CallID] = e }
	execD := withToolEvents(func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		h.toolCur.report("exec", "exec shown")
		h.toolCur.noteEdits(tc.ID, []FileEdit{{Path: "a.go"}})
		return llm.TextResult("exec raw"), nil
	}, h)
	evalD := withToolEvents(func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		h.toolCur.report("eval", "eval early") // before the host call
		host := llm.ToolCall{ID: "host-1"}
		host.Function.Name = "exec"
		_, _ = execD(ctx, host)
		return llm.TextResult("eval raw"), nil
	}, h)
	tc := llm.ToolCall{ID: "c1"}
	tc.Function.Name = "eval"
	_, _ = evalD(context.Background(), tc)

	if strings.Join(order, ",") != "start c1,start host-1,end host-1,end c1" {
		t.Fatalf("order %v", order)
	}
	if e := ends["host-1"]; e.Result != "exec shown" || len(e.Edits) != 1 {
		t.Errorf("host call end %+v", e)
	}
	if e := ends["c1"]; e.Result != "eval early" || len(e.Edits) != 0 {
		t.Errorf("eval end %+v", e)
	}

	// The eval reports while the host call is still open (it ran past
	// mcpshell's wait): the report is the eval's, by its tool.
	fe := h.toolCur.begin("c2", "eval")
	fx := h.toolCur.begin("host-2", "exec")
	h.toolCur.report("eval", "eval late")
	h.toolCur.noteAgent("c2", 3)
	if x := h.toolCur.end(fx); x.has || x.agent != 0 {
		t.Errorf("host frame took the eval's notes: %+v", x)
	}
	if e := h.toolCur.end(fe); e.reported != "eval late" || e.agent != 3 {
		t.Errorf("eval frame %+v", e)
	}
	if len(h.toolCur.frames) != 0 {
		t.Errorf("frames left: %d", len(h.toolCur.frames))
	}

	// A host call outlives its eval, and the next eval starts: the host
	// call's notes stay its own, and a note that matches no open call is
	// dropped, not put on the next eval's frame.
	fx = h.toolCur.begin("host-3", "exec")
	fe = h.toolCur.begin("c3", "eval")
	h.toolCur.report("exec", "late exec")
	h.toolCur.noteEdits("host-3", []FileEdit{{Path: "b.go"}})
	h.toolCur.report("file_read", "stray")
	h.toolCur.noteEdits("gone", []FileEdit{{Path: "c.go"}})
	if e := h.toolCur.end(fe); e.has || len(e.edits) != 0 {
		t.Errorf("the next eval took another call's notes: %+v", e)
	}
	if x := h.toolCur.end(fx); x.reported != "late exec" || len(x.edits) != 1 {
		t.Errorf("host frame %+v", x)
	}
	// One call open: its notes are its own, whatever name the reporter uses.
	f1 := h.toolCur.begin("c4", "read_saved")
	h.toolCur.report("recap", "shown")
	if e := h.toolCur.end(f1); e.reported != "shown" {
		t.Errorf("single frame %+v", e)
	}
}

// The hosted set is decided at the first shell start and kept: a restart
// without host functions, or a shell that is down, changes no tool list.
func TestHostedToolsFixedAtFirstStart(t *testing.T) {
	eval := []mcpmgr.MCPTool{{Name: "eval", ServerID: mcpserver.ServerShell}}
	h := newNoteHarness(t)
	h.cfg.HostTools, h.cfg.Exec = []string{"exec"}, &HostShell{Dir: t.TempDir()}
	if got := h.hostedTools(nil); got != nil || h.hostFixed {
		t.Fatalf("before the shell starts: %v fixed=%v", got, h.hostFixed)
	}
	h.setShellHost([]hostFunction{{Name: "exec"}})
	if got := h.hostedTools(eval); !got["exec"] {
		t.Fatalf("first start: %v", got)
	}
	h.setShellHost(nil) // restarted with an mcpshell too old
	if got := h.hostedTools(nil); !got["exec"] {
		t.Errorf("down: %v", got)
	}
	if got := h.hostedTools(eval); !got["exec"] {
		t.Errorf("restarted: %v", got)
	}

	// First start too old: exec stays a tool, also after a later start
	// that has host functions.
	o := newNoteHarness(t)
	o.cfg.HostTools, o.cfg.Exec = []string{"exec"}, &HostShell{Dir: t.TempDir()}
	if got := o.hostedTools(eval); got != nil {
		t.Fatalf("old first start: %v", got)
	}
	o.setShellHost([]hostFunction{{Name: "exec"}})
	if got := o.hostedTools(eval); got != nil {
		t.Errorf("later start changed the set: %v", got)
	}
}

// A queued note is not lifted into a host call's result (a script value):
// it waits for the eval's.
func TestHostCallKeepsQueue(t *testing.T) {
	h := newNoteHarness(t)
	inner := func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		h.Notify("job #1 finished")
		return llm.TextResult("out"), nil
	}
	out, _ := withLiftedQueue(inner, h)(context.WithValue(context.Background(), hostCallKey{}, true), llm.ToolCall{})
	if out.Text != "out" {
		t.Errorf("lifted into a host result: %q", out.Text)
	}
	out, _ = withLiftedQueue(func(context.Context, llm.ToolCall) (llm.ToolResult, error) {
		return llm.TextResult("eval"), nil
	}, h)(context.Background(), llm.ToolCall{})
	if !strings.Contains(out.Text, "job #1 finished") {
		t.Errorf("not lifted into the eval's: %q", out.Text)
	}
}

func TestHostEvalDocs(t *testing.T) {
	// The default addendum is pinned: host functions must not change it
	// (sha256 of the agentkit-0.43 text, 1342 bytes).
	sum := sha256.Sum256([]byte(toolDocs["eval"]))
	if got := hex.EncodeToString(sum[:]); got != "c67f9dd30327088317ebc5b5b7316d78434330e93651947f6e8cce2db50c5655" || len(toolDocs["eval"]) != 1342 {
		t.Errorf("eval's default addendum changed: %d bytes, sha256 %s", len(toolDocs["eval"]), got)
	}
	defs := mcpToolDefs([]mcpmgr.MCPTool{{Name: "eval", ServerID: mcpserver.ServerShell, Description: "x"}})
	hostEvalDocs(defs, nil, "file_write")
	if defs[0].Function.Description != "x"+toolDocs["eval"] {
		t.Error("off: changed")
	}
	hostEvalDocs(defs, map[string]bool{"exec": true}, "file_write")
	d := defs[0].Function.Description
	if !strings.HasPrefix(d, "x\n\n") || strings.Contains(d, "exec tool") || !strings.Contains(d, "{output, failed}") ||
		!strings.Contains(d, "the jobs tool") || !strings.Contains(d, "Write files with file_write") || strings.Contains(d, "double-escaping") {
		t.Errorf("on: %s", d)
	}
	if n := len(hostEvalAddendum(map[string]bool{"exec": true}, "file_write")); n > 1200 {
		t.Errorf("host addendum %d bytes, over 1200", n)
	}
	for _, want := range []string{"ONE eval", "never one Host.exec per eval", "Host.exec({command: cmd})", "multi-line shell"} {
		if !strings.Contains(d, want) {
			t.Errorf("on: no %q", want)
		}
	}
	if a := hostEvalAddendum(map[string]bool{"exec": true, "jobs": true}, ""); !strings.Contains(a, "Host.jobs") || strings.Contains(a, "Write files") {
		t.Errorf("jobs hosted, no write tool: %s", a)
	}
	if !strings.Contains(recapToolDef(true).Function.Parameters.(map[string]any)["properties"].(map[string]any)["keep"].(map[string]any)["description"].(string), "Host.exec") {
		t.Error("recap's keep does not name Host.exec")
	}
	if !strings.Contains(systemHostExecDir(nil), "Each Host.exec starts") || !strings.Contains(systemExecDir(nil), "Each exec starts") {
		t.Error("exec dir rule")
	}
}

// hostShellBin is an mcpshell with host functions: $DUN_TEST_MCPSHELL, or
// the PATH's when new enough.
func hostShellBin(t *testing.T) string {
	t.Helper()
	p := os.Getenv("DUN_TEST_MCPSHELL")
	if p == "" {
		p, _ = exec.LookPath("mcpshell")
	}
	if p == "" || !hostFunctionsBinary(p) {
		t.Skip("no mcpshell with host functions (v0.17.0+): set DUN_TEST_MCPSHELL")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

var eventsMu sync.Mutex

func lockedCopy(events *[]string) []string {
	eventsMu.Lock()
	defer eventsMu.Unlock()
	return slices.Clone(*events)
}

func shellOn(t *testing.T, hostTools []string, events *[]string, commands ...string) *Harness {
	t.Helper()
	t.Setenv(mcpserver.ToolEnv("mcpshell"), hostShellBin(t))
	dir := t.TempDir()
	cfg := Config{
		Workspace:     dir,
		Exec:          &HostShell{Dir: dir},
		HostTools:     hostTools,
		ShellCommands: strings.Join(commands, ""),
		Servers:       []mcpserver.Server{{ID: mcpserver.ServerShell, Command: "mcpshell", Args: []string{"mcp", "--files-dir", dir}, Timeout: 30}},
	}
	if events != nil {
		cfg.OnToolStart = func(s ToolStart) { eventsMu.Lock(); *events = append(*events, "start "+s.Tool); eventsMu.Unlock() }
		cfg.OnToolEnd = func(e ToolEnd) { eventsMu.Lock(); *events = append(*events, "end "+e.Tool); eventsMu.Unlock() }
	}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	if err := h.StartServer(context.Background(), mcpserver.ServerShell); err != nil {
		t.Fatal(err)
	}
	return h
}

func toolListed(h *Harness, name string) bool {
	return slices.ContainsFunc(h.Session.Tools, func(d llm.ToolDef) bool { return d.Function.Name == name })
}

func evalCall(t *testing.T, h *Harness, code string) string {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"code": code})
	tc := llm.ToolCall{ID: "e1", Type: "function"}
	tc.Function.Name, tc.Function.Arguments = "eval", string(b)
	out, err := h.Session.Dispatch(context.Background(), tc)
	if err != nil {
		t.Fatal(err)
	}
	return out.Text
}

// End to end with a real mcpshell: Host.exec runs a command through dun.
func TestHostExecEndToEnd(t *testing.T) {
	var events []string
	h := shellOn(t, []string{"exec"}, &events)
	if toolListed(h, "exec") || !toolListed(h, "eval") {
		t.Fatalf("tools: %v", *h.toolNames.Load())
	}
	if !strings.Contains(h.Session.System, "Each Host.exec starts") {
		t.Error("system prompt names exec, not Host.exec")
	}
	out := evalCall(t, h, `let r = Host.exec({command: "echo hi"}); r.output.trim() + "|" + r.failed`)
	if !strings.Contains(out, "hi|false") {
		t.Errorf("eval: %s", out)
	}
	// The host call's events are inside the eval's.
	if got := strings.Join(lockedCopy(&events), ","); got != "start eval,start exec,end exec,end eval" {
		t.Errorf("events %s", got)
	}
	out = evalCall(t, h, `let f = Host.exec({command: "exit 3"}); f.failed`)
	if !strings.Contains(out, "true") {
		t.Errorf("failed command: %s", out)
	}
	// The addendum's two examples run as written (commands swapped).
	out = evalCall(t, h, `let t = Host.exec({command: "echo '--- FAIL: TestX'; exit 1"})
t.failed ? t.output.split("\n").filter(l => l.includes("FAIL")) : "ok"`)
	if !strings.Contains(out, "--- FAIL: TestX") {
		t.Errorf("example 1: %s", out)
	}
	out = evalCall(t, h, `let b = Host.exec({command: "true"}); b.failed ? b.output : Host.exec({command: "echo checked"}).output`)
	if !strings.Contains(out, "checked") {
		t.Errorf("example 2: %s", out)
	}
	if d := h.Session.Tools[slices.IndexFunc(h.Session.Tools, func(d llm.ToolDef) bool { return d.Function.Name == "eval" })].Function.Description; !strings.Contains(d, "{output, failed}") {
		t.Errorf("eval description lacks the host addendum: %s", d)
	}
	// A multi-line command with quotes, in vars, as the addendum says.
	vb, _ := json.Marshal(map[string]any{"code": `Host.exec({command: cmd}).output`,
		"vars": `{"cmd": "cat <<'EOF'\nsay \"hi\"\nEOF"}`})
	vc := llm.ToolCall{ID: "e3", Type: "function"}
	vc.Function.Name, vc.Function.Arguments = "eval", string(vb)
	if res, err := h.Session.Dispatch(context.Background(), vc); err != nil || !strings.Contains(res.Text, `say \"hi\"`) && !strings.Contains(res.Text, `say "hi"`) {
		t.Errorf("command in vars: %v %s", err, res.Text)
	}
	// A shell restart keeps the tool list; Host.exec works again after it.
	if err := h.StopServer(mcpserver.ServerShell); err != nil {
		t.Fatal(err)
	}
	if toolListed(h, "exec") {
		t.Error("exec back in the tool list while the shell is down")
	}
	if err := h.StartServer(context.Background(), mcpserver.ServerShell); err != nil {
		t.Fatal(err)
	}
	if toolListed(h, "exec") {
		t.Error("exec back in the tool list after a restart")
	}
	if out := evalCall(t, h, `Host.exec({command: "echo again"}).output`); !strings.Contains(out, "again") {
		t.Errorf("after restart: %s", out)
	}
	// Called as a tool: refused.
	tc := llm.ToolCall{ID: "x1", Type: "function"}
	tc.Function.Name, tc.Function.Arguments = "exec", `{"command":"echo no"}`
	res, _ := h.Session.Dispatch(context.Background(), tc)
	if !strings.Contains(res.Text, "Host.exec") {
		t.Errorf("top-level exec: %s", res.Text)
	}
}

// Off with the same mcpshell: exec is a tool, eval has no Host.
func TestHostExecOffEndToEnd(t *testing.T) {
	h := shellOn(t, nil, nil)
	if !toolListed(h, "exec") || !strings.Contains(h.Session.System, "Each exec starts") {
		t.Fatal("off: exec is not a tool")
	}
	if out := evalCall(t, h, `typeof Host`); strings.Contains(out, "object") {
		t.Errorf("off: Host defined: %s", out)
	}
}

// The request's ctx ending (agentkit cancels it on mcpshell's
// notifications/cancelled) ends the dispatched call's.
func TestAnswerHostCallCancelReachesDispatch(t *testing.T) {
	h, _ := hostTestHarness(t, "")
	started := make(chan struct{})
	d := agent.ToolDispatcher(func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		close(started)
		<-ctx.Done()
		return llm.TextResult("cut"), nil
	})
	h.hostDispatch.Store(&d)
	defer h.hostEvalBegin(h, context.Background())()
	req, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	done := make(chan struct{})
	go func() {
		_, _ = h.answerHostCall(req, json.RawMessage(`{"name":"exec","arguments":{"command":"sleep 9"}}`))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the dispatched call did not end with the request")
	}
}

// End to end: mcpshell's eval time limit cancels the host call, and dun's
// exec stops waiting for it (it becomes a background job) at once.
func TestHostExecCancelledEndToEnd(t *testing.T) {
	var events []string
	h := shellOn(t, []string{"exec"}, &events)
	b, _ := json.Marshal(map[string]any{"code": `Host.exec({command: "sleep 20", timeout: 60})`, "limits": map[string]any{"timeout": 1500}})
	tc := llm.ToolCall{ID: "e2", Type: "function"}
	tc.Function.Name, tc.Function.Arguments = "eval", string(b)
	t0 := time.Now()
	out, err := h.Session.Dispatch(context.Background(), tc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.Text, "time limit") {
		t.Errorf("eval: %s", out.Text)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(lockedCopy(&events), "end exec") && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if !slices.Contains(lockedCopy(&events), "end exec") || time.Since(t0) > 10*time.Second {
		t.Errorf("the host call did not end on the cancel: %v after %s", lockedCopy(&events), time.Since(t0))
	}
}

// The starter commands file (examples/harbor/commands.json) is one
// mcpshell v0.17.0 takes, its namespaces are in eval's description, and a
// call runs without a shell.
func TestShellCommandsEndToEnd(t *testing.T) {
	c, err := ReadShellCommands(filepath.Join("..", "..", "examples", "harbor", "commands.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	h := shellOn(t, []string{"exec"}, nil, c)
	d := h.Session.Tools[slices.IndexFunc(h.Session.Tools, func(d llm.ToolDef) bool { return d.Function.Name == "eval" })].Function.Description
	for _, ns := range []string{"git", "python", "pytest", "make", "go", "cargo", "npm"} {
		if !strings.Contains(d, ns+".") {
			t.Errorf("eval description lacks %s: %s", ns, d)
		}
	}
	out := evalCall(t, h, `Host.exec({command: "git init -q . && touch a.txt"}); let s = git.status(); s.exit + "|" + s.stdout.trim()`)
	if !strings.Contains(out, "0|?? a.txt") {
		t.Errorf("git.status: %s", out)
	}
	if _, err := ReadShellCommands(filepath.Join(t.TempDir(), "none.json")); err == nil {
		t.Error("a missing file read")
	}
}
