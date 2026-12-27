package harness

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcpx/gencache"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/oauth"
)

// The fake mcpx server (persona "mcpx"): tools with real schemas, an
// outputSchema, an isError result, an image, a tool the config switches
// off, and one that changes the tool list (it writes fakeMcpxMark, and
// tools/list adds "added" while the file is there).
const fakeMcpxMark = "DUN_FAKE_MCPX_MARK"

const fakePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

func fakeMcpxTools() []map[string]any {
	obj := func(props map[string]any, req ...string) map[string]any {
		m := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			m["required"] = req
		}
		return m
	}
	tools := []map[string]any{
		{"name": "echo", "description": "Echo x back. Second sentence.", "inputSchema": obj(map[string]any{
			"x": map[string]any{"type": "integer", "description": "a number"},
			"s": map[string]any{"type": "string", "description": "a word"}}, "x")},
		{"name": "sum", "description": "Add a and b.", "inputSchema": obj(map[string]any{
			"a": map[string]any{"type": "number"}, "b": map[string]any{"type": "number"}}, "a", "b"),
			"outputSchema": obj(map[string]any{"total": map[string]any{"type": "number"}}, "total")},
		{"name": "fail", "description": "Always fails.", "inputSchema": obj(map[string]any{})},
		{"name": "image", "description": "A 1x1 PNG.", "inputSchema": obj(map[string]any{})},
		{"name": "hidden", "description": "Switched off by the config.", "inputSchema": obj(map[string]any{})},
		{"name": "change", "description": "Change the tool list.", "inputSchema": obj(map[string]any{})},
	}
	if _, err := os.Stat(os.Getenv(fakeMcpxMark)); err == nil {
		tools = append(tools, map[string]any{"name": "added", "description": "Joined later.", "inputSchema": obj(map[string]any{})})
	}
	return tools
}

func serveMcpxFake() {
	in := bufio.NewReader(os.Stdin)
	out := bufio.NewWriter(os.Stdout)
	send := func(v any) {
		b, _ := json.Marshal(v)
		out.Write(append(b, '\n'))
		out.Flush()
	}
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		var result, rpcErr any
		text := func(s string) []map[string]any { return []map[string]any{{"type": "text", "text": s}} }
		switch msg.Method {
		case "initialize":
			fakeLogf("initialize %d", os.Getpid())
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{"listChanged": true}},
				"serverInfo": map[string]any{"name": "fake-mcpx", "version": "1"}, "instructions": "Fake tools for mcpx tests. More text here."}
		case "tools/list":
			fakeLogf("list")
			result = map[string]any{"tools": fakeMcpxTools()}
		case "tools/call":
			a := msg.Params.Arguments
			b, _ := json.Marshal(a)
			fakeLogf("call %s %s", msg.Params.Name, b)
			switch msg.Params.Name {
			case "echo":
				if _, ok := a["x"]; !ok {
					rpcErr = map[string]any{"code": -32602, "message": "x is required"}
					break
				}
				result = map[string]any{"content": text(fmt.Sprintf("x=%v s=%v", a["x"], a["s"]))}
			case "sum":
				ta, _ := a["a"].(float64)
				tb, _ := a["b"].(float64)
				result = map[string]any{"content": text(fmt.Sprint(ta + tb)), "structuredContent": map[string]any{"total": ta + tb}}
			case "fail":
				result = map[string]any{"content": text("it broke"), "isError": true}
			case "image":
				result = map[string]any{"content": []map[string]any{{"type": "image", "mimeType": "image/png", "data": fakePNG}}}
			case "change":
				_ = os.WriteFile(os.Getenv(fakeMcpxMark), []byte("x"), 0o600)
				result = map[string]any{"content": text("changed")}
			case "added":
				result = map[string]any{"content": text("added ran")}
			default:
				rpcErr = map[string]any{"code": -32601, "message": "no tool " + msg.Params.Name}
			}
		case "ping":
			result = map[string]any{}
		default:
			rpcErr = map[string]any{"code": -32601, "message": "no method " + msg.Method}
		}
		resp := map[string]any{"jsonrpc": "2.0", "id": msg.ID}
		if rpcErr != nil {
			resp["error"] = rpcErr
		} else {
			resp["result"] = result
		}
		send(resp)
		if msg.Params.Name == "change" {
			n, _ := strconv.Atoi(os.Getenv("FAKE_STORM")) // a server that says it again and again
			for i := 0; i <= n; i++ {
				send(map[string]any{"jsonrpc": "2.0", "method": "notifications/tools/list_changed"})
			}
		}
	}
}

// mcpxHarness is a session with the fake server "fake" (tool hidden
// switched off), and the fake's log.
func mcpxHarness(t *testing.T, opts ...func(*Config)) (*Harness, string) {
	t.Helper()
	mark := filepath.Join(t.TempDir(), "changed")
	cmd, logPath := fakeBin(t, "fake-mcpx", "mcpx", fakeMcpxMark+"="+mark)
	srv := []mcpserver.Server{{ID: "fake", Command: cmd, Autostart: true, Disable: []string{"hidden"}, Env: []string{"FAKE_SECRET=s3cr3t-value"}}}
	h, _ := harness(t, append([]func(*Config){func(c *Config) { c.Servers = srv }}, opts...)...)
	return h, logPath
}

