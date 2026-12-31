package acpgw

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// The windowed load: a session/load whose _meta asks for a window answers
// with the newest window's coalesced entries and the snapshot — the state
// the whole log folds to — not the whole replay.
func TestWindowedReattach(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	d1 := dial(t, hs)
	d1.init()
	sid := d1.newSession()
	a := s.agent("fake")
	a.mu.Lock()
	sess := a.sessions[sid]
	if sess == nil {
		a.mu.Unlock()
		t.Fatal("no session")
	}
	// 50 user chunks, a plan, then 50 agent chunks: the newest window of
	// 10 is all agent chunks, coalesced into one, and the snapshot is the
	// plan (which the window does not reach).
	for i := range 50 {
		sess.record(chunkNote(sid, "user_message_chunk", fmt.Sprintf("u%d", i)))
	}
	sess.record(notification("session/update", map[string]any{
		"sessionId": sid,
		"update":    map[string]any{"sessionUpdate": "plan", "entries": []any{map[string]any{"content": "the plan"}}},
	}))
	for i := range 50 {
		sess.record(chunkNote(sid, "agent_message_chunk", fmt.Sprintf("a%d", i)))
	}
	a.mu.Unlock()
	d1.ws.Close()

	d2 := dial(t, hs)
	d2.init()
	id := d2.requestMeta("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}},
		map[string]any{windowMetaKey: 10})
	g, seen := d2.until("windowed load answer", isResponse(id))
	if g.Error != nil {
		t.Fatalf("windowed session/load: %s", g.Error)
	}
	if len(seen) != 3 {
		t.Fatalf("got %d messages, want the window + the snapshot + the seq-range note: %+v", len(seen), seen)
	}
	if txt := chunkText(seen[0]); txt != "agent_message_chunk:a40a41a42a43a44a45a46a47a48a49" {
		t.Fatalf("window: %s", seen[0].Params)
	}
	if !strings.Contains(string(seen[1].Params), `"sessionUpdate":"plan"`) {
		t.Fatalf("snapshot: %s", seen[1].Params)
	}
	if seen[2].Method != noteWindow || !strings.Contains(string(seen[2].Params), `"hasOlder":true`) {
		t.Fatalf("seq-range note: %s", seen[2].Params)
	}
}

// Paging: the desk asks for the entries below a window's first seq, and gets
// them, with hasOlder saying whether more lie below.
func TestWindowPages(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	d1 := dial(t, hs)
	d1.init()
	sid := d1.newSession()
	a := s.agent("fake")
	a.mu.Lock()
	sess := a.sessions[sid]
	sess.record(notification("session/update", map[string]any{
		"sessionId": sid,
		"update":    map[string]any{"sessionUpdate": "plan", "entries": []any{map[string]any{"content": "the plan"}}},
	}))
	for i := range 30 {
		sess.record(chunkNote(sid, "agent_message_chunk", fmt.Sprintf("a%d", i)))
	}
	a.mu.Unlock()

	d2 := dial(t, hs)
	d2.init()
	id := d2.request(methodSessionWindow, map[string]any{"sessionId": sid, "count": 10})
	g, _ := d2.until("the newest window", isResponse(id))
	var res windowResult
	if err := json.Unmarshal(g.Result, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 1 || !strings.Contains(string(mustBytes(res.Entries[0])), "a20") || !res.HasOlder {
		t.Fatalf("newest window: %+v", res)
	}
	if res.Snapshot == nil {
		t.Fatal("the newest window carries no snapshot")
	}
	id2 := d2.request(methodSessionWindow, map[string]any{"sessionId": sid, "before": res.First, "count": 10})
	g2, _ := d2.until("the older page", isResponse(id2))
	var res2 windowResult
	if err := json.Unmarshal(g2.Result, &res2); err != nil {
		t.Fatal(err)
	}
	if len(res2.Entries) != 1 || !strings.Contains(string(mustBytes(res2.Entries[0])), "a10") || !res2.HasOlder {
		t.Fatalf("older page: %+v", res2)
	}
	if res2.Snapshot != nil {
		t.Fatal("an older page carries no snapshot")
	}
}

// Coalescing: consecutive pure-text chunks of one kind merge into one entry
// with their text joined; anything else stands alone.
func TestCoalesceChunks(t *testing.T) {
	t.Parallel()
	sid := "s"
	in := []msg{
		chunkNote(sid, "agent_message_chunk", "Hel"),
		chunkNote(sid, "agent_message_chunk", "lo"),
		notification("session/update", map[string]any{"sessionId": sid, "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1"}}),
		chunkNote(sid, "agent_thought_chunk", "th1"),
		chunkNote(sid, "agent_thought_chunk", "th2"),
		chunkNote(sid, "user_message_chunk", "u"),
	}
	out := coalesceChunks(in)
	if len(out) != 4 {
		t.Fatalf("got %d entries, want 4: %s", len(out), strings.Join(methodsOf(out), "|"))
	}
	if txt := chunkText(got{Params: out[0].get("params")}); txt != "agent_message_chunk:Hello" {
		t.Fatalf("merged message: %s", out[0].get("params"))
	}
	if out[1].method() == "" || !strings.Contains(string(out[1].get("params")), "tool_call") {
		t.Fatalf("tool call must stand alone: %s", out[1].get("params"))
	}
	if txt := chunkText(got{Params: out[2].get("params")}); txt != "agent_thought_chunk:th1th2" {
		t.Fatalf("merged thought: %s", out[2].get("params"))
	}
}

// Seqs survive a log rewrite: the header carries the first entry's seq, and
// a read-back numbers entries from it, so a page's seqs stay true.
func TestLogSeqsStableAcrossRewrite(t *testing.T) {
	old := maxLogEntries
	maxLogEntries = 10
	t.Cleanup(func() { maxLogEntries = old })
	dir := t.TempDir()
	s := &session{id: "s1", nextSeq: 1}
	for i := range 15 { // the ring keeps the last 10: seqs 6..15
		s.record(chunkNote("s1", "agent_message_chunk", fmt.Sprintf("a%d", i)))
	}
	lf, err := writeLog(filepath.Join(dir, "logs", "fake", "s1.jsonl"), s, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	lf.close()
	st := &logStore{home: func() string { return dir }, agent: "fake", logf: t.Logf}
	saved, err := st.read("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.log) != 10 || saved.hdr.FirstSeq != 6 || saved.nextSeq != 16 {
		t.Fatalf("read back: %d entries, firstSeq %d, nextSeq %d", len(saved.log), saved.hdr.FirstSeq, saved.nextSeq)
	}
	if saved.seqs[0] != 6 || saved.seqs[9] != 15 {
		t.Fatalf("seqs: %v", saved.seqs)
	}
}

// requestMeta is desk.request with a _meta: how a desk asks for a window.
func (d *desk) requestMeta(method string, params any, meta map[string]any) int {
	d.id++
	if err := d.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": d.id, "method": method, "params": params, "_meta": meta}); err != nil {
		d.t.Fatal(err)
	}
	return d.id
}

// chunkNote is a session/update carrying one text chunk.
func chunkNote(sid, kind, text string) msg {
	return notification("session/update", map[string]any{
		"sessionId": sid,
		"update":    map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": text}},
	})
}

func mustBytes(m msg) json.RawMessage { return m.bytes() }

func methodsOf(ms []msg) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m.method())
	}
	return out
}
