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
func TestAfterRecord_NoSeqDropsWhatTheItemsHold(t *testing.T) {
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
	got := afterRecord(items, replay, 0)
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
func TestAfterRecord_NoSeqDedupesRepliesByID(t *testing.T) {
	items := []harness.HistoryItem{
		{Kind: "user", ID: "u1", Content: "ping"},
		{Kind: "assistant", ID: "r1", Content: "pong"},
	}
	replay := []proto.Event{
		proto.NewEvent(&proto.Message{Role: "assistant", Content: "pong", ID: "r1"}),
		proto.NewEvent(&proto.UserEcho{ID: "u2", Content: "ping"}),
		proto.NewEvent(&proto.Message{Role: "assistant", Content: "pong", ID: "r2"}),
	}
	got := afterRecord(items, replay, 0)
	if len(got) != 2 || got[1].Payload.(*proto.Message).ID != "r2" {
		t.Fatalf("kept %d: %+v", len(got), got)
	}
	old := afterRecord(items, []proto.Event{proto.NewEvent(&proto.Message{Role: "assistant", Content: "pong"})}, 0)
	if len(old) != 0 {
		t.Errorf("an old engine's repeat of the last reply was kept")
	}
}

// A snapshot by record seq while the engine writes: an entry that enters
// the record after dund took the log's last seq and before its read, its
// echo and its delivered in the log after last, is sent once: in the
// items, its events dropped from the replay by its seq (R3).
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
	var at uint64 // the log's last when the snapshot took it
	afterLast = func() {
		once.Do(func() {
			at = ses.log.Last()
			ses.log.Append(proto.NewEvent(&proto.UserEcho{ID: "u2", Content: "next"}))
			for _, p := range []string{strings.TrimSuffix(f, ".jsonl") + ".record.jsonl", f} { // the record first, as the store writes
				fh, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = fh.WriteString(u2)
				fh.Close()
			}
			ev := proto.NewEvent(&proto.Delivered{IDs: []string{"u2"}}) // after the write, as the engine sends it
			ev.RecordSeq = 3
			ses.log.Append(ev)
		})
	}
	t.Cleanup(func() { afterLast = nil })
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
	for _, ev := range replay { // the engine's own events (ready) may be there
		switch p := ev.Payload.(type) {
		case *proto.UserEcho, *proto.Delivered:
			t.Fatalf("u2's event in the replay too: %s %+v", ev.Type, p)
		}
	}
	if n != 1 {
		t.Fatalf("u2 in the items %d times, want once", n)
	}
	if sn.After != at {
		t.Fatalf("snapshot after %d, want %d: the log's last seq when it was taken", sn.After, at)
	}
}

// The replay after a snapshot whose read reached record line R (R3): an
// entry event at or below R goes, with the deltas since the entry event
// before it and a delivered's echo; one above R stays with its deltas.
// A turn's deltas no entry took (an interrupt) stay; a queued echo whose
// message is not in the read stays; an older engine's events with no
// seq are dropped by the items.
func TestAfterRecord(t *testing.T) {
	ev := func(p any, seq uint64) proto.Event { e := proto.NewEvent(p); e.RecordSeq = seq; return e }
	replay := []proto.Event{
		ev(&proto.UserEcho{ID: "u1", Content: "go"}, 0),
		ev(&proto.Delivered{IDs: []string{"u1"}}, 3),
		ev(&proto.Reasoning{Text: "think"}, 0),
		ev(&proto.Token{Text: "o"}, 0),
		ev(&proto.Message{Role: "assistant", ID: "a1", Content: "ok"}, 4),
		ev(&proto.ToolCall{CallID: "k1", Tool: "exec"}, 5), // R
		ev(&proto.ToolResult{CallID: "k1", Tool: "exec"}, 6),
		ev(&proto.Token{Text: "n"}, 0),
		ev(&proto.Message{Role: "assistant", ID: "a2", Content: "next"}, 7),
		ev(&proto.Token{Text: "cut"}, 0),
		ev(&proto.Done{Reason: "interrupted"}, 0),
		ev(&proto.UserEcho{ID: "q1", Content: "later", Queued: true}, 0),
		ev(&proto.ToolCall{CallID: "k0", Tool: "exec"}, 0), // an older engine's, in the items
		ev(&proto.ToolCall{CallID: "k9", Tool: "exec"}, 0), // an older engine's, not
	}
	items := []harness.HistoryItem{{Kind: "user", ID: "u1"}, {Kind: "assistant", ID: "a1"}, {Kind: "tool_call", CallID: "k1"}, {Kind: "tool_call", CallID: "k0"}}
	var got []string
	for _, e := range afterRecord(items, replay, 5) {
		got = append(got, fmt.Sprintf("%s@%d", e.Type, e.RecordSeq))
	}
	want := "[tool_result@6 token@0 message@7 token@0 done@0 user@0 tool_call@0]"
	if fmt.Sprint(got) != want {
		t.Fatalf("replay %v, want %s", got, want)
	}
}

// The incremental load runs only for an idle session (docs/dun-acp.md
// "The incremental load", only when idle): mid-turn, or with a message
// queued, a snapshot by record seq is the full path (no
// record_after, the whole history); idle again, it is by record seq.
func TestSnapshotAfterRecordSeq_OnlyWhenIdle(t *testing.T) {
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
	snap := func() *proto.Snapshot {
		t.Helper()
		ev, _, sub, err := ses.subscribeRecord(0, "an old epoch", 1, 10)
		if err != nil || ev == nil {
			t.Fatalf("no snapshot: %v", err)
		}
		sub.Close()
		return ev.Payload.(*proto.Snapshot)
	}
	for _, c := range []struct {
		name  string
		state proto.TurnState
		by    bool
	}{
		{"mid-turn", proto.TurnState{Phase: proto.PhaseWorking, Queued: []proto.QueuedMsg{}}, false},
		{"a queued message", proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{{ID: "m9", Text: "next"}}}, false},
		{"idle", proto.TurnState{Phase: proto.PhaseIdle, Queued: []proto.QueuedMsg{}}, true},
	} {
		ses.track(proto.NewEvent(&c.state))
		sn := snap()
		if by := sn.RecordAfter == 1; by != c.by || (!c.by && len(sn.Items) != 2) {
			t.Fatalf("%s: record_after %d, %d items; by record seq %v, want %v", c.name, sn.RecordAfter, len(sn.Items), by, c.by)
		}
	}
	// An older engine's echo has no seq (an answer typed in the chat): no
	// turn starts. A received message's echo has its mark's seq: one does.
	ses.track(proto.NewEvent(&proto.UserEcho{ID: "q1", Content: "yes"}))
	if sn := snap(); sn.RecordAfter != 1 {
		t.Fatalf("an echo with no seq: record_after %d, want 1 (idle)", sn.RecordAfter)
	}
	ev := proto.NewEvent(&proto.UserEcho{ID: "m2", Content: "next"})
	ev.RecordSeq = 3
	ses.track(ev)
	if sn := snap(); sn.RecordAfter != 0 {
		t.Fatalf("a received message's echo: record_after %d, want 0 (a turn runs)", sn.RecordAfter)
	}
}
