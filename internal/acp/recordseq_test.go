package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// recordSeqs are the record seqs the editor was sent so far, in order
// (any update's _meta["dun/recordSeq"]).
func recordSeqs(e *fakeEditor) []uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []uint64
	for _, u := range e.updates {
		if n := seqOf(u); n > 0 {
			out = append(out, n)
		}
	}
	return out
}

// seqOf is the record seq u carries in its _meta, 0 for none.
func seqOf(u sdk.SessionUpdate) uint64 {
	b, _ := json.Marshal(u)
	var x struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	_ = json.Unmarshal(b, &x)
	var n uint64
	_ = json.Unmarshal(x.Meta[recordSeqKey], &n)
	return n
}

// An engine's entry event goes through a real dund with its record seq
// as it came, and the bridge sends it to the editor as
// _meta["dun/recordSeq"] (docs/acp.md "Updates").
func TestRecordSeq_ThroughDund(t *testing.T) {
	t.Setenv("DUN_HOME", shortDir(t))
	base := shortDir(t)
	startRealDund(t, filepath.Join(base, "dund"), filepath.Join(base, "d.sock"), "v1", &stubSpawner{})
	r := realRig(t, filepath.Join(base, "d.sock"))
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	if res := waitPrompt(t, r.prompt(res.SessionId, "commit")); res.err != nil {
		t.Fatalf("prompt: %+v", res)
	}
	var got []uint64
	if !testwait.Eventually(t, func() bool { got = recordSeqs(r.ed); return len(got) > 0 }) {
		t.Fatal("no record seq reached the editor")
	}
	if len(got) != 1 || got[0] != 42 {
		t.Fatalf("record seqs %v, want [42]", got)
	}
}

// A replay puts each entry's record seq on its last item's update, as
// live: the reply the reasoning rode on carries it; a notification the
// replay leaves out sends it alone; an item with no seq carries none.
func TestRecordSeq_Replay(t *testing.T) {
	items := []proto.HistoryItem{
		{Kind: "user", ID: "u1", Content: "hi", RecordSeq: 3},
		{Kind: "reasoning", Content: "think", RecordSeq: 4},
		{Kind: "assistant", ID: "a1", Content: "ok", RecordSeq: 4},
		{Kind: "notification", Content: "aside", RecordSeq: 5},
		{Kind: "tool_call", CallID: "k", Tool: "exec", RecordSeq: 6},
		{Kind: "tool_result", CallID: "k", Tool: "exec", Content: "out", RecordSeq: 7},
		{Kind: "user", ID: "u2", Content: "older engine's"},
	}
	want := "[user@3 thought reply@4 seq@5 call@6 result@7 user]"
	if got := fmt.Sprint(kindsAndSeqs(replayItems(items, ""))); got != want {
		t.Fatalf("replay %s, want %s", got, want)
	}
}

// kindsAndSeqs names each update and the seq it carries.
func kindsAndSeqs(us []sdk.SessionUpdate) []string {
	var got []string
	for _, u := range us {
		k := "other"
		switch {
		case u.UserMessageChunk != nil:
			k = "user"
		case u.AgentThoughtChunk != nil:
			k = "thought"
		case u.AgentMessageChunk != nil:
			k = "reply"
		case u.ToolCall != nil:
			k = "call"
		case u.ToolCallUpdate != nil:
			k = "result"
		case u.SessionInfoUpdate != nil:
			k = "seq"
		}
		if n := seqOf(u); n > 0 {
			k += fmt.Sprintf("@%d", n)
		}
		got = append(got, k)
	}
	return got
}

