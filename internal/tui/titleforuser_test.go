package tui

import (
	"strings"
	"testing"
)

// titleforuser_test.go: a call's title_for_user is its line in the run, and
// a group shows the latest one (dun/titleforuser.go).

// Live: the line is the title, the call itself is in the pager; replayed
// from history, the same.
func TestTitleForUser_CallLine(t *testing.T) {
	v := tallConvo(t)
	v.send("go")
	v.event(map[string]any{"type": "turn"})
	v.event(map[string]any{"type": "tool_call", "tool": "exec", "call_id": "c1",
		"args": map[string]any{"command": "go test ./internal/x/..."}, "title_for_user": "Running the x package's tests"})
	if got := v.m.activeTool; got != "Running the x package's tests" {
		t.Errorf("status line's tool %q", got)
	}
	v.event(map[string]any{"type": "tool_result", "tool": "exec", "call_id": "c1", "result": "ok\n"})
	run := v.m.convo[runIdx(v.m)].run
	it := run.single()
	if it == nil {
		t.Fatal("no single call")
	}
	line := stripANSI(callLine(it))
	if !strings.HasPrefix(line, "✓ Running the x package's tests") || strings.Contains(line, "go test") {
		t.Errorf("call line %q", line)
	}
	if page := run.page(); !strings.Contains(stripANSI(page.nodes[0].head), "go test ./internal/x/...") {
		t.Errorf("the pager's node does not show the call: %q", page.nodes[0].head)
	}
	if plain := run.plain(); !strings.Contains(plain, "Running the x package's tests") || !strings.Contains(plain, "go test") {
		t.Errorf("plain text (search) %q", plain)
	}

	// Without one, today's line.
	v.event(map[string]any{"type": "tool_call", "tool": "exec", "call_id": "c2", "args": map[string]any{"command": "ls"}})
	v.event(map[string]any{"type": "tool_result", "tool": "exec", "call_id": "c2", "result": "a\n"})
	run = v.m.convo[runIdx(v.m)].run
	if line := stripANSI(callLine(run.items[1])); !strings.Contains(line, "ls") {
		t.Errorf("no title: line %q", line)
	}
}

// A replayed tool_call item carries it the same way.
func TestTitleForUser_Replay(t *testing.T) {
	v := tallConvo(t)
	v.event(map[string]any{"type": "history", "items": []any{
		map[string]any{"kind": "user", "content": "go"},
		map[string]any{"kind": "tool_call", "tool": "file_read", "call_id": "r1", "args": map[string]any{"path": "a.go"}, "title_for_user": "Reading the entry point"},
		map[string]any{"kind": "tool_result", "tool": "file_read", "call_id": "r1", "content": "package a"},
	}})
	i := runIdx(v.m)
	if i < 0 {
		t.Fatal("no run")
	}
	if line := stripANSI(callLine(v.m.convo[i].run.items[0])); !strings.HasPrefix(line, "✓ Reading the entry point") {
		t.Errorf("replayed line %q", line)
	}
}

// A group of calls shows the latest title, the tool and count after it; a
// group with none is as before.
func TestTitleForUser_GroupLine(t *testing.T) {
	items := []*runItem{
		{tool: "file_read", args: map[string]any{"path": "a.go"}, done: true, show: "Reading the config loader"},
		{tool: "file_read", args: map[string]any{"path": "b.go"}, done: true},
		{tool: "file_read", args: map[string]any{"path": "c.go"}, done: true, show: "Reading its tests"},
	}
	if n := groupLen(items); n != 3 {
		t.Fatalf("groupLen = %d", n)
	}
	if got := stripANSI(groupLine(items, 80)); got != "✓ Reading its tests · read ×3" {
		t.Errorf("group line %q", got)
	}
	if got := stripANSI(groupLine(items, 24)); !strings.HasSuffix(got, " · read ×3") || len([]rune(got)) > 24 {
		t.Errorf("narrow group line %q", got)
	}
	for _, it := range items {
		it.show = ""
	}
	if got := stripANSI(groupLine(items, 80)); got != "✓ read ×3: a.go, b.go, c.go" {
		t.Errorf("no titles: %q", got)
	}
}
