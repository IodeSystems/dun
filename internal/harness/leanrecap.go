package harness

import (
	"context"
	"encoding/json"
	"errors"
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
		out.Text = strings.TrimRight(out.Text, "\n") + "\n\n[recap] " + note
		return out, err
	}
}
