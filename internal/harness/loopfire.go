package harness

import (
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// loopfire.go: a loop's plan action (docs/scheduling.md "Loops", the delta
// amending F7). dund delivers a plan firing to the engine as a LoopFire
// command (proto/schedule.go) instead of a user message: the engine picks
// the work with NO model call — no turn starts, the main session's model is
// not asked what to do — and dispatches through the same paths a person's
// dunctl uses: agentRunWith for plan <step>, the go picks for plan alone
// (go.go, up to agents.max).
//
// A firing that cannot go — nothing ready, the step already has a child,
// conduct already dispatches — is skipped, and LoopFireResult says why;
// cmd/dun answers the LoopFireDone event, and dund counts the skipped run
// as a gated one. The conduct dispatch itself (conductTick → conductNext)
// stays behind --conduct; this reuses its pieces (agentRunWith, agentStart,
// goPlan), not its trigger.

// LoopFireResult is one LoopFire command's answer: the steps whose
// sub-agents started (Started), or the run skipped with why (Skipped, Why)
// — nothing ready, the step already running, conduct on. A skipped run
// counts as a gated one at dund.
type LoopFireResult struct {
	Started []string
	Skipped bool
	Why     string
}

// skipped is a result that could not go, with why.
func loopSkipped(why string) LoopFireResult {
	return LoopFireResult{Skipped: true, Why: why}
}

// LoopFire carries out one of dund's plan firings: step names the step
// plan <step> starts ("" is plan alone — every ready agent: sub step, up
// to agents.max), gate is the loop's gate output for the brief (it rides
// the fired loop's notice, not the dispatch; the step's brief carrying it
// is the sibling promise). No model call is made either way.
func (h *Harness) LoopFire(step, gate string) LoopFireResult {
	if h.parent != nil {
		return loopSkipped("a sub-agent cannot fire a plan loop")
	}
	if h.conductOn() {
		// Conduct gives every ready step to a sub-agent itself (settlePlan →
		// conductTick): there is nothing for the loop to add.
		return loopSkipped("conduct is on: dun gives every ready step to a sub-agent itself")
	}
	_ = gate // the gate's output riding the step's brief is the sibling promise
	if strings.TrimSpace(step) != "" {
		return h.loopFireStep(strings.TrimSpace(step))
	}
	return h.loopFireGo()
}

// loopFireStep is plan <step>: that step's sub-agent starts when the step
// is ready; a step a child already works (or waits in the queue for) is
// skipped, so no second agent starts on it (AB2: node ownership).
func (h *Harness) loopFireStep(id string) LoopFireResult {
	pl := h.currentPlan()
	n := pl.Get(id)
	if n == nil {
		return loopSkipped(fmt.Sprintf("no step %s: dunctl plan show lists them", id))
	}
	switch n.Status {
	case taskgraph.Done, taskgraph.Dropped:
		return loopSkipped(fmt.Sprintf("step %s is [%s]: nothing to work", id, planfile.Box(n.Status)))
	}
	if planfile.Agent(n) != "sub" {
		return loopSkipped(fmt.Sprintf("step %s is agent: %s (the default): a plan firing starts only \"agent: sub\" steps", id, planfile.Agent(n)))
	}
	if h.stepHasChild(id) {
		return loopSkipped(fmt.Sprintf("step %s already has a sub-agent: no second one starts on it", id))
	}
	if n.Status == taskgraph.Todo {
		if ok, _ := pl.CanStart(id); !ok {
			return loopSkipped(fmt.Sprintf("step %s is not ready: its needs are not done", id))
		}
	}
	if !h.agentSlotFree() {
		return loopSkipped(fmt.Sprintf("agents.max %d reached: no slot for step %s", h.agentsMax(), id))
	}
	if _, err := h.agentRunWith(id, stepDispatch{}); err != nil {
		return loopSkipped("step " + id + " not started: " + err.Error())
	}
	return LoopFireResult{Started: []string{id}}
}

// loopFireGo is plan alone: `plan go` (go.go) — every ready agent: sub step
// to a child, as many as agents.max has slots for. A plan with no eligible
// step is skipped, with the first reason go gives.
func (h *Harness) loopFireGo() LoopFireResult {
	picks, left, _ := h.goPlan()
	if len(picks) == 0 {
		why := "no step can go to a sub-agent: a step goes when it is ready (todo, needs done), has an effort, and no child works it"
		if len(left) > 0 {
			why = "step " + left[0].id + ": " + left[0].why
		}
		return loopSkipped(why)
	}
	var started []string
	var why string
	for _, p := range picks {
		if !h.agentSlotFree() {
			why = fmt.Sprintf("agents.max %d reached", h.agentsMax())
			break
		}
		if _, err := h.agentRunWith(p.id, stepDispatch{}); err != nil {
			why = "step " + p.id + " not started: " + err.Error()
			if len(started) == 0 {
				started = nil // none of it went: the run skipped, not half-ran
			}
			break
		}
		started = append(started, p.id)
	}
	if len(started) == 0 {
		if why == "" {
			why = "no step could start"
		}
		return loopSkipped(why)
	}
	h.settlePlan() // the parent's own step handed off: its level back, the next step (planGo)
	return LoopFireResult{Started: started}
}
