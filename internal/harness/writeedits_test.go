package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/planfile"
)

// dispatchCall dispatches one call with an id, as a turn does.
func dispatchCall(t *testing.T, h *Harness, id, name string, args map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(args)
	tc := llm.ToolCall{ID: id}
	tc.Function.Name, tc.Function.Arguments = name, string(b)
	out, err := h.Session.Dispatch(context.Background(), tc)
	if err != nil {
		t.Fatal(err)
	}
	return out.Text
}

// Every form of dun's write reaches the client as file_write or
// file_edit, with the file's edit: content, old/new, section, node and a
// write of the plan file (which dun writes itself, not the file tools).
// bash and read are exec and file_read.
func Test_WriteEventsNamesAndEdits(t *testing.T) {
	parallel(t)
	var mu sync.Mutex
	starts := map[string]ToolStart{}
	ends := map[string]ToolEnd{}
	h, ws := harness(t, func(c *Config) {
		c.OnToolStart = func(e ToolStart) { mu.Lock(); starts[e.CallID] = e; mu.Unlock() }
		c.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends[e.CallID] = e; mu.Unlock() }
	})
	md := filepath.Join(ws, "r.md")
	gof := filepath.Join(ws, "p.go")
	_ = os.WriteFile(gof, []byte(outlineGoFile(2)), 0o644)
	plan := planfile.Header + "# Plan: x\n\n## 1 [ ] a\ndone when: y\n"

	calls := []struct {
		id, name string
		args     map[string]any
		tool     string
		path     string
		check    func(e FileEdit) bool
	}{
		{"c1", "write", map[string]any{"path": "r.md", "content": "# Doc\n\n## Setup\n\nold\n"}, "file_write", md,
			func(e FileEdit) bool { return e.Created && strings.Contains(e.NewText, "old") }},
		{"c2", "write", map[string]any{"path": "r.md", "old": "old\n", "new": "mid\n"}, "file_edit", md,
			func(e FileEdit) bool { return strings.Contains(e.OldText, "old") && strings.Contains(e.NewText, "mid") }},
		{"c3", "write", map[string]any{"path": "r.md", "section": "setup", "content": "sect\n"}, "file_edit", md,
			func(e FileEdit) bool {
				return strings.Contains(e.OldText, "mid") && strings.Contains(e.NewText, "sect")
			}},
		{"c4", "write", map[string]any{"path": "p.go", "node": "func F1", "content": "func F1() int { return 100 }"}, "file_edit", gof,
			func(e FileEdit) bool {
				return strings.Contains(e.NewText, "return 100") && !strings.Contains(e.OldText, "return 100")
			}},
		{"c5", "write", map[string]any{"path": "$DUN_PLAN", "content": plan}, "file_edit", h.planPath(),
			func(e FileEdit) bool {
				return strings.Contains(e.NewText, "# Plan: x") && !strings.Contains(e.OldText, "# Plan: x")
			}},
	}
	dispatchCall(t, h, "r0", "read", map[string]any{"path": "p.go", "outline": true})
	for _, c := range calls {
		if out := dispatchCall(t, h, c.id, c.name, c.args); strings.HasPrefix(out, "ERROR") {
			t.Fatalf("%s: %s", c.id, out)
		}
	}
	dispatchCall(t, h, "b1", "bash", map[string]any{"command": "true"})

	mu.Lock()
	defer mu.Unlock()
	for _, c := range calls {
		s, e := starts[c.id], ends[c.id]
		if s.Tool != c.tool || e.Tool != c.tool {
			t.Errorf("%s: start %q end %q, want %q", c.id, s.Tool, e.Tool, c.tool)
		}
		if len(e.Edits) != 1 || e.Edits[0].Path != c.path || !c.check(e.Edits[0]) {
			t.Errorf("%s: edits %+v", c.id, e.Edits)
		}
	}
	if starts["r0"].Tool != "file_read" || starts["b1"].Tool != "exec" || ends["b1"].Tool != "exec" {
		t.Errorf("read/bash: %q %q %q", starts["r0"].Tool, starts["b1"].Tool, ends["b1"].Tool)
	}
	// The plan write's edit is in the sidecar too, for a replay.
	if got := h.store.edits()["c5"]; len(got) != 1 {
		t.Errorf("plan write not in the sidecar: %+v", got)
	}
}

// The history names dun's calls as the live events do, a result by its
// call's arguments; legacy names are unchanged.
func Test_HistoryClientNames(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	ctx := context.Background()
	at := int64(0)
	add := func(kind agent.EntryKind, tool, id, content string) {
		at++
		if err := h.store.Append(ctx, "", agent.Entry{Kind: kind, ToolName: tool, ToolCallID: id, Content: content, CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ tool, id, args string }{
		{"bash", "1", `{"command":"ls"}`},
		{"read", "2", `{"path":"a.go"}`},
		{"write", "3", `{"path":"a.go","content":"x"}`},
		{"write", "4", `{"path":"a.go","old":"x","new":"y"}`},
		{"write", "5", `{"path":"a.go","node":"func F","content":"x"}`},
		{"write", "6", `{"path":"$DUN_PLAN","content":"# Plan: x\n"}`},
		{"write", "7", `{"path":"` + h.planPath() + `","content":"# Plan: x\n"}`},
		{"file_edit", "8", `{"path":"a.go","edits":[{"old":"x","new":"y"}]}`},
	} {
		add(agent.KindToolCall, c.tool, c.id, c.args)
		add(agent.KindToolResult, c.tool, c.id, "ok")
	}
	want := map[string]string{"1": "exec", "2": "file_read", "3": "file_write", "4": "file_edit", "5": "file_edit", "6": "file_edit", "7": "file_edit", "8": "file_edit"}
	for name, items := range map[string][]HistoryItem{"live": h.History(), "file": SessionHistory(h.store.path)} {
		n := 0
		for _, it := range items {
			if it.Kind != "tool_call" && it.Kind != "tool_result" {
				continue
			}
			n++
			if it.Tool != want[it.CallID] {
				t.Errorf("%s: %s %s is %q, want %q", name, it.Kind, it.CallID, it.Tool, want[it.CallID])
			}
		}
		if n != 2*len(want) {
			t.Errorf("%s: %d tool items", name, n)
		}
	}
}
