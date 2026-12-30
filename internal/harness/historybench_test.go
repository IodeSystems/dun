package harness

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// BenchmarkSnapshotHistory is what dund reads for a snapshot of a session
// of N turns (a message, a call, its result, a reply each): the whole
// history with the record's originals (SessionHistory, withRecord), the
// same without withRecord, and the tail after the last entry
// (HistoryAfter, a load by record seq with nothing new).
//
//	go test ./internal/harness/ -run XXX -bench SnapshotHistory
func BenchmarkSnapshotHistory(b *testing.B) {
	for _, turns := range []int{2000, 8000} {
		path := filepath.Join(b.TempDir(), "s.jsonl")
		s, err := openSessionStore(path)
		if err != nil {
			b.Fatal(err)
		}
		s.openRecord()
		ctx := context.Background()
		for i := 0; i < turns; i++ {
			n := int64(4 * i)
			c := fmt.Sprintf("k%d", i)
			s.Append(ctx, "x", agent.Entry{ID: fmt.Sprintf("u%d", i), Kind: agent.KindUser, Content: "please do the next thing", CreatedAt: n + 1})
			s.Append(ctx, "x", agent.Entry{ID: c, Kind: agent.KindToolCall, ToolCallID: c, ToolName: "exec", Content: `{"command":"ls -la"}`, CreatedAt: n + 2})
			s.Append(ctx, "x", agent.Entry{ID: "r" + c, Kind: agent.KindToolResult, ToolCallID: c, ToolName: "exec", Content: "a b c d e f g", CreatedAt: n + 3})
			s.Append(ctx, "x", agent.Entry{ID: fmt.Sprintf("a%d", i), Kind: agent.KindAssistant, Content: "done: the next thing is done", CreatedAt: n + 4})
		}
		last := uint64(0)
		for _, l := range readRecord(path).Lines {
			last = max(last, l.Seq)
		}
		b.Run(fmt.Sprintf("full-%d", turns), func(b *testing.B) {
			for b.Loop() {
				SessionHistory(path)
			}
		})
		b.Run(fmt.Sprintf("full-no-record-%d", turns), func(b *testing.B) {
			for b.Loop() {
				st, _ := openSessionStore(path)
				historyItemsSeq(st.History(), newClientNames(""), nil)
			}
		})
		b.Run(fmt.Sprintf("after-%d", turns), func(b *testing.B) {
			for b.Loop() {
				if _, ok := HistoryAfter(path, last, 50000); !ok {
					b.Fatal("not ok")
				}
			}
		})
	}
}
