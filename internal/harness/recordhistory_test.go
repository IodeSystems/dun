package harness

import (
	"context"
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
