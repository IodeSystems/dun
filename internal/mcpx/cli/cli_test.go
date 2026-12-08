package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// fakeSocket serves mcp.* from canned tools: one server "gh", tools
// search (q required, limit integer) and broken (isError), one off.
func fakeSocket(t *testing.T) (env map[string]string, calls *[]protocol.CallParams) {
	t.Helper()
	srv, err := ctl.Listen(filepath.Join(t.TempDir(), "ctl.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	srv.Allow("tok", ctl.Caller{Session: "s1", Role: ctl.RoleParent})
	tool := func(name, desc, in string) protocol.Tool {
		pt := protocol.Tool{Name: name, Description: desc, InputSchema: json.RawMessage(in)}
		d, err := schema.FromTool(pt)
		if err != nil {
			t.Fatal(err)
		}
		pt.Hash = d.Hash
		return pt
	}
	tools := []protocol.Tool{
		tool("broken", "Always fails.", `{"type":"object"}`),
		tool("search", "Search repositories. Returns names.", `{"type":"object","properties":{"q":{"type":"string","description":"the query"},"limit":{"type":"integer"}},"required":["q"]}`),
	}
	docs := []*schema.Doc{}
	for _, tl := range tools {
		d, _ := schema.FromTool(tl)
		docs = append(docs, d)
	}
	hash := schema.ToolsHash(docs)
	var got []protocol.CallParams
	srv.Handle(protocol.MethodServers, func(context.Context, ctl.Caller, json.RawMessage) (any, error) {
		return protocol.ServersResult{Servers: []protocol.Server{
			{ID: "gh", State: protocol.StateRunning, Auth: protocol.Auth{State: protocol.AuthOK}, Tools: 2, ToolsHash: hash, Description: "GitHub repositories and issues"},
			{ID: "jira", State: protocol.StateStopped, Auth: protocol.Auth{State: protocol.AuthNeedsLogin}},
		}}, nil
	})
	srv.Handle(protocol.MethodTools, func(_ context.Context, _ ctl.Caller, raw json.RawMessage) (any, error) {
		var p protocol.ToolsParams
		_ = json.Unmarshal(raw, &p)
		switch p.Server {
		case "gh":
			return protocol.ToolsResult{Server: "gh", ToolsHash: hash, Tools: tools, Off: []string{"delete_repo"}}, nil
		case "jira":
			return nil, &ctl.Error{Message: "jira needs a login", Code: protocol.CodeNeedsLogin}
		}
		return nil, &ctl.Error{Message: "no server " + p.Server, Code: protocol.CodeUnknownServer}
	})
	srv.Handle(protocol.MethodCall, func(_ context.Context, _ ctl.Caller, raw json.RawMessage) (any, error) {
		var p protocol.CallParams
		_ = json.Unmarshal(raw, &p)
		got = append(got, p)
		if p.Tool == "broken" {
			return protocol.CallResult{Content: []protocol.Block{{Type: "text", Text: "it broke"}}, IsError: true}, nil
		}
		return protocol.CallResult{Content: []protocol.Block{{Type: "text", Text: "found: dun"}}, Hash: tools[1].Hash}, nil
	})
	return map[string]string{"DUN_CTL": srv.Path(), "DUN_SESSION_TOKEN": "tok", "DUN_SESSION": "s1"}, &got
}

func run(env map[string]string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run("dunctl mcp", args, IO{Getenv: func(k string) string { return env[k] }, Stdout: &out, Stderr: &errb})
	return code, out.String(), errb.String()
}

func TestRun(t *testing.T) {
	env, calls := fakeSocket(t)

	code, out, _ := run(env)
	want := "MCP servers (dunctl mcp <server> --help lists a server's tools):\n" +
		"- gh (2 tools): GitHub repositories and issues\n" +
		"- jira (needs login)\n"
	if code != 0 || out != want {
		t.Errorf("servers (%d):\n%s\nwant:\n%s", code, out, want)
	}
	code, out, _ = run(env, "gh")
	if code != 0 || !strings.Contains(out, "dunctl mcp gh <tool> [flags]") || !strings.Contains(out, "search") ||
		!strings.Contains(out, "Search repositories.") || strings.Contains(out, "Returns names") || !strings.Contains(out, "switched off for this session: delete_repo") {
		t.Errorf("tools (%d):\n%s", code, out)
	}
	if c2, out2, _ := run(env, "gh", "--help"); c2 != 0 || out2 != out {
		t.Errorf("gh --help differs:\n%s", out2)
	}
	code, out, _ = run(env, "gh", "search", "--help")
	if code != 0 || !strings.Contains(out, "dunctl mcp gh search --q <string> [flags]") || !strings.Contains(out, "--limit <int>") || !strings.Contains(out, "--output text|json") {
		t.Errorf("tool help (%d):\n%s", code, out)
	}
	code, out, _ = run(env, "gh", "search", "--q", "dun", "--limit", "3")
	if code != 0 || out != "found: dun\n" || len(*calls) != 1 || string((*calls)[0].Args) != `{"limit":3,"q":"dun"}` || (*calls)[0].Hash == "" {
		t.Errorf("call (%d) %q %+v", code, out, *calls)
	}
	code, out, _ = run(env, "--output", "json", "gh", "search", "--q", "x")
	var res protocol.CallResult
	if code != 0 || json.Unmarshal([]byte(out), &res) != nil || res.Content[0].Text != "found: dun" {
		t.Errorf("json (%d): %s", code, out)
	}
	// exit codes
	cases := []struct {
		args []string
		code int
		msg  string
	}{
		{[]string{"gh", "broken"}, 1, "it broke"},
		{[]string{"gh", "search"}, 2, "--q"}, // required
		{[]string{"gh", "search", "--q", "x", "--nope", "1"}, 2, "nope"},
		{[]string{"gh", "search", "--q", "x", "--limit", "many"}, 2, "integer"},
		{[]string{"gh", "nope"}, 2, "no tool"},
		{[]string{"gh", "delete_repo"}, 1, "switched off"},
		{[]string{"ghost"}, 2, "no server"},
		{[]string{"jira"}, 3, "login"},
		{[]string{"--frob"}, 2, "unknown flag"},
	}
	for _, c := range cases {
		code, _, errOut := run(env, c.args...)
		if code != c.code || !strings.Contains(errOut, c.msg) {
			t.Errorf("%v: exit %d, want %d; stderr %q", c.args, code, c.code, errOut)
		}
	}
	if code, _, errOut := run(map[string]string{"DUN_HOME": t.TempDir()}); code != 4 || !strings.Contains(errOut, "no socket") {
		t.Errorf("no socket: %d %q", code, errOut)
	}
	// DUN_CTL set and dead: exit 4, no fall through to dund
	if code, _, _ := run(map[string]string{"DUN_CTL": filepath.Join(t.TempDir(), "gone.sock")}); code != 4 {
		t.Errorf("dead DUN_CTL: %d", code)
	}
	if code, out, _ := run(map[string]string{"DUN_HOME": t.TempDir()}, "--help"); code != 0 || !strings.Contains(out, "Exit: 0 ok") {
		t.Errorf("help with no socket: %d %q", code, out)
	}
}

func TestServerLine(t *testing.T) {
	for want, s := range map[string]protocol.Server{
		"- a (1 tool)":                                   {ID: "a", State: protocol.StateRunning, Tools: 1},
		"- b (off): x":                                   {ID: "b", State: protocol.StateOff, Description: "x"},
		"- c (starting)":                                 {ID: "c", State: protocol.StateStarting},
		"- d (not available: start failed)":              {ID: "d", State: protocol.StateFailed, Error: "boom"},
		"- d2 (not available)":                           {ID: "d2", State: protocol.StateFailed},
		"- g (not available: timed out)":                 {ID: "g", State: protocol.StateFailed, Error: "mcp: initialize g: context deadline exceeded"},
		"- h (not available: not installed)":             {ID: "h", State: protocol.StateMissing, Error: "npx: not found"},
		"- i (not available: auth failed)":               {ID: "i", State: protocol.StateFailed, Error: "mcp: 401 Unauthorized"},
		"- j (not available: could not run its command)": {ID: "j", State: protocol.StateFailed, Error: `exec: "uvx": executable file not found in $PATH`},
		"- k (not available: kept exiting)":              {ID: "k", State: protocol.StateFailed, Error: "exited 4 times in 1m0s; not restarted (/bin/x, 1.0)"},
		"- e (starts on first use)":                      {ID: "e", State: protocol.StateStopped},
		"- f (needs login): issue work":                  {ID: "f", State: protocol.StateRunning, Tools: 3, Auth: protocol.Auth{State: protocol.AuthNeedsLogin}, Description: "issue work"},
	} {
		if got := ServerLine(s); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// A clipped description never ends inside an open parenthesis
// (i_1m99g3s3m9qw91121yv5f0, 2026-12-07: "the editor's MCP server mcpshell
// (air-plugin:idea…" reached the model), and one that fits is not clipped.
func TestBlurb(t *testing.T) {
	cases := map[string]string{
		"issue work.": "issue work",
		"the editor's MCP server mcpshell (air-plugin:idea, IntelliJ IDEA 2026.3 Ultimate)": "the editor's MCP server mcpshell (air-plugin:idea…)",
		"Browser automation [Chromium, Firefox and WebKit] through the Playwright driver":   "Browser automation [Chromium, Firefox and WebKit] through…",
		"a (b [c d e f g h i j k l m n o p q r s t u v w x y z aa bb cc dd ee":              "a (b [c d e f g h i j k l m n o p q r s t u v w x y z aa…])",
	}
	for in, want := range cases {
		got := Blurb(in)
		if got != want {
			t.Errorf("Blurb(%q) = %q, want %q", in, got, want)
		}
		if n := len([]rune(got)); n > BlurbMax {
			t.Errorf("Blurb(%q): %d characters", in, n)
		}
	}
}
