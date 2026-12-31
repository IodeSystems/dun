package acpgw

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/std/testwait"
)

const (
	// fakeSPEnv makes the fake agent offer ACP's systemPrompt.
	fakeSPEnv = "ACPGW_FAKE_SP"
	// fakeMCPServerEnv runs the test binary as an MCP server on stdio: one
	// tool, echo {text}; each start appends a line to $ACPGW_FAKE_MCP_LOG.
	fakeMCPServerEnv = "ACPGW_FAKE_MCPSERVER"
	fakeMCPLogEnv    = "ACPGW_FAKE_MCP_LOG"
)

func fakeCaps() map[string]any {
	meta := fakeSteerCaps()
	if os.Getenv(fakeDeleteEnv) != "" { // closeempty_test.go: as dun
		meta["dun/deleteEmpty"] = map[string]any{"method": "_dun/session/delete"}
	}
	caps := map[string]any{"loadSession": os.Getenv(fakeLoadEnv) != "", "mcpCapabilities": map[string]any{"http": true}, "_meta": meta}
	if os.Getenv(fakeSPEnv) != "" {
		caps["sessionCapabilities"] = map[string]any{"systemPrompt": map[string]any{}} // as claude-agent-acp and codex-acp
	}
	return caps
}

// fakeSessionPrompt answers the prompts about the process itself: "pid";
// "env" (whether it has DUN_CTL, DUN_SESSION_TOKEN, DUN_MCP_TOKEN and
// dunctl first on PATH, never a value, and $ACPGW_TEST_INSTR); "args";
// "opened" (its session/new or session/load params); "instr" (the prompt
// route's prefix it last saw); "sh CMD" (CMD's output in its environment).
func fakeSessionPrompt(text string, opened json.RawMessage, instr string) (string, bool) {
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	switch {
	case text == "pid":
		return strconv.Itoa(os.Getpid()), true
	case text == "env":
		first := strings.Split(os.Getenv("PATH"), string(os.PathListSeparator))[0]
		_, err := os.Stat(filepath.Join(first, "dunctl"))
		return fmt.Sprintf("ctl:%s token:%s owner:%s dunctl:%s instr:%s", yes(os.Getenv("DUN_CTL") != ""), yes(os.Getenv("DUN_SESSION_TOKEN") != ""),
			yes(os.Getenv("DUN_MCP_TOKEN") != ""), yes(err == nil), os.Getenv("ACPGW_TEST_INSTR")), true
	case text == "args":
		return strings.Join(os.Args[1:], " "), true
	case text == "opened":
		return string(opened), true
	case text == "instr":
		return instr, true
	case strings.HasPrefix(text, "reply "): // msg_test.go
		return strings.TrimPrefix(text, "reply "), true
	case strings.HasPrefix(text, "sh "):
		out, err := exec.Command("sh", "-c", strings.TrimPrefix(text, "sh ")).CombinedOutput()
		if err != nil {
			return string(out) + "(" + err.Error() + ")", true
		}
		return string(out), true
	}
	return "", false
}

// fakeMCPServer is a minimal MCP server on stdio.
func fakeMCPServer() {
	if p := os.Getenv(fakeMCPLogEnv); p != "" {
		f, _ := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		fmt.Fprintln(f, os.Getpid())
		f.Close()
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 8<<20)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue
		}
		var res any
		switch m.Method {
		case "initialize":
			res = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "echo", "version": "1"}}
		case "tools/list":
			res = map[string]any{"tools": []any{map[string]any{"name": "echo", "description": "Echoes its text.",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []any{"text"}}}}}
		case "tools/call":
			// Every argument the server was called with, not only "text", so
			// a test can tell what the caller's gateway forwarded (its
			// outbox_draft_test.go asserts the forwarded map exactly).
			args, _ := json.Marshal(m.Params.Arguments)
			res = map[string]any{"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf("echo: %v args=%s", m.Params.Arguments["text"], args)}}}
		default:
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "no " + m.Method}})
			continue
		}
		_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": res})
	}
}

// serverLogs is each test gateway's log (logsOf), by its *Server.
var serverLogs sync.Map

type logBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuf) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.b.WriteString(line + "\n")
}

// logsOf is what test gateway s has logged so far.
func logsOf(s *Server) string {
	v, ok := serverLogs.Load(s)
	if !ok {
		return ""
	}
	l := v.(*logBuf)
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// mcpServer is a gateway with a home, the fake agent configured by mod.
func mcpServer(t *testing.T, mod func(*AgentConfig)) (*Server, *httptest.Server) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := AgentConfig{Command: exe, Env: map[string]string{fakeAgentEnv: "1"}}
	if mod != nil {
		mod(&cfg)
	}
	lb := &logBuf{}
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": cfg}}, "tok", func(f string, a ...any) {
		lb.add(fmt.Sprintf(f, a...))
		t.Logf(f, a...)
	})
	serverLogs.Store(s, lb)
	t.Cleanup(func() { serverLogs.Delete(s) })
	s.Home = t.TempDir()
	s.reviewConfPath = filepath.Join(t.TempDir(), "config.json") // never the host's config.json
	s.tools.find = func() string { return exe }                  // a dunctl to link; the real one in TestDunctlFromAgentBash
	s.mcpx.dund, s.mcpx.dunServers = nil, nil                    // never the host's own dund or dun config
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	return s, hs
}

func putJSON(t *testing.T, hs *httptest.Server, path string, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	req, _ := http.NewRequest("PUT", hs.URL+path, strings.NewReader(string(b)))
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT %s: %d", path, r.StatusCode)
	}
}

// reply is the agent's text in a prompt's updates.
func reply(seen []got) string {
	var b strings.Builder
	for _, g := range seen {
		if c := chunkText(g); strings.HasPrefix(c, "agent_message_chunk:") && !strings.HasPrefix(c, "agent_message_chunk:transcript:") {
			b.WriteString(strings.TrimPrefix(c, "agent_message_chunk:"))
		}
	}
	return b.String()
}

func echoServer(t *testing.T, via string) ServerEntry {
	exe, _ := os.Executable()
	return ServerEntry{ID: "echo", Command: exe, Env: []string{fakeMCPServerEnv + "=1", fakeMCPLogEnv + "=" + filepath.Join(t.TempDir(), "starts")},
		Description: "echoes text", Via: via}
}

func TestResolveServers(t *testing.T) {
	t.Parallel()
	on, off := true, false
	g := &ScopeConfig{Servers: []ServerEntry{{ID: "a", Command: "a-mcp"}, {ID: "b", Command: "b-mcp", Via: ViaInline}, {ID: "d", URL: "https://d", Disabled: true}}}
	p := &ScopeConfig{Servers: []ServerEntry{{ID: "a", On: &off}, {ID: "d", On: &on}}}
	s := &ScopeConfig{Servers: []ServerEntry{{ID: "b", Command: "b2-mcp"}, {ID: "c", Via: ViaInline}, {ID: "a", Via: ViaInline}}}
	got := map[string]Resolved{}
	for _, r := range resolveServers(g, p, s) {
		got[r.ID] = r
	}
	if r := got["a"]; r.IsOn || r.OnScope != scopeProject || !r.Inline || r.Command != "a-mcp" || r.DefScope != scopeGlobal {
		t.Errorf("a: %+v", r)
	}
	// The session's definition replaces the global one,
	// the global via kept (each is decided on its own).
	if r := got["b"]; !r.IsOn || r.Command != "b2-mcp" || !r.Inline || r.ViaScope != scopeGlobal || r.DefScope != scopeSession {
		t.Errorf("b: %+v", r)
	}
	if r := got["c"]; r.DefScope != "" || r.IsOn {
		t.Errorf("c (named only: dun's, and not switched on): %+v", r)
	}
	if r := got["d"]; !r.IsOn || r.OnScope != scopeProject {
		t.Errorf("d: %+v", r)
	}
	if rules := joinRules(&ScopeConfig{Rules: "one"}, nil, &ScopeConfig{Rules: " two "}); rules != "one\n\ntwo" {
		t.Errorf("rules: %q", rules)
	}
	bad := &ScopeConfig{Servers: []ServerEntry{{ID: "office:github", Command: "x"}}}
	if err := bad.check("global"); err == nil || !strings.Contains(err.Error(), "host-provided") {
		t.Errorf("a host-provided id: %v", err)
	}
	two := &ScopeConfig{Servers: []ServerEntry{{ID: "x", Command: "x", URL: "http://x"}}}
	if err := two.check("global"); err == nil {
		t.Error("a command and a url")
	}
	v := &ScopeConfig{Servers: []ServerEntry{{ID: "x", Command: "x", Via: "direct"}}}
	if err := v.check("global"); err != nil || v.Servers[0].Via != ViaInline {
		t.Errorf("dun's direct: %v %q", err, v.Servers[0].Via)
	}
}

