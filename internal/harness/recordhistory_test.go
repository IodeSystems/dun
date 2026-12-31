package harness

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// SessionHistory's items carry their entries' record seqs, the same on
// every read (a dund restart reads again), and an entry stubbed in place
// has its original text; a large entry's blob is read. A session with no
// record has no seqs and the transcript's texts.
func TestSessionHistory_RecordSeqsAndOriginals(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	big := strings.Repeat("x", blobThreshold+10)
	s.Append(ctx, "x", agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "read it", CreatedAt: 1})
	s.Append(ctx, "x", agent.Entry{ID: "c1", Kind: agent.KindToolCall, ToolCallID: "k1", ToolName: "file_read", Content: `{"path":"a"}`, CreatedAt: 2})
	s.Append(ctx, "x", agent.Entry{ID: "r1", Kind: agent.KindToolResult, ToolCallID: "k1", ToolName: "file_read", Content: "the file", CreatedAt: 3})
	s.Append(ctx, "x", agent.Entry{ID: "a1", Kind: agent.KindAssistant, Content: big, CreatedAt: 4})
	s.replaceContents(map[string]string{"r1": "[stub]", "a1": "[clipped]"})

	seqOf := map[string]uint64{}
	for _, l := range readRecord(path).Lines {
		if l.Entry != nil {
			seqOf[l.Entry.ID] = l.Seq
		}
	}
	read := func() map[string]HistoryItem {
		out := map[string]HistoryItem{}
		for _, it := range SessionHistory(path) {
			k := it.ID
			if k == "" {
				k = it.Kind + ":" + it.CallID
			}
			out[k] = it
		}
		return out
	}
	first := read()
	want := map[string]string{"u1": "u1", "tool_call:k1": "c1", "tool_result:k1": "r1", "a1": "a1"}
	for k, id := range want {
		if it := first[k]; it.RecordSeq == 0 || it.RecordSeq != seqOf[id] {
			t.Errorf("%s: record seq %d, the record's %d", k, it.RecordSeq, seqOf[id])
		}
	}
	if got := first["tool_result:k1"].Content; got != "the file" {
		t.Errorf("the stubbed result: %q, want the original", got)
	}
	if got := first["a1"].Content; got != big {
		t.Errorf("the clipped reply: %d bytes, want the original's %d", len(got), len(big))
	}
	again := read()
	for k := range want {
		if again[k].RecordSeq != first[k].RecordSeq {
			t.Errorf("%s: seq %d on a second read, %d on the first", k, again[k].RecordSeq, first[k].RecordSeq)
		}
	}
	// A fold: what it kept keeps its seqs and its originals.
	if err := s.Compact(ctx, "x", agent.Compaction{Subsumes: []agent.Entry{{ID: "u1"}},
		Marker: agent.Entry{ID: "m1", Kind: agent.KindCompaction, Content: "fold", CreatedAt: 5}}); err != nil {
		t.Fatal(err)
	}
	folded := read()
	if _, ok := folded["u1"]; ok {
		t.Errorf("the folded message is in the history: %+v", folded["u1"])
	}
	for _, k := range []string{"tool_call:k1", "tool_result:k1", "a1"} {
		if folded[k].RecordSeq != first[k].RecordSeq {
			t.Errorf("%s after a fold: seq %d, %d before it", k, folded[k].RecordSeq, first[k].RecordSeq)
		}
	}
	if got := folded["tool_result:k1"].Content; got != "the file" {
		t.Errorf("the stubbed result after a fold: %q", got)
	}

	// No record: a transcript an older engine wrote.
	old := testSessionFile(t, t.TempDir())
	r, err := openSessionStore(old)
	if err != nil {
		t.Fatal(err)
	}
	r.Append(ctx, "x", agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "hi", CreatedAt: 1})
	for _, it := range SessionHistory(old) {
		if it.RecordSeq != 0 || it.Content != "hi" {
			t.Fatalf("no record: %+v", it)
		}
	}
}

// HistoryAfter is the record's entries after a seq, as they entered:
// one a fold took since is there, one dropped since is not and its seq
// is said when it is at or below the seq. The record cannot say (no
// line at the seq, a gap after it, over max) means not ok.
func TestHistoryAfter(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	for i, id := range []string{"u1", "a1", "u2", "a2"} {
		kind := agent.KindUser
		if id[0] == 'a' {
			kind = agent.KindAssistant
		}
		s.Append(ctx, "x", agent.Entry{ID: id, Kind: kind, Content: "text " + id, CreatedAt: int64(i + 1)})
	}
	seq := map[string]uint64{}
	for _, l := range readRecord(path).Lines {
		if l.Entry != nil {
			seq[l.Entry.ID] = l.Seq
		}
	}
	w := seq["a1"]
	s.dropEntry("u1")
	if err := s.Compact(ctx, "x", agent.Compaction{Subsumes: []agent.Entry{{ID: "u2"}},
		Marker: agent.Entry{ID: "m1", Kind: agent.KindCompaction, Content: "fold", CreatedAt: 5}}); err != nil {
		t.Fatal(err)
	}
	tail, ok := HistoryAfter(path, w, 10)
	items, dropped := tail.Items, tail.Dropped
	if !ok {
		t.Fatal("not ok")
	}
	var got []string
	for _, it := range items {
		got = append(got, it.ID+"@"+strconv.FormatUint(it.RecordSeq, 10)+":"+it.Content)
	}
	want := []string{"u2@" + strconv.FormatUint(seq["u2"], 10) + ":text u2", "a2@" + strconv.FormatUint(seq["a2"], 10) + ":text a2"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("after %d: %v, want %v", w, got, want)
	}
	if len(dropped) != 1 || dropped[0] != (DroppedEntry{Seq: seq["u1"]}) {
		t.Fatalf("dropped %v, want [{%d text u1}]", dropped, seq["u1"])
	}
	if _, ok := HistoryAfter(path, w, 1); ok {
		t.Error("ok with more entries after it than max")
	}
	if _, ok := HistoryAfter(path, 999, 10); ok {
		t.Error("ok for a seq the record does not have")
	}
	if _, ok := HistoryAfter(testSessionFile(t, t.TempDir()), 1, 10); ok {
		t.Error("ok with no record")
	}
	s.mu.Lock()
	s.markLocked(recordMark{Mark: markGap, Entry: "m9"})
	s.mu.Unlock()
	if _, ok := HistoryAfter(path, w, 10); ok {
		t.Error("ok with a fold the record did not see after it")
	}
}

