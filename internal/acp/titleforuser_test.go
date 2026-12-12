package acp

import (
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A call's title_for_user is its ACP tool_call title, live and on
// session/load; without one, the tool and its argument as before. The
// arguments stay the rawInput either way.
func TestTitleForUser_ToolCallTitle(t *testing.T) {
	live := startCall(&proto.ToolCall{CallID: "c1", Tool: "exec", Args: map[string]any{"command": "go test ./..."},
		TitleForUser: "Running the tests"}, "/w")
	if live.ToolCall == nil || live.ToolCall.Title != "Running the tests" {
		t.Fatalf("live title: %+v", live.ToolCall)
	}
	if raw := string(live.ToolCall.RawInput); raw != `{"command":"go test ./..."}` {
		t.Errorf("rawInput: %s", raw)
	}
	plain := startCall(&proto.ToolCall{CallID: "c2", Tool: "exec", Args: map[string]any{"command": "ls"}, TitleForUser: "  "}, "/w")
	if plain.ToolCall.Title != "bash: ls" {
		t.Errorf("no title: %q", plain.ToolCall.Title)
	}
	ups := replayItems([]proto.HistoryItem{{Kind: "tool_call", CallID: "r1", Tool: "file_read",
		Args: map[string]any{"path": "/w/a.go"}, TitleForUser: "Reading the entry point"}}, "/w")
	if len(ups) != 1 || ups[0].ToolCall == nil || ups[0].ToolCall.Title != "Reading the entry point" {
		t.Errorf("replayed: %+v", ups)
	}
}
