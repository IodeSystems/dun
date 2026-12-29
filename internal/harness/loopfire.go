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
// to agents.max), gate is the loop's gate output, which rides the steps
// the firing starts into their briefs ("Gate output", briefFor), as a
// prompt firing's carries its own. No model call is made either way.
//
// The loop↔step binding is the engine's to record, from the LoopFire
// command itself (BindPlanLoop): a loop bound to a step ends when the
// step's done-when passes after its join, skipped runs and all.
func (h *Harness) LoopFire(step, gate string) LoopFireResult {
	if h.noSpawn() {
		return loopSkipped("a sub-agent, or a session with no spawn right, cannot fire a plan loop")
	}
	if h.conductOn() {
		// Conduct gives every ready step to a sub-agent itself (settlePlan →
		// conductTick): there is nothing for the loop to add.
		return loopSkipped("conduct is on: dun gives every ready step to a sub-agent itself")
	}
	// The plan file first, as a dunctl plan call does (ctl.go): an edit not
	// yet checked is taken in or put back before the firing reads the plan,
	// so it never starts a step the file has since marked done. Its notice
	// is the model's, held for its next check.
	h.loopPlanCheck()
	if strings.TrimSpace(step) != "" {
		return h.loopFireStep(strings.TrimSpace(step), gate)
	}
	return h.loopFireGo(gate)
}

// loopPlanCheck is planCheck for a firing: no model reads its answer
// here, so a notice it has (an edit put back, a move) is held for the
// root's next check instead of dropped.
func (h *Harness) loopPlanCheck() {
	r := h.root()
	note := r.planCheck()
	if note == "" {
		return
	}
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	if r.control.notes == nil {
		r.control.notes = map[*Harness]string{}
	}
	r.control.notes[r] = strings.TrimSpace(r.control.notes[r] + "\n\n" + note)
}

// BindPlanLoop records dund's LoopFire binding: loop (the entry's id) is
// bound to step (plan <step>; "" — plan alone — binds no step). A loop
// bound to a step ends when the step's done-when passes after its join:
// the join's conformance pass (conduct.go) ends every loop bound to the
// step, through loopEnd (SetLoopEnd). A firing that skipped still binds:
// the binding is the loop's, not the run's — conduct on, the step is
// conducted, and its done ends the loop just the same.
func (h *Harness) BindPlanLoop(loop int, step string) {
	step = strings.TrimSpace(step)
	if loop <= 0 || step == "" {
		return
	}
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	for _, l := range h.control.planLoops[step] {
		if l == loop {
			return // bound already
		}
	}
	if h.control.planLoops == nil {
		h.control.planLoops = map[string][]int{}
	}
	h.control.planLoops[step] = append(h.control.planLoops[step], loop)
}

// SetLoopEnd says how a loop bound to a step ends: fn(loop, step), as
// dund's sched cancel (cmd/dun/peers.go wires it). Nil — a session
// without dund — leaves the loops to their next fire.
func (h *Harness) SetLoopEnd(fn func(loop int, step string)) {
	h.control.mu.Lock()
	h.control.loopEnd = fn
	h.control.mu.Unlock()
}

// loopStepDone ends every loop bound to step: the join's conformance pass
// found the step's done-when passed (conduct.go), which is the step's
// done moment for its loops. The bindings go with them: a loop dund no
// longer holds is not ended again.
func (h *Harness) loopStepDone(step string) {
	h.control.mu.Lock()
	loops := h.control.planLoops[step]
	fn := h.control.loopEnd
	delete(h.control.planLoops, step)
	h.control.mu.Unlock()
	if fn == nil {
		return
	}
	for _, l := range loops {
		fn(l, step)
	}
}

// loopFireStep is plan <step>: that step's sub-agent starts when the step
// is ready; a step a child already works (or waits in the queue for) is
// skipped, so no second agent starts on it (AB2: node ownership). The
// fired loop's gate output rides the step's brief.
func (h *Harness) loopFireStep(id, gate string) LoopFireResult {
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
	if _, err := h.agentRunWith(id, stepDispatch{gate: gate, unattended: true}); err != nil {
		return loopSkipped("step " + id + " not started: " + err.Error())
	}
	h.settlePlan() // as agent run does: the parent's own step handed off
	return LoopFireResult{Started: []string{id}}
}

// loopFireGo is plan alone: `plan go` (go.go) — every ready agent: sub step
// to a child, as many as agents.max has slots for. A plan with no eligible
// step is skipped, with the first reason go gives. The fired loop's gate
// output rides every step the go starts into its brief.
func (h *Harness) loopFireGo(gate string) LoopFireResult {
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
		if _, err := h.agentRunWith(p.id, stepDispatch{gate: gate, unattended: true}); err != nil {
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