func TestMaskAndPodman(t *testing.T) {
	t.Parallel()
	c := &ScopeConfig{Servers: []ServerEntry{{ID: "gh", Command: "gh-mcp", Env: []string{"TOKEN=ghp_secret", "REF=$HOME"},
		Headers: map[string]string{"X-Key": "k"}, Bearer: "b"}}}
	m := masked(c)
	b, _ := json.Marshal(m)
	if strings.Contains(string(b), "ghp_secret") || strings.Contains(string(b), `"k"`) || !strings.Contains(string(b), "REF=$HOME") {
		t.Fatalf("masked: %s", b)
	}
	if c.Servers[0].Env[0] != "TOKEN=ghp_secret" {
		t.Fatal("masking changed the stored config")
	}
	next := cloneScope(*m)
	next.Servers[0].Env = append(next.Servers[0].Env, "NEW=v")
	unmask(&next, c)
	if next.Servers[0].Env[0] != "TOKEN=ghp_secret" || next.Servers[0].Headers["X-Key"] != "k" || next.Servers[0].Bearer != "b" || next.Servers[0].Env[2] != "NEW=v" {
		t.Fatalf("unmasked: %+v", next.Servers[0])
	}
	cmd, args, env := stdioArgv(ServerEntry{ID: "x", Image: "ghcr.io/x/y:1", Args: []string{"--stdio"}, Env: []string{"A=1"}}, "")
	if cmd != "podman" || strings.Join(args, " ") != "run -i --rm -e A=1 ghcr.io/x/y:1 --stdio" || env != nil {
		t.Fatalf("image: %s %q %q", cmd, args, env)
	}
}

// One process per session, each with the session's environment: the
// mcpx socket, a token, dunctl first on PATH, and never dund's owner
// token, though the gateway has it.
func TestProcessPerSession(t *testing.T) {
	t.Setenv("DUN_MCP_TOKEN", "owner-token-not-for-agents")
	s, hs := mcpServer(t, nil)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	s1, s2 := d.newSessionIn(cwd), d.newSessionIn(cwd)
	if s1 == s2 {
		t.Fatal("two sessions, one id")
	}
	p1, p2 := reply(d.promptAll(s1, "pid")), reply(d.promptAll(s2, "pid"))
	if p1 == p2 || p1 == "" {
		t.Fatalf("pids %q %q: one process", p1, p2)
	}
	if env := reply(d.promptAll(s1, "env")); env != "ctl:yes token:yes owner:no dunctl:yes instr:" {
		t.Fatalf("env: %q", env)
	}
	// The same environment in the terminals the gateway runs for it.
	a := s.agents["fake"]
	a.mu.Lock()
	te := a.sessions[s1].proc.termEnv
	a.mu.Unlock()
	if len(te) != 3 || !strings.HasPrefix(te[1], "DUN_CTL=") {
		t.Fatalf("terminal env: %d entries", len(te))
	}
	if n := a.running(); n != 3 { // two sessions and the one that answered initialize
		t.Fatalf("%d processes", n)
	}
}

