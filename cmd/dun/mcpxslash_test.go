package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

func TestSplitArgs(t *testing.T) {
	for in, want := range map[string][]string{
		``:                               nil,
		`dun read --path=./`:             {"dun", "read", "--path=./"},
		`a  --grep="x y" --k='{"a": 1}'`: {"a", "--grep=x y", `--k={"a": 1}`},
		`--q="a\"b\n" b\ c`:              {`--q=a"b\n`, "b c"},
		`--e="" ''`:                      {"--e=", ""},
	} {
		got, err := splitArgs(in)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("splitArgs(%s) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := splitArgs(`--a="open`); err == nil {
		t.Error("an unclosed quote split")
	}
}

// /mcpx keeps the rest of the line as typed: case and quotes.
func TestRouteSlash_MCPX(t *testing.T) {
	var id, action string
	routeSlash(`/MCPX dun read --grep="Foo  Bar" --path=./`, slashRoutes{
		control: func(i, a string) { id, action = i, a },
		reply:   func(m string) { t.Errorf("reply %q", m) },
		server:  func(string, string) { t.Error("server") },
	})
	if id != "mcpx" || action != `dun read --grep="Foo  Bar" --path=./` {
		t.Errorf("routed %q %q", id, action)
	}
}

func mcpxHarness(t *testing.T) (*harness.Harness, string) {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	h, err := harness.Start(context.Background(), harness.Config{Workspace: ws, SessionFile: filepath.Join(t.TempDir(), "s.jsonl"),
		Servers: []mcpserver.Server{}, Exec: &harness.HostShell{Dir: ws}, NonInteractive: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h, ws
}

// /mcpx dun read is the model's read: the same text after the flags line;
// --list names dun's tools; a bad flag shows the tool's flags.
func TestMCPXSlash_DunRead(t *testing.T) {
	h, ws := mcpxHarness(t)
	_ = os.WriteFile(filepath.Join(ws, "a.go"), []byte("package a\n\n// Token is the thing.\nfunc Token() {}\n"), 0o644)
	ctx := context.Background()

	got := mcpxSlash(ctx, h, `dun read --path=a.go --outline=true`)
	var tc llm.ToolCall
	tc.Function.Name, tc.Function.Arguments = "read", `{"outline":true,"path":"a.go"}`
	want, err := h.Session.Dispatch(ctx, tc)
	if err != nil {
		t.Fatal(err)
	}
	head, body, _ := strings.Cut(got, "\n")
	flags, text, _ := strings.Cut(body, "\n")
	if head != `/mcpx dun read {"outline":true,"path":"a.go"}` || flags != "[ok]" || text != want.Text {
		t.Errorf("/mcpx dun read:\n%s\nthe model's read:\n%s", got, want.Text)
	}

	if got := mcpxSlash(ctx, h, `dun read --path a.go --grep Token`); !strings.Contains(got, "a.go:4:func Token() {}") {
		t.Errorf("--k v form, grep:\n%s", got)
	}
	if got := mcpxSlash(ctx, h, `dun read --path=missing.go`); !strings.Contains(got, "\n[error]\n") {
		t.Errorf("a failed read is not flagged:\n%s", got)
	}

	list := mcpxSlash(ctx, h, "--list")
	for _, w := range []string{"dun <tool> [flags]", "\n  bash ", "\n  read ", "\n  write "} {
		if !strings.Contains(list, w) {
			t.Errorf("--list has no %q:\n%s", w, list)
		}
	}

	bad := mcpxSlash(ctx, h, `dun read --pth=a.go`)
	if !strings.HasPrefix(bad, "mcpx: ") || !strings.Contains(bad, "--[no-]outline") || !strings.Contains(bad, "/mcpx dun read --path <string>") {
		t.Errorf("bad flag:\n%s", bad)
	}
	if got := mcpxSlash(ctx, h, `dun read`); !strings.HasPrefix(got, "mcpx: ") || !strings.Contains(got, "path") {
		t.Errorf("missing required path:\n%s", got)
	}
	if got := mcpxSlash(ctx, h, `dun nope`); !strings.Contains(got, `has no tool "nope"`) {
		t.Errorf("unknown tool:\n%s", got)
	}
	if got := mcpxSlash(ctx, h, `nosuch`); !strings.Contains(got, "nosuch") || !strings.HasPrefix(got, "mcpx: ") {
		t.Errorf("unknown server:\n%s", got)
	}
	if got := mcpxSlash(ctx, h, `dun read --help`); !strings.Contains(got, "--[no-]outline") {
		t.Errorf("--help:\n%s", got)
	}
}

// fakeMCPX is a session with one MCP server, srv, running, and a stopped
// one, idle.
type fakeMCPX struct{}

func (fakeMCPX) HandTools() []llm.ToolDef { return nil }
func (fakeMCPX) CallByHand(context.Context, string, json.RawMessage) (llm.ToolResult, bool, error) {
	return llm.ToolResult{}, false, nil
}
func (fakeMCPX) MCPX(_ context.Context, method string, params, out any) error {
	var v any
	switch method {
	case protocol.MethodServers:
		v = protocol.ServersResult{Servers: []protocol.Server{{ID: "idle", State: protocol.StateStopped}, {ID: "srv", State: protocol.StateRunning, Tools: 1}}}
	case protocol.MethodTools:
		v = protocol.ToolsResult{Server: "srv", Tools: []protocol.Tool{{Name: "echo", Description: "Say it back. More words.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"msg":{"type":"string"}},"required":["msg"]}`)}}}
	case protocol.MethodCall:
		p := params.(protocol.CallParams)
		var a map[string]string
		_ = json.Unmarshal(p.Args, &a)
		v = protocol.CallResult{Content: []protocol.Block{{Type: "text", Text: a["msg"]}}, IsError: true}
	}
	b, _ := json.Marshal(v)
	return json.Unmarshal(b, out)
}

// An MCP server's tool: listed under its server, called through mcp.call,
// its result as dun mcp call prints it after the flags line.
func TestMCPXSlash_MCPServer(t *testing.T) {
	ctx := context.Background()
	if got := mcpxSlash(ctx, fakeMCPX{}, "srv echo --msg=hi"); got != "/mcpx srv echo {\"msg\":\"hi\"}\n[error]\nhi\n" {
		t.Errorf("call: %q", got)
	}
	list := mcpxSlash(ctx, fakeMCPX{}, "--list")
	for _, w := range []string{"dun <tool> [flags]  (0 tools", "idle: stopped — /mcpx idle starts it", "srv <tool> [flags]  (1 tools", "\n  echo    Say it back."} {
		if !strings.Contains(list, w) {
			t.Errorf("--list has no %q:\n%s", w, list)
		}
	}
	if got := mcpxSlash(ctx, fakeMCPX{}, "srv echo"); !strings.Contains(got, "--msg") || !strings.HasPrefix(got, "mcpx: ") {
		t.Errorf("missing required msg:\n%s", got)
	}
}
