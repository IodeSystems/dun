package harness

import (
	"fmt"
	"log"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// deliberation.go — a reply that works the problem out in its TEXT, with no
// thinking and no tool call yet, is stopped at a share of the output cap.
//
// Measured 2026-12-07 (Terminal-Bench held runs v2/v7/v8, Qwen4-35B-A3B on
// basalt; aw4 i_1m947a0bxegaphw0pbj789 item 3 is the small case): 22 rounds
// in 8 of 209 trials wrote 8k-96k chars of reply text before their call,
// "...Let me write it." then the write. Every one of the 22 streamed NO
// reasoning: the model skipped its think block (87% of all rounds do, with
// no reasoning replayed) and deliberated in the reply instead. It is not a
// thinking-budget cut: the 116 rounds whose reasoning reached the budget
// wrote 143 chars of reply on average, and no round that reasoned wrote over
// 4.3k. So a larger budget changes nothing here.
//
// The deliberation is not waste as such: write-compressor passed in 6 of 6
// trials that had it and 5 of 10 that did not. What IS waste is a reply that
// runs into the output cap before the call it leads to: one ran to its
// 32768-token cap and its write was cut off and lost (5 minutes), another
// used 28126 of 32768 (7 minutes) before its write; both then sat in history
// as one 94-97k-char message, and a fold followed each. So the guard is
// set high, at pct (50) of the round's cap, which leaves the other half for
// the call: on 2026-12-07's runs it would have stopped 3 rounds, not the 19
// shorter ones.
//
// The cut ends the stream (the request's context is cancelled, so the server
// stops generating) and hands agentkit a length cut with finish
// "deliberation". Its overflow path keeps the text as the reply and runs the
// round again after onOverflow's note (deliberationHint): the working-out is
// in context; act on it now. Nothing is replayed from the think block
// (thinking stays scratch); the text was the reply.
//
// Tokens are counted as content deltas: a llama-style server streams one
// token per delta (2026-12-07: 30639 deltas in a 32768-token round whose
// last 2k tokens were a tool call). A provider that sends several tokens a
// delta trips later, never sooner.

// defaultDeliberationPct is the share of the round's output cap the reply
// may deliberate in; the rest is room for the call (see above).
const defaultDeliberationPct = 50

// finishDeliberation is the finish reason the tee puts on a cut round, so
// onOverflow tells it from a cut the endpoint made.
const finishDeliberation = "deliberation"

// deliberationGuard watches one round's stream.
type deliberationGuard struct {
	limit  int // content tokens that trip it
	tokens int
	off    bool // the round reasoned or called a tool: not deliberation in the reply
}

// see takes one chunk and reports whether the round is to be stopped.
func (g *deliberationGuard) see(c llm.StreamChunk) bool {
	if g == nil || g.off {
		return false
	}
	// A round that thought put its working-out where it belongs; a long
	// reply after that is an answer, not deliberation. A tool call means the
	// reply already got to its action.
	if c.Reasoning != "" || c.ToolCall != nil || len(c.PartialToolCalls) > 0 {
		g.off = true
		return false
	}
	if c.Content != "" {
		g.tokens++
	}
	return g.tokens >= g.limit
}

// deliberationLimit is the content tokens a round may stream with no
// reasoning and no tool call, for a round whose output cap is maxTokens
// (0: the default cap). 0 is off.
func (h *Harness) deliberationLimit(maxTokens int) int {
	st := h.nudgeAt(nudgeDeliberation)
	if !st.On {
		return 0
	}
	pct := st.Knob("pct")
	if pct <= 0 {
		return 0
	}
	if maxTokens <= 0 {
		maxTokens = maxOutputTokens()
	}
	return max(maxTokens*pct/100, 1)
}

// deliberationCut is the last round the guard stopped, for onOverflow's note.
type deliberationCut struct {
	tokens, maxTokens int
}

// noteDeliberationCut records a stopped round (the tee's hook).
func (h *Harness) noteDeliberationCut(tokens, maxTokens int) {
	if maxTokens <= 0 {
		maxTokens = maxOutputTokens()
	}
	h.noteMu.Lock()
	h.lastDeliberation = deliberationCut{tokens: tokens, maxTokens: maxTokens}
	h.noteMu.Unlock()
}

// onDeliberationCut is onOverflow for a round the guard stopped: a note and
// a retry, never a fold (the history did not fill anything; the reply ran).
func (h *Harness) onDeliberationCut(o agent.Overflow) agent.OverflowDecision {
	h.noteMu.Lock()
	cut := h.lastDeliberation
	h.overflowCuts++
	h.noteMu.Unlock()
	h.noteRoundEvent(RoundEvent{Kind: "length_cut", Cause: finishDeliberation, Attempt: o.Attempt, Before: o.PromptTokens, Trace: h.trace.Last()})
	hint := deliberationHint(cut)
	log.Printf("dun: deliberation: stopped a reply after %d tokens of text with no thinking and no tool call (cap %d, attempt %d); sent a hint",
		cut.tokens, cut.maxTokens, o.Attempt)
	h.retry(RetryNote{Scope: "turn", Kind: "interrupted", Attempt: o.Attempt,
		Reason: fmt.Sprintf("the reply deliberated for %d tokens with no tool call; stopped it and asked for the action", cut.tokens)})
	h.fired(nudgeDeliberation)
	return agent.OverflowDecision{Note: hint, Retry: true}
}

// deliberationHint is what the model reads. It says the text is kept, so the
// model does not write it again, and names the action, because the stopped
// reply was always on its way to one.
func deliberationHint(c deliberationCut) string {
	return fmt.Sprintf("dun stopped your last reply after about %d tokens of working-out in the reply text, "+
		"with no thinking and no tool call: past that, the %d-token output cap leaves too little room for "+
		"the call it leads to. Your working-out is above and stays in context; do not repeat it. "+
		"Act on it now: make the tool call it was leading to (write the file, run the test). "+
		"If more working-out is needed, do it in your thinking, not in the reply.", c.tokens, c.maxTokens)
}
