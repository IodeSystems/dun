package harness

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// After a weak fold the next builds do not fold, while the prompt fits the
// budget without one; once the history has grown by a quarter of the budget,
// folding is allowed again.
func TestFoldBackoff_NoRefoldUntilTheHistoryGrows(t *testing.T) {
	parallel(t)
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

// While a backoff holds, consecutive builds extend each other: the LOD
// boundary is agentkit's sticky one, shaped to the budget, so a round's
// result is not turned into a stub the round after it leaves the pristine
// tail. The backoff used to render with AlwaysLOD, which stubbed every entry
// older than the tail on every build, so each request rewrote the one before
// it just short of its end (basalt, 2026-12-08). At most one build moves the
// boundary; none folds; each fits the budget.
func TestFoldBackoff_BuildsExtendEachOther(t *testing.T) {
	parallel(t)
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
	round := func() {
		id := "r" + itoa(int(at))
		for _, e := range []agent.Entry{
			{ID: id + "a", Kind: agent.KindAssistant, Content: "next file"},
			{ID: id + "c", Kind: agent.KindToolCall, ToolName: toolRead, ToolCallID: id, Content: `{"path":"f` + id + `.go"}`},
			{ID: id + "r", Kind: agent.KindToolResult, ToolName: toolRead, ToolCallID: id, Content: strings.Repeat("func x() {} // "+id+"\n", 300)},
		} {
			e.CreatedAt = at
			at++
			if err := h.store.Append(ctx, "dun", e); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := h.store.Append(ctx, "dun", agent.Entry{ID: "ask", Kind: agent.KindUser, Content: repoAsk, CreatedAt: 0}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 22; i++ { // ~36k tokens: over the 30k target, under the 40k budget
		round()
	}
	h.noteCompaction(agent.CompactionInfo{SubsumedCount: 2, TokensBefore: 30_000, TokensAfter: 29_900})
	if h.foldBackoffAt == 0 {
		t.Fatal("a weak fold started no backoff")
	}
	var builds [][]llm.Message
	for h.foldBackoffAt != 0 && len(builds) < 12 {
		msgs, err := build(ctx, "dun", "system")
		if err != nil {
			t.Fatal(err)
		}
		if h.foldBackoffAt == 0 {
			break // the backoff ended at this build: a normal build, which may fold
		}
		builds = append(builds, msgs)
		round()
	}
	if len(builds) < 4 {
		t.Fatalf("only %d builds under the backoff: the scenario does not test it", len(builds))
	}
	if n := runner.calls.Load(); n != 0 {
		t.Fatalf("%d fold call(s) under the backoff", n)
	}
	rewrites, stubbed := 0, false
	for i, msgs := range builds {
		n := 0
		for _, m := range msgs {
			for _, s := range promptTexts(m) {
				n += h.meter.Estimate(s)
			}
			stubbed = stubbed || strings.HasPrefix(m.Content, "[truncated")
		}
		if n > budget {
			t.Fatalf("build %d: %d tokens, over the %d budget", i, n, budget)
		}
		if i > 0 && !extends(builds[i-1], msgs) {
			rewrites++
		}
	}
	if !stubbed {
		t.Fatalf("no build of %d stubbed a result: the scenario never reaches the budget", len(builds))
	}
	if rewrites > 1 {
		t.Errorf("%d of %d backoff builds rewrote the one before, want at most 1 (a boundary move)", rewrites, len(builds)-1)
	}
}

// extends: cur is prev with messages appended, every sent message unchanged.
func extends(prev, cur []llm.Message) bool {
	if len(cur) < len(prev) {
		return false
	}
	for i := range prev {
		a, _ := json.Marshal(prev[i])
		b, _ := json.Marshal(cur[i])
		if string(a) != string(b) {
			return false
		}
	}
	return true
}