// Live, an entry's seq rides its own update: a tool call's, its result's,
// a whole reply's chunk. A streamed reply's (its chunks went before the
// write) and a delivered message's go alone, at the event. An event with
// no seq (an older engine, a live-only start) carries none.
func TestRecordSeq_OnTheEntrysUpdate(t *testing.T) {
	r := newRig(t)
	r.newSession()
	r.barrier()
	r.ed.take()
	seq := func(p any, n uint64) proto.Event { ev := proto.NewEvent(p); ev.RecordSeq = n; return ev }
	r.d.emitEvents(
		seq(&proto.ToolCall{CallID: "k", Tool: "exec"}, 1),
		seq(&proto.ToolResult{CallID: "k", Tool: "exec", Result: "out"}, 2),
		seq(&proto.Message{Role: "assistant", ID: "a1", Content: "whole"}, 3),
		proto.NewEvent(&proto.Token{Text: "stre"}),
		seq(&proto.Message{Role: "assistant", ID: "a2", Content: "streamed"}, 4),
		seq(&proto.Delivered{IDs: []string{"u9"}}, 5),
		proto.NewEvent(&proto.ToolCall{CallID: "k2", Tool: "exec"}),
	)
	r.barrier()
	got := fmt.Sprint(kindsAndSeqs(r.ed.take()))
	if want := "[call@1 result@2 reply@3 reply seq@4 seq@5 call]"; got != want {
		t.Fatalf("updates %s, want %s", got, want)
	}
}

// A delivered message's seq line names its lines for a tombstone (R4):
// this client's prompt by the gateway's key it came with, a message from
// elsewhere by dun's id, which its echo carries too.
func TestRecordSeq_DeliveredNamesItsLines(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	ch := make(chan promptResult, 1)
	go func() {
		res, err := r.cc.Prompt(context.Background(), sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock("look")},
			Meta: sdk.Meta{promptKey: jsonString("k1")}})
		ch <- promptResult{res.StopReason, err}
	}()
	if c := r.d.next(); c.Type != "user" {
		t.Fatalf("sent %s", c.Type)
	}
	r.barrier()
	r.ed.take()
	delivered := func(id string, seq uint64) proto.Event {
		ev := proto.NewEvent(&proto.Delivered{IDs: []string{id}})
		ev.RecordSeq = seq
		return ev
	}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "look"}, &proto.Turn{Kind: "user"})
	r.d.emitEvents(delivered("m1", 7))
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "from the tui", Queued: true})
	r.d.emitEvents(delivered("m2", 8))
	r.d.emit(&proto.Message{Role: "assistant", Content: "ok"}, &proto.Done{})
	if res := waitPrompt(t, ch); res.err != nil {
		t.Fatalf("prompt: %+v", res)
	}
	r.barrier()
	var got []string
	for _, u := range r.ed.take() {
		b, _ := json.Marshal(u)
		var x struct {
			Kind string                     `json:"sessionUpdate"`
			Meta map[string]json.RawMessage `json:"_meta"`
		}
		_ = json.Unmarshal(b, &x)
		if x.Meta[promptKey] != nil || x.Meta[messageKey] != nil {
			got = append(got, fmt.Sprintf("%s %s %s%s", x.Kind, string(x.Meta[recordSeqKey]), string(x.Meta[promptKey]), string(x.Meta[messageKey])))
		}
	}
	want := `[session_info_update 7 "k1" user_message_chunk  "m2" session_info_update 8 "m2"]`
	if fmt.Sprint(got) != want {
		t.Fatalf("named lines %v, want %s", got, want)
	}
}

