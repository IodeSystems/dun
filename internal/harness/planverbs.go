package harness

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/plansvc"
)

// The plan's verbs are plansvc's (dunctl plan add, start, close, block,
// drop, needs, show, reopen: ctl.go); the engine is their host. Its plan
// is the plan file over the session's sidecar (enginePlan: planEdit
// validates, saves, writes the file and tells the children), and its host
// (engineHost) is what the engine adds: conduct refuses the main session's
// start, a [>] step dun gave the parent is taken by a start, a close's
// check runs on the session's backend and is recorded with the step's
// runs, a closed step's child is released, and a reopened step goes back
// to a sub-agent with its previous report.

// enginePlan is the session's plan as plansvc's verbs see it.
type enginePlan struct{ h *Harness }

var _ plansvc.Plan = (*enginePlan)(nil)

// Stored is the stored plan (currentPlan).
func (p enginePlan) Stored() *taskgraph.Graph { return p.h.currentPlan() }

// Edit is planEdit, a change of needs on other plans resolved by dund
// first, off the lock (xneeds.go): a bad one refuses the change.
func (p enginePlan) Edit(ctx context.Context, f func(*taskgraph.Graph) error) error {
	before, after, err := p.h.refsChecked(ctx, f)
	if err != nil {
		return err
	}
	return p.h.planEdit(func(g *taskgraph.Graph) error {
		if err := f(g); err != nil {
			return err
		}
		if after != nil {
			adoptRefs(g, before, after)
		}
		return nil
	})
}

// engineHost is the engine as the verbs' host. prev is a reopen's previous
// report, read before the step's child is stopped.
type engineHost struct {
	h    *Harness
	prev string
}

var _ plansvc.Host = (*engineHost)(nil)

// planVerbs are the verbs on h's plan.
func (h *Harness) planVerbs() plansvc.Verbs {
	return plansvc.Verbs{Plan: enginePlan{h}, Host: &engineHost{h: h}}
}

// Refuse: under conduct the main session does not work steps; a blocked
// one is its to decide, and that one it may start.
func (e *engineHost) Refuse(n *taskgraph.Node, to taskgraph.Status) error {
	// The root rule: an owned plan's root closes only when its done-when
	// passes, or, with no command in it, once the person approved
	// (plansvc.RootRule). Deeper steps close on the owner's account.
	if to == taskgraph.Done && n != nil && !e.h.isChild() {
		if t := e.h.ownerRoot(e.h.currentPlan()); t != "" && n.ID == t {
			if err := plansvc.RootRule(n); err != nil {
				return err
			}
		}
	}
	if to == taskgraph.Doing && n != nil && n.Status == taskgraph.Todo && e.h.conductOn() {
		return fmt.Errorf("conductor mode: dun gives ready steps to sub-agents and the main session does not work them; "+
			"a step is yours to start only when it is blocked (dunctl agent run --step %s gives it to a sub-agent now)", n.ID)
	}
	return nil
}

// Take: starting the parent's own [>] step (one dun gave it) is taking it.
func (e *engineHost) Take(n *taskgraph.Node, to taskgraph.Status) bool {
	if to == taskgraph.Doing && n != nil && n.Status == taskgraph.Doing && !childOwned(n) && !e.h.stepHasChild(n.ID) {
		e.h.startByModel(n.ID)
		return true
	}
	return false
}

// CloseCheck is closeCheck: run here only when the main session closes its
// own open step with conduct off.
func (e *engineHost) CloseCheck(ctx context.Context, n *taskgraph.Node, timeout time.Duration) (bool, error) {
	if n == nil {
		return false, nil
	}
	return e.h.closeCheck(ctx, n.ID, timeout)
}

// CloseTodo: closing a todo step starts it first (the pilot's model closed
// todo steps 5 times in 3 of 5 trials); a child's is refused.
func (e *engineHost) CloseTodo(n *taskgraph.Node) error {
	if strings.HasPrefix(n.Owner, "child ") {
		return fmt.Errorf("step %s is %s's; its report arrives as a notice", n.ID, n.Owner)
	}
	return nil
}

