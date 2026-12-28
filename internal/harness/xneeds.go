package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Needs on other plans' steps, the engine's half (planfile/xneeds.go,
// plansvc/xneeds.go; docs/sessions.md "Plans that need other plans"). A
// step's need may be `<session>#<step>`; dund knows the other plans, so it
// resolves one (peer op plan_refs: the handle made the plan's id, an
// unknown plan or step or a cycle through the plans refused) and tells
// this engine when the other step moves (the control plan-xneed:
// PlanXNeed). A step whose need is not met is not ready: auto-advance,
// plan go and conduct pass it over, and its siblings go on. Waiting costs
// no turn: /until plan stops with nothing ready, and the word that the
// need is met starts the next run.
//
// The call to dund is never made under the plan's lock, nor on the
// command reader (dund's reply comes in on it): the verbs resolve a
// change first and refuse it on a bad need (enginePlan.Edit); a change
// that came another way (the plan file, a plan-import from dund) is kept
// with its need not resolved, and resolved after (resolveLater), a bad
// need taken out with a word.

// PlanRefsLink is a PeerLink that resolves needs on other plans' steps
// (cmd/dun's peerLink: dund). A session without it has no such needs.
type PlanRefsLink interface {
	ResolveRefs(ctx context.Context, g *taskgraph.Graph) (*taskgraph.Graph, error)
}

// refsTimeout bounds a resolve made after a change.
const refsTimeout = 30 * time.Second

// planRefs is the engine's Refs: dund, through the peer link (nil: none,
// so a need on another plan is refused).
func (h *Harness) planRefs() plansvc.Refs {
	if h.isChild() {
		return h.root().planRefs()
	}
	link, _ := h.cfg.Peers.(PlanRefsLink)
	if link == nil {
		return nil
	}
	return engineRefs{link}
}

type engineRefs struct{ link PlanRefsLink }

var _ plansvc.Refs = (*engineRefs)(nil)

// ResolveNeeds asks dund to resolve next, and takes its answer into next.
func (e engineRefs) ResolveNeeds(ctx context.Context, _ string, next *taskgraph.Graph) error {
	if ctx == nil {
		ctx = context.Background()
	}
	got, err := e.link.ResolveRefs(ctx, next)
	if err != nil {
		return err
	}
	adoptRefs(next, next.Clone(), got)
	return nil
}

// adoptRefs takes into g what dund resolved of before (the graph it was
// asked about) in after, step by step, where g's step still has before's
// needs: the needs made the plans' ids, their states, and the notes of
// needs met at once.
func adoptRefs(g *taskgraph.Graph, before taskgraph.Graph, after *taskgraph.Graph) {
	for _, n := range g.Nodes {
		b, a := before.Get(n.ID), after.Get(n.ID)
		if b == nil || a == nil || !slices.Equal(planfile.XNeeds(n), planfile.XNeeds(b)) {
			continue
		}
		planfile.SetMeta(n, planfile.MetaXNeeds, a.Meta[planfile.MetaXNeeds])
		planfile.SetMeta(n, planfile.MetaXState, a.Meta[planfile.MetaXState])
		for _, p := range strings.Split(a.Details, "\n\n") {
			if p = strings.TrimSpace(p); strings.HasPrefix(p, planfile.NotePrefix) && !strings.Contains(n.Details, p) {
				n.Details = strings.TrimSpace(n.Details + "\n\n" + p)
			}
		}
	}
}

// refsChecked is a verb's change resolved before it is made: f on a copy
// of the plan, its needs on other plans resolved by dund. nil, nil:
// nothing to resolve. An error refuses the change.
func (h *Harness) refsChecked(ctx context.Context, f func(*taskgraph.Graph) error) (before taskgraph.Graph, after *taskgraph.Graph, err error) {
	refs := h.planRefs()
	stored := h.currentPlan()
	cand := stored.Clone()
	if err := f(&cand); err != nil {
		return taskgraph.Graph{}, nil, err
	}
	if len(planfile.Unresolved(&cand)) == 0 && !planfile.NeedsChanged(stored, &cand) {
		return taskgraph.Graph{}, nil, nil
	}
	before = cand.Clone()
	if err := plansvc.CheckRefs(ctx, refs, "", stored, &cand); err != nil {
		return taskgraph.Graph{}, nil, err
	}
	return before, &cand, nil
}

// noRefs refuses a change that adds a need on another plan where nothing
// resolves it (no dund). Caller holds the root's control.mu.
func (r *Harness) noRefs(stored, g *taskgraph.Graph) error {
	if r.planRefs() != nil {
		return nil
	}
	var fresh []string
	for _, u := range planfile.Unresolved(g) {
		id, ref, _ := strings.Cut(u, ": ")
		if s := stored.Get(id); s == nil || !slices.Contains(planfile.XNeeds(s), ref) {
			fresh = append(fresh, u)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	return fmt.Errorf("step %s: %w", strings.Join(fresh, ", step "), plansvc.ErrNoRefs)
}

// resolveLater resolves the plan's needs on other plans that a change
// kept unresolved (the plan file, a plan-import), off the lock and the
// reader. A need dund refuses is taken out of its step, and the model is
// told why.
//
// One resolve runs at a time. A change that comes while one runs is not
// dropped: that resolve read the plan before it, so it goes again when it
// ends (resolveAgain). Dropped, a need added then stayed unresolved for
// good (TestXNeeds_EngineWaitsAndWakes, under load, i_1ma37drnx85m8yw5y8f9zr).
func (r *Harness) resolveLater() {
	if r.planRefs() == nil || len(planfile.Unresolved(r.currentPlan())) == 0 {
		return
	}
	for !r.control.resolving.CompareAndSwap(false, true) {
		// The running one clears resolving and then reads resolveAgain:
		// still running after this store, it sees it; ended, the CAS takes
		// it here.
		r.control.resolveAgain.Store(true)
		if r.control.resolving.Load() {
			return
		}
	}
	started := r.bg.Go(func() {
		defer RecoverSide("plan_refs")
		defer func() {
			r.control.resolving.Store(false)
			if r.control.resolveAgain.Swap(false) {
				r.resolveLater()
			}
		}()
		if err := r.resolveNow(context.Background()); err != nil {
			r.AsideWith("[plan] "+err.Error(), AsideOpts{Key: "plan-refs", Tag: "plan"})
		}
	})
	if !started { // closing: the next start resolves them
		r.control.resolving.Store(false)
	}
}

// resolveNow resolves the needs on other plans the plan holds unresolved:
// those dund resolves are kept so; a refusal takes the unresolved needs
// out and says why.
func (r *Harness) resolveNow(ctx context.Context) error {
	refs := r.planRefs()
	g := r.currentPlan()
	open := planfile.Unresolved(g)
	if refs == nil || len(open) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, refsTimeout)
	defer cancel()
	before := g.Clone()
	err := refs.ResolveNeeds(ctx, "", g)
	if err == nil {
		_ = r.planEdit(func(p *taskgraph.Graph) error {
			adoptRefs(p, before, g)
			return nil
		})
		r.settlePlan()
		return nil
	}
	_ = r.planEdit(func(p *taskgraph.Graph) error {
		for _, u := range open {
			id, ref, _ := strings.Cut(u, ": ")
			if n := p.Get(id); n != nil {
				if _, ok := planfile.XStateOf(n, ref); !ok {
					planfile.SetXNeeds(n, slices.DeleteFunc(planfile.XNeeds(n), func(x string) bool { return x == ref }))
				}
			}
		}
		return nil
	})
	r.settlePlan()
	return fmt.Errorf("a need on another plan's step was taken out (step %s), because: %v", strings.Join(open, ", step "), err)
}

// PlanXNeed is the task layer's control plan-xneed: another plan's step
// that step c.Step needs moved (planfile.ApplyX: met, its account as a
// note; lost, the step blocked for a decision; waiting, reopened). The
// message that tells the model follows the control.
func (h *Harness) PlanXNeed(c proto.PlanXNeedCtl) (string, error) {
	id, ref := strings.TrimSpace(c.Step), strings.TrimSpace(c.Ref)
	if id == "" || ref == "" || c.State == "" {
		return "", errors.New("plan-xneed: a step, the need and its state")
	}
	r := h.root()
	var eff planfile.XEffect
	err := r.planEdit(func(p *taskgraph.Graph) error {
		var err error
		eff, err = planfile.ApplyX(p, id, ref, planfile.XState{Title: c.Title, StepTitle: c.StepTitle, State: c.State, Why: c.Why})
		return err
	})
	if err != nil {
		return "", fmt.Errorf("plan-xneed: %w", err)
	}
	r.settlePlan()
	switch {
	case !eff.Changed:
		return "plan-xneed: step " + id + "'s need " + ref + " is " + c.State + " already", nil
	case eff.Blocked:
		return "plan-xneed: step " + id + "'s need " + ref + " is lost: the step is blocked", nil
	}
	return "plan-xneed: step " + id + "'s need " + ref + " is " + c.State, nil
}

// PlanXNeedCmd is the control plan-xneed's action (proto.PlanXNeedCtl as JSON).
func (h *Harness) PlanXNeedCmd(action string) string {
	var c proto.PlanXNeedCtl
	if err := json.Unmarshal([]byte(action), &c); err != nil {
		return "plan-xneed: the action is not JSON: " + err.Error()
	}
	out, err := h.PlanXNeed(c)
	if err != nil {
		return err.Error()
	}
	return out
}

// waitsOnPlans: an open step of g needs another plan's step not done yet.
func waitsOnPlans(g *taskgraph.Graph) bool {
	for _, n := range g.Nodes {
		if len(planfile.WaitingOnPlans(n)) > 0 {
			return true
		}
	}
	return false
}

// PlanRaiseCmd is the task layer's control plan-raise (proto.PlanRaiseCtl
// as JSON): another plan's step needs low-priority step c.Step, which is
// raised to normal priority (planfile priority.go). The notice that tells
// the model follows the control (plansvc.RaisedNotice).
func (h *Harness) PlanRaiseCmd(action string) string {
	var c proto.PlanRaiseCtl
	if err := json.Unmarshal([]byte(action), &c); err != nil {
		return "plan-raise: the action is not JSON: " + err.Error()
	}
	id := strings.TrimSpace(c.Step)
	r := h.root()
	raised := false
	err := r.planEdit(func(p *taskgraph.Graph) error {
		raised = planfile.RaiseStep(p, id)
		return nil
	})
	if err != nil {
		return "plan-raise: " + err.Error()
	}
	r.settlePlan()
	if !raised {
		return "plan-raise: step " + id + " is not of low priority (already raised, or closed)"
	}
	return "plan-raise: step " + id + " raised from low, needed by " + c.By
}
