package dund

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// A reconnect by snapshot, twice: every state event in it is marked
// replayed (a client shows no note for it), both times.
func TestSnapshotStateIsMarkedReplayed(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, _ := svc.Create(alice, t.TempDir(), []string{"--model", "m"}, "")
	ses, _ := svc.Get(alice, id)
	ses.log.Append(proto.NewEvent(&proto.ServerEvent{ID: "rag", Action: "on", Message: "rag: on"}))
	for range 2 {
		snap, _, sub, err := ses.subscribe(1, "an old epoch")
		if err != nil || snap == nil {
			t.Fatal(err)
		}
		sub.Close()
		st := snap.Payload.(*proto.Snapshot).State
		if len(st) == 0 {
			t.Fatal("no state")
		}
		for _, ev := range st {
			if !ev.Replayed {
				t.Errorf("%s not marked replayed", ev.Type)
			}
		}
	}
	// The log's own copy is not marked: a live client sees it as news.
	for _, ev := range ses.log.State() {
		if ev.Replayed {
			t.Errorf("the log's %s was marked", ev.Type)
		}
	}
}

// What a snapshot's items hold is not replayed after it again.
func TestAfterSnapshotDropsWhatTheItemsHold(t *testing.T) {
	items := []harness.HistoryItem{
		{Kind: "user", ID: "u1", Content: "hi"},
		{Kind: "tool_call", CallID: "c1", Tool: "exec"},
		{Kind: "tool_result", CallID: "c1", Tool: "exec"},
		{Kind: "assistant", Content: "done."},
	}
	replay := []proto.Event{
		proto.NewEvent(&proto.UserEcho{ID: "u1", Content: "hi"}),
		proto.NewEvent(&proto.ToolCall{CallID: "c1", Tool: "exec"}),
		proto.NewEvent(&proto.ToolResult{CallID: "c1", Tool: "exec"}),
		proto.NewEvent(&proto.Message{Role: "assistant", Content: "done."}),
		proto.NewEvent(&proto.UserEcho{ID: "u2", Content: "next"}),
		proto.NewEvent(&proto.ToolCall{CallID: "c2", Tool: "exec"}),
		proto.NewEvent(&proto.UserEcho{Content: "an old engine's, no id"}),
	}
	got := afterSnapshot(items, replay)
	if len(got) != 3 || got[0].Payload.(*proto.UserEcho).ID != "u2" || got[1].Payload.(*proto.ToolCall).CallID != "c2" {
		var types []string
		for _, ev := range got {
			types = append(types, ev.Type)
		}
		t.Fatalf("kept %v", types)
	}
}

// Two identical replies in a row both survive a reconnect: the one the
// items hold is dropped by its id, the next one (same text, new id) is not.
// An old engine's reply (no id) falls back to the text rule.
func TestAfterSnapshotDedupesRepliesByID(t *testing.T) {
	items := []harness.HistoryItem{
		{Kind: "user", ID: "u1", Content: "ping"},
		{Kind: "assistant", ID: "r1", Content: "pong"},
	}
	replay := []proto.Event{
		proto.NewEvent(&proto.Message{Role: "assistant", Content: "pong", ID: "r1"}),
		proto.NewEvent(&proto.UserEcho{ID: "u2", Content: "ping"}),
		proto.NewEvent(&proto.Message{Role: "assistant", Content: "pong", ID: "r2"}),
	}
	got := afterSnapshot(items, replay)
	if len(got) != 2 || got[1].Payload.(*proto.Message).ID != "r2" {
		t.Fatalf("kept %d: %+v", len(got), got)
	}
	old := afterSnapshot(items, []proto.Event{proto.NewEvent(&proto.Message{Role: "assistant", Content: "pong"})})
	if len(old) != 0 {
		t.Errorf("an old engine's repeat of the last reply was kept")
	}
}