// Ended: a closed or dropped step's child is dismissed, a closed step
// recorded, and a start is the model's choice.
func (e *engineHost) Ended(id string, to taskgraph.Status) string {
	released := ""
	if to == taskgraph.Done || to == taskgraph.Dropped {
		released = e.h.stepRelease(id) // its child is dismissed (agentlimits.go)
	}
	if to == taskgraph.Done {
		e.h.markStepClosed(id)
	}
	if to == taskgraph.Doing {
		e.h.startByModel(id) // the model's choice wins
	}
	return released
}

// Settled: the first ready step is the parent's (advance.go).
func (e *engineHost) Settled() { e.h.settlePlan() }

// Reopens is how many times step id was sent back in this plan.
func (e *engineHost) Reopens(id string) int {
	e.h.control.mu.Lock()
	defer e.h.control.mu.Unlock()
	return len(e.h.stat(id).reopens)
}

// ReopenCheck: a reopen sends a sub-agent's report back; a step with none
// has nothing to send.
func (e *engineHost) ReopenCheck(n *taskgraph.Node) error {
	e.h.control.mu.Lock()
	st := e.h.stat(n.ID)
	runs := len(st.runs)
	if runs > 0 {
		e.prev = st.runs[runs-1].reportText
	}
	e.h.control.mu.Unlock()
	if runs == 0 {
		return fmt.Errorf("step %s has no sub-agent's report to send back: dunctl agent run --step %s gives it to one", n.ID, n.ID)
	}
	return nil
}

func (e *engineHost) ReopenBlocked(id string) error {
	return fmt.Errorf("step %s is blocked: dunctl agent run --step %s gives it to a sub-agent again", id, id)
}

// ReopenStop stops the step's child, if one works it.
func (e *engineHost) ReopenStop(id string) {
	if e.h.stepHasChild(id) {
		if sa, err := e.h.agentOn(id); err == nil {
			sa.quit()
		}
		e.h.stepEnded(id)
	}
}

func (e *engineHost) ReopenCapped(id, why string) string {
	e.h.stepNote(PlanStepNote{Kind: stepBlocked, Step: id, Reason: why})
	e.h.settlePlan()
	return fmt.Sprintf("Step %s is [!] blocked: %s. It is yours to decide: dunctl agent run --step %s (a sub-agent again), "+
		"dunctl plan start %s (work it here), or dunctl plan drop %s --reason \"…\".", id, why, id, id, id)
}

// ReopenSend gives the step to a sub-agent with the reason and the
// previous report: under conduct the tick dispatches it, else now.
func (e *engineHost) ReopenSend(_ context.Context, id, reason string, count int) (string, error) {
	h := e.h
	d := stepDispatch{reason: reason, prev: e.prev}
	h.control.mu.Lock()
	st := h.stat(id)
	st.reopens = append(st.reopens, reason)
	st.pending = &d
	h.control.finished = false
	h.control.mu.Unlock()
	if h.conductOn() {
		h.settlePlan() // the tick dispatches it
		return fmt.Sprintf("Step %s is sent back (reopen %d of %d): a sub-agent gets it with your reason and the previous report.",
			id, count+1, maxReopens), nil
	}
	out, err := h.agentRunWith(id, d)
	if err != nil {
		return "", err
	}
	h.settlePlan()
	return fmt.Sprintf("Step %s is sent back (reopen %d of %d). ", id, count+1, maxReopens) + out, nil
}

// reopen is `dunctl plan reopen N --reason`: the step goes back to a
// sub-agent with the reason and the previous report; past maxReopens it
// is blocked instead, and the main session decides (plansvc's Reopen).
func (h *Harness) reopen(id, reason string) (string, error) {
	return h.planVerbs().Reopen(context.Background(), id, reason)
}
