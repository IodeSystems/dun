package harness

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

// Lean plan auto-advance (docs/lean.md "Auto-advance", Carl 2026-11-27):
// when the plan first has a ready step, and whenever the parent's own [>]
// step is closed, blocked, dropped or handed off, dun gives the parent the
// next ready step (leanplan.Next) and says so once, with the next tool
// result. Effort follows the assignment: the parent's level is saved on
// assign and restored on hand-off or end. It is the plan-advance nudge
// (nudges.go): on in the lean preset; DUN_PLAN_ADVANCE=0 turns it off.

// EffortNote is a lean effort change (proto.Effort).
type EffortNote struct {
	// Level is what the requests send (after the clamp and the map onto the
	// model's levels, effortmap.go); Asked is the level the step, the
	// step-up or the person asked for.
	Level, Asked, Source, Step string
}

// PlanAdvanceNote is an auto-advance (proto.PlanAdvance).
type PlanAdvanceNote struct {
	Step, Recommend, Text string
}

// The effort sources an EffortNote names.
const (
	effortFromStep    = "step"
	effortFromRestore = "restore"
	effortFromStepUp  = "stepup"
	effortFromUser    = "user"
)

// The recommendations a PlanAdvanceNote names.
const (
	recommendHandoff = "handoff"
	recommendHere    = "here"
)

// PlanAdvanceOff reads DUN_PLAN_ADVANCE: 0, false, off or no turn
// auto-advance off; anything else (unset too) leaves it on.
func PlanAdvanceOff(env string) bool {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "0", "false", "off", "no":
		return true
	}
	return false
}

// leanAdvanceNotice is the notice for step n, now the parent's, and what it
// recommends: a low or medium step with a done when is one to hand off;
// otherwise the parent works on it. handoff false (DUN_PLAN_HANDOFF=0): no
// step is recommended for hand-off.
func leanAdvanceNotice(n *taskgraph.Node, handoff bool) (text, recommend string) {
	var b strings.Builder
	fmt.Fprintf(&b, "[plan] step %s is now yours: %s", n.ID, n.Title)
	if n.Effort != "" {
		b.WriteString(" · effort: " + n.Effort)
	}
	if n.DoneWhen != "" {
		b.WriteString("\ndone when: " + n.DoneWhen)
	}
	if t := leanTierOfEffort(n.Effort); handoff && (t == TierLow || t == TierMedium) && n.DoneWhen != "" {
		fmt.Fprintf(&b, "\nSelf-contained (clear done when, few files)? Hand it off: dunctl agent run --step %s. Otherwise work on it here.", n.ID)
		return b.String(), recommendHandoff
	}
	b.WriteString("\nWork on it here; hand off sub-steps if they are self-contained.")
	return b.String(), recommendHere
}

// leanWaitingNotice is the notice when nothing is ready for the parent and
// children work: "[plan] waiting on step 2 (child 1); nothing else is
// ready." busy maps a step to its child's number.
func leanWaitingNotice(busy [][2]string) string {
	parts := make([]string, len(busy))
	for i, b := range busy {
		parts[i] = fmt.Sprintf("%s (child %s)", b[0], b[1])
	}
	word := "step"
	if len(parts) > 1 {
		word = "steps"
	}
	return fmt.Sprintf("[plan] waiting on %s %s; nothing else is ready.", word, strings.Join(parts, ", "))
}

// childOwned: the step's owner line names a child.
func childOwned(n *taskgraph.Node) bool { return strings.HasPrefix(n.Owner, "child ") }

// leanOwnStep is the parent's own [>] step: the one it was given (lean.mine)
// while it is [>] and no child works it; else the first [>] step no child
// works (one the model marked by hand, or took back with agent stop). nil:
// none.
func (r *Harness) leanOwnStep(pl *taskgraph.Graph) *taskgraph.Node {
	r.lean.mu.Lock()
	mine := r.lean.mine
	r.lean.mu.Unlock()
	own := func(s *taskgraph.Node) bool {
		return s != nil && s.Status == taskgraph.Doing && !childOwned(s) && !r.leanStepHasChild(s.ID) && !r.leanPending(s.ID)
	}
	if s := pl.Get(mine); mine != "" && own(s) {
		return s
	}
	for _, s := range pl.Nodes {
		if own(s) {
			return s
		}
	}
	return nil
}