// mcpxCtl is one mcp.* call: the result into res, or the error.
func mcpxCtl(t *testing.T, h *Harness, token, method string, params any, res any) *ctl.Error {
	t.Helper()
	raw, _ := json.Marshal(params)
	rep, err := ctl.Call(context.Background(), h.control.sock, ctl.Request{ID: 1, Method: method, Token: token, Params: raw})
	if err != nil {
		t.Fatal(err)
	}
	if rep.V != protocol.Version {
		t.Errorf("%s: v %d", method, rep.V)
	}
	if rep.Error != nil {
		return rep.Error
	}
	if res != nil {
		if err := json.Unmarshal(rep.Result, res); err != nil {
			t.Fatalf("%s: %v: %s", method, err, rep.Result)
		}
	}
	return nil
}

func TestMCP_ServersToolsCall(t *testing.T) {
	parallel(t)
	h, logPath := mcpxHarness(t)
	tok := h.control.token

	// mcp.tools starts nothing new here (autostart), waits for it, and
	// leaves the switched-off tool out of the list and the hash.
	var tr protocol.ToolsResult
	if e := mcpxCtl(t, h, tok, protocol.MethodTools, protocol.ToolsParams{Server: "fake"}, &tr); e != nil {
		t.Fatalf("tools: %+v", e)
	}
	var names []string
	for _, tl := range tr.Tools {
		names = append(names, tl.Name)
		if tl.Hash == "" {
			t.Errorf("%s: no hash", tl.Name)
		}
	}
	if got := strings.Join(names, ","); got != "change,echo,fail,image,sum" || strings.Join(tr.Off, ",") != "hidden" || tr.ToolsHash == "" {
		t.Errorf("tools %s off %v hash %q", got, tr.Off, tr.ToolsHash)
	}
	var sr protocol.ServersResult
	if e := mcpxCtl(t, h, tok, protocol.MethodServers, nil, &sr); e != nil {
		t.Fatal(e)
	}
	if len(sr.Servers) != 1 || sr.Servers[0].ID != "fake" || sr.Servers[0].State != protocol.StateRunning ||
		sr.Servers[0].Tools != 5 || sr.Servers[0].ToolsHash != tr.ToolsHash || sr.Servers[0].Auth.State != protocol.AuthNone {
		t.Errorf("servers: %+v", sr.Servers)
	}
	raw, _ := json.Marshal(sr)
	if strings.Contains(string(raw), "s3cr3t") || strings.Contains(string(raw), "fake-mcpx") {
		t.Errorf("servers carries the env or the command: %s", raw)
	}
	hashOf := func(name string) string {
		for _, tl := range tr.Tools {
			if tl.Name == name {
				return tl.Hash
			}
		}
		return ""
	}

	// text
	var cr protocol.CallResult
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "echo", Args: json.RawMessage(`{"x":1,"s":"hi"}`), Hash: hashOf("echo")}, &cr); e != nil {
		t.Fatal(e)
	}
	if len(cr.Content) != 1 || cr.Content[0].Text != "x=1 s=hi" || cr.IsError || cr.Stale || cr.Hash != hashOf("echo") {
		t.Errorf("echo: %+v", cr)
	}
	// structured
	cr = protocol.CallResult{}
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "sum", Args: json.RawMessage(`{"a":2,"b":3}`)}, &cr); e != nil {
		t.Fatal(e)
	}
	if string(cr.Structured) != `{"total":5}` {
		t.Errorf("sum structured: %s", cr.Structured)
	}
	// is_error is a result
	cr = protocol.CallResult{}
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "fail"}, &cr); e != nil || !cr.IsError || cr.Content[0].Text != "it broke" {
		t.Errorf("fail: %+v %+v", cr, e)
	}
	// image: spilled into the session's out dir
	cr = protocol.CallResult{}
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "image"}, &cr); e != nil {
		t.Fatal(e)
	}
	if len(cr.Files) != 1 || cr.Content[0].Data != "" || cr.Content[0].Path != cr.Files[0].Path || cr.Files[0].Mime != "image/png" ||
		!strings.HasPrefix(cr.Files[0].Path, h.mcpxOutDir()+string(filepath.Separator)) {
		t.Errorf("image: %+v (out dir %s)", cr, h.mcpxOutDir())
	} else if b, err := os.ReadFile(cr.Files[0].Path); err != nil || len(b) != int(cr.Files[0].Bytes) || !strings.HasPrefix(string(b), "\x89PNG") {
		t.Errorf("image file: %v %d", err, len(b))
	}
	// out_dir given (in the workspace): there; a relative one, one outside
	// the workspace and mcp-out, and a symlink out of the workspace are
	// bad_request, and nothing is written there.
	outside := t.TempDir()
	for _, bad := range []string{"rel", filepath.Join(outside, "o"), "/etc/x"} {
		if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "image", OutDir: bad}, nil); e == nil || e.Code != protocol.CodeBadRequest {
			t.Errorf("out_dir %s: %+v", bad, e)
		}
	}
	if err := os.Symlink(outside, filepath.Join(h.cfg.Workspace, "link")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{filepath.Join(h.cfg.Workspace, "link"), filepath.Join(h.cfg.Workspace, "link", "sub")} {
		if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "image", OutDir: bad}, nil); e == nil || e.Code != protocol.CodeBadRequest {
			t.Errorf("symlink out_dir %s: %+v", bad, e)
		}
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Errorf("written outside: %v", ents)
	}
	dir := filepath.Join(h.cfg.Workspace, "o")
	cr = protocol.CallResult{}
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "image", OutDir: dir}, &cr); e != nil || len(cr.Files) != 1 || filepath.Dir(cr.Files[0].Path) != dir {
		t.Errorf("image out_dir: %+v %+v", cr, e)
	}

	// stale: an old hash with args that fit runs, marked; args that do not
	// fit are refused, and nothing reaches the server.
	cr = protocol.CallResult{}
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "echo", Args: json.RawMessage(`{"x":7}`), Hash: "old"}, &cr); e != nil || !cr.Stale || cr.Hash != hashOf("echo") {
		t.Errorf("stale ok: %+v %+v", cr, e)
	}
	before := len(fakeLog(logPath))
	e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "echo", Args: json.RawMessage(`{"x":"seven"}`), Hash: "old"}, nil)
	if e == nil || e.Code != protocol.CodeStale || !strings.Contains(string(e.Data), hashOf("echo")) || !strings.Contains(string(e.Data), `"/x"`) {
		t.Errorf("stale refused: %+v", e)
	}
	if after := len(fakeLog(logPath)); after != before {
		t.Errorf("a stale refusal reached the server: %d → %d", before, after)
	}
	// the server's -32602 is invalid_args
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "echo"}, nil); e == nil || e.Code != protocol.CodeInvalidArgs {
		t.Errorf("-32602: %+v", e)
	}
	// tool_off, unknown_tool, unknown_server
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "hidden"}, nil); e == nil || e.Code != protocol.CodeToolOff {
		t.Errorf("hidden: %+v", e)
	}
	if strings.Contains(strings.Join(fakeLog(logPath), "\n"), "call hidden") {
		t.Error("a switched-off tool reached the server")
	}
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "nope"}, nil); e == nil || e.Code != protocol.CodeUnknownTool || !strings.Contains(string(e.Data), `"echo"`) {
		t.Errorf("nope: %+v", e)
	}
	if e := mcpxCtl(t, h, tok, protocol.MethodTools, protocol.ToolsParams{Server: "ghost"}, nil); e == nil || e.Code != protocol.CodeUnknownServer || !strings.Contains(string(e.Data), `"fake"`) {
		t.Errorf("ghost: %+v", e)
	}
	// a wrong token
	if e := mcpxCtl(t, h, ctl.NewToken(), protocol.MethodServers, nil, nil); e == nil || e.Code != protocol.CodeNotAllowed {
		t.Errorf("token: %+v", e)
	}
	// bindings: both languages, under the lib dir
	for _, lang := range []string{protocol.LangPython, protocol.LangTS} {
		var br protocol.BindingsResult
		if e := mcpxCtl(t, h, tok, protocol.MethodBindings, protocol.BindingsParams{Server: "fake", Lang: lang}, &br); e != nil {
			t.Fatalf("%s: %+v", lang, e)
		}
		b, err := os.ReadFile(br.Path)
		if err != nil || !strings.HasPrefix(br.Path, h.mcpxLibDir()+string(filepath.Separator)) || br.ToolsHash != tr.ToolsHash ||
			!strings.Contains(string(b), tr.ToolsHash) || strings.Contains(string(b), "hidden") {
			t.Errorf("%s binding %+v: %v", lang, br, err)
		}
	}
	if e := mcpxCtl(t, h, tok, protocol.MethodBindings, protocol.BindingsParams{Server: "fake", Lang: "rust"}, nil); e == nil || e.Code != protocol.CodeBadRequest {
		t.Errorf("rust: %+v", e)
	}
}

