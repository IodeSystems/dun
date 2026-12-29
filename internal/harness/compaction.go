package harness

import (
	"fmt"
	"log"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/internal/tokenmeter"
)

// CompactionNote is one history fold, for a UI and for the logs.
type CompactionNote struct {
	Subsumed      int    // entries folded into the summary
	TokensBefore  int    // estimated active-window tokens before
	TokensAfter   int    // and after: what the next build sends (without LOD: a fold lands under target)
	SummaryTokens int    // the summary marker's tokens, in TokensAfter
	PinnedTokens  int    // pinned entries older than the kept part, in TokensAfter
	Kept          int    // the newest entries kept verbatim
	KeptTokens    int    // and their tokens: TokensAfter − SummaryTokens − PinnedTokens
	Summary       string // the summary that replaced them
	Turn          int    // how many folds this turn — >1 is thrashing
	SinceLastSecs int    // seconds since the previous fold (0 = first)
	Cause         string // WHY this fold ran: "shaper" (budget) or "overflow" (endpoint cut a reply)
	Weak          bool   // it freed little or left the history over target (foldWeak)
}

// String renders the note as one plain line: what was summarized, what was
// kept, the history size before and after, why, and when the last fold was.
// The summary, pinned and kept sizes add up to the after figure (agentkit
// v0.39.0 measures all three on the store after the fold).
func (n CompactionNote) String() string {
	s := fmt.Sprintf("compacted: oldest %d entries → summary", n.Subsumed)
	if n.SummaryTokens > 0 {
		s += " (" + numfmt.TokN(n.SummaryTokens) + ")"
	}
	if n.PinnedTokens > 0 {
		s += ", pinned (" + numfmt.TokN(n.PinnedTokens) + ")"
	}
	if n.Kept > 0 {
		s += fmt.Sprintf(", newest %d kept (%s)", n.Kept, numfmt.TokN(n.KeptTokens))
	}
	// Both ends leave out the system prompt and the tools; the arrow ends at
	// what the next build sends, without LOD (agentkit v0.39.0).
	s += fmt.Sprintf(" · history %s → %s tokens", numfmt.TokN(n.TokensBefore), numfmt.TokN(n.TokensAfter))
	if c := causeWords(n.Cause); c != "" {
		s += " · " + c
	}
	if n.Weak {
		s += " · freed little"
	}
	if n.Turn > 1 {
		s += " · " + ordinal(n.Turn) + " fold this turn"
	}
	if n.SinceLastSecs > 0 {
		s += " · " + foldAge(n.SinceLastSecs) + " since the last"
	}
	return s
}

// causeWords is a fold's Cause key in words. An unknown key prints as is.
func causeWords(c string) string {
	switch c {
	case "shaper":
		return "over budget"
	case "overflow":
		return "the endpoint cut a reply"
	case "boundary":
		return "turn end or cold cache"
	}
	return c
}

// ordinal is 2 → "2nd", 3 → "3rd", 11 → "11th".
func ordinal(n int) string {
	suf := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suf = "st"
		case 2:
			suf = "nd"
		case 3:
			suf = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suf)
}

// foldAge is a gap as 45s, 26m or 1h3m.
func foldAge(secs int) string {
	d := time.Duration(secs) * time.Second
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", secs)
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	h, m := int(d.Hours()), int(d.Minutes())%60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh%dm", h, m)
}