// leanBase is the main role's level with no step: the session's (/effort's
// saved value, facets.main, the default) on the session's model, as
// sessionOpts reads it.
func (h *Harness) leanBase() string { return h.mainLevel(h.leanBaseValue()) }

// leanBaseValue is the session's effort value (a scale value, or default)
// before it is mapped onto the model: what a released step restores.
func (h *Harness) leanBaseValue() string {
	return h.resolver(context.Background()).main(RoleArg{}).Effort.Wanted
}

// leanAssign makes step id the parent's: the level before it is saved (once:
// a switch from one step to another keeps the level from before both), and
// the effort event says the step's level. byModel: the model started it, so
// dun never moves it off.
func (r *Harness) leanAssign(n *taskgraph.Node, byModel bool) {
	r.lean.mu.Lock()
	if r.lean.mine == "" {
		r.lean.saved = r.leanBaseValue()
	}
	r.lean.mine, r.lean.mineByModel = n.ID, byModel
	r.lean.mineAt = r.lean.rootRounds
	saved := r.lean.saved
	r.lean.mu.Unlock()
	r.leanEffortNote(orStr(n.Effort, saved), effortFromStep, n.ID)
}

// leanRelease ends the parent's step (handed off, closed, blocked, dropped):
// the saved level is back.
func (r *Harness) leanRelease() {
	r.lean.mu.Lock()
	had, saved := r.lean.mine, r.lean.saved
	r.lean.mine, r.lean.mineByModel = "", false
	r.lean.mu.Unlock()
	if had != "" {
		r.leanEffortNote(saved, effortFromRestore, "")
	}
}

// leanStartByModel is `dunctl plan start id`: the model's choice wins. A step
// dun gave the parent goes back to todo (a step the model started is never
// moved off); id becomes the parent's.
func (r *Harness) leanStartByModel(id string) {
	r.lean.mu.Lock()
	mine, byModel := r.lean.mine, r.lean.mineByModel
	r.lean.mu.Unlock()
	if mine != "" && mine != id && !byModel {
		_ = r.leanPlanEdit(func(p *taskgraph.Graph) error {
			n := p.Get(mine)
			if n == nil || n.Status != taskgraph.Doing || childOwned(n) {
				return nil
			}
			if n.Owner == leanParentOwner {
				n.Owner = ""
			}
			return leanplan.SetStatus(p, mine, taskgraph.Todo, "")
		})
	}
	if n := r.leanPlanNow().Get(id); n != nil {
		r.leanAssign(n, true)
	}
}

// leanParentOwner is the owner line of a step dun gave the parent.
const leanParentOwner = "parent"

// leanSettle runs after every plan change on the root: it follows the
// parent's own step (ended: the level is restored; another one [>] by hand:
// it is the parent's now), and when the parent has none, auto-advance gives
// it the next ready step, or says it waits on children.
func (r *Harness) leanSettle() {
	if r.parent != nil {
		return
	}
	defer r.leanGoNotice() // last: after the assignment below (leango.go)
	pl := r.leanPlanNow()
	// A step a dropped or blocked need holds, or a [>] step whose need was
	// reopened: said once per change, with the nothing-ready notice when
	// that one is said.
	stuck, said := r.leanStuckText(pl), false
	defer func() {
		if !said {
			r.leanStuckNotice(stuck)
		}
	}()
	own := r.leanOwnStep(pl)
	r.lean.mu.Lock()
	mine := r.lean.mine
	r.lean.mu.Unlock()
	switch {
	case own != nil && own.ID == mine:
		return
	case own != nil:
		r.leanAssign(own, true)
		return
	case mine != "":
		r.leanRelease()
	}
	if r.leanConductOn() { // steps go to sub-agents, not to the parent (leanconduct.go)
		r.leanConductTick()
		return
	}
	if r.cfg.NoPlanAdvance || !r.nudgeOn(nudgePlanAdvance) {
		return
	}
	next := leanplan.Next(pl)
	if next == nil {
		said = r.leanWaiting(pl, stuck)
		return
	}
	id := next.ID
	err := r.leanPlanEdit(func(p *taskgraph.Graph) error {
		if err := leanplan.SetStatus(p, id, taskgraph.Doing, ""); err != nil {
			return err
		}
		p.Get(id).Owner = leanParentOwner
		return nil
	})
	if err != nil {
		return
	}
	next = r.leanPlanNow().Get(id)
	r.leanAssign(next, false)
	text, rec := leanAdvanceNotice(next, r.nudgeKnob(nudgePlanAdvance, "handoff") != 0)
	r.leanNotice(text)
	r.fired(nudgePlanAdvance)
	if f := r.cfg.OnPlanAdvance; f != nil {
		f(PlanAdvanceNote{Step: id, Recommend: rec, Text: text})
	}
}

