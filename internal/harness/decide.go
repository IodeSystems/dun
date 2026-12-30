package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Decisions made for the person (proto.Decision, F13; docs/asks.md
// "Decided for you"). The engine records two of the sources: work
// started on a completed brief (F22: CompleteAsk's rewrite) and the
// agent's own call (dunctl decide). dund keeps them (peer op decide) and
// lists them for the person; a reversal comes back as a work item
// (PeerMsg.Reverses).

// DecideLink is a PeerLink that keeps a decision with dund (cmd/dun's
// peerLink): its id.
type DecideLink interface {
	Decide(ctx context.Context, d proto.Decision) (string, error)
}

// decideWait bounds the brief's record: a best-effort call beside the
// turn, never in its way.
const decideWait = 30 * time.Second

// decide hands d to dund: its id. Without dund nothing keeps it.
func (h *Harness) decide(ctx context.Context, d proto.Decision) (string, error) {
	link, _ := h.cfg.Peers.(DecideLink)
	if link == nil {
		return "", errors.New("decide reaches nobody: this session runs without dund, so nothing lists the decision for the person")
	}
	return link.Decide(ctx, d)
}

// briefDecided records that work starts on a completed brief (F22): the
// parts the rewrite filled in are the call made for the person, and the
// rewrite's file is the evidence. In the background: the turn starts at
// once. Without dund nothing is recorded (the chat line stays).
func (h *Harness) briefDecided(missing []string, doc, why string) {
	if _, ok := h.cfg.Peers.(DecideLink); !ok {
		return
	}
	d := proto.Decision{Source: proto.DecisionBrief,
		Question: "Your ask left out " + strings.Join(missing, ", ") + ": fill it in, or ask you first?",
		Choice:   "Filled in " + strings.Join(missing, ", ") + " and started work on the completed brief",
		Why:      why,
		Evidence: []string{doc}}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), decideWait)
		defer cancel()
		if _, err := h.decide(ctx, d); err != nil {
			h.AsideWith("[decide] the completed brief was not recorded as a decision: "+err.Error(), AsideOpts{Key: "decide-brief", Tag: "plan"})
		}
	}()
}

// decideParams are `dunctl decide`'s.
type decideParams struct {
	Question string   `json:"question"`
	Choice   string   `json:"choice"`
	Why      string   `json:"why"`
	Evidence []string `json:"evidence"`
	Step     string   `json:"step"`
}

// decideHandler is `dunctl decide`: a call the agent made for the person,
// recorded for them to review or reverse.
func (h *Harness) decideHandler(srv *ctl.Server) {
	srv.Handle("decide", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p decideParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if strings.TrimSpace(p.Question) == "" || strings.TrimSpace(p.Choice) == "" || strings.TrimSpace(p.Why) == "" {
			return nil, errors.New(`decide needs --question, --choice and --why: what was open, what you chose, and why (dunctl decide --question "…" --choice "…" --why "…")`)
		}
		id, err := ch.decide(ctx, proto.Decision{Source: proto.DecisionAgent, Step: strings.TrimSpace(p.Step),
			Question: p.Question, Choice: p.Choice, Why: strings.TrimSpace(p.Why), Evidence: p.Evidence})
		if err != nil {
			return nil, fmt.Errorf("decide: %w", err)
		}
		return text(fmt.Sprintf("Decision %s recorded: the person sees it in Decided for you, with your why. A reversal from them arrives as a message naming %s.", id, id)), nil
	})
}

// DecisionReversed is the person's reversal of a decision this session
// made (PeerMsg.Reverses, dund decisions.go): a work item, woken as the
// person's message, that names the decision and carries their words, for
// the agent to undo or redo what the call led to.
func (h *Harness) DecisionReversed(fromID, fromName string, r proto.DecisionRef, item string) {
	h.PeerMessageAs(fromID, fromName, plansvc.ReversalText(r), true, true, item)
}