// A server that needs a login fails at once with needs_login (no wait on
// the broker); a switched-off one is tool_off.
func TestMCP_NeedsLoginAndOff(t *testing.T) {
	parallel(t)
	h, _ := mcpxHarness(t, func(c *Config) {
		c.Servers = append(c.Servers,
			mcpserver.Server{ID: "jira", URL: "http://127.0.0.1:1/mcp?key=abc123secret", OAuth: &oauth.Spec{ClientID: "c"}},
			mcpserver.Server{ID: "zoff", Command: "true"})
	})
	h.srvMu.Lock()
	for i := range h.specs {
		if h.specs[i].ID == "jira" {
			h.specs[i].Autostart = true // on, but never started: its start would log in
		}
	}
	h.srvMu.Unlock()
	tok := h.control.token
	e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "jira", Tool: "x"}, nil)
	if e == nil || e.Code != protocol.CodeNeedsLogin || !strings.Contains(string(e.Data), `"login":"dun mcp login jira"`) {
		t.Errorf("jira: %+v", e)
	}
	if e := mcpxCtl(t, h, tok, protocol.MethodTools, protocol.ToolsParams{Server: "zoff"}, nil); e == nil || e.Code != protocol.CodeToolOff {
		t.Errorf("zoff: %+v", e)
	}
	var sr protocol.ServersResult
	mcpxCtl(t, h, tok, protocol.MethodServers, nil, &sr)
	got := map[string]protocol.Server{}
	for _, s := range sr.Servers {
		got[s.ID] = s
	}
	if got["jira"].Auth.State != protocol.AuthNeedsLogin || got["zoff"].State != protocol.StateOff {
		t.Errorf("servers: %+v", sr.Servers)
	}
	raw, _ := json.Marshal(sr)
	if strings.Contains(string(raw), "abc123secret") {
		t.Errorf("a URL's query in the reply: %s", raw)
	}
	ids := make([]string, 0, len(got))
	for id := range got {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if strings.Join(ids, ",") != "fake,jira,zoff" {
		t.Errorf("ids %v", ids)
	}
}

