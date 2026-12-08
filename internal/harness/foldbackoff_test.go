package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// After a weak fold the next builds do not fold, while the prompt fits the
// budget without one; once the history has grown by a quarter of the budget,
// folding is allowed again.
func TestFoldBackoff_NoRefoldUntilTheHistoryGrows(t *testing.T) {
	h := newNoteHarness(t)
	window := 40_000 + outputReserve()
	h.window.Store(int64(window))
	budget := shapingBudget(window)
	runner := &countFolds{}
	sh := &agent.Shaper{Store: h.store, Runner: runner, Estimate: &h.meter, Policy: shaperPolicy(window, false),
		ToolLOD: toolLOD(), Rehead: h.rehead, Pause: h.foldPause}
	h.foldWire(sh)
	h.shaper = sh
	h.Session = &agent.Session{SessionID: "dun", Store: h.store, ChatOpts: &llm.ChatOpts{}, Estimate: &h.meter}
	build := measuredBuild(sh, h)
	ctx := context.Background()
	at := int64(1)
	rounds := func(n int) {
		for i := 0; i < n; i++ {
			id := "r" + itoa(int(at))
			for _, e := range []agent.Entry{
				{ID: id + "c", Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: id, Content: `{"command":"make test"}`},
				{ID: id + "r", Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: id, Content: strings.Repeat("ok  pkg/x 0.1s\n", 200)},
			} {
				e.CreatedAt = at
				at++
				if err := h.store.Append(ctx, "dun", e); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err := h.store.Append(ctx, "dun", agent.Entry{ID: "ask", Kind: agent.KindUser, Content: repoAsk, CreatedAt: 0}); err != nil {
		t.Fatal(err)
	}
	rounds(45) // ~34k tokens at the meter's 4 chars/token: over the 30k target, under the 40k budget
	h.noteCompaction(agent.CompactionInfo{SubsumedCount: 2, TokensBefore: 34_000, TokensAfter: 33_900})
	if h.foldBackoffAt == 0 {
		t.Fatal("a weak fold started no backoff")
	}
	if _, err := build(ctx, "dun", "system"); err != nil {
		t.Fatal(err)
	}
	if n := runner.calls.Load(); n != 0 {
		t.Fatalf("%d fold call(s) right after a weak fold, with the prompt under the %d budget", n, budget)
	}
	rounds(14) // +10k tokens: a quarter of the budget
	if _, err := build(ctx, "dun", "system"); err != nil {
		t.Fatal(err)
	}
	if h.foldBackoffAt != 0 {
		t.Error("the backoff outlived the history's growth")
	}
	if runner.calls.Load() == 0 {
		t.Error("no fold once the history grew past the backoff")
	}
}
