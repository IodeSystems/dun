package harness

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

// leango.go: `dunctl plan go [--dry]` (docs/lean.md "Plan go"; docs/decisions.md
// "plan go: the one way a plan starts sub-agents"). Outside conduct nothing
// starts a sub-agent but `dunctl agent run --step N` and this: writing
// agent: or owner: into the plan starts nothing. go hands every eligible
// step to a child through the agent run path (leanAgentRunWith), as many as
// agents.max has slots for; --dry prints the same list and starts nothing.
//
// Eligible (leanGoEligible), in plan order: the step is "agent: sub" (the
// delegate signal; without it the main agent works the step) with an
// effort (which picks the child's tier), no child works or waits for it,
// and it is either todo with its needs done, or the [>] step dun gave the
// parent (owner: parent) that the parent has not worked yet: dun chose it,
// not the model, and at most one round of the parent's has passed since
// (the one that reads the notice, which may be the one that calls go). A
// step the model started, or one dun gave it longer ago, stays the parent's.
// Overlapping files: of busy steps or earlier picks do not hold a step back:
// go prints a note per collision (Carl 2026-12-01). The conductor keeps its
// own rule (leanconduct.go); it does not share leanGoPlan.

// goPick is a step go gives a child, and the child it gets.
type goPick struct {
	id, title           string
	step                string // the step's effort as written: "2.5"
	tier, model, effort string
}

// goLeft is an eligible step go does not start now, and why.
type goLeft struct{ id, why string }

// leanGoEligible is the eligible steps (above), in plan order. todoOnly: the
// parent's own unworked step is left out (the notice: the advance notice
// names that one).
func (r *Harness) leanGoEligible(pl *taskgraph.Graph, todoOnly bool) []*taskgraph.Node {
	r.lean.mu.Lock()
	mine, byModel, fresh := r.lean.mine, r.lean.mineByModel, r.lean.rootRounds-r.lean.mineAt <= 1
	r.lean.mu.Unlock()
	var out []*taskgraph.Node
	for _, n := range pl.Nodes {
		if n.Effort == "" || leanplan.Agent(n) != "sub" || childOwned(n) || r.leanStepHasChild(n.ID) || r.leanPending(n.ID) {
			continue
		}
		switch n.Status {
		case taskgraph.Todo:
			if ok, _ := pl.CanStart(n.ID); ok {
				out = append(out, n)
			}
		case taskgraph.Doing:
			if !todoOnly && n.ID == mine && !byModel && fresh && n.Owner == leanParentOwner {
				out = append(out, n)
			}
		}
	}
	return out
}

// leanGoPlan is what go would do now: the picks, at most the free slots, the
// eligible steps left each with why, and notes (files: collisions, the
// no-information message). Eligible steps start in plan order, which is DAG
// order (a step is eligible only when its needs are done). A files: overlap
// with a busy step or an earlier pick does not hold a step back: it is a
// note (Carl 2026-12-01). A plan with no needs: and no files: anywhere has
// no information on what is safe in parallel: one child at a time.
func (r *Harness) leanGoPlan() (picks []goPick, left []goLeft, notes []string) {
	pl := r.leanPlanNow()
	slots := 0
	r.spawnQ.mu.Lock()
	if len(r.spawnQ.waiting) == 0 {
		slots = r.agentsMax() - r.runningAgents() - r.spawnQ.starting
	}
	r.spawnQ.mu.Unlock()
	noInfo := !planHasOrdering(pl)
	if noInfo {
		slots = min(slots, max(0, 1-r.runningAgents()))
	}
	var picked []*taskgraph.Node
	held := false
	for _, n := range r.leanGoEligible(pl, false) {
		if len(picks) >= slots {
			if noInfo {
				held = true
				left = append(left, goLeft{n.ID, "no needs:/files: in the plan to order or separate steps"})
			} else {
				left = append(left, goLeft{n.ID, fmt.Sprintf("agents.max %d reached", r.agentsMax())})
			}
			continue
		}
		for _, o := range pl.Nodes {
			if o.ID == n.ID || o.Status == taskgraph.Done || o.Status == taskgraph.Dropped {
				continue
			}
			if !r.leanStepHasChild(o.ID) && !slices.Contains(picked, o) {
				continue
			}
			if e := filesCollision(o, n); e != "" {
				notes = append(notes, fmt.Sprintf("steps %s and %s both touch %s", o.ID, n.ID, e))
			}
		}
		picked = append(picked, n)
		picks = append(picks, r.leanGoPick(n))
	}
	if held {
		notes = append(notes, "started 1 sub-agent: the plan has no needs:/files: to order or separate steps; raise with `dunctl plan set-agent-max <n>`")
	}
	return picks, left, notes
}

// planHasOrdering: some open step has needs: or files:, the information on
// which steps may run at the same time.
func planHasOrdering(pl *taskgraph.Graph) bool {
	for _, n := range pl.Nodes {
		if n.Status == taskgraph.Dropped {
			continue
		}
		if len(n.Needs) > 0 || len(leanplan.Files(n)) > 0 {
			return true
		}
	}
	return false
}

// filesCollision is what steps a and b both touch ("d/ and d/x.go"), "" when
// either names no files: (that is no information, not a collision).
func filesCollision(a, b *taskgraph.Node) string {
	fa, fb := leanplan.Files(a), leanplan.Files(b)
	for _, x := range fa {
		for _, y := range fb {
			if scopeEntriesOverlap(x, y) {
				if x == y {
					return x
				}
				return x + " and " + y
			}
		}
	}
	return ""
}

