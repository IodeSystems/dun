package acpgw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// A server the gateway's scopes only name is dun's: through dund's mcp
// socket when dund runs, with dund's token, which the agent never sees.
func TestMCPXThroughDund(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	dund, err := ctl.Listen(filepath.Join(dir, "mcp.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dund.Close)
	dund.SetAuth(func(tok string) (ctl.Caller, bool) { return ctl.Caller{Role: ctl.RoleOwner}, tok == "owner" })
	var mu sync.Mutex
	var asked []string
	answer := func(method string, res any) {
		dund.Handle(method, func(_ context.Context, _ ctl.Caller, params json.RawMessage) (any, error) {
			mu.Lock()
			asked = append(asked, method+" "+string(params))
			mu.Unlock()
			return res, nil
		})
	}
	answer(protocol.MethodServers, map[string]any{"servers": []any{map[string]any{"id": "gh", "state": "running", "auth": map[string]any{"state": "none"}, "tools": 1}}})
	answer(protocol.MethodTools, map[string]any{"server": "gh", "tools_hash": "x", "tools": []any{map[string]any{"name": "t", "description": "d", "input_schema": map[string]any{"type": "object"}, "hash": "h"}}})
	answer(protocol.MethodCall, map[string]any{"content": []any{map[string]any{"type": "text", "text": "from dund"}}, "is_error": false, "hash": "h"})
	s.mcpx.dund = func() (string, string, bool) { return dund.Path(), "owner", true }
	on := true
	putJSON(t, hs, "/mcp/global", ScopeConfig{Servers: []ServerEntry{{ID: "gh", On: &on}}})
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	sid := d.newSessionIn(cwd)
	a := s.agents["fake"]
	a.mu.Lock()
	tok := a.sessions[sid].proc.token
	a.mu.Unlock()
	call := func(method string, params any) ctl.Reply {
		raw, _ := json.Marshal(params)
		rep, err := ctl.Call(context.Background(), s.mcpx.listen(), ctl.Request{ID: 1, Method: method, Token: tok, Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	if rep := call(protocol.MethodServers, nil); rep.Error != nil || !strings.Contains(string(rep.Result), `"state":"running"`) {
		t.Fatalf("servers: %s %+v", rep.Result, rep.Error)
	}
	if rep := call(protocol.MethodCall, map[string]any{"server": "gh", "tool": "t"}); rep.Error != nil || !strings.Contains(string(rep.Result), "from dund") {
		t.Fatalf("call: %s %+v", rep.Result, rep.Error)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) < 2 || !strings.Contains(strings.Join(asked, "\n"), `"workspace":"`+cwd+`"`) {
		t.Fatalf("dund was asked: %q", asked)
	}
}
