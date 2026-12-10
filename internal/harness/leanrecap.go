package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/ctl"
)

// `dunctl recap` (docs/lean.md "Recap"): the recap tool's fold, for lean,
// which has no recap tool (Carl 2026-11-27). It acts on the caller's own
// context, so a parent's token and a child's both may use it.
//
// When (Carl 2026-11-27: "The apply should happen at the bash call result
// such that the result is in the compacted session"): the socket handler
// only checks and queues it; the fold is applied when the bash call that
// ran it returns, before that call's result is stored (withLeanRecap). The
// span stops below the live bash call (planRecap), so the session reads
// [before the span][summary][bash call][bash result], and the next request
// is the folded one. The recap's account rides that bash result.

type recapParams struct {
	Summary string   `json:"summary"`
	From    string   `json:"from"`
	Keep    []string `json:"keep"`
	Drop    []string `json:"drop"`
}

// recapSummaryMax and recapKeepMax bound a recap's text, in characters.
//
// A recap is there to shrink the window, and its summary is paid twice: in
// the bash call that carries it (the live call stays, planRecap) and as the
// entry that replaces the span. On Terminal-Bench 2026-12-07 a recap's stdin
// was 90k characters of notes and whole C files: it added ~180k to the
// window it was meant to shrink, and the call alone kept every fold over
// budget (aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3). 8000 is the after-fold
// note's cap on the ask (foldAskCap), some 2-3k tokens: about what a fold
// writes for a whole 96k window. Refused rather than clipped: a clipped
// summary loses its end without the model knowing, and a refusal says to
// write it short, with the code in files. A --keep is a phrase matched
// against a call's arguments (matchCalls); 200 holds any such phrase, and a
// longer one is a note in the wrong place.
const (
	recapSummaryMax = 8000
	recapKeepMax    = 200
)

// recapTooBig is why a recap's text is refused, "" when it is not.
func recapTooBig(p recapParams) string {
	if n := len(p.Summary); n > recapSummaryMax {
		return fmt.Sprintf("recap not queued: the summary is %d characters; keep it under %d. A recap replaces what it "+
			"removes, so a long one grows the context it should shrink. Write what is true now and what is next, short; "+
			"put code and long notes in files and name the paths.", n, recapSummaryMax)
	}
	for _, k := range append(append([]string(nil), p.Keep...), p.Drop...) {
		if len(k) > recapKeepMax {
			return fmt.Sprintf("recap not queued: a --keep/--drop term is %d characters; keep each under %d. It is a "+
				"tool name or a short phrase from a call's arguments, not a note: notes go in the summary.", len(k), recapKeepMax)
		}
	}
	return ""
}

// leanRecapHandler is the socket's recap method.
func (h *Harness) leanRecapHandler(srv *ctl.Server) {
	srv.Handle("recap", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p recapParams
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
		}
		if strings.TrimSpace(p.Summary) == "" {
			return nil, errors.New(`a summary: dunctl recap --summary "<what is true now>", or the summary on stdin`)
		}
		if why := recapTooBig(p); why != "" {
			return nil, errors.New(why)
		}
		ch.lean.mu.Lock()
		ch.lean.recap = &p // a second one in the same call replaces the first
		ch.lean.mu.Unlock()
		return text("Recap queued: it is applied when this bash call returns; its result says what was removed."), nil
	})
}

// withLeanRecap applies a queued `dunctl recap` when the call that queued it
// returns, and adds its account to that call's result.
func withLeanRecap(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		out, err := inner(ctx, tc)
		h.lean.mu.Lock()
		p := h.lean.recap
		h.lean.recap = nil
		h.lean.mu.Unlock()
		if p == nil {
			return out, err
		}
		note := h.runRecap(context.WithoutCancel(ctx), p.From, p.Summary, p.Keep, p.Drop)
		text := "\n\n[recap] " + note
		out.Text = strings.TrimRight(out.Text, "\n") + text
		// The note rides the tool_result event too: what the model got is
		// what the record keeps (toolevents.go's appendShown).
		h.toolCur.appendShown(tc.ID, text)
		return out, err
	}
}