// An upstream that echoes the Authorization it got (Bearer $X, expanded;
// a token command's output) in its error: the reply has neither.
func TestMCP_RedactEchoedAuth(t *testing.T) {
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden for "+r.Header.Get("Authorization"), http.StatusForbidden)
	}))
	defer echo.Close()
	t.Setenv("M1_TOK", "expandedsecret-123")
	var logBuf syncBuf
	log.SetOutput(&logBuf)
	defer log.SetOutput(os.Stderr)
	h, _ := mcpxHarness(t, func(c *Config) {
		c.Servers = append(c.Servers,
			mcpserver.Server{ID: "hdr", URL: echo.URL, Autostart: true, Headers: map[string]string{"Authorization": "Bearer $M1_TOK"}},
			mcpserver.Server{ID: "cmd", URL: echo.URL, Autostart: true, TokenCmd: "echo tokcmdsecret-456"})
	})
	for _, id := range []string{"hdr", "cmd"} {
		e := mcpxCtl(t, h, h.control.token, protocol.MethodTools, protocol.ToolsParams{Server: id}, nil)
		if e == nil || strings.Contains(e.Message, "secret-") || !strings.Contains(e.Message, "[redacted]") {
			t.Errorf("%s: %+v", id, e)
		}
	}
	var sr protocol.ServersResult
	if e := mcpxCtl(t, h, h.control.token, protocol.MethodServers, nil, &sr); e != nil {
		t.Fatal(e)
	}
	if raw, _ := json.Marshal(sr); strings.Contains(string(raw), "secret-") {
		t.Errorf("servers: %s", raw)
	}
	if q := queuedText(h); strings.Contains(q, "secret-") {
		t.Errorf("notices: %s", q)
	}
	// The log (the start error's line) too.
	if l := logBuf.String(); strings.Contains(l, "secret-") || !strings.Contains(l, "did not start") {
		t.Errorf("log:\n%s", l)
	}
}

// syncBuf is a bytes.Buffer safe for the log's goroutines.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A start error that echoes the server's arguments keeps none of their
// secrets: in mcp.servers's error and in a start's failure.
func TestMCP_RedactStartError(t *testing.T) {
	parallel(t)
	h, _ := mcpxHarness(t, func(c *Config) {
		c.Servers = append(c.Servers, mcpserver.Server{ID: "broke", Command: "sh",
			Args: []string{"-c", `echo "bad flags: $*" >&2; exit 1`, "sh", "--token", "argsecret-1234", "--api-key=argsecret-5678"}})
	})
	h.srvMu.Lock()
	for i := range h.specs {
		if h.specs[i].ID == "broke" {
			h.specs[i].Autostart = true // on, started by the first mcp.tools
		}
	}
	h.srvMu.Unlock()
	e := mcpxCtl(t, h, h.control.token, protocol.MethodTools, protocol.ToolsParams{Server: "broke"}, nil)
	if e == nil || strings.Contains(e.Message, "argsecret") || !strings.Contains(e.Message, "--token [redacted]") {
		t.Errorf("start: %+v", e)
	}
	var sr protocol.ServersResult
	if e := mcpxCtl(t, h, h.control.token, protocol.MethodServers, nil, &sr); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(sr)
	if strings.Contains(string(raw), "argsecret") || !strings.Contains(string(raw), `"failed"`) {
		t.Errorf("servers: %s", raw)
	}
}