// A round's written calls go pending; each runs from its tool_started,
// so the second shows pending while the first runs (R5). A call with no
// pending (a release's engine) runs from its tool_call.
func TestRecordSeq_PendingUntilStarted(t *testing.T) {
	r := newRig(t)
	r.newSession()
	r.barrier()
	r.ed.take()
	seq := func(p any, n uint64) proto.Event { ev := proto.NewEvent(p); ev.RecordSeq = n; return ev }
	status := map[string]string{}
	var steps []string
	look := func() {
		t.Helper()
		r.barrier()
		for _, u := range r.ed.take() {
			switch {
			case u.ToolCall != nil:
				status[string(u.ToolCall.ToolCallId)] = string(u.ToolCall.Status)
			case u.ToolCallUpdate != nil:
				if st, ok := u.ToolCallUpdate.Status.Value(); ok {
					status[string(u.ToolCallUpdate.ToolCallId)] = string(st)
				}
			}
		}
		steps = append(steps, fmt.Sprintf("a=%s b=%s", status["a"], status["b"]))
	}
	r.d.emitEvents(seq(&proto.ToolCall{CallID: "a", Pending: true, Tool: "exec"}, 1), seq(&proto.ToolCall{CallID: "b", Pending: true, Tool: "exec"}, 2))
	look()
	r.d.emit(&proto.ToolStarted{CallID: "a"})
	look()
	r.d.emitEvents(seq(&proto.ToolResult{CallID: "a", Tool: "exec"}, 3))
	r.d.emit(&proto.ToolStarted{CallID: "b"})
	look()
	r.d.emitEvents(seq(&proto.ToolCall{CallID: "a", Tool: "exec"}, 4)) // a release's
	look()
	want := "[a=pending b=pending a=in_progress b=pending a=completed b=in_progress a=in_progress b=in_progress]"
	if fmt.Sprint(steps) != want {
		t.Fatalf("states %v\nwant %s", steps, want)
	}
}

// A turn's own message is named by delivered's entry, and its seq line
// names its lines as an ids one does; a steering message's seq line
// names it by the client's steering id, which the gateway's steered lines
// carry (R5).
func TestRecordSeq_DeliveredEntryAndSteered(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	ch := make(chan promptResult, 1)
	go func() {
		res, err := r.cc.Prompt(context.Background(), sdk.PromptRequest{SessionId: sid, Prompt: []sdk.ContentBlock{sdk.TextBlock("look")},
			Meta: sdk.Meta{promptKey: jsonString("k1")}})
		ch <- promptResult{res.StopReason, err}
	}()
	if c := r.d.next(); c.Type != "user" {
		t.Fatalf("sent %s", c.Type)
	}
	seq := func(p any, n uint64) proto.Event { ev := proto.NewEvent(p); ev.RecordSeq = n; return ev }
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "look"}, &proto.Turn{Kind: "user"})
	r.d.emitEvents(seq(&proto.Delivered{IDs: []string{}, Entry: "m1"}, 7))
	if _, err := r.cc.CallExtension(context.Background(), methodSteering, map[string]any{
		"sessionId": sid, "_meta": map[string]any{steerIDKey: "q1"}, "prompt": []map[string]string{{"type": "text", "text": "also"}},
	}); err != nil {
		t.Fatal(err)
	}
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "also", Queued: true},
		&proto.ToolCall{CallID: "c1", Tool: "exec"}, &proto.ToolResult{CallID: "c1", Tool: "exec"})
	r.d.emitEvents(seq(&proto.Delivered{IDs: []string{"m2"}, CallID: "c1"}, 9))
	r.d.emit(&proto.Message{Role: "assistant", Content: "ok"}, &proto.Done{})
	if res := waitPrompt(t, ch); res.err != nil {
		t.Fatalf("prompt: %+v", res)
	}
	r.barrier()
	var got []string
	for _, u := range r.ed.take() {
		if u.SessionInfoUpdate == nil {
			continue
		}
		m, _ := u.SessionInfoUpdate.Meta.Value()
		if m[recordSeqKey] != nil {
			line := string(m[recordSeqKey])
			for _, k := range []string{promptKey, messageKey, steeredKey} {
				if m[k] != nil {
					line += " " + k + "=" + string(m[k])
				}
			}
			got = append(got, line)
		}
	}
	if want := `[7 dun/prompt="k1" 9 dun/steered="q1"]`; fmt.Sprint(got) != want {
		t.Fatalf("seq lines %v, want %s", got, want)
	}
	if x := r.ed.takeExt(); strings.Count(strings.Join(x, "\n"), `"state":"delivered"`) != 1 {
		t.Errorf("steering notes %q, want one delivered", x)
	}
}
