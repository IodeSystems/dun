package dund

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/vclock"
)

// fakeMCPEnv makes the test binary a stdio MCP server (TestMain).
const fakeMCPEnv = "DUND_FAKE_MCP"

// fakeStdioMCP serves tools on stdin/stdout, one JSON-RPC message a line:
// echo (text in, text out), img (a 1-pixel PNG), typed (structuredContent,
// outputSchema), fail (isError), bad (a -32602 error), change (adds the
// tool "added" and sends tools/list_changed) and pid (the process id, and
// how many tools/list it answered: "<pid> <lists>").
func fakeStdioMCP() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<24)
	out := json.NewEncoder(os.Stdout)
	changed := false // "change" adds the tool "added" and says list_changed
	lists := 0       // tools/list answered
	for in.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		rep := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
		switch msg.Method {
		case "initialize":
			rep["result"] = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "fake", "version": "1"}}
		case "tools/list":
			lists++
			text := map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []string{"text"}}
			open := map[string]any{"type": "object"}
			rep["result"] = map[string]any{"tools": []map[string]any{
				{"name": "echo", "description": "say it back", "inputSchema": text},
				{"name": "img", "description": "a picture", "inputSchema": open},
				{"name": "typed", "description": "structured", "inputSchema": open,
					"outputSchema": map[string]any{"type": "object", "properties": map[string]any{"n": map[string]any{"type": "integer"}}}},
				{"name": "fail", "description": "fails", "inputSchema": open},
				{"name": "bad", "description": "refuses", "inputSchema": open},
				{"name": "change", "description": "changes the tool list", "inputSchema": open},
				{"name": "pid", "description": "the process id", "inputSchema": open},
			}}
			if changed {
				tools := rep["result"].(map[string]any)["tools"].([]map[string]any)
				rep["result"].(map[string]any)["tools"] = append(tools, map[string]any{"name": "added", "description": "joined later", "inputSchema": open})
			}
		case "tools/call":
			switch msg.Params.Name {
			case "echo":
				t, _ := msg.Params.Arguments["text"].(string)
				rep["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": "echo: " + t}}}
			case "img":
				rep["result"] = map[string]any{"content": []map[string]any{{"type": "image", "mimeType": "image/png",
					"data": "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="}}}
			case "typed":
				rep["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": `{"n":3}`}}, "structuredContent": map[string]any{"n": 3}}
			case "fail":
				rep["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": "it broke"}}, "isError": true}
			case "change":
				changed = true
				rep["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": "changed"}}}
			case "pid", "added":
				rep["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": strconv.Itoa(os.Getpid()) + " " + strconv.Itoa(lists)}}}
			default:
				rep["error"] = map[string]any{"code": -32602, "message": "bad arguments"}
			}
		default:
			rep["error"] = map[string]any{"code": -32601, "message": "no " + msg.Method}
		}
		_ = out.Encode(rep)
		if msg.Params.Name == "change" {
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "notifications/tools/list_changed"})
		}
	}
}

// mcpSockEnv is a dund with an mcp socket over a DUN_HOME whose mcp.json
// has servers: fake (on), sleepy (off), sso (OAuth, never logged in).
type mcpSockEnv struct {
	svc   *Service
	sock  *MCPSocket
	token string
	home  string
}

func newMCPSock(t *testing.T) *mcpSockEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	on, off := true, false
	cfg := map[string]any{"servers": []map[string]any{
		{"id": "fake", "command": os.Args[0], "env": []string{fakeMCPEnv + "=1"}, "autostart": on, "description": "Fake tools for the socket."},
		{"id": "sleepy", "command": os.Args[0], "env": []string{fakeMCPEnv + "=1"}, "autostart": off},
		{"id": "sso", "url": "http://127.0.0.1:9/mcp", "oauth": map[string]any{"client_id": "x"}, "autostart": on},
	}}
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "dund")
	svc, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	m, err := svc.ServeMCP(filepath.Join(home, "mcp.sock"), home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	tok, err := os.ReadFile(MCPTokenFile(dir))
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(MCPTokenFile(dir)); st.Mode().Perm() != 0o600 {
		t.Errorf("token file %v", st.Mode())
	}
	return &mcpSockEnv{svc: svc, sock: m, token: strings.TrimSpace(string(tok)), home: home}
}

