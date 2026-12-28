package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// `dunctl revise <step>` and `dunctl withdraw <step> --reason` (plansvc
// revise.go; docs/decisions.md "Correcting a proposal: revise, withdraw,
// versions", Carl 2026-12-22): a pending proposal is corrected in place.
// The main agent revises or withdraws its own; a discussion, the one item
// it discusses, and its parent is told the delta. Revise rewrites the
// step and hands dund the new ask with Revises (dund keeps the id and
// bumps the version); withdraw drops the step "withdrawn: <reason>" and
// dund keeps the proposal as withdrawn.
//
// A question waiting on the person is revised the same way (Carl
// 2026-12-28): `dunctl revise <step> --question "…" --option …` rewrites
// its ask:, options: and recommend: (plansvc.ReviseQuestionStep), and
// dund keeps it as the same ask's next version, the edit old → new.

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

// stepOfRef is the step of the root's plan that ref names: ref itself
// when it is a step, else the step of the root session's pending proposal
// whose id it is ("pa7", as dunctl propose printed it). ok false: neither.
func (h *Harness) stepOfRef(ctx context.Context, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	r := h.root()
	if ref == "" || r.currentPlan().Get(ref) != nil {
		return ref, ref != ""
	}
	if st, err := h.proposalStatus(ctx, ref, nil); err == nil && st.Status == proto.ProposalPending && st.Step != "" {
		return st.Step, true
	}
	return ref, false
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
		return "", plansvc.NameDup(err, r.proposalID)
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

// reviseQuestion rewrites pending question step with o, and has dund
// keep it as the next version of the same ask. The delta, in words.
func (h *Harness) reviseQuestion(ctx context.Context, step, by string, o plansvc.QuestionOpts) (string, error) {
	r := h.root()
	link, _ := r.cfg.Peers.(PlanAskLink)
	if link == nil {
		return "", errors.New("revise reaches nobody: this session runs without dund, so nothing keeps the question for the person")
	}
	prev := r.currentPlan().Get(step)
	if prev == nil {
		return "", fmt.Errorf("revise: the plan has no step %s (dunctl plan show lists them)", step)
	}
	before := *prev
	before.Meta = maps.Clone(prev.Meta)
	if err := r.planEdit(plansvc.ReviseQuestionStep(step, o)); err != nil {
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
		// The person still has the question they were shown: the step goes back to it.
		_ = r.planEdit(func(g *taskgraph.Graph) error {
			if x := g.Get(step); x != nil {
				x.Title, x.Why, x.Meta = before.Title, before.Why, before.Meta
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

// withdrawChildProposal has dund withdraw proposal id of a session h
// started (its spawnedBy), as its parent; dund checks that it is.
func (h *Harness) withdrawChildProposal(ctx context.Context, id, reason string) (string, error) {
	link, _ := h.root().cfg.Peers.(WithdrawLink)
	if link == nil {
		return "", errors.New("withdraw reaches nobody: this session runs without dund")
	}
	if strings.TrimSpace(reason) == "" {
		return "", errors.New(`withdraw needs --reason: one line, for the person and the others told (dunctl withdraw <step|id> --reason "…")`)
	}
	got, err := link.WithdrawProposal(ctx, id, "parent", reason)
	if err != nil {
		return "", fmt.Errorf("withdraw: %w", err)
	}
	return got, nil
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
			Question  string   `json:"question"`
			Options   []string `json:"options"`
			Recommend string   `json:"recommend"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		ref, _ := ch.stepOfRef(ctx, p.ID)
		step, by, err := ch.correctable(ref)
		if err != nil {
			return nil, err
		}
		if n := ch.root().currentPlan().Get(step); n != nil && plansvc.PendingQuestion(n) {
			d, err := ch.reviseQuestion(ctx, step, by, plansvc.QuestionOpts{Question: p.Question, Options: p.Options, Recommend: p.Recommend})
			if err != nil {
				return nil, err
			}
			if by == "discussion" && ch.parent != nil {
				ch.parent.notifyAndWake(fmt.Sprintf("agent #%d revised your question, step %s, with the person (the same item, its next version): %s", ch.self.num, step, d))
			}
			return text(fmt.Sprintf("Step %s's question revised in place: %s. The person sees the edit on the item.", step, d)), nil
		}
		if p.Question != "" || len(p.Options) > 0 {
			return nil, fmt.Errorf("step %s is no question waiting on the person: --question and --option revise a question; a proposal takes its artifacts, --use, --why, --tldr and --risks", step)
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
		ref, mine := ch.stepOfRef(ctx, p.ID)
		if !mine && ref != "" && !ch.isChild() {
			// No step of this plan, no proposal of this session: one of a
			// session it started, its parent's to withdraw (decision 3).
			if id, err := ch.withdrawChildProposal(ctx, ref, p.Reason); err == nil {
				return text(fmt.Sprintf("Proposal %s withdrawn, as the session that started its proposer: its step is dropped and its proposer told why; the person sees it withdrawn.", id)), nil
			} else if !strings.Contains(err.Error(), "no pending proposal") {
				return nil, err
			}
		}
		step, by, err := ch.correctable(ref)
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