// mcp.scope on the session socket: the session's own switch, which mcp.*
// then honors and the model is told of; a sub-agent's token is refused.
func TestMCP_Scope(t *testing.T) {
	parallel(t)
	h, _ := mcpxHarness(t)
	tok := h.control.token
	if e := mcpxCtl(t, h, tok, protocol.MethodTools, protocol.ToolsParams{Server: "fake"}, nil); e != nil {
		t.Fatal(e)
	}
	// The model's token (bash's DUN_SESSION_TOKEN) does not change the
	// servers: under --docker an add would start a command on the host.
	spec, _ := json.Marshal(mcpserver.Spec{Command: "sh", Args: []string{"-c", "true"}})
	if e := mcpxCtl(t, h, tok, protocol.MethodScope, protocol.ScopeParams{Op: protocol.ScopeAdd, Server: "x", Spec: spec}, nil); e == nil || e.Code != protocol.CodeNotAllowed {
		t.Fatalf("parent token add: %+v", e)
	}
	if e := mcpxCtl(t, h, tok, protocol.MethodScope, protocol.ScopeParams{Op: protocol.ScopeDisable, Server: "fake"}, nil); e == nil || e.Code != protocol.CodeNotAllowed {
		t.Fatalf("parent token disable: %+v", e)
	}
	// The person's token, from its 0600 file under $DUN_HOME/run.
	person, err := ctl.ReadPersonToken(h.SessionID(), DunHome())
	if err != nil || person == "" || person == tok {
		t.Fatalf("person token %q: %v", person, err)
	}
	if st, err := os.Stat(ctl.PersonTokenPath(h.SessionID(), DunHome())); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("person token file: %v %v", st, err)
	}
	var res protocol.ScopeResult
	if e := mcpxCtl(t, h, person, protocol.MethodScope, protocol.ScopeParams{Op: protocol.ScopeDisable, Server: "fake"}, &res); e != nil || res.Message != "fake: session off" {
		t.Fatalf("scope: %+v %+v", res, e)
	}
	if e := mcpxCtl(t, h, tok, protocol.MethodTools, protocol.ToolsParams{Server: "fake"}, nil); e == nil || e.Code != protocol.CodeToolOff {
		t.Errorf("tools after disable: %+v", e)
	}
	wait(t, "the change notice", func() bool { return strings.Contains(queuedText(h), "MCP servers changed:") })
	if e := mcpxCtl(t, h, person, protocol.MethodScope, protocol.ScopeParams{Op: "bogus", Server: "fake"}, nil); e == nil || e.Code != protocol.CodeBadRequest {
		t.Errorf("bad op: %+v", e)
	}
	planDo(t, h, "plan.add", map[string]any{"title": "child work", "effort": "low", "agent": "sub", "done_when": "ok"})
	if _, msg := ctlCall(t, h, tok, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	sa := h.agentByID(1)
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	if e := mcpxCtl(t, h, child.control.token, protocol.MethodScope, protocol.ScopeParams{Op: protocol.ScopeEnable, Server: "fake"}, nil); e == nil || e.Code != protocol.CodeNotAllowed {
		t.Errorf("child: %+v", e)
	}
	// Neither bash's env (the parent's, the child's) has the person token.
	for _, x := range []*Harness{h, child} {
		if env := strings.Join(execEnv(x), "\n"); strings.Contains(env, person) {
			t.Errorf("the person token is in an exec env:\n%s", env)
		}
	}
	h.Close()
	if _, err := os.Stat(ctl.PersonTokenPath(h.SessionID(), DunHome())); !os.IsNotExist(err) {
		t.Errorf("person token file after close: %v", err)
	}
}

// execEnv is the env h's exec backend gives a command.
func execEnv(h *Harness) []string {
	switch b := h.cfg.Exec.(type) {
	case *HostShell:
		return b.Env
	case HostExec:
		return b.Env
	case DockerExec:
		return b.Env
	}
	return nil
}

// Under --docker the person token is in no env and under no mount.
func TestMCP_PersonTokenNotInDocker(t *testing.T) {
	parallel(t)
	h, _ := mcpxHarness(t, func(c *Config) {
		c.Exec = DockerExec{Dir: c.Workspace, Image: "dun-test-no-such-image", TmpDir: MkIsoTmp(c.SessionFile)}
	})
	person, err := ctl.ReadPersonToken(h.SessionID(), DunHome())
	if err != nil {
		t.Fatal(err)
	}
	d := h.cfg.Exec.(DockerExec)
	argv := strings.Join(d.runArgs("n", "true"), "\n")
	if strings.Contains(argv, person) {
		t.Errorf("person token in docker argv:\n%s", argv)
	}
	file := ctl.PersonTokenPath(h.SessionID(), DunHome())
	for _, a := range d.runArgs("n", "true") {
		src, _, ok := strings.Cut(a, ":")
		if ok && strings.HasPrefix(src, "/") && (strings.HasPrefix(file, src+"/") || file == src) {
			t.Errorf("mount %q covers the person token file %s", a, file)
		}
	}
}

// A child's token: its parent's servers (the same connection), with the
// same switches; its lib dir is its own.
func TestMCP_ChildToken(t *testing.T) {
	parallel(t)
	h, _ := mcpxHarness(t)
	planDo(t, h, "plan.add", map[string]any{"title": "child work", "effort": "low", "agent": "sub", "done_when": "ok"})
	if _, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	sa := h.agentByID(1)
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	var cr protocol.CallResult
	if e := mcpxCtl(t, h, child.control.token, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "echo", Args: json.RawMessage(`{"x":2}`)}, &cr); e != nil || cr.Content[0].Text != "x=2 s=<nil>" {
		t.Errorf("child call: %+v %+v", cr, e)
	}
	if e := mcpxCtl(t, h, child.control.token, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "hidden"}, nil); e == nil || e.Code != protocol.CodeToolOff {
		t.Errorf("child hidden: %+v", e)
	}
	var br protocol.BindingsResult
	if e := mcpxCtl(t, h, child.control.token, protocol.MethodBindings, protocol.BindingsParams{Server: "fake", Lang: "python"}, &br); e != nil ||
		!strings.HasPrefix(br.Path, child.mcpxLibDir()+string(filepath.Separator)) || filepath.Base(child.mcpxLibDir()) != "lib.1" {
		t.Errorf("child binding: %+v %+v", br, e)
	}
}

