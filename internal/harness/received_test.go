package harness

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// userItems is the user items of items, as "id:text@seq".
func userItems(items []HistoryItem) string {
	var got []string
	for _, it := range items {
		if it.Kind == "user" {
			got = append(got, fmt.Sprintf("%s:%s@%d", it.ID, it.Content, it.RecordSeq))
		}
	}
	return strings.Join(got, " ")
}

// A received message (docs/dun-acp.md "The incremental load", the
// person's message is received first) has its echo from the mark's write,
// with its seq. Before its entry, both history reads show it as the
// person's message; after its entry (a rewrite of it) each shows it once,
// in the person's words, with the mark's seq; a tail after the mark
// leaves the entry out: the client has the message.
func TestReceived_ShowsOnceBeforeAndAfterItsEntry(t *testing.T) {
	parallel(t)
	h, got := recordedHarness(t)
	ctx := context.Background()
	file := h.cfg.SessionFile
	h.store.Append(ctx, "x", agent.Entry{ID: "a0", Kind: agent.KindAssistant, Content: "hi", CreatedAt: 1})
	if !h.Received("m1", "look at it") {
		t.Fatal("no echo from the write")
	}
	rs := got()
	if len(rs) != 2 || !rs[1].Received || rs[1].Entry.ID != "m1" || rs[1].RecordSeq != rs[0].RecordSeq+1 {
		t.Fatalf("recorded %+v; want the reply, then m1 received at the next seq", rs)
	}
	rseq := rs[1].RecordSeq
	full := func() string {
		t.Helper()
		items, r := SessionHistoryAt(file)
		if r < rseq {
			t.Fatalf("R %d below the received line %d: its echo would be sent again", r, rseq)
		}
		return userItems(items)
	}
	tail := func(after uint64) string {
		t.Helper()
		tl, ok := HistoryAfter(file, after, 100)
		if !ok {
			t.Fatalf("no tail after %d", after)
		}
		return userItems(tl.Items)
	}
	want := fmt.Sprintf("m1:look at it@%d", rseq)
	if g := full(); g != want {
		t.Fatalf("full, before the entry: %q, want %q", g, want)
	}
	if g := tail(rs[0].RecordSeq); g != want {
		t.Fatalf("tail, before the entry: %q, want %q", g, want)
	}
	h.store.Append(ctx, "x", agent.Entry{ID: "m1", Kind: agent.KindUser, Content: "look at it, rephrased", CreatedAt: 3})
	if g := full(); g != want {
		t.Fatalf("full, after the entry: %q, want %q", g, want)
	}
	if g := tail(rs[0].RecordSeq); g != want {
		t.Fatalf("tail after the reply, after the entry: %q, want %q", g, want)
	}
	if g := tail(rseq); g != "" {
		t.Fatalf("tail after the received line: %q, want none (the client has it)", g)
	}
}

// A turn that failed or stopped before its entry leaves the received
// line alone: the person sent it, so it shows, once, where it came,
// before a later turn's message.
func TestReceived_AFailedTurnsMessageShowsOnce(t *testing.T) {
	parallel(t)
	h, _ := recordedHarness(t)
	ctx := context.Background()
	h.Received("m1", "first, failed")
	h.store.Append(ctx, "x", agent.Entry{ID: "m2", Kind: agent.KindUser, Content: "second", CreatedAt: 2})
	h.store.Append(ctx, "x", agent.Entry{ID: "a2", Kind: agent.KindAssistant, Content: "ok", CreatedAt: 3})
	items, _ := SessionHistoryAt(h.cfg.SessionFile)
	if g := userItems(items); g != "m1:first, failed@1 m2:second@2" {
		t.Fatalf("full: %q", g)
	}
	tl, _ := HistoryAfter(h.cfg.SessionFile, 2, 100)
	if g := userItems(tl.Items); g != "" {
		t.Fatalf("tail after the second: %q, want none", g)
	}
}

// A received message given back (images refused) is dropped: neither
// read shows it, and a tail after it names its line for the tombstone.
func TestReceived_GivenBackIsDropped(t *testing.T) {
	parallel(t)
	h, _ := recordedHarness(t)
	ctx := context.Background()
	h.store.Append(ctx, "x", agent.Entry{ID: "a0", Kind: agent.KindAssistant, Content: "hi", CreatedAt: 1})
	h.Received("m1", "with an image")
	h.store.dropEntry("m1")
	h.store.dropEntry("never") // neither received nor an entry: no line
	items, _ := SessionHistoryAt(h.cfg.SessionFile)
	if g := userItems(items); g != "" {
		t.Fatalf("full: %q, want none", g)
	}
	tl, ok := HistoryAfter(h.cfg.SessionFile, 2, 100)
	if !ok || userItems(tl.Items) != "" || len(tl.Dropped) != 1 || tl.Dropped[0].Seq != 2 {
		t.Fatalf("tail after it: ok %v, %q, dropped %+v; want its seq 2 dropped", ok, userItems(tl.Items), tl.Dropped)
	}
}

