package harness

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// BenchmarkAppend is one Append to a session already holding n entries of
// ~2 KB each (2000 ≈ 4 MB, 8000 ≈ 16 MB: the sizes measured in
// i_1m8ahnbd9c7n63pm19fvmw).
func BenchmarkAppend(b *testing.B) {
	for _, n := range []int{2000, 8000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "s.jsonl")
			s, err := openSessionStore(path)
			if err != nil {
				b.Fatal(err)
			}
			body := strings.Repeat("x", 2000)
			for i := range n {
				s.entries = append(s.entries, agent.Entry{ID: fmt.Sprint(i), Kind: agent.KindToolResult, Content: body})
			}
			s.mu.Lock()
			s.flushLocked()
			s.mu.Unlock()
			ctx := context.Background()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = s.Append(ctx, "x", agent.Entry{ID: fmt.Sprint("a", i), Kind: agent.KindAssistant, Content: "a reply"})
			}
		})
	}
}
