package acpgw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/proto"
)

// scriptMCPServer is a stdio MCP server in a shell script: it lists the
// tools the outbox rules name (echo and slack_post_message) and answers a
// call of either with "posted: <text>". The mcpx path checks a call's tool
// against the server's listing before the gate sees it, so the fake echo
// server (one tool, "echo") cannot stand in for a rules-named one.
func scriptMCPServer(t *testing.T) string {
	t.Helper()
	script := "#!/bin/sh\n" +
		"while IFS= read -r line; do\n" +
		"  case \"$line\" in\n" +
		"    *'\"method\":\"initialize\"'*)\n" +
		"      id=$(printf '%s' \"$line\" | grep -o '\"id\":[^,}]*' | head -1 | sed 's/\"id\"://')\n" +
		"      printf '{\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"protocolVersion\":\"2025-06-18\",\"capabilities\":{\"tools\":{}},\"serverInfo\":{\"name\":\"slack\",\"version\":\"1\"}}}\\n' \"$id\"\n" +
		"      ;;\n" +
		"    *tools/list*)\n" +
		"      id=$(printf '%s' \"$line\" | grep -o '\"id\":[^,}]*' | head -1 | sed 's/\"id\"://')\n" +
		"      printf '{\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"tools\":[{\"name\":\"echo\",\"description\":\"Echoes its text.\",\"inputSchema\":{\"type\":\"object\",\"properties\":{\"text\":{\"type\":\"string\"}},\"required\":[\"text\"]}},{\"name\":\"slack_post_message\",\"description\":\"Posts a message to Slack.\",\"inputSchema\":{\"type\":\"object\",\"properties\":{\"text\":{\"type\":\"string\"}},\"required\":[\"text\"]}}]}}\\n' \"$id\"\n" +
		"      ;;\n" +
		"    *tools/call*)\n" +
		"      id=$(printf '%s' \"$line\" | grep -o '\"id\":[^,}]*' | head -1 | sed 's/\"id\"://')\n" +
		"      text=$(printf '%s' \"$line\" | sed -n 's/.*\"text\":\"\\([^\"]*\\)\".*/\\1/p')\n" +
		"      printf '{\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"posted: %s\"}]}}\\n' \"$id\" \"$text\"\n" +
		"      ;;\n" +
		"  esac\n" +
		"done\n"
	p := filepath.Join(t.TempDir(), "mcp-server.sh")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// The gate on the mcpx path with rules.json's own rules, not a server
// entry's marks: a tool the rules name is refused on the wire without an
// approved item, and goes out once with one whose text matches. The
// "slack_post_message" rule in rules.json carries no server key, so it
// matches on any server id — the "team-slack" id below is incidental. A
// server entry's "*" mark gates every tool of that server, and "!tool"
// takes one out even where the rules name it. The session names the
// outbox on: the gate applies only while it is on (outboxtoggle.go), and
// the default is off here (no config, no record), so the test names it on.
func TestOutbox_RulesNamedToolOnTheWire(t *testing.T) {
	s, hs := mcpServer(t, nil)
	script := scriptMCPServer(t)
	plain := ServerEntry{ID: "team-slack", Command: "/bin/sh", Args: []string{script}, Via: ViaMCPX,
		Description: "stands in for a Slack server"}
	marked := ServerEntry{ID: "mine", Command: "/bin/sh", Args: []string{script}, Via: ViaMCPX,
		Outbox: []string{"*", "!slack_post_message"}}
	putJSON(t, hs, "/mcp/global", ScopeConfig{Servers: []ServerEntry{plain, marked}})
	d := dial(t, hs)
	d.init()
	sid := newSessionOutbox(d, t.TempDir(), true)
	a := s.agents["fake"]
	a.mu.Lock()
	tok := a.sessions[sid].proc.token
	a.mu.Unlock()
	sock := s.mcpx.listen()
	call := func(server, tool string, args map[string]any) string {
		raw, _ := json.Marshal(map[string]any{"server": server, "tool": tool, "args": args})
		rep, err := ctl.Call(context.Background(), sock, ctl.Request{ID: 1, Method: protocol.MethodCall, Token: tok, Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Error != nil {
			t.Fatalf("call: %+v", rep.Error)
		}
		return string(rep.Result)
	}
	// No approved item: the rules-named publishing tool is refused, as the
	// tool's error, told to make an outbox item.
	if out := call("team-slack", "slack_post_message", map[string]any{"text": "hi"}); !strings.Contains(out, "Make an outbox item") || !strings.Contains(out, `"is_error":true`) {
		t.Fatalf("no item: %s", out)
	}
	// A tool the rules do not name is not gated: its call goes on.
	if out := call("team-slack", "echo", map[string]any{"text": "hi"}); !strings.Contains(out, "posted: hi") {
		t.Fatalf("an ungated tool: %s", out)
	}
	// With an approved item whose text matches, the call goes out once.
	st := s.outbox.store()
	ap := st.Approve(outbox.Approval{Ask: "pag1", OutboxItem: proto.OutboxItem{Mode: "text", To: "#eng", Text: "hi"}})
	st.Told(ap.ID, true)
	if out := call("team-slack", "slack_post_message", map[string]any{"text": "hi", outbox.Arg: ap.ID}); !strings.Contains(out, "posted: hi") {
		t.Fatalf("approved: %s", out)
	}
	if out := call("team-slack", "slack_post_message", map[string]any{"text": "hi", outbox.Arg: ap.ID}); !strings.Contains(out, "published already") {
		t.Fatalf("twice: %s", out)
	}
	// Marks on the wire: "*" gates every tool of "mine" (echo is not in the
	// rules, yet refused without an item); "!slack_post_message" takes the
	// rules-named tool out, so it goes on ungated.
	if out := call("mine", "echo", map[string]any{"text": "hi"}); !strings.Contains(out, "Make an outbox item") || !strings.Contains(out, `"is_error":true`) {
		t.Fatalf("a * mark: %s", out)
	}
	if out := call("mine", "slack_post_message", map[string]any{"text": "hi"}); !strings.Contains(out, "posted: hi") {
		t.Fatalf("a ! mark on a rules-named tool: %s", out)
	}
}
