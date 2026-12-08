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
// entries to take. Meanwhile a build renders without folding: older entries
// stubbed (LOD) and oversized ones clipped (foldclip.go). If that is still
// over the budget, the build folds anyway: the prompt has to fit.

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
	// Unbudgeted with AlwaysLOD: every entry older than the pristine tail
	// stubbed, no fold (agentkit's Build with no budget).
	render := func() ([]llm.Message, int, error) {
		b, lod := shaper.Policy.BudgetTokens, shaper.Policy.AlwaysLOD
		shaper.Policy.BudgetTokens, shaper.Policy.AlwaysLOD = 0, true
		msgs, err := shaper.Build(ctx, sessionID, system)
		shaper.Policy.BudgetTokens, shaper.Policy.AlwaysLOD = b, lod
		n := 0
		for _, m := range msgs {
			for _, s := range promptTexts(m) {
				n += est.Estimate(s)
			}
		}
		return msgs, n, err
	}
	msgs, n, err := render()
	if err == nil && n > budget-foldHeadroom && h.clipOversized(ctx, sessionID, budget, est) > 0 {
		msgs, n, err = render()
	}
	if err != nil || n > budget {
		log.Printf("dun: fold backoff: the prompt is %d tokens without a fold, over the %d budget; folding", n, budget)
		return nil, false
	}
	return msgs, true
}
