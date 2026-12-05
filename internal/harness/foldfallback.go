package harness

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// foldfallback.go — a fold that fails must not end the turn (Terminal-Bench,
// 2026-12-05: five headless trials ended mid-task on "agent: build context:
// agent/shaper: summarize: the reply was cut at the length limit"). The
// Shaper returns a failed summary as a failed Build, and agentkit's Session
// ends the Turn on a failed build; in a headless run that ends the run.
//
// The rungs, in order:
//
//  1. The fold call itself retries a cut or empty reply once, with thinking
//     off and twice the room (foldRunner, fold.go).
//  2. The build is run again with a summary written from dun's own records
//     instead of by the model (recordsSummary): the ask, the plan, what is in
//     flight, the files and commits. No model call, so it cannot be cut.
//     What the folded span said is lost from context (it stays in the
//     session log, and in the sessions index when dund keeps one); the
//     restore note (foldRestoreNote) follows as after every fold.
//  3. The prompt is built unshaped (no budget, so no fold) and sent over
//     budget: the endpoint's refusal is what the rescue ladder (rescue.go)
//     acts on, and a prompt that fits after all is simply sent.
//
// A cancelled context is not a fold failure: it is returned as is.

// foldNoModelWhy is why folds are written from records right now; ok false
// when they are not.
func (h *Harness) foldNoModelWhy() (string, bool) {
	p := h.foldNoModel.Load()
	if p == nil {
		return "", false
	}
	return *p, true
}

// recordsSummary is a fold summary written without the model, from dun's
// records: the four sections foldSummaryProblems checks, the ask verbatim.
// why is the model fold's failure, said in the summary so the model knows
// detail is missing and where it went.
func (h *Harness) recordsSummary(why string, _ []llm.Message) string {
	var b strings.Builder
	b.WriteString("## Ask\n")
	if a := h.askNow(); a.text != "" {
		b.WriteString(a.block())
	} else {
		b.WriteString("(no ask recorded; the newest messages below carry the work)")
	}
	b.WriteString("\n## Done\n")
	if r := h.recordFacts(); r != "" {
		b.WriteString(r)
	} else {
		b.WriteString("(nothing recorded)")
	}
	b.WriteString("\n## Learned\n")
	fmt.Fprintf(&b, "No summary of the earlier events: the summary call failed (%s), so they were folded without one. "+
		"Their findings are not in context; re-check a fact before relying on it, "+
		"and do not repeat work the Done list shows.", oneLine(why, 200))
	b.WriteString("\n## Next\n")
	next := []string{}
	if p := h.planOpenSansAsk(); p != "" {
		next = append(next, p)
	}
	if f := h.inFlight(); f != "" {
		next = append(next, "Still running:\n"+f)
	}
	if len(next) == 0 {
		next = append(next, "Continue the ask from the newest messages below.")
	}
	b.WriteString(strings.Join(next, "\n"))
	return b.String()
}

// shapedBuild is shaper.Build with the fallback rungs 2 and 3 above. The
// caller holds foldMu.
func (h *Harness) shapedBuild(ctx context.Context, shaper *agent.Shaper, sessionID, system string) ([]llm.Message, error) {
	msgs, err := shaper.Build(ctx, sessionID, system)
	// A fold the build began and did not finish (its summary call failed or
	// was cancelled) ends here; a finished one already has.
	h.foldEnd(err)
	if err == nil || ctx.Err() != nil {
		return msgs, err
	}

	why := foldFailure(err)
	log.Printf("dun: the build failed (%v); folding without the model", err)
	h.foldNoModel.Store(&why)
	msgs, err2 := shaper.Build(ctx, sessionID, system)
	h.foldNoModel.Store(nil)
	h.foldEnd(err2)
	if err2 == nil {
		h.noteRoundEvent(RoundEvent{Kind: "fold_fallback", Reason: "records summary: " + oneLine(why, 160)})
		return msgs, nil
	}
	if ctx.Err() != nil {
		return msgs, err2
	}

	log.Printf("dun: the records fold failed too (%v); sending the prompt unshaped, over budget, "+
		"for the endpoint to refuse or take", err2)
	budget := shaper.Policy.BudgetTokens
	shaper.Policy.BudgetTokens = 0
	h.foldNoModel.Store(&why) // a ShapeHint can still budget the build: no model call in it
	msgs, err3 := shaper.Build(ctx, sessionID, system)
	h.foldNoModel.Store(nil)
	shaper.Policy.BudgetTokens = budget
	h.foldEnd(err3)
	if err3 != nil {
		return msgs, err // the first failure is the one worth reading
	}
	h.noteRoundEvent(RoundEvent{Kind: "fold_fallback", Reason: "unshaped: " + oneLine(why, 160)})
	return msgs, nil
}

// foldFailure is a build error as the summary says it: the summarizer's own
// words, without agentkit's wrapping.
func foldFailure(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, "summarize: "); i >= 0 {
		s = s[i+len("summarize: "):]
	}
	return s
}
