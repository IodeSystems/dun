package harness

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// recordedHarness is a harness on a store with a record, its after-write
// hook wired as New wires it, and what OnRecorded got.
func recordedHarness(t *testing.T) (*Harness, func() []Recorded) {
	t.Helper()
	h := newNoteHarness(t)
	h.store = engineStore(t, h.cfg.SessionFile)
	var mu sync.Mutex
	var got []Recorded
	h.cfg.OnRecorded = func(r Recorded) {
		mu.Lock()
		got = append(got, r)
		mu.Unlock()
	}
	h.store.onToolResult = h.deliverLifted
	h.store.setOnCommit(h.recorded)
	return h, func() []Recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]Recorded(nil), got...)
	}
}

// Each entry's event goes from its write, in the record's order, with
// its line's seq: a round's two calls before either result (agentkit
// writes the calls first), each result with its dispatch's notes, the
// message a result lifted with that call, the reply. The items are the
// history's, so the live event names a call as the replay does.
func TestRecorded_EntryEventsInRecordOrder(t *testing.T) {
	parallel(t)
	h, got := recordedHarness(t)
	ctx := context.Background()
	call := func(id string) llm.ToolCall {
		tc := llm.ToolCall{ID: id}
		tc.Function.Name, tc.Function.Arguments = "exec", `{"command":"ls `+id+`"}`
		return tc
	}
	h.store.Append(ctx, "x", agent.Entry{ID: "u", Kind: agent.KindUser, Content: "list", CreatedAt: 1})
	for i, id := range []string{"c1", "c2"} {
		tc := call(id)
		h.store.Append(ctx, "x", agent.Entry{ID: "k" + id, Kind: agent.KindToolCall, ToolCallID: id, ToolName: "exec",
			Content: tc.Function.Arguments, CreatedAt: int64(2 + i)})
	}
	h.noteMu.Lock()
	h.stashLiftedLocked([]queued{{id: "m", kind: queuedUser, text: "also this"}})
	h.noteMu.Unlock()
	for i, id := range []string{"c1", "c2"} {
		tc := call(id)
		dispatch := withToolEvents(func(context.Context, llm.ToolCall) (llm.ToolResult, error) {
			return llm.TextResult("out " + id), nil
		}, h)
		out, _ := dispatch(ctx, tc)
		h.store.Append(ctx, "x", agent.Entry{ID: "r" + id, Kind: agent.KindToolResult, ToolCallID: id, ToolName: "exec",
			Content: out.Text, CreatedAt: int64(10 + i)})
	}
	h.store.Append(ctx, "x", agent.Entry{ID: "a", Kind: agent.KindAssistant, Content: "done", CreatedAt: 20})

	var order []string
	for _, r := range got() {
		var kinds []string
		for _, it := range r.Items {
			kinds = append(kinds, it.Kind)
		}
		order = append(order, fmt.Sprintf("%s:%s", r.Entry.ID, strings.Join(kinds, "+")))
	}
	want := "[u:user kc1:tool_call kc2:tool_call rc1:tool_result m:user rc2:tool_result a:assistant]"
	if fmt.Sprint(order) != want {
		t.Fatalf("events %v, want %s", order, want)
	}
	var lines []uint64
	for _, l := range readRecord(h.cfg.SessionFile).Lines {
		if l.Entry != nil {
			lines = append(lines, l.Seq)
		}
	}
	for i, r := range got() {
		if i >= len(lines) || r.RecordSeq != lines[i] || r.Items[len(r.Items)-1].RecordSeq != r.RecordSeq {
			t.Errorf("%s: seq %d, the record's line %v", r.Entry.ID, r.RecordSeq, lines)
		}
	}
	for _, r := range got() {
		switch r.Entry.ID {
		case "rc1", "rc2":
			if r.End == nil || r.End.Result != "out "+r.Entry.ToolCallID || r.End.CallID != r.Entry.ToolCallID {
				t.Errorf("%s: the dispatch's notes %+v", r.Entry.ID, r.End)
			}
		case "m":
			if r.CallID != "c1" {
				t.Errorf("the lifted message's call %q, want c1", r.CallID)
			}
		case "u":
			if r.CallID != "" || r.End != nil {
				t.Errorf("the turn's message %+v", r)
			}
		}
	}
	if n := len(h.recd.ends) + len(h.recd.carried); n != 0 {
		t.Errorf("%d notes left after their writes", n)
	}
}

// A healed orphan's result carries the heal's end (an error), as
// OnToolEnd told it before: the write takes it, not the item's guess.
func TestRecorded_OrphanEndIsTheHealsEnd(t *testing.T) {
	parallel(t)
	h, got := recordedHarness(t)
	ctx := context.Background()
	h.store.Append(ctx, "x", agent.Entry{ID: "k", Kind: agent.KindToolCall, ToolCallID: "c1", ToolName: "exec",
		Content: `{"command":"sleep 9"}`, CreatedAt: 1})
	if n := h.healOrphans(ctx, func(string) string { return "the engine restarted" }, true); n != 1 {
		t.Fatalf("healed %d", n)
	}
	rs := got()
	last := rs[len(rs)-1]
	if last.Entry.Kind != agent.KindToolResult || last.End == nil || !last.End.IsError || last.End.Result != "the engine restarted" {
		t.Fatalf("the heal's result %+v end %+v", last.Entry, last.End)
	}
}