// leanGoPick is step n's child as agent run would spawn it with no call
// choices (leantier.go): its tier, model and wanted effort. A scale
// decimal is shown as the level it asks of the tier's model (scaleLevel).
func (r *Harness) leanGoPick(n *taskgraph.Node) goPick {
	tier, prov, model, eff := r.leanSpawnChoice(n.Effort, stepDispatch{})
	// A decimal (the step's, a tier's) is a level on the model's ladder:
	// its client is built, no request is made.
	ctx := context.Background()
	rr := r.resolver(ctx)
	frac := -1
	if eff != "" {
		_, frac, _ = parseScale(eff)
	}
	c := rr.Resolve(ChildRole(tier), RoleArg{Provider: prov, Model: model})
	if frac >= 0 {
		c.Effort.Wanted = scaleLevel(r.profileOf(ctx, c.Provider, c.Model), frac)
	}
	t := orStr(c.Tier, orStr(tier, "default"))
	if c.Tier == "" && tier != "" {
		t = tier + " (no model: child default)"
	}
	return goPick{id: n.ID, title: n.Title, step: n.Effort, tier: t, model: c.ModelName(orStr(r.cfg.Endpoint.Model, "the session's model")),
		effort: orStr(c.Effort.Wanted, "inherited")}
}

// line is the pick in one line: "step 2 · title · 2.5 → medium: m on gw, effort high".
func (p goPick) line() string {
	return fmt.Sprintf("step %s · %s · %s → %s: %s, effort %s", p.id, p.title, p.step, p.tier, p.model, p.effort)
}

// leanGo is `dunctl plan go`: dry, the list only; else each pick is started
// through the agent run path, then the plan settles once.
func (r *Harness) leanGo(dry bool) (string, error) {
	if r.leanConductOn() {
		return "Conduct is on: dun gives every ready step to a sub-agent itself. Nothing to do.", nil
	}
	picks, left, notes := r.leanGoPlan()
	var b strings.Builder
	if len(picks) == 0 && len(left) == 0 {
		return "No step can go to a sub-agent: a step goes when it is ready (todo, needs done), has an effort, and no child works it. " +
			"dunctl plan show lists them.", nil
	}
	if dry {
		if len(picks) > 0 {
			b.WriteString("Would start:\n")
		}
		for _, p := range picks {
			b.WriteString("  " + p.line() + "\n")
		}
	} else {
		var started []string
		for i, p := range picks {
			if !r.agentSlotFree() {
				for _, q := range picks[i:] {
					left = append(left, goLeft{q.id, fmt.Sprintf("agents.max %d reached", r.agentsMax())})
				}
				break
			}
			out, err := r.leanAgentRunWith(p.id, stepDispatch{})
			if err != nil {
				left = append(left, goLeft{p.id, "not started: " + err.Error()})
				for _, q := range picks[i+1:] {
					left = append(left, goLeft{q.id, "not tried after step " + p.id + "'s error"})
				}
				break
			}
			started = append(started, p.line()+"\n    "+out)
		}
		if len(started) > 0 {
			b.WriteString("Started:\n  " + strings.Join(started, "\n  ") + "\n")
			r.leanSettle() // the parent's own step handed off: its level back, the next step
		}
	}
	for _, n := range notes {
		b.WriteString("Note: " + n + "\n")
	}
	if len(left) > 0 {
		b.WriteString("Left:\n")
		for _, l := range left {
			fmt.Fprintf(&b, "  step %s: %s\n", l.id, l.why)
		}
		b.WriteString("Run dunctl plan go again when a sub-agent finishes.\n")
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// leanGoNotice says, outside conduct, which todo steps can go to sub-agents,
// when a step is among them that the last notice did not name: once per
// new step, not once per edit. After every plan change (leanSettle). Off
// with the plan-advance handoff knob at 0 (DUN_PLAN_HANDOFF=0: the arm in
// which the parent works every step).
func (r *Harness) leanGoNotice() {
	if r.parent != nil || r.leanConductOn() || r.nudgeKnob(nudgePlanAdvance, "handoff") == 0 {
		return
	}
	var ids []string
	for _, n := range r.leanGoEligible(r.leanPlanNow(), true) {
		ids = append(ids, n.ID)
	}
	r.lean.mu.Lock()
	news := false
	for _, id := range ids {
		if !r.lean.goSaid[id] {
			news = true
		}
	}
	r.lean.goSaid = map[string]bool{}
	for _, id := range ids {
		r.lean.goSaid[id] = true
	}
	r.lean.mu.Unlock()
	if news {
		r.AsideWith(leanGoNoticeText(ids), AsideOpts{Key: "plan-go", Tag: "plan"})
	}
}

// leanGoNoticeText: "[plan] steps 3, 5 can go to sub-agents; none runs them until `dunctl plan go`."
func leanGoNoticeText(ids []string) string {
	word := "step"
	if len(ids) > 1 {
		word = "steps"
	}
	return fmt.Sprintf("[plan] %s %s can go to sub-agents; none runs them until `dunctl plan go` (--dry: the list).", word, strings.Join(ids, ", "))
}

// leanSetAgentMax is `dunctl plan set-agent-max [n]`: alone, agents.max and
// its source; with n, the session's override (the same one /limits agents
// sets, above every other source; config.json is not written).
func (h *Harness) leanSetAgentMax(arg string) (string, error) {
	r := h.leanRoot()
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return "agents.max " + r.limitLine(nudgeAgents+".max") + ": sub-agents running at once", nil
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 1 {
		return "", fmt.Errorf("set-agent-max %q: want a whole number, at least 1", arg)
	}
	r.limits.set(nudgeAgents+".max", n)
	r.spawnDrain() // a higher agents.max starts what waits
	return "agents.max " + r.limitLine(nudgeAgents+".max") + " for this session", nil
}
