package harness

import (
	"context"
	"log"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// Fold backoff — after a weak fold, do not fold again on the next round.
//
// A fold that freed little (foldWeak) leaves the prompt where it was, so the
// next build is over target again and the Shaper folds again: the summary
// call, the cache break, and nothing freed, round after round
// (Terminal-Bench 2026-12-07: "history 112.8k → 112.7k", then 6+ folds in a
// turn; aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3). After one, folding waits until
// the history has grown by a quarter of the budget: by then a fold has new
// entries to take. Meanwhile a build renders without folding, shaped to the
// budget: older entries stubbed (LOD, at agentkit's sticky boundary) and
// oversized ones clipped (foldclip.go). If that is still over the budget, the
// build folds anyway: the prompt has to fit.

// foldBackoffShare: folding resumes once the history has grown by
// BudgetTokens/foldBackoffShare since the weak fold.
const foldBackoffShare = 4

// foldEstimator is the estimator the Shaper counts with.
func (h *Harness) foldEstimator() agent.TokenEstimator {
	if h.shaper != nil && h.shaper.Estimate != nil {
		return h.shaper.Estimate
	}
	return &h.meter
}

// foldBackoffTokens is the history's size as the backoff measures it: every
// entry's content (a call's arguments included), uncut.
func (h *Harness) foldBackoffTokens(ctx context.Context, sessionID string) int {
	if h.store == nil {
		return 0
	}
	entries, err := h.store.Context(ctx, sessionID)
	if err != nil {
		return 0
	}
	est, n := h.foldEstimator(), 0
	for _, e := range entries {
		n += est.Estimate(e.Content)
	}
	return n
}

// foldBackoffFrom starts a backoff after a weak shaper fold. budget 0 (no
// window known): no backoff.
func (h *Harness) foldBackoffFrom(budget int) {
	if budget <= 0 {
		return
	}
	now := h.foldBackoffTokens(context.Background(), "dun")
	h.compactMu.Lock()
	h.foldBackoffAt = now + budget/foldBackoffShare
	h.compactMu.Unlock()
	log.Printf("dun: the fold freed little; no fold again until the history grows from %d to %d tokens "+
		"(a quarter of the %d budget); until then builds stub and clip instead", now, h.foldBackoffAt, budget)
}

// backoffBuild is the build while a backoff holds: ok false when there is
// none, it has ended, or the prompt does not fit the budget without a fold
// (the caller then builds as usual, and may fold). The caller holds foldMu.
func (h *Harness) backoffBuild(ctx context.Context, shaper *agent.Shaper, sessionID, system string) ([]llm.Message, bool) {
	h.compactMu.Lock()
	at := h.foldBackoffAt
	h.compactMu.Unlock()
	budget := shaper.Policy.BudgetTokens
	if at <= 0 || budget <= 0 {
		return nil, false
	}
	if now := h.foldBackoffTokens(ctx, sessionID); now >= at {
		h.compactMu.Lock()
		h.foldBackoffAt = 0
		h.compactMu.Unlock()
		log.Printf("dun: the history grew to %d tokens since the weak fold; folding is allowed again", now)
		return nil, false
	}
	est := h.foldEstimator()
	// A build that never folds, shaped to the budget rather than the target:
	// the target is what a fold would make room under, and the fold just
	// freed little. The LOD boundary is agentkit's sticky one
	// (ShaperPolicy.LODHysteresisPct): it holds while the prompt fits the budget and then
	// moves in one batch, with the clip (rehead.go, the Shaper's Rehead) at
	// the same build when stubs alone do not make the room, so these builds
	// extend each other. It was an unbudgeted AlwaysLOD build, which stubbed
	// every entry older than the pristine tail on every build: the previous
	// round's result turned into a stub each round, and the prompt cache
	// missed from there (basalt, 2026-12-08).
	headroom, noFold := shaper.Policy.LODHeadroomTokens, shaper.Policy.NoFold
	shaper.Policy.LODHeadroomTokens, shaper.Policy.NoFold = -1, true
	msgs, err := shaper.Build(ctx, sessionID, system)
	shaper.Policy.LODHeadroomTokens, shaper.Policy.NoFold = headroom, noFold
	n := 0
	for _, m := range msgs {
		for _, s := range promptTexts(m) {
			n += est.Estimate(s)
		}
	}
	if err != nil || n > budget {
		log.Printf("dun: fold backoff: the prompt is %d tokens without a fold, over the %d budget; folding", n, budget)
		return nil, false
	}
	return msgs, true
}