// A call at or below W with no result is open: the client has it as
// running and its bridge ends it (Carl 2026-12-18). One whose result came
// after W is not, and its result is named as its call was (ask_user).
func TestHistoryAfter_OpenCalls(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	ask := orphanAsk // orphanend_test.go
	for i, e := range []agent.Entry{
		{ID: "u1", Kind: agent.KindUser, Content: "go"},
		{ID: "k1", Kind: agent.KindToolCall, ToolCallID: "k1", ToolName: "exec", Content: `{"command":"sleep 9"}`, Reasoning: "wait"},
		{ID: "k2", Kind: agent.KindToolCall, ToolCallID: "k2", ToolName: "bash", Content: ask},
		{ID: "k3", Kind: agent.KindToolCall, ToolCallID: "k3", ToolName: "exec", Content: `{"command":"ls"}`},
		{ID: "r3", Kind: agent.KindToolResult, ToolCallID: "k3", ToolName: "exec", Content: "a b"},
		{ID: "a1", Kind: agent.KindAssistant, Content: "waiting"},
		{ID: "r2", Kind: agent.KindToolResult, ToolCallID: "k2", ToolName: "bash", Content: "yes"},
	} {
		e.CreatedAt = int64(i + 1)
		s.Append(ctx, "x", e)
	}
	var w uint64
	for _, l := range readRecord(path).Lines {
		if l.Entry != nil && l.Entry.ID == "a1" {
			w = l.Seq
		}
	}
	tail, ok := HistoryAfter(path, w, 10)
	if !ok {
		t.Fatal("not ok")
	}
	if fmt.Sprint(tail.Open) != "[k1]" {
		t.Errorf("open %v, want [k1]", tail.Open)
	}
	var got []string
	for _, it := range tail.Items {
		got = append(got, it.Kind+":"+it.Tool+":"+it.CallID)
	}
	if fmt.Sprint(got) != "[tool_result:ask_user:k2]" {
		t.Errorf("items %v, want only k2's result, named ask_user", got)
	}
}

// A recap after W is not new conversation: its summary replaces entries
// the client already has, and the bridge sends no live update for it, so
// the load by record seq leaves it out (the client keeps the originals,
// as the live desk showed them). Before, it came at the bottom.
func TestHistoryAfter_RecapIsNotNew(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	s.Append(ctx, "x", agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "go", CreatedAt: 1})
	s.Append(ctx, "x", agent.Entry{ID: "a1", Kind: agent.KindAssistant, Content: "long work", CreatedAt: 2})
	var w uint64
	for _, l := range readRecord(path).Lines {
		if l.Entry != nil && l.Entry.ID == "a1" {
			w = l.Seq
		}
	}
	s.recap([]agent.Entry{{ID: "a1"}}, agent.Entry{ID: "r1", Kind: agent.KindAssistant, Content: "summary", CreatedAt: 3},
		agent.Entry{ID: "c1", Kind: kindRecap, Content: "recap: 1 entries", CreatedAt: 4})
	s.Append(ctx, "x", agent.Entry{ID: "a2", Kind: agent.KindAssistant, Content: "after", CreatedAt: 5})
	tail, ok := HistoryAfter(path, w, 10)
	if !ok {
		t.Fatal("not ok")
	}
	var got []string
	for _, it := range tail.Items {
		got = append(got, it.ID)
	}
	if fmt.Sprint(got) != "[a2]" {
		t.Fatalf("items %v, want [a2]: the recap's summary is not new", got)
	}
}

// Dropped names every drop of an entry at or below W by its seq alone
// (R4): one whose mark came before W too (the client removes it if it
// still has it), and one after; no text.
func TestHistoryAfter_DroppedBySeq(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	for i, id := range []string{"u1", "a1", "u2"} {
		kind := agent.KindUser
		if id[0] == 'a' {
			kind = agent.KindAssistant
		}
		s.Append(ctx, "x", agent.Entry{ID: id, Kind: kind, Content: "again", CreatedAt: int64(i + 1)})
	}
	s.dropEntry("u1") // its mark below W
	s.Append(ctx, "x", agent.Entry{ID: "u3", Kind: agent.KindUser, Content: "again", CreatedAt: 4})
	seq := map[string]uint64{}
	for _, l := range readRecord(path).Lines {
		if l.Entry != nil {
			seq[l.Entry.ID] = l.Seq
		}
	}
	s.dropEntry("u3") // its mark after W
	tail, ok := HistoryAfter(path, seq["u3"], 10)
	if !ok {
		t.Fatal("not ok")
	}
	if want := fmt.Sprint([]DroppedEntry{{seq["u1"]}, {seq["u3"]}}); fmt.Sprint(tail.Dropped) != want {
		t.Fatalf("dropped %v, want %s", tail.Dropped, want)
	}
}