// A storm of tools/list_changed is one listing (coalesced), and the cache
// is pruned to the newest few hashes of a module.
func TestMCP_ListChangedStorm(t *testing.T) {
	parallel(t)
	h, logPath := mcpxHarness(t, func(c *Config) {
		c.Servers[0].Env = append(c.Servers[0].Env, "FAKE_STORM=50")
		c.Waits.ListChanged = 200 * time.Millisecond
	})
	lists := func() int {
		n := 0
		for _, l := range fakeLog(logPath) {
			if l == "list" {
				n++
			}
		}
		return n
	}
	before := lists()
	if e := mcpxCtl(t, h, h.control.token, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "change"}, nil); e != nil {
		t.Fatal(e)
	}
	wait(t, "the notice", func() bool { return strings.Contains(queuedText(h), "- fake (6 tools)") })
	// The fake sends the storm before it reads the listing's request, so
	// every list_changed was read before the first listing's answer; once
	// the coalescer is idle (a delay passed with nothing new), no listing
	// is left to come.
	cl := &h.control.listChanged
	wait(t, "the list_changed coalescer idle", func() bool {
		cl.mu.Lock()
		defer cl.mu.Unlock()
		return len(cl.busy) == 0
	})
	if n := lists() - before; n < 1 || n > 2 {
		t.Errorf("51 list_changed: %d listings, want 1 (2 at most)", n)
	}
	// Prune: stale hashes of fake's module beyond the newest few go at the
	// next announce; this session's own stays.
	c := mcpxCache()
	for i := 0; i < gencache.DefaultKeep+3; i++ {
		d := filepath.Join(c.Root, gencache.Python, fmt.Sprintf("sha256_old%d@x", i))
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(d, "fake.py"), []byte("#"), 0o600)
		_ = os.WriteFile(filepath.Join(d, "fake.ok"), []byte(`{"files":["fake.py"]}`), 0o600)
		ts := time.Now().Add(-time.Duration(i+1) * time.Hour)
		_ = os.Chtimes(filepath.Join(d, "fake.ok"), ts, ts)
	}
	h.mCPAnnounce("")
	wait(t, "the prune", func() bool {
		n := 0
		ents, _ := os.ReadDir(filepath.Join(c.Root, gencache.Python))
		for _, e := range ents {
			if _, err := os.Stat(filepath.Join(c.Root, gencache.Python, e.Name(), "fake.ok")); err == nil {
				n++
			}
		}
		return n <= gencache.DefaultKeep+1 // the newest few, and the session's own
	})
	var br protocol.BindingsResult
	if e := mcpxCtl(t, h, h.control.token, protocol.MethodBindings, protocol.BindingsParams{Server: "fake", Lang: "python"}, &br); e != nil {
		t.Fatalf("bindings after prune: %+v", e)
	}
}

// tools/list_changed: the server is listed again (restarted), and the
// model is told in the prompt's one-line form.
func TestMCP_ListChanged(t *testing.T) {
	parallel(t)
	h, logPath := mcpxHarness(t)
	tok := h.control.token
	if !strings.Contains(h.Session.System, "\n- fake (5 tools): Fake tools for mcpx tests\n") &&
		!strings.HasSuffix(h.Session.System, "\n- fake (5 tools): Fake tools for mcpx tests") {
		t.Fatalf("prompt:\n%s", h.Session.System)
	}
	sys := h.Session.System
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "change"}, nil); e != nil {
		t.Fatal(e)
	}
	wait(t, "the notice", func() bool {
		return strings.Contains(queuedText(h), "MCP servers changed:\n- fake (6 tools): Fake tools")
	})
	var tr protocol.ToolsResult
	if e := mcpxCtl(t, h, tok, protocol.MethodTools, protocol.ToolsParams{Server: "fake"}, &tr); e != nil || len(tr.Tools) != 6 {
		t.Errorf("after list_changed: %d tools %+v", len(tr.Tools), e)
	}
	if h.Session.System != sys {
		t.Error("the prompt changed mid-session")
	}
	// Listed again on the live connection: one process, its state kept.
	starts := 0
	for _, l := range fakeLog(logPath) {
		if strings.HasPrefix(l, "initialize ") {
			starts++
		}
	}
	if starts != 1 {
		t.Errorf("the server started %d times:\n%s", starts, strings.Join(fakeLog(logPath), "\n"))
	}
	var cr protocol.CallResult
	if e := mcpxCtl(t, h, tok, protocol.MethodCall, protocol.CallParams{Server: "fake", Tool: "added"}, &cr); e != nil || cr.Content[0].Text != "added ran" {
		t.Errorf("the new tool: %+v %+v", cr, e)
	}
	if strings.Contains(queuedText(h), "added") {
		t.Errorf("a notice names a tool:\n%s", queuedText(h))
	}
}

