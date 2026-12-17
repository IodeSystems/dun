package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// agentNotes are the _dun/agent notifications among ext, decoded.
func agentNotes(t *testing.T, ext []string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, e := range ext {
		if !strings.HasPrefix(e, noteAgent+" ") {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(e, noteAgent+" ")), &m); err != nil {
			t.Fatalf("%s: %v", e, err)
		}
		out = append(out, m)
	}
	return out
}

// A view of child 2 is the engine's agent view: its history comes as
// _dun/agent with history, its brief and its spawning call's line, each entry after it as updates,
// a tell as the engine's tell and its answer as told; another child's
// events and those after the leave are not passed on.
func TestChildView(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	call := func(method string, p map[string]any) {
		t.Helper()
		p["sessionId"] = sid
		if _, err := r.cc.CallExtension(context.Background(), method, p); err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	cmd := func(action, content string) {
		t.Helper()
		c := r.d.next()
		a, ok := c.Payload.(*proto.AgentCmd)
		if !ok || a.ID != "2" || a.Action != action || a.Content != content {
			t.Fatalf("sent %s %+v, want agent 2 %s %q", c.Type, c.Payload, action, content)
		}
	}
	r.d.emit(&proto.ToolCall{CallID: "sp", Tool: "agent", TitleForUser: "Fix the flaky tests"},
		&proto.ToolResult{CallID: "sp", Tool: "agent", Agent: 2})
	r.barrier()
	r.ed.takeExt()
	call(methodAgentView, map[string]any{"agent": 2})
	cmd("view", "")
	r.d.emit(
		&proto.AgentHistory{Agent: 3, Prompt: "not viewed"},
		&proto.AgentHistory{Agent: 2, Prompt: "fix the tests", Items: []proto.HistoryItem{
			{Kind: "user", Content: "fix the tests"},
			{Kind: "tool_call", CallID: "c1", Tool: "exec", TitleForUser: "Run the tests", Args: map[string]any{"command": "go test"}},
			{Kind: "tool_result", CallID: "c1", Tool: "exec", Content: "ok"},
		}},
		&proto.AgentEntry{Agent: 2, Items: []proto.HistoryItem{{Kind: "assistant", Content: "fixed"}}},
	)
	got := agentNotes(t, r.ed.waitExt(t, 2))
	if len(got) != 2 {
		t.Fatalf("notes %v", got)
	}
	h, e := got[0], got[1]
	if h["agent"] != float64(2) || h["history"] != true || h["prompt"] != "fix the tests" || h["title"] != "Fix the flaky tests" || h["sessionId"] != string(sid) {
		t.Fatalf("history %v", h)
	}
	if ups, _ := h["updates"].([]any); len(ups) != 3 || !strings.Contains(mustJSON(ups[1]), "Run the tests") {
		t.Fatalf("history updates %v", h["updates"])
	}
	if ups, _ := e["updates"].([]any); e["history"] != nil || len(ups) != 1 || !strings.Contains(mustJSON(ups[0]), "fixed") {
		t.Fatalf("entry %v", e)
	}

	call(methodAgentTell, map[string]any{"agent": 2, "text": "also lint"})
	cmd("tell", "also lint")
	r.d.emit(&proto.AgentTold{Agent: 2, Message: "Told agent #2."})
	if got := agentNotes(t, r.ed.waitExt(t, 1)); len(got) != 1 || got[0]["told"] != "Told agent #2." {
		t.Fatalf("told %v", got)
	}

	call(methodAgentLeave, map[string]any{"agent": 2})
	cmd("leave", "")
	r.d.emit(&proto.AgentEntry{Agent: 2, Items: []proto.HistoryItem{{Kind: "assistant", Content: "late"}}})
	r.barrier()
	if got := agentNotes(t, r.ed.takeExt()); len(got) != 0 {
		t.Fatalf("after the leave: %v", got)
	}
}

// A request with no child, or an empty tell, is refused; so is another
// session's.
func TestChildViewRefused(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	for _, tc := range []struct {
		method string
		params map[string]any
		code   int
	}{
		{methodAgentView, map[string]any{"sessionId": sid}, -32602},
		{methodAgentTell, map[string]any{"sessionId": sid, "agent": 1, "text": "  "}, -32602},
		{methodAgentView, map[string]any{"sessionId": "nope", "agent": 1}, -32002},
	} {
		_, err := r.cc.CallExtension(context.Background(), tc.method, tc.params)
		re, ok := err.(*sdk.RequestError)
		if !ok || re.Code != tc.code {
			t.Errorf("%s %v: %v, want code %d", tc.method, tc.params, err, tc.code)
		}
	}
}

// A new link to dund (it restarted) asks again for the views open, since
// dund let the old link's go.
func TestChildViewAfterRelink(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	if _, err := r.cc.CallExtension(context.Background(), methodAgentView, map[string]any{"sessionId": sid, "agent": 2}); err != nil {
		t.Fatal(err)
	}
	r.d.next()
	r.d.restart("e2", nil)
	for {
		c := r.d.next()
		if a, ok := c.Payload.(*proto.AgentCmd); ok {
			if a.ID != "2" || a.Action != "view" {
				t.Fatalf("after the relink: %+v", a)
			}
			return
		}
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
