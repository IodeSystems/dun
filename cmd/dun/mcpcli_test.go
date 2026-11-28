package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	ctlpkg "github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

const fakeMCPEnv = "DUN_TEST_FAKE_MCP"

// fakeStdioMCP serves echo (text in, text out), img (a PNG) and fail
// (isError) on stdin/stdout.
func fakeStdioMCP() {
	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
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
			rep["result"] = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}}
		case "tools/list":
			rep["result"] = map[string]any{"tools": []map[string]any{
				{"name": "echo", "description": "Say it back. Twice if asked.", "inputSchema": map[string]any{"type": "object",
					"properties": map[string]any{"text": map[string]any{"type": "string", "description": "what to say"}}, "required": []string{"text"}}},
				{"name": "img", "description": "A picture.", "inputSchema": map[string]any{"type": "object"}},
				{"name": "fail", "description": "Fails.", "inputSchema": map[string]any{"type": "object"}},
			}}
		case "tools/call":
			switch msg.Params.Name {
			case "echo":
				t, _ := msg.Params.Arguments["text"].(string)
				rep["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": "echo: " + t}}}
			case "img":
				rep["result"] = map[string]any{"content": []map[string]any{{"type": "image", "mimeType": "image/png", "data": "aGk="}}}
			default:
				rep["result"] = map[string]any{"content": []map[string]any{{"type": "text", "text": "it broke"}}, "isError": true}
			}
		default:
			rep["error"] = map[string]any{"code": -32601, "message": "no " + msg.Method}
		}
		_ = out.Encode(rep)
	}
}

// mcpHome is a DUN_HOME whose mcp.json has the fake server.
func mcpHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	b, _ := json.Marshal(map[string]any{"servers": []map[string]any{
		{"id": "fake", "command": os.Args[0], "env": []string{fakeMCPEnv + "=1"}, "autostart": true}}})
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

type cliRun struct {
	code           int
	stdout, stderr string
}

func runCLI(t *testing.T, env map[string]string, cwd string, args ...string) cliRun {
	t.Helper()
	var out, errb bytes.Buffer
	c := &mcpCLI{getenv: func(k string) string { return env[k] }, cwd: cwd, home: env["DUN_HOME"], stdin: strings.NewReader(""), stdout: &out, stderr: &errb}
	code := runMCPCLI(c, args)
	return cliRun{code, out.String(), errb.String()}
}