// leanWaiting says, once per change, that nothing is ready for the parent
// while children work steps, or because steps are stuck (stuck, from
// leanStuckText, is then part of it). Reports whether it said stuck.
func (r *Harness) leanWaiting(pl *taskgraph.Graph, stuck string) bool {
	var busy [][2]string
	for _, s := range pl.Nodes {
		if s.Status != taskgraph.Doing {
			continue
		}
		r.lean.mu.Lock()
		num, ok := r.lean.steps[s.ID]
		r.lean.mu.Unlock()
		if ok && r.leanStepHasChild(s.ID) {
			busy = append(busy, [2]string{s.ID, strconv.Itoa(num)})
		}
	}
	var text string
	switch {
	case len(busy) > 0:
		text = leanWaitingNotice(busy)
	case stuck != "":
		text = "[plan] nothing is ready."
	default:
		return false
	}
	if stuck == "" {
		r.leanNotice(text)
		return false
	}
	r.lean.mu.Lock()
	r.lean.lastStuck = stuck
	r.lean.mu.Unlock()
	r.leanNotice(text + "\n" + stuck)
	return true
}

// leanStuckText is a line per stuck step (leanplan.StuckSteps), with the
// child that works a [>] one; "" none.
func (r *Harness) leanStuckText(pl *taskgraph.Graph) string {
	var lines []string
	for _, s := range leanplan.StuckSteps(pl) {
		who := ""
		if s.Doing && r.leanStepHasChild(s.ID) {
			r.lean.mu.Lock()
			who = fmt.Sprintf("child %d", r.lean.steps[s.ID])
			r.lean.mu.Unlock()
		}
		lines = append(lines, s.Line(who))
	}
	return strings.Join(lines, "\n")
}

// leanStuckNotice says text (leanStuckText) when it changed and is not "".
func (r *Harness) leanStuckNotice(text string) {
	r.lean.mu.Lock()
	same := text == r.lean.lastStuck
	r.lean.lastStuck = text
	r.lean.mu.Unlock()
	if !same && text != "" {
		r.AsideWith(text, AsideOpts{Key: "plan-stuck", Tag: "plan"})
	}
}

// leanNotice queues text for the model's next tool result (an aside: it
// never starts a turn), once: the same text twice in a row is said once.
func (r *Harness) leanNotice(text string) {
	r.lean.mu.Lock()
	same := text == r.lean.lastNotice
	r.lean.lastNotice = text
	r.lean.mu.Unlock()
	if !same {
		r.AsideWith(text, AsideOpts{Key: "plan-advance", Tag: "plan"})
	}
}

// leanEffortNote is the effort event: level clamped to the model, from
// source, for step. A change only; the root's only; with the person's
// /effort set, only its own.
func (h *Harness) leanEffortNote(level, source, step string) {
	f := h.cfg.OnEffort
	if h.parent != nil || f == nil {
		return
	}
	if h.effortHere.Load() && source != effortFromUser {
		return
	}
	asked := level
	if level != "" {
		p := h.sessionProfile()
		if source == effortFromStep {
			// A step's effort, on the model's ladder; a bare integer (or no
			// effort: the saved value) is the session's level.
			if l := h.stepLevel(p, level); l != "" {
				level = l
			} else {
				level = h.leanBase()
			}
		} else {
			level = h.mainLevel(level) // a scale value; a level as it is
		}
		level = efforts.Clamp(p, level).Effective
	}
	note := EffortNote{Level: level, Asked: asked, Source: source, Step: step}
	h.lean.mu.Lock()
	same := note == h.lean.lastEffort
	h.lean.lastEffort = note
	h.lean.mu.Unlock()
	if !same {
		f(note)
	}
}

// leanEffortRefresh says the last effort event again when what it asked now
// sends another level: the record learned a refusal since (agentkit, after
// a 400), and the step's word maps elsewhere.
func (h *Harness) leanEffortRefresh() {
	if h.parent != nil {
		return
	}
	h.lean.mu.Lock()
	last := h.lean.lastEffort
	h.lean.mu.Unlock()
	if last.Asked != "" {
		h.leanEffortNote(last.Asked, last.Source, last.Step)
	}
}