// compactionThrashTurns is how many WEAK folds in a row count as thrashing: a
// fold is weak when it freed little or left the history over the target
// (foldWeak). Back to back, they mean what a fold keeps cannot fit the
// budget, so every fold spends an LLM call to destroy context and frees
// nothing. Saying so beats letting it grind.
//
// It was "more than one fold in ONE turn", and then "a second fold within
// compactionThrashRounds rounds". Neither looked at what a fold freed. A
// headless run (--non-interactive, a benchmark) is ONE turn: on Terminal-Bench
// 2026-12-07 a 45-minute run folding every ~6 minutes, each fold freeing ~50k,
// read as THRASHING, while the real thrash beside it (112.8k → 112.7k, the
// kept tail alone over the budget) got the same words and the wrong advice
// (aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3).
//
// The diagnosis is only true of folds the SHAPER decided on. The overflow
// policy folds for an unrelated reason — the endpoint cut a reply, and a second
// cut escalates to shedding history — and it can do so with the budget nowhere
// near full. Observed live (2026-08-24): two overflow folds in one turn on a
// 9,824-token prompt against a 178,354-token budget, reported as "the context
// budget cannot fit one turn's floor. Raise DUN_CONTEXT_TOKENS." Every word of
// that was wrong, and it is the exact failure this session's work was about — a
// number that is confidently misattributed. So the counter is split by cause.
//
// A headless run is ONE turn of hundreds of rounds, which folds every few
// dozen rounds by design: a fold leaves the prompt at FoldKeepPct of the
// target and the work fills it again. Observed (Terminal-Bench, 2026-12-05):
// two folds 2 minutes and many rounds apart, each 85k → 34k, reported as
// THRASHING. Those folds were not weak.
const compactionThrashTurns = 2

// compactionThrashRounds: the fold fixtures (foldfix_test.go) call a second
// fold this few rounds after the first a re-fold.
const compactionThrashRounds = 3

// foldWeakPct: a fold that freed less than this share of the history it
// started from freed little. A fold that lands where it aims (FoldKeepPct of
// the target, from over the target) frees at least 45%.
const foldWeakPct = 20

// foldWeak is whether a fold freed little: under foldWeakPct of its history,
// or the history left over target (the next build folds again). target 0:
// not known, the share alone decides. Unmeasured (TokensBefore 0): not weak.
func foldWeak(ci agent.CompactionInfo, target int) bool {
	if ci.TokensBefore <= 0 {
		return false
	}
	if target > 0 && ci.TokensAfter > target {
		return true
	}
	return (ci.TokensBefore-ci.TokensAfter)*100 < ci.TokensBefore*foldWeakPct
}

// foldTarget is the Shaper's budget and shape target as measuredBuild sets
// them (agentkit's default 10k headroom), 0 while no window is known.
func (h *Harness) foldTarget() (budget, target int) {
	budget = shapingBudget(h.windowTokens()) - h.meter.Overhead()
	if budget <= 0 {
		return 0, 0
	}
	target = budget - foldHeadroom
	if target <= 0 {
		target = budget
	}
	return budget, target
}

// foldHeadroom is agentkit's defaultLODHeadroom: dun leaves
// LODHeadroomTokens at 0.
const foldHeadroom = 10_000

// noteUsage keeps a CHILD's token tally live. It fires after every chat round,
// not just when a turn finishes, which is what makes the parent's view of a
// child move while the child is still working.
//
// Why it matters more than it sounds: agent({id:N})'s report is the only thing a
// parent has to judge a child by, and its two moving parts are elapsed time and
// tokens. With both frozen, "still working" and "stopped making progress" print
// the same line — which is exactly how a wedged child went unnoticed for 15
// minutes while its parent polled it three times.
//
// A root harness has no record in a parent, so this is a child-only signal.
func (h *Harness) noteUsage(u agent.TokenUsage) {
	// Calibrate first: this is the only place the provider's own count of the
	// prompt meets our count of the chars that produced it, and every number
	// below (including Active) is denominated in the ratio it sets.
	obs, ok := h.meter.NoteUsage(u)
	tokenmeter.LogObservation(obs.WithTrace(h.trace.Last()), ok)
	h.cache.noteRound(u, time.Now())
	h.noteSurfacingRound()
	// A large window earns a reminder that recap exists, naming what is filling
	// it. See maybeNudgeRecap: the system prompt alone did not move the model.
	h.maybeNudgeRecap(u.Active)
	h.noteTurnRound()
	if h.cfg.OnRound != nil {
		h.cfg.OnRound(u)
	}
	h.noteStepRound(u) // the root's own step's tokens (conduct.go)
	if h.stepTrack != nil {
		h.stepTrack.noteUsage(u) // a step's child's own run (stepchild.go)
	}
	if h.self == nil {
		return
	}
	h.self.track.noteUsage(u)
	h.self.setTokens(u.Total)
	h.self.noteActivity()
}