func (e *mcpSockEnv) call(t *testing.T, method string, params any) protocol.Reply {
	t.Helper()
	p, _ := json.Marshal(params)
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	rep, err := ctl.Call(ctx, e.sock.Path(), ctl.Request{ID: 1, Method: method, Token: e.token, Params: p})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(rep)
	var pr protocol.Reply
	if err := json.Unmarshal(b, &pr); err != nil {
		t.Fatal(err)
	}
	if pr.V != protocol.Version {
		t.Errorf("v %d", pr.V)
	}
	return pr
}

func code(r protocol.Reply) string {
	if r.Error == nil {
		return ""
	}
	return r.Error.Code
}

func TestMCPSocket_Token(t *testing.T) {
	e := newMCPSock(t)
	if st, err := os.Stat(e.sock.Path()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("socket %v %v", st, err)
	}
	for _, tok := range []string{"", "nope", apiTokenPrefix + "nope"} {
		rep, err := ctl.Call(context.Background(), e.sock.Path(), ctl.Request{Method: protocol.MethodServers, Token: tok})
		if err != nil || rep.Error == nil || rep.Error.Code != ctl.CodeNotAllowed {
			t.Errorf("token %q: %v %+v", tok, err, rep.Error)
		}
	}
	if r := e.call(t, protocol.MethodServers, nil); r.Error != nil {
		t.Fatalf("%+v", r.Error)
	}
	// A revoked token is refused at once; the next dund makes a new one.
	if err := RevokeAPIToken(e.svc.dir, MCPTokenName); err != nil {
		t.Fatal(err)
	}
	if r := e.call(t, protocol.MethodServers, nil); code(r) != ctl.CodeNotAllowed {
		t.Errorf("revoked: %+v", r.Error)
	}
	tok, err := EnsureMCPToken(e.svc.dir)
	if err != nil || tok == e.token || !e.svc.CheckAPIToken(tok) {
		t.Errorf("EnsureMCPToken: %v %v", tok == e.token, err)
	}
	if again, _ := EnsureMCPToken(e.svc.dir); again != tok {
		t.Error("a live token is replaced")
	}
}