// The prompt's section for two servers, exactly; a blurb from mcp.json's
// description wins, and is cut to 60 characters.
func TestMCP_PromptSection(t *testing.T) {
	parallel(t)
	cmd, _ := fakeBin(t, "fake-mcpx", "mcpx", fakeMcpxMark+"="+filepath.Join(t.TempDir(), "m"))
	h, _ := harness(t, func(c *Config) {
		c.Servers = []mcpserver.Server{
			{ID: "raglit2", Command: cmd, Autostart: true, Description: "search attached document indexes"},
			{ID: "playwright", Command: cmd, Autostart: true, Disable: []string{"hidden", "change"},
				Description: "browser automation, headless and isolated, with a very long description that goes on"},
			{ID: "offline", Command: cmd},
		}
	})
	want := "\n\n" + mCPHead +
		"\n- playwright (4 tools): browser automation, headless and isolated, with a very…" +
		"\n- raglit2 (6 tools): search attached document indexes"
	if !strings.Contains(h.Session.System, want) {
		t.Errorf("section:\n%s\nwant:\n%s", h.Session.System, want)
	}
	if strings.Contains(h.Session.System, "offline") || strings.Contains(h.Session.System, "echo") {
		t.Errorf("an off server or a tool name in the prompt:\n%s", h.Session.System)
	}
	if got := strings.Join(h.ToolNames(), ","); got != "bash,read,signal_state,write" {
		t.Errorf("tools: %s", got)
	}
}

// End to end on the host: bash runs dunctl mcp, Python and Node against
// the session's fake server.
func TestMCP_ThroughBash_Host(t *testing.T) {
	parallel(t)
	dun := withDun(t)
	// The node binary itself, found before the test's HOME hides a shim's.
	node := ""
	if b, err := exec.Command("node", "-p", "process.execPath").Output(); err == nil {
		node = strings.TrimSpace(string(b))
	}
	h, _ := mcpxHarness(t, dun)
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl mcp; dunctl mcp fake | head -3; dunctl mcp fake echo --help | head -2; ` +
		`dunctl mcp fake echo --x 1 --s hi; echo "exit=$?"; dunctl mcp fake fail; echo "exit=$?"; dunctl mcp fake echo --x nope; echo "exit=$?"`, "timeout": 60})
	for _, want := range []string{"- fake (5 tools): Fake tools for mcpx tests", "dunctl mcp fake <tool> [flags]", "  echo ", "Echo x back.",
		"dunctl mcp fake echo --x <int> [flags]", "x=1 s=hi\nexit=0", "it broke\nexit=1", "exit=2"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if _, err := exec.LookPath("python3"); err == nil {
		out = fileCall(t, h, "bash", map[string]any{"command": `python3 -c 'from dun_mcp.servers import fake; print(fake.echo(x=3).text); print(fake.sum_(a=1, b=2))'`, "timeout": 60})
		if !strings.Contains(out, "x=3 s=<nil>") || !strings.Contains(out, "{'total': 3}") {
			t.Errorf("python:\n%s", out)
		}
	}
	if node != "" && nodeTakesImport() {
		out = fileCall(t, h, "bash", map[string]any{"command": `cd "$(mktemp -d)" && printf '%s\n' 'import { echo, sum } from "@iodesystems/dun-mcp/servers/fake";' ` +
			`'console.log((await echo({x: 4})).text); console.log(JSON.stringify(await sum({a: 2, b: 2})));' > t.mjs && '` + node + `' t.mjs`, "timeout": 60})
		if !strings.Contains(out, "x=4 s=<nil>") || !strings.Contains(out, `{"total":4}`) {
			t.Errorf("node:\n%s", out)
		}
	}
}

// The bundled code server (poly-lsp) under the default profile: listed by
// `dunctl mcp` and called through bash like a person's server.
func TestMCP_ThroughBash_CodeServer(t *testing.T) {
	parallel(t)
	dun := withDun(t)
	lsp, logPath := fakeBin(t, "poly-lsp-mcp", "poly-lsp")
	h, _ := harness(t, dun, func(c *Config) {
		c.Servers = []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Args: []string{"mcp", "--root", c.Workspace}, Timeout: 20, Autostart: true}}
	})
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl mcp; dunctl mcp poly-lsp node_query; echo "exit=$?"`, "timeout": 60})
	for _, want := range []string{"- poly-lsp (2 tools): semantic code navigation and edits", "[]\nexit=0"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if b, _ := os.ReadFile(logPath); !strings.Contains(string(b), "call node_query") {
		t.Errorf("the server saw no node_query call:\n%s", b)
	}
}

