package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// optsFake replies with a passing summary and keeps each request's system
// message and options.
type optsFake struct {
	reply   string
	systems []string
	opts    []llm.ChatOpts
}

func (f *optsFake) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	sys := ""
	if len(msgs) > 0 && msgs[0].Role == "system" {
		sys = msgs[0].Content
	}
	f.systems = append(f.systems, sys)
	var o llm.ChatOpts
	if opts != nil {
		o = *opts
	}
	f.opts = append(f.opts, o)
	return replay(f.reply, ""), nil
}

const prefixSystem = "You are dun, the session's own system prompt."

// prefixHarness is a harness whose main round has set its options at
// medium, as roundOpts leaves them on Session.ChatOpts.
func prefixHarness(t *testing.T) *Harness {
	t.Helper()
	h := newNoteHarness(t)
	h.Session = &agent.Session{ChatOpts: &llm.ChatOpts{}}
	h.effort.Store(EffortMedium)
	h.roundOpts(h.Session.ChatOpts, tbWindow, tbPrompt)
	if e := h.Session.ChatOpts.Effort; e == llm.EffortNone || e == llm.EffortUnset {
		t.Fatalf("the main round's effort is %q: the test needs one that thinks", e)
	}
	return h
}

// thinkingFields are the request fields that decide the rendered prompt's
// thinking and so its cache identity.
func thinkingFields(o llm.ChatOpts) (llm.Effort, int, bool, string) {
	n, set := 0, o.ReasoningBudgetTokens != nil
	if set {
		n = *o.ReasoningBudgetTokens
	}
	return o.Effort, n, set, o.ReasoningBudgetMessage
}

// The fold that carries the session's prefix is sent with the session's own
// effort and thinking fields (USER 2026-12-08): basalt renders the effort
// ahead of the system prompt, so a fold at none shared no cache. Its
// MaxTokens holds thinking on top of the summary's cap.
func TestPrefixFold_SessionEffortAndRoom(t *testing.T) {
	parallel(t)
	h := prefixHarness(t)
	rec := &optsFake{reply: foldGoodSummary(repoAsk)}
	sh := &agent.Shaper{Store: h.store, Runner: rec, Estimate: &h.meter,
		Policy: agent.ShaperPolicy{BudgetTokens: 100000, PreserveLastMessages: 6, PreserveLastToolCalls: 4}}
	h.foldWire(sh)
	sh.SessionPrefix = agent.SessionPrefix{System: prefixSystem}
	toolHeavyTurn(t, h, 8, 0)
	if _, did, err := sh.Compact(context.Background(), "dun"); err != nil || !did {
		t.Fatalf("compact: %v %v", did, err)
	}
	if len(rec.opts) == 0 || rec.systems[0] != prefixSystem {
		t.Fatalf("no prefix fold request: systems %q", rec.systems)
	}
	got := rec.opts[0]
	e, n, set, msg := thinkingFields(got)
	we, wn, wset, wmsg := thinkingFields(*h.Session.ChatOpts)
	if e != we || n != wn || set != wset || msg != wmsg {
		t.Errorf("prefix fold thinking = (%q %d %v %q), the main round's = (%q %d %v %q)", e, n, set, msg, we, wn, wset, wmsg)
	}
	if fold := h.foldOpts(); got.Effort == fold.Effort {
		t.Errorf("effort %q: the fold role's, not the session's", got.Effort)
	}
	// agentkit set the summary's cap, at least SummaryCap(SummaryMinTokens);
	// the room is on top of it.
	if got.MaxTokens <= agent.SummaryCap(agent.SummaryMinTokens) {
		t.Errorf("MaxTokens %d: no room for thinking above the summary cap", got.MaxTokens)
	}
	if got.PromptCacheKey == "" {
		t.Error("the prefix fold lost the session's prompt-cache key")
	}
}

// The room: the summary's cap plus the session's thinking budget, held to
// the output limit.
func TestPrefixFoldOpts_MaxTokens(t *testing.T) {
	parallel(t)
	h := prefixHarness(t)
	opts := h.foldOpts()
	opts.MaxTokens = 1500
	got := h.prefixFoldOpts(opts)
	b := h.Session.ChatOpts.ReasoningBudgetTokens
	if b == nil || *b <= 0 {
		t.Fatalf("the main round set no thinking budget: %v", b)
	}
	if want := min(1500+*b, h.foldOutLimit()); got.MaxTokens != want || got.MaxTokens <= 1500 {
		t.Errorf("MaxTokens %d, want %d (summary cap 1500 + thinking %d, held to %d)", got.MaxTokens, want, *b, h.foldOutLimit())
	}
	if got.PromptCacheKey != opts.PromptCacheKey {
		t.Errorf("cache key changed")
	}
}

// A staged fold (agentkit's worker system prompt) still thinks nothing,
// though the session thinks and the Shaper carries a prefix.
func TestPrefixFold_StagedStaysOff(t *testing.T) {
	parallel(t)
	h := prefixHarness(t)
	h.ask = foldAsk{id: "u", text: repoAsk, at: 1}
	rec := &optsFake{reply: foldGoodSummary(repoAsk)}
	sh := &agent.Shaper{SessionPrefix: agent.SessionPrefix{System: prefixSystem}}
	r := foldRunner{inner: rec, h: h, sh: sh}
	opts := h.foldOpts()
	opts.MaxTokens = 1000
	msgs := []llm.Message{{Role: "system", Content: agent.DefaultSummarySystem}, {Role: "user", Content: "events"}}
	if _, _, _, err := collectText(foldCtx(t), r, msgs, nil, opts); err != nil {
		t.Fatal(err)
	}
	if len(rec.opts) != 1 {
		t.Fatalf("%d requests", len(rec.opts))
	}
	if got := rec.opts[0]; got.Effort != llm.EffortNone || got.ReasoningBudgetTokens != nil || got.MaxTokens != 1000 {
		t.Errorf("staged fold sent effort %q, budget %v, max_tokens %d; want none, no budget, 1000",
			got.Effort, got.ReasoningBudgetTokens, got.MaxTokens)
	}

	// The same runner on the prefix request: the session's effort, and the
	// caller's options are not changed.
	msgs[0].Content = prefixSystem
	if _, _, _, err := collectText(foldCtx(t), r, msgs, nil, opts); err != nil {
		t.Fatal(err)
	}
	if got := rec.opts[1]; got.Effort != h.Session.ChatOpts.Effort || got.MaxTokens <= 1000 {
		t.Errorf("prefix fold sent effort %q, max_tokens %d", got.Effort, got.MaxTokens)
	}
	if opts.Effort != llm.EffortNone || opts.MaxTokens != 1000 {
		t.Errorf("the caller's options changed: %+v", opts)
	}
}

// Before a main round has set its options there is no session cache to
// match: the prefix fold keeps the fold's own effort.
func TestPrefixFold_NoMainRoundYet(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	h.Session = &agent.Session{ChatOpts: &llm.ChatOpts{}}
	opts := h.foldOpts()
	opts.MaxTokens = 1000
	if got := h.prefixFoldOpts(opts); got.Effort != llm.EffortNone || got.MaxTokens != 1000 {
		t.Errorf("effort %q, max_tokens %d; want the fold's none and 1000", got.Effort, got.MaxTokens)
	}
}