// A peer of another uid is refused before its request is read.
func TestMCPSocket_PeerUID(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("unix", filepath.Join(dir, "p.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// The peer stays connected until the checks are done (a unix dial is
	// queued for Accept: it needs no goroutine).
	peer, err := net.Dial("unix", filepath.Join(dir, "p.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := checkPeerUID(c, uint32(os.Getuid())); err != nil {
		t.Errorf("own uid refused: %v", err)
	}
	if err := checkPeerUID(c, uint32(os.Getuid())+1); err == nil {
		t.Error("another uid taken")
	}
}

func TestMCPSocket_ServersToolsCall(t *testing.T) {
	e := newMCPSock(t)
	var sr protocol.ServersResult
	r := e.call(t, protocol.MethodServers, protocol.ServersParams{})
	if r.Error != nil || json.Unmarshal(r.Result, &sr) != nil {
		t.Fatalf("%+v", r.Error)
	}
	state := map[string]protocol.Server{}
	for _, s := range sr.Servers {
		state[s.ID] = s
	}
	if len(sr.Servers) != 3 || state["fake"].State != protocol.StateStopped || state["sleepy"].State != protocol.StateOff ||
		state["sso"].Auth.State != protocol.AuthNeedsLogin || state["fake"].Auth.State != protocol.AuthNone {
		t.Fatalf("servers %+v", sr.Servers)
	}

	var tr protocol.ToolsResult
	r = e.call(t, protocol.MethodTools, protocol.ToolsParams{Server: "fake"})
	if r.Error != nil || json.Unmarshal(r.Result, &tr) != nil {
		t.Fatalf("%+v", r.Error)
	}
	if len(tr.Tools) != 7 || tr.Tools[0].Name != "bad" || tr.ToolsHash == "" || tr.Tools[0].Hash == "" {
		t.Fatalf("tools %+v", tr)
	}
	var echoHash string
	for _, tl := range tr.Tools {
		if tl.Name == "echo" {
			echoHash = tl.Hash
		}
		if tl.Name == "typed" && len(tl.OutputSchema) == 0 {
			t.Error("typed: no output schema")
		}
	}

	// Two calls, one upstream: the start is the gateway's, kept after a call.
	for i := 0; i < 2; i++ {
		var cr protocol.CallResult
		r = e.call(t, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "echo", Args: json.RawMessage(`{"text":"hi"}`), Hash: echoHash})
		if r.Error != nil || json.Unmarshal(r.Result, &cr) != nil {
			t.Fatalf("%+v", r.Error)
		}
		if len(cr.Content) != 1 || cr.Content[0].Text != "echo: hi" || cr.IsError || cr.Stale || cr.Hash != echoHash {
			t.Fatalf("call %+v", cr)
		}
	}
	if n := e.svc.gateway().Starts(); n != 1 {
		t.Errorf("%d upstream starts for two calls", n)
	}
	r = e.call(t, protocol.MethodServers, protocol.ServersParams{})
	_ = json.Unmarshal(r.Result, &sr)
	for _, s := range sr.Servers {
		if s.ID == "fake" && (s.State != protocol.StateRunning || s.Tools != 7 || s.ToolsHash != tr.ToolsHash) {
			t.Errorf("after the calls: %+v", s)
		}
	}

	// isError is a result; structuredContent passes through.
	var cr protocol.CallResult
	r = e.call(t, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "fail"})
	if r.Error != nil || json.Unmarshal(r.Result, &cr) != nil || !cr.IsError || protocol.ExitFor(protocol.MethodCall, r) != 1 {
		t.Errorf("fail: %+v %+v", r.Error, cr)
	}
	r = e.call(t, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "typed"})
	cr = protocol.CallResult{}
	if r.Error != nil || json.Unmarshal(r.Result, &cr) != nil || string(cr.Structured) != `{"n":3}` {
		t.Errorf("typed: %+v %s", r.Error, cr.Structured)
	}

	// Files: the image goes into out_dir (in the caller's workspace);
	// without one it is inline.
	ws := t.TempDir()
	out := filepath.Join(ws, "out")
	cr = protocol.CallResult{}
	r = e.call(t, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "img", OutDir: out, Workspace: ws})
	if r.Error != nil || json.Unmarshal(r.Result, &cr) != nil || len(cr.Files) != 1 || cr.Content[0].Data != "" || cr.Content[0].Path != cr.Files[0].Path {
		t.Fatalf("img: %+v %+v", r.Error, cr)
	}
	if !strings.HasPrefix(cr.Files[0].Path, out+"/img-1.png") || cr.Files[0].Mime != "image/png" {
		t.Errorf("file %+v", cr.Files[0])
	}
	if r := e.call(t, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "img", OutDir: "rel"}); code(r) != protocol.CodeBadRequest {
		t.Errorf("relative out_dir: %+v", r.Error)
	}
	// Outside the workspace and dund's mcp-out: bad_request, nothing made.
	outside := filepath.Join(t.TempDir(), "elsewhere")
	if r := e.call(t, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "img", OutDir: outside, Workspace: ws}); code(r) != protocol.CodeBadRequest {
		t.Errorf("outside out_dir: %+v", r.Error)
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Errorf("outside out_dir made: %v", err)
	}

	for _, c := range []struct {
		name string
		p    protocol.CallParams
		code string
	}{
		{"unknown server", protocol.CallParams{Server: "nope", Tool: "echo"}, protocol.CodeUnknownServer},
		{"unknown tool", protocol.CallParams{Server: "fake", Tool: "nope"}, protocol.CodeUnknownTool},
		{"server off", protocol.CallParams{Server: "sleepy", Tool: "echo"}, protocol.CodeToolOff},
		{"upstream -32602", protocol.CallParams{Server: "fake", Tool: "bad"}, protocol.CodeInvalidArgs},
		{"stale, args wrong now", protocol.CallParams{Server: "fake", Tool: "echo", Args: json.RawMessage(`{"text":3}`), Hash: "old"}, protocol.CodeStale},
		{"needs login", protocol.CallParams{Server: "sso", Tool: "x"}, protocol.CodeNeedsLogin},
		{"args not an object", protocol.CallParams{Server: "fake", Tool: "echo", Args: json.RawMessage(`[1]`)}, protocol.CodeBadRequest},
	} {
		t0 := time.Now()
		r := e.call(t, protocol.MethodCall, c.p)
		if code(r) != c.code {
			t.Errorf("%s: %+v", c.name, r.Error)
		}
		if c.code == protocol.CodeNeedsLogin {
			var d protocol.LoginData
			if json.Unmarshal(r.Error.Data, &d) != nil || d.Login != "dun mcp login sso" || time.Since(t0) > 5*time.Second {
				t.Errorf("needs_login: %s after %s", r.Error.Data, time.Since(t0))
			}
		}
	}
	cr = protocol.CallResult{}
	r = e.call(t, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "echo", Args: json.RawMessage(`{"text":"x"}`), Hash: "old"})
	if r.Error != nil || json.Unmarshal(r.Result, &cr) != nil || !cr.Stale || cr.Hash != echoHash {
		t.Errorf("stale, args still good: %+v %+v", r.Error, cr)
	}
}

