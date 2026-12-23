package harness

import (
	"context"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// replyRunner answers every request with reply, and keeps the last request.
type replyRunner struct {
	reply string
	calls int
	last  []llm.Message
}

func (r *replyRunner) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.calls++
	r.last = append([]llm.Message(nil), msgs...)
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: r.reply}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

// idleHarness is a session with one turn begun: a user message and, with
// tools, one tool call and its result.
func idleHarness(t *testing.T, reply string, tools bool) (*Harness, *replyRunner) {
	t.Helper()
	h := newNoteHarness(t)
	r := &replyRunner{reply: reply}
	h.Session = &agent.Session{SessionID: "dun", Store: h.store, Runner: r, System: "You are dun.",
		Build: func(ctx context.Context, sid, system string) ([]llm.Message, error) {
			return agent.DefaultContextBuilder(ctx, h.store, sid, system)
		}}
	ctx := context.Background()
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "write the parser tests", CreatedAt: 1})
	if tools {
		_ = h.store.Append(ctx, "dun", agent.Entry{ID: "c1", Kind: agent.KindToolCall, ToolCallID: "x1", ToolName: "exec", Content: `{}`, CreatedAt: 2})
		_ = h.store.Append(ctx, "dun", agent.Entry{ID: "r1", Kind: agent.KindToolResult, ToolCallID: "x1", ToolName: "exec", Content: "ok", CreatedAt: 3})
	}
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "a1", Kind: agent.KindAssistant, Content: "Done.", CreatedAt: 4})
	return h, r
}

const sugsOnly = `"suggestions":[{"text":"run the tests","prob":0.5}]`

// countRunner answers every request with reply, counting. IdleSuggestions
// holds its lock across the call, so two clients in one idle are one call
// whether or not they overlap: no pause is needed to make them.
type countRunner struct {
	mu    sync.Mutex
	n     int
	reply string
}

func (r *countRunner) ChatStream(_ context.Context, _ []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.n++
	r.mu.Unlock()
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: r.reply}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

func (r *countRunner) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.n
}

// Two clients asking in the same idle get one call between them; a new
// idle makes another; after a turn the person did not start, none until
// the person is seen.
func TestIdleSuggestions_OncePerIdleAcrossClients(t *testing.T) {
	parallel(t)
	h, _ := idleHarness(t, "", false)
	r := &countRunner{reply: `{` + sugsOnly + `}`}
	h.Session.Runner = r
	h.turnBegin(originPerson)
	var wg sync.WaitGroup
	got := make([][]Suggestion, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], _ = h.IdleSuggestions(context.Background())
		}()
	}
	wg.Wait()
	if r.count() != 1 || len(got[0]) != 1 || len(got[1]) != 1 {
		t.Fatalf("%d calls for two clients; answers %v", r.count(), got)
	}
	h.turnBegin(originPerson)
	if _, err := h.IdleSuggestions(context.Background()); err != nil || r.count() != 2 {
		t.Fatalf("a new idle: %d calls, %v", r.count(), err)
	}
	h.turnBegin(originAuto)
	if s, _ := h.IdleSuggestions(context.Background()); s != nil || r.count() != 2 {
		t.Fatalf("after an automatic turn, nobody seen: %d calls, %v", r.count(), s)
	}
	h.SettlePresence()
	if s, _ := h.IdleSuggestions(context.Background()); len(s) != 1 || r.count() != 3 {
		t.Fatalf("after presence: %d calls, %v", r.count(), s)
	}
}