// A received message folded away with its entry (or with the entries
// after it, its turn failed) is not brought back by its mark.
func TestReceived_FoldedIsNotBack(t *testing.T) {
	parallel(t)
	h, _ := recordedHarness(t)
	ctx := context.Background()
	h.Received("m0", "failed, folded")
	h.store.Append(ctx, "x", agent.Entry{ID: "a0", Kind: agent.KindAssistant, Content: "old", CreatedAt: 1})
	h.Received("m1", "folded")
	h.store.Append(ctx, "x", agent.Entry{ID: "m1", Kind: agent.KindUser, Content: "folded", CreatedAt: 2})
	h.store.Append(ctx, "x", agent.Entry{ID: "a1", Kind: agent.KindAssistant, Content: "kept", CreatedAt: 3})
	if err := h.store.reRoot(ctx, []agent.Entry{{ID: "a0"}, {ID: "m1"}}, agent.Entry{ID: "f", Kind: agent.KindCompaction, Content: "earlier", CreatedAt: 4}); err != nil {
		t.Fatal(err)
	}
	items, _ := SessionHistoryAt(h.cfg.SessionFile)
	if g := userItems(items); g != "" {
		t.Fatalf("full after the fold: %q, want none", g)
	}
}

// allItems is items as "kind:id@seq".
func allItems(items []HistoryItem) string {
	var got []string
	for _, it := range items {
		got = append(got, fmt.Sprintf("%s:%s@%d", it.Kind, it.ID, it.RecordSeq))
	}
	return strings.Join(got, " ")
}

// A turn's aside, written between its message's mark and its entry,
// comes after the message on both reads, as live: the message sits at
// its mark with the mark's seq, and the seqs ascend.
func TestReceived_AnAsideBeforeTheEntrySitsAfterTheMessage(t *testing.T) {
	parallel(t)
	h, _ := recordedHarness(t)
	ctx := context.Background()
	file := h.cfg.SessionFile
	h.store.Append(ctx, "x", agent.Entry{ID: "a0", Kind: agent.KindAssistant, Content: "hi", CreatedAt: 1})
	h.Received("m1", "look")
	h.store.Append(ctx, "x", agent.Entry{ID: "n1", Kind: agent.KindAssistant, Content: "an aside", CreatedAt: 2})
	h.store.Append(ctx, "x", agent.Entry{ID: "m1", Kind: agent.KindUser, Content: "look, rephrased", CreatedAt: 3})
	h.store.Append(ctx, "x", agent.Entry{ID: "a1", Kind: agent.KindAssistant, Content: "ok", CreatedAt: 4})
	const want = "assistant:a0@1 user:m1@2 assistant:n1@3 assistant:a1@5"
	ascend := func(read string, items []HistoryItem) {
		t.Helper()
		for i := 1; i < len(items); i++ {
			if items[i].RecordSeq <= items[i-1].RecordSeq {
				t.Fatalf("%s: seqs not ascending: %s", read, allItems(items))
			}
		}
	}
	items, r := SessionHistoryAt(file)
	if g := allItems(items); g != want || r != 5 {
		t.Fatalf("full: %q R %d, want %q R 5", g, r, want)
	}
	ascend("full", items)
	if g := userItems(items); g != "m1:look@2" {
		t.Fatalf("full: %q, want the person's words", g)
	}
	tl, ok := HistoryAfter(file, 1, 100)
	if !ok {
		t.Fatal("no tail after 1")
	}
	if g := allItems(tl.Items); g != "user:m1@2 assistant:n1@3 assistant:a1@5" || tl.Last != 5 {
		t.Fatalf("tail after 1: %q last %d", g, tl.Last)
	}
	ascend("tail", tl.Items)
	if tl, _ := HistoryAfter(file, 3, 100); allItems(tl.Items) != "assistant:a1@5" {
		t.Fatalf("tail after the aside: %q, want the reply alone", allItems(tl.Items))
	}
}

// A [loop] firing is received in dunctl's words (loopText), as AskAs
// writes its entry: the echo, the full read and the tail show the same.
func TestReceived_ALoopFiringIsInDunctlsWords(t *testing.T) {
	parallel(t)
	h, got := recordedHarness(t)
	const fired = "[loop every 5m; loop_ctl can stop it] check the build"
	want := loopText(fired)
	if want == fired {
		t.Fatal("loopText left the bracket alone: the test proves nothing")
	}
	h.store.Append(context.Background(), "x", agent.Entry{ID: "a0", Kind: agent.KindAssistant, Content: "hi", CreatedAt: 1})
	h.Received("m1", fired)
	if rs := got(); len(rs) != 2 || rs[1].Items[0].Content != want {
		t.Fatalf("echo: %+v, want %q", rs, want)
	}
	items, _ := SessionHistoryAt(h.cfg.SessionFile)
	tl, _ := HistoryAfter(h.cfg.SessionFile, 1, 100)
	for read, its := range map[string][]HistoryItem{"full": items[1:], "tail": tl.Items} {
		if len(its) != 1 || its[0].Content != want {
			t.Fatalf("%s: %+v, want %q", read, its, want)
		}
	}
}