func TestMCPSocket_Bindings(t *testing.T) {
	e := newMCPSock(t)
	for _, lang := range []string{protocol.LangPython, protocol.LangTS} {
		var br protocol.BindingsResult
		r := e.call(t, protocol.MethodBindings, protocol.BindingsParams{Server: "fake", Lang: lang})
		if r.Error != nil || json.Unmarshal(r.Result, &br) != nil {
			t.Fatalf("%s: %+v", lang, r.Error)
		}
		if !strings.HasPrefix(br.Path, filepath.Join(e.home, "mcp", "gen", lang)+"/") || br.ToolsHash == "" || br.Import == "" {
			t.Errorf("%s: %+v", lang, br)
		}
		if _, err := os.Stat(br.Path); err != nil {
			t.Error(err)
		}
	}
	if r := e.call(t, protocol.MethodBindings, protocol.BindingsParams{Server: "fake", Lang: "rust"}); code(r) != protocol.CodeBadRequest {
		t.Errorf("rust: %+v", r.Error)
	}
}

// The project layer of params.workspace joins the global one.
func TestMCPSocket_Workspace(t *testing.T) {
	e := newMCPSock(t)
	ws := t.TempDir()
	b, _ := json.Marshal(map[string]any{"servers": []map[string]any{{"id": "local", "command": os.Args[0], "env": []string{fakeMCPEnv + "=1"}}}})
	if err := os.WriteFile(filepath.Join(ws, "dun.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	ids := func(ws string) []string {
		var sr protocol.ServersResult
		r := e.call(t, protocol.MethodServers, protocol.ServersParams{Workspace: ws})
		if r.Error != nil || json.Unmarshal(r.Result, &sr) != nil {
			t.Fatalf("%+v", r.Error)
		}
		var out []string
		for _, s := range sr.Servers {
			out = append(out, s.ID)
		}
		return out
	}
	if got := strings.Join(ids(""), ","); got != "fake,sleepy,sso" {
		t.Errorf("no workspace: %s", got)
	}
	if got := strings.Join(ids(ws), ","); got != "fake,local,sleepy,sso" {
		t.Errorf("workspace: %s", got)
	}
	if r := e.call(t, protocol.MethodServers, protocol.ServersParams{Workspace: "rel"}); code(r) != protocol.CodeBadRequest {
		t.Errorf("relative workspace: %+v", r.Error)
	}
}

// A server that fails to start with its args in the error: neither the
// call's error nor mcp.servers's keeps an arg's secret.
func TestMCPSocket_StartErrorRedacted(t *testing.T) {
	e := newMCPSock(t)
	ws := t.TempDir()
	b, _ := json.Marshal(map[string]any{"servers": []map[string]any{{"id": "leaky", "command": "sh",
		"args": []string{"-c", `echo "bad flags: $*" >&2; exit 1`, "sh", "--token", "argsecret-9999"}, "autostart": true}}})
	if err := os.WriteFile(filepath.Join(ws, "dun.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	r := e.call(t, protocol.MethodTools, protocol.ToolsParams{Server: "leaky", Workspace: ws})
	if r.Error == nil {
		t.Fatal("leaky started")
	}
	if strings.Contains(r.Error.Message, "argsecret") {
		t.Errorf("start error: %s", r.Error.Message)
	}
	r = e.call(t, protocol.MethodServers, protocol.ServersParams{Workspace: ws})
	if strings.Contains(string(r.Result), "argsecret") {
		t.Errorf("servers: %s", r.Result)
	}
}

// tools/list_changed: the gateway lists the upstream's tools again on its
// live connection, so mcp.tools has the new tool and the process is the
// same one. The listing waits listChangedDelay (2 s) for more of the same:
// on a fake clock, not at 1.999 s, once at 2 s, and no second listing
// after (i_1m9ktqh59cpyntnz7b23v9).
func TestMCPSocket_ListChanged(t *testing.T) {
	e := newMCPSock(t)
	clk := vclock.NewFake(time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
	e.svc.gwh.mu.Lock()
	if e.svc.gwh.gw != nil {
		t.Fatal("the gateway was made before the test set its clock")
	}
	e.svc.gwh.clock = clk
	e.svc.gwh.mu.Unlock()
	// pid is the server's process id and how many tools/list it answered.
	pid := func() (string, int) {
		var cr protocol.CallResult
		r := e.call(t, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "pid"})
		if r.Error != nil || json.Unmarshal(r.Result, &cr) != nil || len(cr.Content) == 0 {
			t.Fatalf("pid: %+v", r.Error)
		}
		f := strings.Fields(cr.Content[0].Text)
		n, _ := strconv.Atoi(f[1])
		return f[0], n
	}
	hasAdded := func() bool {
		var tr protocol.ToolsResult
		r := e.call(t, protocol.MethodTools, protocol.ToolsParams{Server: "fake"})
		if r.Error != nil || json.Unmarshal(r.Result, &tr) != nil {
			t.Fatalf("tools: %+v", r.Error)
		}
		return strings.Contains(string(r.Result), `"name":"added"`)
	}
	before, lists := pid()
	// The upstream's grace stop is armed already (it is on the fake clock
	// too, and 2 minutes long): the wait is one more timer.
	armed := clk.Pending()
	if r := e.call(t, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "change"}); r.Error != nil {
		t.Fatal(r.Error)
	}
	// The sync point: the notification reached the coalescer, which armed
	// its wait.
	if !clk.WaitPending(armed+1, testwait.Limit) {
		t.Fatal("tools/list_changed armed no wait")
	}
	clk.Advance(listChangedWait - time.Millisecond)
	if _, n := pid(); n != lists || hasAdded() {
		t.Fatalf("listed again before the wait: %d listings, was %d", n, lists)
	}
	// Advance runs the listing before it returns.
	clk.Advance(time.Millisecond)
	if !hasAdded() {
		t.Fatal("no new tool after the wait")
	}
	after, n := pid()
	if after != before {
		t.Errorf("restarted: pid %s, then %s", before, after)
	}
	if n != lists+1 {
		t.Errorf("%d listings after the wait, want %d", n, lists+1)
	}
	// The wait after the listing finds nothing new: the key goes idle,
	// with no second listing.
	clk.Advance(listChangedWait)
	if _, m := pid(); m != n || clk.Pending() != armed {
		t.Errorf("after the quiet wait: %d listings (want %d), %d timers armed (want %d)", m, n, clk.Pending(), armed)
	}
}

// listChangedWait is the harness's tools/list_changed wait
// (harness.listChangedDelay), which the gateway's coalescer uses.
const listChangedWait = 2 * time.Second

// mcp.servers carries mcp.json's description, shortened as a session's.
func TestMCPSocket_Description(t *testing.T) {
	e := newMCPSock(t)
	r := e.call(t, protocol.MethodServers, protocol.ServersParams{})
	if !strings.Contains(string(r.Result), `"description":"Fake tools for the socket"`) {
		t.Errorf("servers: %s", r.Result)
	}
}
