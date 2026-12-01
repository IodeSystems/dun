package harness

import (
	"context"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

// leango.go: `dunctl plan go [--dry]` (docs/lean.md "Plan go"; docs/decisions.md
// "plan go: the one way a plan starts sub-agents"). Outside conduct nothing
// starts a sub-agent but `dunctl agent run --step N` and this: writing
// effort: or owner: into the plan starts nothing. go hands every eligible
// step to a child through the agent run path (leanAgentRunWith), as many as
// agents.max has slots for; --dry prints the same list and starts nothing.
//
// Eligible (leanGoEligible), in plan order: the step has an effort (the
// delegate signal; it picks the child's tier), no child works or waits for
// it, and it is either todo with its needs done, or the [>] step dun gave
// the parent (owner: parent) that the parent has not worked yet: dun chose
// it, not the model, and at most one round of the parent's has passed since
// (the one that reads the notice, which may be the one that calls go). A
// step the model started, or one dun gave it longer ago, stays the parent's.
// In a shared tree, as under conduct, a step whose files: overlap a busy
// step's or an earlier pick's waits (a step with no files: runs alone).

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
		if n.Effort == "" || childOwned(n) || r.leanStepHasChild(n.ID) || r.leanPending(n.ID) {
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

// leanGoPlan is what go would do now: the picks, at most the free slots,
// and the eligible steps left, each with why.
func (r *Harness) leanGoPlan() (picks []goPick, left []goLeft) {
	pl := r.leanPlanNow()
	slots := 0
	r.spawnQ.mu.Lock()
	if len(r.spawnQ.waiting) == 0 {
		slots = r.agentsMax() - r.runningAgents() - r.spawnQ.starting
	}
	r.spawnQ.mu.Unlock()
	shared := r.leanConductIso() == ConductShared
	var picked []*taskgraph.Node
	for _, n := range r.leanGoEligible(pl, false) {
		if shared {
			if over := r.leanOverlapping(pl, n.ID); len(over) > 0 {
				left = append(left, goLeft{n.ID, "files overlap busy step " + strings.Join(over, ", ")})
				continue
			}
			if p := overlapsAny(n, picked); p != "" {
				left = append(left, goLeft{n.ID, "files overlap step " + p + " (shared tree: one after the other)"})
				continue
			}
		}
		if len(picks) >= slots {
			left = append(left, goLeft{n.ID, fmt.Sprintf("agents.max %d reached", r.agentsMax())})
			continue
		}
		picked = append(picked, n)
		picks = append(picks, r.leanGoPick(n))
	}
	return picks, left
}

// overlapsAny is the first of picked whose files: overlap n's, "" none.
func overlapsAny(n *taskgraph.Node, picked []*taskgraph.Node) string {
	for _, p := range picked {
		if scopesOverlap(leanplan.Files(n), leanplan.Files(p)) {
			return p.ID
		}
	}
	return ""
}

// leanGoPick is step n's child as agent run would spawn it with no call
// choices (leantier.go): its tier, model and wanted effort. A scale
// decimal is shown as the level it asks of the tier's model (scaleLevel).
func (r *Harness) leanGoPick(n *taskgraph.Node) goPick {
	tier, prov, model, eff := r.leanSpawnChoice(n.Effort, stepDispatch{})
	ctx := context.Background()
	rr := r.resolver(ctx)
	rr.Profile = nil // the words, not a clamp: no client is built for a list
	frac := -1
	if isScale(eff) {
		_, frac, _ = parseScale(eff)
		eff = ""
	}
	c := rr.Resolve(ChildRole(tier), RoleArg{Provider: prov, Model: model, Effort: eff})
	if frac >= 0 {
		// The decimal's level needs the model's ladder: its client is built
		// (no request is made).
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
	picks, left := r.leanGoPlan()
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