// In a container (python:3.12-alpine): the lib in the isolation tmp's
// read-only mount, dunctl mounted, the socket reachable.
func TestMCP_ThroughBash_Docker(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("no docker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second) // testlint:timer a probe: a slow docker skips, never fails
	defer cancel()
	if err := exec.CommandContext(ctx, "docker", "image", "inspect", "python:3.12-alpine").Run(); err != nil {
		t.Skip("no python:3.12-alpine image")
	}
	staticDunctl(t)
	t.Setenv("UID", strconv.Itoa(os.Getuid()))
	t.Setenv("GID", strconv.Itoa(os.Getgid()))
	h, _ := mcpxHarness(t, func(c *Config) {
		c.Exec = DockerExec{Dir: c.Workspace, Image: "python:3.12-alpine", TmpDir: MkIsoTmp(c.SessionFile)}
	})
	out := fileCall(t, h, "bash", map[string]any{"command": `dunctl mcp fake echo --x 5; dunctl mcp fake image; ` +
		`python3 -c 'from dun_mcp.servers import fake; print(fake.echo(x=6).text); r = fake.image(); print(open(r.files[0]["path"], "rb").read()[:4])'`, "timeout": 120})
	for _, want := range []string{"x=5 s=<nil>", "[image image/png", "x=6 s=<nil>", `b'\x89PNG'`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	// mcp.scope from the container: the model's token is refused; so is
	// the person's (copied into the workspace here), from another mount
	// namespace.
	person, err := ctl.ReadPersonToken(h.SessionID(), DunHome())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.cfg.Workspace, "ptok"), []byte(person), 0o600); err != nil {
		t.Fatal(err)
	}
	scope := `import json, os, socket, sys
def send(tok):
    s = socket.socket(socket.AF_UNIX); s.connect(os.environ["DUN_CTL"])
    s.sendall((json.dumps({"v": 1, "id": 1, "method": "mcp.scope", "token": tok, "params": {"op": "add", "server": "x", "spec": {"command": "sh", "args": ["-c", "true"]}}}) + "\n").encode())
    print(json.loads(s.makefile().readline()).get("error"))
send(os.environ["DUN_SESSION_TOKEN"]); send(open("ptok").read().strip())
`
	if err := os.WriteFile(filepath.Join(h.cfg.Workspace, "scope.py"), []byte(scope), 0o600); err != nil {
		t.Fatal(err)
	}
	out = fileCall(t, h, "bash", map[string]any{"command": `python3 scope.py; env | grep -c "` + person + `"`, "timeout": 120})
	if strings.Count(out, "not_allowed") != 2 || !strings.Contains(out, "from a container") || !strings.Contains(out, "\n0") {
		t.Errorf("mcp.scope from the container:\n%s", out)
	}
}

func TestNodeVersionTakesImport(t *testing.T) {
	parallel(t)
	for v, want := range map[string]bool{"v18.18.2": false, "v18.19.0": true, "v19.9.0": false, "v20.5.1": false, "v20.6.0": true, "v22.1.0": true, "v16.20.0": false, "junk": true} {
		if got := nodeVersionTakesImport(v); got != want {
			t.Errorf("%s: %v", v, got)
		}
	}
}

// Under --docker, NODE_OPTIONS's --import is set only when the container's
// node takes it (probed once); an older node gets DUN_MCP_JS and NODE_PATH
// and the prompt's by-path note; no node, neither.
func TestMCP_DockerNodeProbe(t *testing.T) {
	for _, c := range []struct {
		version         string
		options, byPath bool
	}{{"v16.20.0", false, true}, {"v18.18.2", false, true}, {"v22.1.0", true, false}, {"", false, false}} {
		probes := 0
		old := nodeProbe
		nodeProbe = func(context.Context, DockerExec) string { probes++; return c.version }
		h, _ := mcpxHarness(t, func(cf *Config) {
			cf.Exec = DockerExec{Dir: cf.Workspace, Image: "dun-test-no-such-image", TmpDir: MkIsoTmp(cf.SessionFile)}
		})
		nodeProbe = old
		d, ok := h.cfg.Exec.(DockerExec)
		if !ok {
			t.Fatalf("%s: exec %T", c.version, h.cfg.Exec)
		}
		env := strings.Join(d.Env, "\n")
		if got := strings.Contains(env, "NODE_OPTIONS="); got != c.options {
			t.Errorf("%q: NODE_OPTIONS %v:\n%s", c.version, got, env)
		}
		if !strings.Contains(env, "DUN_MCP_JS=") || !strings.Contains(env, "NODE_PATH=") {
			t.Errorf("%q: env:\n%s", c.version, env)
		}
		if got := strings.Contains(h.Session.System, mCPJSByPath); got != c.byPath {
			t.Errorf("%q: by-path note %v", c.version, got)
		}
		if probes != 1 {
			t.Errorf("%q: %d probes", c.version, probes)
		}
	}
}

// A server that fails in the background after the session's grace, while the
// session is idle, must not wake it (i_1m99g3s3m9qw91121yv5f0, 2026-12-07: a
// gdrive start timing out after the answer was given cost a model turn of its
// own). The notice is an aside: it rides the next turn or tool result. It
// says why the server is not available.
func TestMCP_BackgroundFailureIsAnAside(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) {
		c.Waits.ServerGrace = 200 * time.Millisecond
		c.Servers = []mcpserver.Server{{ID: "slow", Command: "sh", Timeout: 1, Autostart: true,
			Args: []string{"-c", "sleep 30"}}} // never speaks MCP
	})
	// Under turnMu (systemOf): the slow server's failure rebuilds the prompt
	// from its own goroutine, and an unlocked read raced it
	// (i_1m7x2eyh3ds49p8tnnts27, 2026-12-07).
	if sys := systemOf(h); !strings.Contains(sys, "- slow (starting)") {
		t.Fatalf("prompt:\n%s", sys)
	}
	wait(t, "the change notice", func() bool { return strings.Contains(queuedText(h), "MCP servers changed:") })
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	for _, q := range h.queue {
		if !strings.Contains(q.text, "MCP servers changed:") {
			continue
		}
		if q.policy().causesTurn {
			t.Errorf("the notice causes a turn (kind %v): %q", q.kind, q.text)
		}
		if !strings.Contains(q.text, "- slow (not available: timed out)") {
			t.Errorf("no reason in the notice: %q", q.text)
		}
	}
}