// CompactingNote is a fold in progress, for a UI: begun, or (Done) ended
// without a CompactionNote. Err is why it ended so: "" when there was
// nothing to fold.
type CompactingNote struct {
	Done bool
	Err  string
}

// foldPause is the Shaper's Pause: called once a fold is decided, before its
// summary call, for every Shaper fold (a build's and Compact's). It says the
// fold has begun, then stops the host's clock (CompactionPause).
func (h *Harness) foldPause() (resume func()) {
	h.foldBegin()
	if CompactionPause != nil {
		return CompactionPause()
	}
	return func() {}
}

// foldBegin says a fold has begun. Once per fold: a second call before the
// fold ends sends nothing.
func (h *Harness) foldBegin() {
	if !h.foldOpen.CompareAndSwap(false, true) {
		return
	}
	// The calls of a fold that wrote no line (nothing to fold) are not this
	// one's.
	h.foldUse.take(&RoundEvent{})
	if _, records := h.foldNoModelWhy(); !records {
		h.dumpFoldFixture() // DUN_FOLD_DUMP (foldfixdump.go)
	}
	if h.cfg.OnCompacting != nil {
		h.cfg.OnCompacting(CompactingNote{})
	}
}

// foldEnd ends a begun fold that sent no CompactionNote: err is why (nil:
// nothing was folded). A no-op when no fold is open, so a caller calls it
// on every path out of a fold. noteCompactionCause is the other end.
func (h *Harness) foldEnd(err error) {
	if err != nil && h.foldOpen.Load() {
		ev := RoundEvent{Kind: "fold_failed", Reason: oneLine(err.Error(), 200)}
		h.foldUse.take(&ev)
		h.noteRoundEvent(ev)
	}
	if !h.foldOpen.CompareAndSwap(true, false) || h.cfg.OnCompacting == nil {
		return
	}
	n := CompactingNote{Done: true}
	if err != nil {
		n.Err = err.Error()
	}
	h.cfg.OnCompacting(n)
}

// noteCompaction records a fold, decorates it with the thrash counters, and
// hands it to the UI.
func (h *Harness) noteCompaction(ci agent.CompactionInfo) {
	h.noteCompactionCause(ci, foldByShaper)
}

// foldCauseName is the cause as a ledger line names it.
func foldCauseName(c foldCause) string {
	switch c {
	case foldByOverflow:
		return "overflow"
	case foldByBoundary:
		return "boundary"
	}
	return "shaper"
}

// foldCause is why a fold happened, which decides what the thrash warning is
// allowed to conclude from a second one in the same turn.
type foldCause int

const (
	// foldByShaper: the Shaper could not fit the prompt in its budget. A second
	// of these in one turn really does mean the budget is too small.
	foldByShaper foldCause = iota
	// foldByOverflow: the endpoint cut a reply and the overflow policy escalated
	// to shedding history. Says nothing about the budget — see the note on
	// compactionThrashTurns for the live case where conflating them printed
	// advice that was wrong in every particular.
	foldByOverflow
	// foldByBoundary: a boundary trigger — turn end with the prompt over
	// 0.7×ceiling, or a cold-cache gap over the provider's TTL. The prompt
	// is not at the budget; the fold keeps the cached prefix intact and
	// preempts the next round's re-read.
	foldByBoundary
)

