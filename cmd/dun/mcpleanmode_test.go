package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// fakeHTTPMCP is a Streamable HTTP MCP server with the named tools.
func fakeHTTPMCP(t *testing.T, names ...string) *httptest.Server {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &msg)
		if len(msg.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any = map[string]any{}
		switch msg.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}}
		case "tools/list":
			var tools []map[string]any
			for _, n := range names {
				tools = append(tools, map[string]any{"name": n, "description": "does " + n, "inputSchema": map[string]any{"type": "object"}})
			}
			result = map[string]any{"tools": tools}
		}
		w.Header().Set("Content-Type", "application/json")
		out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		fmt.Fprint(w, string(out))
	}))
	t.Cleanup(ts.Close)
	return ts
}

// In lean, /mcp mode stores direct or scripted and says what it does to
// the model's tool list and the prompt cache; a no-op says so.
func TestRunViaCmd_Lean(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	ts := fakeHTTPMCP(t, "ping", "pong")
	ws := t.TempDir()
	ctx := context.Background()
	h, err := harness.Start(ctx, harness.Config{Workspace: ws, Lean: true, NonInteractive: true,
		SessionFile: filepath.Join(t.TempDir(), "s.jsonl"), Exec: &harness.HostShell{Dir: ws},
		Servers: []mcpserver.Server{{ID: "vay", URL: ts.URL, Autostart: true}}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, c := range []struct{ args, want string }{
		{"vay direct", "vay: direct (set direct at session) — its 2 tools join the model's list next turn; prompt cache resets"},
		{"vay direct", "vay: mode unchanged (direct (+mcpx)) — set direct at session; the tool list and the prompt cache are as they were"},
		{"vay scripted", "vay: scripted (set scripted at session) — its 2 tools leave the model's list next turn (bash still reaches them: dunctl mcp vay); prompt cache resets"},
		{"vay unset", "vay: mode unchanged (scripted (mcpx)) — unset at session; the tool list and the prompt cache are as they were"},
		{"vay sideways", "usage: /mcp mode <id> direct|scripted|unset [--global|--project|--session] (bare: this session)"},
	} {
		if got := runViaCmd(ctx, h, strings.Fields(c.args)); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.args, got, c.want)
		}
	}
	if _, err := h.SetServerVia(ctx, "vay", mcpserver.ScopeSession, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	if names := strings.Join(h.ToolNames(), ","); !strings.Contains(names, "vay__ping") {
		t.Errorf("tools after direct: %s", names)
	}
}