func TestMCPCLI_DundSocket(t *testing.T) {
	home := mcpHome(t)
	svc, err := dund.New(filepath.Join(home, "dund"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	sock := filepath.Join(home, "m.sock")
	m, err := svc.ServeMCP(sock, home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	env := map[string]string{"DUN_HOME": home, "DUN_MCP_SOCK": sock}
	cwd := t.TempDir()

	if r := runCLI(t, env, cwd, "list"); r.code != 0 || !strings.Contains(r.stdout, "\n- fake (starts on first use)\n") {
		t.Fatalf("list: %+v", r)
	}
	if r := runCLI(t, env, cwd, "tools", "fake"); r.code != 0 || !strings.Contains(r.stdout, "dun mcp call fake <tool>") || !strings.Contains(r.stdout, "echo") {
		t.Errorf("tools: %+v", r)
	}
	if r := runCLI(t, env, cwd, "call", "fake", "echo", "--text", "hi"); r.code != 0 || r.stdout != "echo: hi\n" {
		t.Errorf("call: %+v", r)
	}
	if r := runCLI(t, env, cwd, "call", "fake", "echo", "--text", "hi", "--output", "json"); r.code != 0 || !strings.Contains(r.stdout, `"is_error":false`) {
		t.Errorf("call json: %+v", r)
	}
	if r := runCLI(t, env, cwd, "call", "fake", "echo"); r.code != 2 {
		t.Errorf("missing required flag: %+v", r)
	}
	if r := runCLI(t, env, cwd, "call", "fake", "echo", "--help"); r.code != 0 || !strings.Contains(r.stdout, "--text") {
		t.Errorf("tool help: %+v", r)
	}
	if r := runCLI(t, env, cwd, "call", "fake", "fail"); r.code != 1 || !strings.Contains(r.stderr, "it broke") {
		t.Errorf("isError: %+v", r)
	}
	if r := runCLI(t, env, cwd, "call", "nope", "x"); r.code != 2 {
		t.Errorf("unknown server: %+v", r)
	}
	out := filepath.Join(t.TempDir(), "o")
	if r := runCLI(t, env, cwd, "call", "fake", "img", "--out-dir", out); r.code != 0 || !strings.Contains(r.stdout, filepath.Join(out, "img-1.png")) {
		t.Errorf("img: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "img-1.png")); string(b) != "hi" {
		t.Errorf("img file %q", b)
	}

	// gen: the cache's path, nothing written in the project; --out writes
	// there and only there.
	r := runCLI(t, env, cwd, "gen", "python", "fake")
	if r.code != 0 || !strings.HasPrefix(strings.TrimSpace(r.stdout), filepath.Join(home, "mcp", "gen", "python")) {
		t.Fatalf("gen: %+v", r)
	}
	gdir := filepath.Join(t.TempDir(), "gen")
	r = runCLI(t, env, cwd, "gen", "ts", "fake", "--out", gdir)
	if r.code != 0 {
		t.Fatalf("gen --out: %+v", r)
	}
	ents, _ := os.ReadDir(gdir)
	if len(ents) < 2 {
		t.Errorf("gen --out wrote %d files", len(ents))
	}
	if ents, _ := os.ReadDir(cwd); len(ents) != 0 {
		t.Errorf("gen wrote into the working directory: %v", ents)
	}
	if r := runCLI(t, env, cwd, "gen", "rust", "fake"); r.code != 2 {
		t.Errorf("gen rust: %+v", r)
	}
}

// No session and no dund: call starts the server itself and says so; the
// others exit 4.
func TestMCPCLI_OneShot(t *testing.T) {
	home := mcpHome(t)
	env := map[string]string{"DUN_HOME": home, "DUN_MCP_SOCK": filepath.Join(home, "none.sock")}
	cwd := t.TempDir()
	r := runCLI(t, env, cwd, "call", "fake", "echo", "--text", "one")
	if r.code != 0 || r.stdout != "echo: one\n" || !strings.Contains(r.stderr, "no session or dund: started fake for one call") {
		t.Errorf("one-shot: %+v", r)
	}
	if r := runCLI(t, env, cwd, "list"); r.code != 4 {
		t.Errorf("list with no socket: %+v", r)
	}
	// In a dun session's command with no DUN_CTL: never the person's
	// socket, and no one-shot.
	env["DUN_SESSION_ID"] = "s1"
	if r := runCLI(t, env, cwd, "call", "fake", "echo", "--text", "x"); r.code != 4 || strings.Contains(r.stderr, "one call") {
		t.Errorf("in a session: %+v", r)
	}
}

// A one-shot call's start error keeps none of the server's secrets: an
// argument's, an expanded header's an upstream echoed.
func TestMCPCLI_OneShotRedacts(t *testing.T) {
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden for "+r.Header.Get("Authorization"), http.StatusForbidden)
	}))
	defer echo.Close()
	t.Setenv("M2_TOK", "hdrsecret-1234")
	home := t.TempDir()
	b, _ := json.Marshal(map[string]any{"servers": []map[string]any{
		{"id": "broke", "command": "sh", "args": []string{"-c", `echo "bad flags: $*" >&2; exit 1`, "sh", "--token", "argsecret-1234"}, "autostart": true},
		{"id": "web", "url": echo.URL, "headers": map[string]string{"Authorization": "Bearer $M2_TOK"}, "autostart": true}}})
	if err := os.WriteFile(filepath.Join(home, "mcp.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DUN_HOME", home)
	env := map[string]string{"DUN_HOME": home, "DUN_MCP_SOCK": filepath.Join(home, "none.sock")}
	for _, id := range []string{"broke", "web"} {
		r := runCLI(t, env, t.TempDir(), "call", id, "x")
		if r.code == 0 || strings.Contains(r.stderr+r.stdout, "secret-1234") || !strings.Contains(r.stderr, "[redacted]") {
			t.Errorf("%s: %+v", id, r)
		}
	}
}

func TestMCPCLI_Scopes(t *testing.T) {
	home := mcpHome(t)
	env := map[string]string{"DUN_HOME": home}
	cwd := t.TempDir()
	if r := runCLI(t, env, cwd, "add", "notes", "--env", "K=$V", "notes-mcp", "--serve", "-v"); r.code != 0 {
		t.Fatalf("add: %+v", r)
	}
	f, _ := mcpserver.ReadConfig(mcpserver.UserServersFile())
	var got *mcpserver.Spec
	for i := range f.Servers {
		if f.Servers[i].ID == "notes" {
			got = &f.Servers[i]
		}
	}
	if got == nil || got.Command != "notes-mcp" || !reflect.DeepEqual(got.Args, []string{"--serve", "-v"}) || got.Env[0] != "K=$V" || got.Autostart == nil || !*got.Autostart {
		t.Fatalf("global entry %+v", got)
	}
	if r := runCLI(t, env, cwd, "add", "proj", "--project", "proj-mcp"); r.code != 0 || !strings.Contains(r.stdout, "project scope") {
		t.Fatalf("add --project: %+v", r)
	}
	ids := func() map[string]bool {
		all, err := mcpserver.Resolve(cwd, cwd, "", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, s := range all {
			out[s.ID] = s.Autostart
		}
		return out
	}
	if s := ids(); !s["proj"] || !s["notes"] {
		t.Fatalf("resolved %v", s)
	}
	if r := runCLI(t, env, cwd, "disable", "notes", "--project"); r.code != 0 {
		t.Fatalf("disable: %+v", r)
	}
	if s := ids(); s["notes"] {
		t.Error("notes still on in the project")
	}
	if r := runCLI(t, env, t.TempDir(), "list"); r.code != 4 {
		t.Errorf("no socket: %+v", r)
	}
	if r := runCLI(t, env, cwd, "enable", "nope"); r.code != 2 {
		t.Errorf("enable unknown: %+v", r)
	}
	if r := runCLI(t, env, cwd, "remove", "proj", "--project"); r.code != 0 {
		t.Fatalf("remove --project: %+v", r)
	}
	if r := runCLI(t, env, cwd, "remove", "notes"); r.code != 0 {
		t.Fatalf("remove: %+v", r)
	}
	if s := ids(); len(s) != 1 || !s["fake"] {
		t.Errorf("after removes: %v", s)
	}
	if r := runCLI(t, env, cwd, "login", "fake"); r.code != 2 || !strings.Contains(r.stderr, "does not log in with OAuth") {
		t.Errorf("login a stdio server: %+v", r)
	}
	if r := runCLI(t, env, cwd, "add", "x"); r.code != 2 {
		t.Errorf("add with no command: %+v", r)
	}
	if r := runCLI(t, env, cwd, "add", "--session", "x", "cmd"); r.code != 4 {
		t.Errorf("add --session with no session: %+v", r)
	}

	// --session goes to the session's socket as mcp.scope.
	srv, err := ctlpkg.Listen(filepath.Join(t.TempDir(), "s.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.Allow("tok", ctlpkg.Caller{Session: "s1", Role: ctlpkg.RoleParent})
	var seen []protocol.ScopeParams
	srv.Handle(protocol.MethodScope, func(_ context.Context, _ ctlpkg.Caller, p json.RawMessage) (any, error) {
		var sp protocol.ScopeParams
		_ = json.Unmarshal(p, &sp)
		seen = append(seen, sp)
		return protocol.ScopeResult{Message: sp.Server + " done"}, nil
	})
	senv := map[string]string{"DUN_HOME": home, "DUN_CTL": srv.Path(), "DUN_SESSION_TOKEN": "tok", "DUN_SESSION": "s1"}
	// No person token file: the model's DUN_SESSION_TOKEN is not sent.
	if r := runCLI(t, senv, cwd, "add", "--session", "tmp", "https://example.com/mcp"); r.code != 1 || !strings.Contains(r.stderr, "no person token") || len(seen) != 0 {
		t.Fatalf("add --session with no person token: %+v %v", r, seen)
	}
	srv.Allow("ptok", ctlpkg.Caller{Session: "s1", Role: ctlpkg.RolePerson})
	if _, err := ctlpkg.WritePersonToken("s1", home, "ptok"); err != nil {
		t.Fatal(err)
	}
	var tokens []string
	srv.Handle(protocol.MethodScope, func(_ context.Context, c ctlpkg.Caller, p json.RawMessage) (any, error) {
		var sp protocol.ScopeParams
		_ = json.Unmarshal(p, &sp)
		seen = append(seen, sp)
		tokens = append(tokens, c.Role)
		return protocol.ScopeResult{Message: sp.Server + " done"}, nil
	})
	if r := runCLI(t, senv, cwd, "add", "--session", "tmp", "https://example.com/mcp"); r.code != 0 || r.stdout != "tmp done\n" {
		t.Fatalf("add --session: %+v", r)
	}
	if r := runCLI(t, senv, cwd, "disable", "fake", "--session"); r.code != 0 {
		t.Fatalf("disable --session: %+v", r)
	}
	var spec mcpserver.Spec
	if len(tokens) != 2 || tokens[0] != ctlpkg.RolePerson {
		t.Errorf("mcp.scope roles %v: want the person's token", tokens)
	}
	if len(seen) != 2 || seen[0].Op != "add" || json.Unmarshal(seen[0].Spec, &spec) != nil || spec.URL != "https://example.com/mcp" || seen[1].Op != "disable" || seen[1].Server != "fake" {
		t.Errorf("mcp.scope calls %+v", seen)
	}
}

func TestParseMCPEdit(t *testing.T) {
	for _, c := range []struct {
		verb string
		args []string
		want mcpEdit
		err  bool
	}{
		{"add", []string{"gh", "npx", "-y", "@x/gh", "--flag"}, mcpEdit{Verb: "add", ID: "gh", Spec: mcpserver.Spec{ID: "gh", Command: "npx", Args: []string{"-y", "@x/gh", "--flag"}}}, false},
		{"add", []string{"lin", "--project", "--header", "X-Key: $K", "https://mcp.linear.app/mcp"}, mcpEdit{Verb: "add", ID: "lin", Scope: "project",
			Spec: mcpserver.Spec{ID: "lin", URL: "https://mcp.linear.app/mcp", Headers: map[string]string{"X-Key": "$K"}}}, false},
		{"add", []string{"a", "--timeout=30", "--", "--weird-cmd"}, mcpEdit{Verb: "add", ID: "a", Spec: mcpserver.Spec{ID: "a", Command: "--weird-cmd", Timeout: 30}}, false},
		{"add", []string{"a", "--session=s9", "cmd"}, mcpEdit{Verb: "add", ID: "a", Scope: "session", Session: "s9", Spec: mcpserver.Spec{ID: "a", Command: "cmd"}}, false},
		{"add", []string{"a", "https://x", "extra"}, mcpEdit{}, true},
		{"add", []string{"a", "--bearer", "t", "cmd"}, mcpEdit{}, true},
		{"add", []string{"a", "--global", "--project", "cmd"}, mcpEdit{}, true},
		{"add", []string{"a", "--nope", "cmd"}, mcpEdit{}, true},
		{"remove", []string{"gh", "--session", "s2"}, mcpEdit{Verb: "remove", ID: "gh", Scope: "session", Session: "s2"}, false},
		{"enable", []string{"--project", "gh"}, mcpEdit{Verb: "enable", ID: "gh", Scope: "project"}, false},
		{"disable", []string{"gh", "other"}, mcpEdit{}, true},
		{"disable", []string{"gh", "--x"}, mcpEdit{}, true},
	} {
		got, err := parseMCPEdit(c.verb, c.args)
		if (err != nil) != c.err {
			t.Errorf("%s %v: err %v", c.verb, c.args, err)
			continue
		}
		if !c.err && !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %v:\n got %+v\nwant %+v", c.verb, c.args, got, c.want)
		}
	}
}