// A snapshot by record seq while the engine writes: an entry that enters
// the record during dund's read, its event in the log after it, is sent
// once, in the items or the replay, never both (the review of I2c: the
// tail was read apart from the read that agreed with last, and the
// replay was dropped by the whole history, not by what was sent).
func TestSnapshotAfterRecordSeq_EntryWrittenDuringTheRead(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, _ := svc.Create(alice, t.TempDir(), []string{"--model", "m"}, "")
	ses, _ := svc.Get(alice, id)
	f := harness.SessionFile(ses.workspace, id)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	lines := `{"ID":"u1","Kind":"user","Content":"go","CreatedAt":1}` + "\n" + `{"ID":"a1","Kind":"assistant","Content":"ok","CreatedAt":2}` + "\n"
	for _, p := range []string{f, strings.TrimSuffix(f, ".jsonl") + ".record.jsonl"} {
		if err := os.WriteFile(p, []byte(lines), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	u2 := `{"ID":"u2","Kind":"user","Content":"next","CreatedAt":3}` + "\n"
	var once sync.Once
	afterHistoryRead = func() {
		once.Do(func() {
			for _, p := range []string{strings.TrimSuffix(f, ".jsonl") + ".record.jsonl", f} { // the record first, as the store writes
				fh, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = fh.WriteString(u2)
				fh.Close()
			}
			ses.log.Append(proto.NewEvent(&proto.UserEcho{ID: "u2", Content: "next"}))
		})
	}
	t.Cleanup(func() { afterHistoryRead = nil })
	snap, replay, sub, err := ses.subscribeRecord(0, "an old epoch", 2, 10)
	if err != nil || snap == nil {
		t.Fatalf("no snapshot: %v", err)
	}
	sub.Close()
	sn := snap.Payload.(*proto.Snapshot)
	if sn.RecordAfter != 2 {
		t.Fatalf("record_after %d, want 2", sn.RecordAfter)
	}
	n := 0
	for _, it := range sn.Items {
		if it.ID == "u2" {
			n++
		}
	}
	for _, ev := range replay {
		if e, ok := ev.Payload.(*proto.UserEcho); ok && e.ID == "u2" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("u2 sent %d times (items %+v, replay %d events), want once", n, sn.Items, len(replay))
	}
}

// A tool result's event goes out before its record write (the engine
// ends the call inside Dispatch, then appends it). A snapshot by record
// seq in that window has the result in neither its items nor a replay
// from last; the commit and done that follow move W past it, and the
// call showed running for good (the re-review of the fixes). The replay
// starts at W's commit instead, so the result is in it, once, and what
// the client has (the call, at or below W) is not.
func TestSnapshotAfterRecordSeq_ResultBeforeItsRecordWrite(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, _ := svc.Create(alice, t.TempDir(), []string{"--model", "m"}, "")
	ses, _ := svc.Get(alice, id)
	f := harness.SessionFile(ses.workspace, id)
	rec := strings.TrimSuffix(f, ".jsonl") + ".record.jsonl"
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	lines := `{"ID":"u1","Kind":"user","Content":"go","CreatedAt":1}` + "\n" +
		`{"ID":"k1","Kind":"tool_call","Content":"{\"command\":\"ls\"}","ToolName":"exec","ToolCallID":"k1","CreatedAt":2}` + "\n"
	for _, p := range []string{f, rec} {
		if err := os.WriteFile(p, []byte(lines), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(kind, callID string, seq uint64) {
		ev := proto.NewEvent(&proto.Committed{Kind: kind, CallID: callID})
		ev.RecordSeq = seq
		ses.log.Append(ev)
	}
	ses.log.Append(proto.NewEvent(&proto.ToolCall{CallID: "k1", Tool: "exec"}))
	commit("tool_call", "k1", 2)                                                                 // W
	ses.log.Append(proto.NewEvent(&proto.ToolResult{CallID: "k1", Tool: "exec", Result: "a b"})) // its record write is still to come
	snap, replay, sub, err := ses.subscribeRecord(0, "an old epoch", 2, 10)
	if err != nil || snap == nil {
		t.Fatalf("no snapshot: %v", err)
	}
	sub.Close()
	if sn := snap.Payload.(*proto.Snapshot); sn.RecordAfter != 2 || len(sn.Items) != 0 {
		t.Fatalf("snapshot record_after %d items %+v, want 2 and none", sn.RecordAfter, sn.Items)
	}
	var got []string
	for _, ev := range replay {
		switch p := ev.Payload.(type) {
		case *proto.ToolResult:
			got = append(got, "result "+p.CallID)
		case *proto.ToolCall:
			got = append(got, "call "+p.CallID)
		case *proto.Committed:
			got = append(got, fmt.Sprintf("commit %d", ev.RecordSeq))
		}
	}
	if fmt.Sprint(got) != "[result k1]" {
		t.Fatalf("replay %v, want [result k1]: the result once, not the call the client has", got)
	}
}