// The mcpx socket takes a session's own token only, and calls its
// servers: one connection across sessions.
func TestMCPXSocket(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	echo := echoServer(t, ViaMCPX)
	putJSON(t, hs, "/mcp/global", ScopeConfig{Servers: []ServerEntry{echo}})
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	s1, s2 := d.newSessionIn(cwd), d.newSessionIn(cwd)
	off := false
	putJSON(t, hs, "/mcp/session?agent=fake&session="+s2, ScopeConfig{Servers: []ServerEntry{{ID: "echo", On: &off}}})
	a := s.agents["fake"]
	a.mu.Lock()
	tok1, tok2 := a.sessions[s1].proc.token, a.sessions[s2].proc.token
	a.mu.Unlock()
	sock := s.mcpx.listen()
	call := func(tok, sess, method string, params any) ctl.Reply {
		raw, _ := json.Marshal(params)
		rep, err := ctl.Call(context.Background(), sock, ctl.Request{ID: 1, Method: method, Token: tok, Session: sess, Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	if rep := call("wrong", "", protocol.MethodServers, nil); rep.Error == nil || rep.Error.Code != ctl.CodeNotAllowed {
		t.Fatalf("a wrong token: %+v", rep)
	}
	if rep := call(tok2, s1, protocol.MethodServers, nil); rep.Error == nil || rep.Error.Code != ctl.CodeNotAllowed {
		t.Fatalf("another session's token: %+v", rep)
	}
	rep := call(tok1, "", protocol.MethodServers, nil)
	if rep.Error != nil || !strings.Contains(string(rep.Result), `"id":"echo"`) || !strings.Contains(string(rep.Result), `"state":"stopped"`) {
		t.Fatalf("servers: %s %+v", rep.Result, rep.Error)
	}
	rep = call(tok1, "", protocol.MethodCall, map[string]any{"server": "echo", "tool": "echo", "args": map[string]any{"text": "hi"}})
	if rep.Error != nil || !strings.Contains(string(rep.Result), "echo: hi") {
		t.Fatalf("call: %s %+v", rep.Result, rep.Error)
	}
	// Session 2 switched it off.
	if rep := call(tok2, "", protocol.MethodCall, map[string]any{"server": "echo", "tool": "echo", "args": map[string]any{"text": "hi"}}); rep.Error == nil || rep.Error.Code != protocol.CodeToolOff {
		t.Fatalf("off for session 2: %s %+v", rep.Result, rep.Error)
	}
	// A third session calls the same server: the same connection.
	s3 := d.newSessionIn(cwd)
	a.mu.Lock()
	tok3 := a.sessions[s3].proc.token
	a.mu.Unlock()
	if rep := call(tok3, "", protocol.MethodCall, map[string]any{"server": "echo", "tool": "echo", "args": map[string]any{"text": "again"}}); rep.Error != nil {
		t.Fatalf("session 3: %+v", rep.Error)
	}
	starts, _ := os.ReadFile(strings.TrimPrefix(echo.Env[1], fakeMCPLogEnv+"="))
	if n := strings.Count(string(starts), "\n"); n != 1 {
		t.Fatalf("the server started %d times", n)
	}
	// A token is gone with its process.
	d.request("session/close", map[string]any{"sessionId": s1})
	if !testwait.Eventually(t, func() bool {
		rep := call(tok1, "", protocol.MethodServers, nil)
		return rep.Error != nil && rep.Error.Code == ctl.CodeNotAllowed
	}) {
		t.Fatal("a closed session's token still works")
	}
}

// dunctl mcp from the agent's own bash, with the host's dun as dunctl.
func TestDunctlFromAgentBash(t *testing.T) {
	t.Parallel()
	if findDun() == "" {
		t.Skip("no dun on this host")
	}
	s, hs := mcpServer(t, nil)
	s.tools.find = nil
	putJSON(t, hs, "/mcp/global", ScopeConfig{Servers: []ServerEntry{echoServer(t, "")}})
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	out := reply(d.promptAll(sid, "sh dunctl mcp"))
	// The host's dun must serve dunctl: one that is a launcher for a
	// beta-managed dun that is not installed answers every dunctl call
	// with "no managed beta dun" — the host's environment, not this
	// code: skip rather than fail.
	if strings.Contains(out, "no managed beta dun") {
		t.Skipf("the dun at %s cannot serve dunctl: %s", findDun(), strings.TrimSpace(out))
	}
	if !strings.Contains(out, "echo") {
		t.Fatalf("dunctl mcp: %q", out)
	}
	if out := reply(d.promptAll(sid, "sh dunctl mcp echo echo --text hello")); !strings.Contains(out, "echo: hello") {
		t.Fatalf("dunctl mcp echo echo: %q", out)
	}
}

// Inline servers go into session/new; a change reloads the session (the
// fake cannot load: it is rebuilt in a new process).
func TestInlineAndReload(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	putJSON(t, hs, "/mcp/global", ScopeConfig{Servers: []ServerEntry{echoServer(t, ViaInline)}})
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	var params struct {
		MCPServers []struct {
			Name    string `json:"name"`
			Command string `json:"command"`
			Env     []struct{ Name, Value string }
		} `json:"mcpServers"`
	}
	opened := func() {
		params.MCPServers = nil
		if err := json.Unmarshal([]byte(reply(d.promptAll(sid, "opened"))), &params); err != nil {
			t.Fatal(err)
		}
	}
	opened()
	if len(params.MCPServers) != 1 || params.MCPServers[0].Name != "echo" || len(params.MCPServers[0].Env) != 2 {
		t.Fatalf("session/new's servers: %+v", params.MCPServers)
	}
	pid := reply(d.promptAll(sid, "pid"))
	second := echoServer(t, ViaInline)
	second.ID = "echo2"
	putJSON(t, hs, "/mcp/session?agent=fake&session="+sid, ScopeConfig{Servers: []ServerEntry{second}})
	note, _ := d.until("the reload's note", isMethod(noteSessionRestored))
	if !strings.Contains(string(note.Params), "servers or instructions changed") {
		t.Fatalf("the note: %s", note.Params)
	}
	opened()
	if len(params.MCPServers) != 2 {
		t.Fatalf("after the change: %+v", params.MCPServers)
	}
	if again := reply(d.promptAll(sid, "pid")); again == pid {
		t.Fatal("the same process after a reload")
	}
	_ = s
}

// The rules and the mcpx note reach the agent by its route; the prompt
// route's prefix is not in the session's history.
func TestInstructionsRoutes(t *testing.T) {
	t.Parallel()
	rules := ScopeConfig{Rules: "Answer in French.", Servers: []ServerEntry{echoServer(t, "")}}
	cases := []struct {
		name  string
		mod   func(*AgentConfig)
		ask   string
		check func(string) bool
	}{
		{"prompt", nil, "instr", func(s string) bool { return strings.HasPrefix(s, "[Instructions for this session") }},
		{"param", func(c *AgentConfig) { c.Env[fakeSPEnv] = "1" }, "opened", func(s string) bool {
			var p struct {
				SP struct {
					Mode    string `json:"mode"`
					Content []struct{ Text string }
				} `json:"systemPrompt"`
			}
			return json.Unmarshal([]byte(s), &p) == nil && p.SP.Mode == "append" && len(p.SP.Content) == 1 && strings.Contains(p.SP.Content[0].Text, "Answer in French.")
		}},
		{"meta", func(c *AgentConfig) { c.Instructions = &InstructionsRoute{Route: "meta", Key: "systemPrompt.append"} }, "opened", func(s string) bool {
			var p struct {
				Meta struct {
					SP struct{ Append string } `json:"systemPrompt"`
				} `json:"_meta"`
			}
			return json.Unmarshal([]byte(s), &p) == nil && strings.Contains(p.Meta.SP.Append, "Answer in French.")
		}},
		{"env", func(c *AgentConfig) {
			c.Instructions = &InstructionsRoute{Route: "env", Name: "ACPGW_TEST_INSTR", Value: "{file}"}
		}, "env", func(s string) bool {
			_, path, _ := strings.Cut(s, "instr:")
			b, err := os.ReadFile(path)
			return err == nil && strings.Contains(string(b), "Answer in French.") && strings.Contains(string(b), "dunctl mcp")
		}},
		{"arg", func(c *AgentConfig) {
			c.Instructions = &InstructionsRoute{Route: "arg", Args: []string{"--instructions={json}"}}
		}, "args",
			func(s string) bool {
				return strings.Contains(s, `--instructions="`) && strings.Contains(s, "Answer in French.")
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, hs := mcpServer(t, tc.mod)
			putJSON(t, hs, "/mcp/global", rules)
			d := dial(t, hs)
			d.init()
			cwd := t.TempDir()
			sid := d.newSessionIn(cwd)
			got := reply(d.promptAll(sid, tc.ask))
			if !tc.check(got) || (tc.name != "env" && !strings.Contains(got, "dunctl mcp")) {
				t.Fatalf("%s: %q", tc.name, got)
			}
			if tc.name != "prompt" {
				if instr := reply(d.promptAll(sid, "instr")); instr != "" {
					t.Fatalf("%s also prefixed the prompt: %q", tc.name, instr)
				}
				return
			}
			// The desk's history has the person's words only.
			d2 := dial(t, hs)
			d2.init()
			_, seen := d2.load(sid, cwd)
			for _, g := range seen {
				if c := chunkText(g); strings.HasPrefix(c, "user_message_chunk:") && c != "user_message_chunk:instr" {
					t.Fatalf("the history shows %q", c)
				}
			}
		})
	}
}

// The first prompt a slash command: the instructions wait for the first
// real one instead of prefixing the command — the agent's isCommand needs
// the prompt's text to start with the slash, and a prefixed command leaks
// to the model as prompt text (i_1m9vrjzbpc4wsnp8v1rymb).
func TestInstructionsSlashFirst(t *testing.T) {
	t.Parallel()
	rules := ScopeConfig{Rules: "Answer in French.", Servers: []ServerEntry{echoServer(t, "")}}
	_, hs := mcpServer(t, nil)
	putJSON(t, hs, "/mcp/global", rules)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	if got := reply(d.promptAll(sid, "/clear")); got != "hi" {
		t.Fatalf("the slash command's turn: %q", got)
	}
	if got := reply(d.promptAll(sid, "instr-on-slash")); got != "false" {
		t.Fatalf("instructions prefixed onto the slash command: %q", got)
	}
	if got := reply(d.promptAll(sid, "instr")); !strings.HasPrefix(got, "[Instructions for this session") {
		t.Fatalf("the first real prompt's prefix: %q", got)
	}
}

// A session whose process sat idle is stopped, and its next prompt brings
// it back (the fake cannot load: rebuilt, with a note).
func TestIdleStopAndWake(t *testing.T) {
	oldTick, oldIdle, oldProbe := idleTick, idleIn, probeIdle
	idleTick, idleIn, probeIdle = 30*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { idleTick, idleIn, probeIdle = oldTick, oldIdle, oldProbe })
	s, hs := mcpServer(t, nil)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	d.promptAll(sid, "hello")
	a := s.agents["fake"]
	if !testwait.Eventually(t, func() bool { return a.running() == 0 }) {
		t.Fatalf("%d processes still run", a.running())
	}
	seen := d.promptAll(sid, "hello")
	if reply(seen) != "hi" {
		t.Fatalf("after the wake: %+v", seen)
	}
	var note bool
	for _, g := range seen {
		note = note || g.Method == noteSessionRestored
	}
	if !note {
		t.Fatal("no note for the rebuild")
	}
}

// The desk's note reaches an agent the desk initialized, on its route (the
// prompt's prefix here), with no rules or servers configured.
func TestDeskNoteSent(t *testing.T) {
	t.Parallel()
	_, hs := mcpServer(t, nil)
	d := dial(t, hs)
	id := d.request("initialize", map[string]any{"protocolVersion": 1, "clientInfo": map[string]any{"name": "dun-acp-desk"},
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": true, "writeTextFile": true}, "terminal": true}})
	if g, _ := d.until("initialize answer", isResponse(id)); g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	sid := d.newSessionIn(t.TempDir())
	got := reply(d.promptAll(sid, "instr"))
	if !strings.HasPrefix(got, "[Instructions for this session") || !strings.Contains(got, deskNote) {
		t.Fatalf("the first prompt's prefix: %q", got)
	}
}
