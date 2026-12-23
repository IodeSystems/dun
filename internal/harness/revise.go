package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/plansvc"
)

// `dunctl revise <step>` and `dunctl withdraw <step> --reason` (plansvc
// revise.go; docs/decisions.md "Correcting a proposal: revise, withdraw,
// versions", Carl 2026-12-22): a pending proposal is corrected in place.
// The main agent revises or withdraws its own; a discussion, the one item
// it discusses, and its parent is told the delta. Revise rewrites the
// step and hands dund the new ask with Revises (dund keeps the id and
// bumps the version); withdraw drops the step "withdrawn: <reason>" and
// dund keeps the proposal as withdrawn.

// WithdrawLink is a PeerLink that withdraws a proposal with dund
// (cmd/dun's peerLink).
type WithdrawLink interface {
	WithdrawProposal(ctx context.Context, id, by, reason string) (string, error)
}

// correctable is the step h may revise or withdraw, and who it is as an
// editor: the main agent any proposal of its plan, a discussion only the
// item it discusses, no other sub-agent.
func (h *Harness) correctable(step string) (string, string, error) {
	step = strings.TrimSpace(step)
	if step == "" {
		return "", "", errors.New("name the proposal's step (dunctl plan show lists it)")
	}
	if !h.isChild() {
		return step, "agent", nil
	}
	if h.self != nil {
		if d, _ := h.self.discussState(); d != "" && yoursOf(d) == "" && itemOf(d) == "" && reviewOf(d) == "" {
			if step != d {
				return "", "", fmt.Errorf("you discuss step %s: it is the one item you may revise or withdraw, not step %s", d, step)
			}
			return step, "discussion", nil
		}
	}
	return "", "", errors.New("a sub-agent cannot revise or withdraw a proposal: say what should change in your report; your parent does it")
}

// reviseProposal rewrites pending proposal step with o, and has dund keep
// it as the next version of the same proposal. The delta, in words.
func (h *Harness) reviseProposal(ctx context.Context, step, by string, o plansvc.ProposeOpts) (string, error) {
	if err := o.Check(); err != nil {
		return "", err
	}
	r := h.root()
	link, _ := r.cfg.Peers.(PlanAskLink)
	if link == nil {
		return "", errors.New("revise reaches nobody: this session runs without dund, so nothing keeps the proposal for the person")
	}
	prev := r.currentPlan().Get(step)
	if prev == nil {
		return "", fmt.Errorf("revise: the plan has no step %s (dunctl plan show lists them)", step)
	}
	before := *prev
	if err := r.planEdit(plansvc.ReviseStep(step, o)); err != nil {
		return "", err
	}
	r.settlePlan()
	cur := r.currentPlan()
	n := cur.Get(step)
	if n == nil {
		return "", fmt.Errorf("revise: step %s went before it was kept", step)
	}
	was, _ := plansvc.StepAsk(&before, r.cfg.Workspace, r.planAskRoots())
	ask, err := plansvc.StepAsk(n, r.cfg.Workspace, r.planAskRoots())
	if err == nil {
		ask.Goal, ask.Revises, ask.RevisedBy = cur.Goal, step, by
		_, err = link.AskPerson(ctx, ask)
	}
	if err != nil {
		// The person still has the version they were shown: the step goes back to it.
		_ = r.planEdit(func(g *taskgraph.Graph) error {
			if x := g.Get(step); x != nil {
				x.Title, x.Details, x.Meta = before.Title, before.Details, before.Meta
			}
			return nil
		})
		r.settlePlan()
		return "", fmt.Errorf("revise: not kept, step %s is as it was: %w", step, err)
	}
	d := plansvc.FaceDiff(plansvc.Face(was), plansvc.Face(ask))
	if d == "" {
		d = "no visible change"
	}
	return d, nil
}

// withdrawProposal drops pending proposal step as withdrawn, and has dund
// keep it so.
func (h *Harness) withdrawProposal(ctx context.Context, step, by, reason string) error {
	r := h.root()
	link, _ := r.cfg.Peers.(WithdrawLink)
	if link == nil {
		return errors.New("withdraw reaches nobody: this session runs without dund, so nothing keeps the proposal for the person")
	}
	if strings.TrimSpace(reason) == "" {
		return errors.New(`withdraw needs --reason: one line, for the person and the others told (dunctl withdraw <step> --reason "…")`)
	}
	// Checked on a copy, then dund first: its record is what the person
	// sees, and an ask left open would wait on them for nothing.
	trial := r.currentPlan().Clone()
	if err := plansvc.WithdrawStep(step, reason)(&trial); err != nil {
		return err
	}
	if _, err := link.WithdrawProposal(ctx, step, by, reason); err != nil {
		return fmt.Errorf("withdraw: %w", err)
	}
	if err := r.planEdit(plansvc.WithdrawStep(step, reason)); err != nil {
		return err
	}
	r.settlePlan()
	return nil
}

// reviseHandlers are `dunctl revise` and `dunctl withdraw`.
func (h *Harness) reviseHandlers(srv *ctl.Server) {
	srv.Handle("revise", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p struct {
			ID string `json:"id"`
			proposeParams
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		step, by, err := ch.correctable(p.ID)
		if err != nil {
			return nil, err
		}
		as, err := p.artifacts()
		if err != nil {
			return nil, err
		}
		d, err := ch.reviseProposal(ctx, step, by, plansvc.ProposeOpts{Artifacts: as, Use: p.Use, Why: p.Why, TLDR: p.TLDR, Risks: p.Risks})
		if err != nil {
			return nil, err
		}
		if by == "discussion" && ch.parent != nil {
			ch.parent.notifyAndWake(fmt.Sprintf("agent #%d revised your proposal, step %s, with the person (the same item, its next version): %s", ch.self.num, step, d))
		}
		return text(fmt.Sprintf("Step %s revised in place: %s. The person sees the edit on the item; an approval of the version before is refused.", step, d)), nil
	})
	srv.Handle("withdraw", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		step, by, err := ch.correctable(p.ID)
		if err != nil {
			return nil, err
		}
		if err := ch.withdrawProposal(ctx, step, by, p.Reason); err != nil {
			return nil, err
		}
		if by == "discussion" && ch.parent != nil {
			ch.parent.notifyAndWake(fmt.Sprintf("agent #%d withdrew your proposal, step %s, with the person: %s", ch.self.num, step, strings.TrimSpace(p.Reason)))
		}
		return text(fmt.Sprintf("Step %s withdrawn: kept as withdrawn with its discussion; the person is told why.", step)), nil
	})
}
