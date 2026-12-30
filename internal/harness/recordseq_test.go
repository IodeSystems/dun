package harness

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// Each entry an append path adds is committed once, with the seq of its
// line in the record, in the record's order; a store with no record
// commits nothing (docs/event-protocol.md "committed").
func TestRecordSeq_EachAppendCommitsItsLine(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	var mu sync.Mutex
	var got []string
	s.setOnCommit(func(e agent.Entry, seq uint64) {
		mu.Lock()
		got = append(got, fmt.Sprintf("%s@%d", e.ID, seq))
		mu.Unlock()
	})
	s.Append(ctx, "x", agent.Entry{ID: "a", Kind: agent.KindUser, Content: "hello", CreatedAt: 1})
	s.publish(agent.Entry{ID: "p", Kind: agent.KindUser, Content: "queued", CreatedAt: 2})
	s.appendSilent(agent.Entry{ID: "q", Kind: agent.KindNotification, Content: "aside", CreatedAt: 3})
	s.Append(ctx, "x", agent.Entry{ID: "r1", Kind: agent.KindToolCall, ToolCallID: "c1", ToolName: "file_read", Content: `{}`, CreatedAt: 4})
	var want []string
	for _, l := range readRecord(path).Lines {
		if l.Entry != nil {
			want = append(want, fmt.Sprintf("%s@%d", l.Entry.ID, l.Seq))
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) || len(want) != 4 {
		t.Fatalf("commits %v, the record's lines %v", got, want)
	}

	reader, err := openSessionStore(testSessionFile(t, t.TempDir())) // no record: a transcript reader's
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	reader.setOnCommit(func(agent.Entry, uint64) { n++ })
	reader.Append(ctx, "x", agent.Entry{ID: "z", Kind: agent.KindUser, Content: "hi", CreatedAt: 1})
	if n != 0 {
		t.Fatalf("a store with no record committed %d", n)
	}
}

// Appends from many goroutines are committed in the record's order: a
// later line's commit never goes before an earlier one's.
func TestRecordSeq_CommitsInRecordOrder(t *testing.T) {
	parallel(t)
	path := testSessionFile(t, t.TempDir())
	ctx := context.Background()
	s := engineStore(t, path)
	var mu sync.Mutex
	var seqs []uint64
	s.setOnCommit(func(_ agent.Entry, seq uint64) {
		mu.Lock()
		seqs = append(seqs, seq)
		mu.Unlock()
	})
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				s.Append(ctx, "x", agent.Entry{ID: fmt.Sprintf("g%d-%d", g, i), Kind: agent.KindUser, Content: "m", CreatedAt: int64(i)})
			}
		}()
	}
	wg.Wait()
	if len(seqs) != 200 {
		t.Fatalf("%d commits, want 200", len(seqs))
	}
	for i := 1; i < len(seqs); i++ {
		if seqs[i] != seqs[i-1]+1 {
			t.Fatalf("commit %d has seq %d after %d", i, seqs[i], seqs[i-1])
		}
	}
}