func (h *Harness) noteCompactionCause(ci agent.CompactionInfo, cause foldCause) {
	// The fold may have taken a once-said hint's text (forget.go). The other
	// call site is applyRecapText (recap.go).
	h.forgetHints()
	// The line carries the summary calls' own tokens (foldUse): cached/prompt
	// on it is the fold's cache reuse. None for a rescue (its call is kind
	// rescue) or a records summary (no call).
	ev := RoundEvent{Kind: "fold", Cause: foldCauseName(cause), Before: ci.TokensBefore, After: ci.TokensAfter}
	h.foldUse.take(&ev)
	h.noteRoundEvent(ev)
	if cause == foldByBoundary {
		h.cache.noteBoundaryFold()
	} else {
		h.cache.noteFold()
	}
	h.compactMu.Lock()
	switch cause {
	case foldByOverflow:
		h.compactOverflow++
	case foldByBoundary:
		h.compactBoundary++
	}
	h.compactTurn++
	note := CompactionNote{
		Subsumed:      ci.SubsumedCount,
		TokensBefore:  ci.TokensBefore,
		TokensAfter:   ci.TokensAfter,
		SummaryTokens: ci.SummaryTokens,
		PinnedTokens:  ci.PinnedTokens,
		Kept:          ci.KeptCount,
		KeptTokens:    ci.KeptTokens,
		Summary:       ci.Summary,
		Turn:          h.compactTurn,
	}
	switch cause {
	case foldByOverflow:
		note.Cause = "overflow"
	case foldByBoundary:
		note.Cause = "boundary"
	default:
		note.Cause = "shaper"
	}
	if !h.compactLast.IsZero() {
		note.SinceLastSecs = int(time.Since(h.compactLast).Seconds())
	}
	h.compactLast = time.Now()
	budget, target := h.foldTarget()
	note.Weak = foldWeak(ci, target)
	if note.Weak {
		h.foldWeakRun++
	} else {
		h.foldWeakRun = 0
	}
	// Said once a run of weak folds, at the fold that makes it thrashing.
	thrash := h.foldWeakRun == compactionThrashTurns
	h.compactThrashSaid = h.compactThrashSaid || thrash
	weakRun := h.foldWeakRun
	// Only the SHAPER's folds indict the budget. If any fold this turn came from
	// the overflow policy, the honest reading is "the endpoint keeps cutting
	// replies", which no amount of DUN_CONTEXT_TOKENS fixes. Boundary folds
	// are the same: the prompt was not at the budget, so a second one does not
	// mean the budget is too small.
	fromOverflow := h.compactOverflow > 0
	fromBoundary := h.compactBoundary > 0
	h.compactMu.Unlock()

	log.Printf("dun: %s", note)
	// The bar's context figure drops now, not at the next request.
	h.req.adjustCtx(ci.TokensAfter - ci.TokensBefore)
	switch {
	case thrash && fromOverflow:
		log.Printf("dun: %d folds in a row freed little, driven by the endpoint cutting replies short — "+
			"NOT by the context budget. Look at why generation is being cut (DUN_MAX_OUTPUT_TOKENS, "+
			"or a prompt near the window) rather than at the budget.", weakRun)
	case thrash && fromBoundary:
		log.Printf("dun: %d folds in a row freed little, driven by a boundary trigger (turn-end or "+
			"cold cache) — NOT by the context budget.", weakRun)
	case thrash:
		// The advice names the real cause: a fold cannot shrink what it keeps.
		// "Raise DUN_CONTEXT_TOKENS or unset it (unset = no compaction)" was
		// wrong twice: unset is the server's window, not no compaction, and
		// the window was not the problem.
		log.Printf("dun: compaction is THRASHING: %d folds in a row each freed little (this one %s → %s tokens; "+
			"the newest %d entries kept %s of the %s budget). A fold cannot shrink the entries it keeps: dun clips "+
			"oversized ones and holds off folding until the history grows. If it goes on, single messages are too "+
			"large for this budget; if DUN_CONTEXT_TOKENS is set below the model's real window, raise it or unset "+
			"it (unset = the window the server states).",
			weakRun, numfmt.TokN(ci.TokensBefore), numfmt.TokN(ci.TokensAfter), ci.KeptCount,
			numfmt.TokN(ci.KeptTokens), numfmt.TokN(budget))
	}
	if note.Weak && cause == foldByShaper {
		h.foldBackoffFrom(budget)
	}
	// What the summary may have dropped, from dun's own records.
	// Keyed: a second fold in the turn replaces the first one's note.
	if n := h.foldRestoreNote(); n != "" {
		h.fired(nudgeFoldRestore)
		h.AsideWith(n, AsideOpts{Key: "fold-restore"})
	}
	// The note ends the fold foldBegin opened.
	h.foldOpen.Store(false)
	if h.cfg.OnCompaction != nil {
		h.cfg.OnCompaction(note)
	}
}
