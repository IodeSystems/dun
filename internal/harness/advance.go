package harness

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// Plan auto-advance (docs/sessions.md "Auto-advance", Carl 2026-11-27):
// when the plan first has a ready step, and whenever the parent's own [>]
// step is closed, blocked, dropped or handed off, dun gives the parent the
// next ready step (planfile.Next) and says so once, with the next tool
// result. Effort follows the assignment: the parent's level is saved on
// assign and restored on hand-off or end. It is the plan-advance nudge
// (nudges.go): on in the default preset; DUN_PLAN_ADVANCE=0 turns it off.

// EffortNote is an effort change (proto.Effort).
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

// advanceNotice is the notice for step n, now the parent's, and what it
// recommends: a low or medium step with a done when is one to hand off;
// otherwise the parent works on it. handoff false (DUN_PLAN_HANDOFF=0): no
// step is recommended for hand-off.
func advanceNotice(n *taskgraph.Node, handoff bool) (text, recommend string) {
	var b strings.Builder
	fmt.Fprintf(&b, "[plan] step %s is now yours: %s", n.ID, n.Title)
	if n.Effort != "" {
		b.WriteString(" · effort: " + n.Effort)
	}
	if n.DoneWhen != "" {
		b.WriteString("\ndone when: " + n.DoneWhen)
	}
	if t := tierOfEffort(n.Effort); handoff && (t == TierLow || t == TierMedium) && n.DoneWhen != "" {
		fmt.Fprintf(&b, "\nSelf-contained (clear done when, few files)? Hand it off: dunctl agent run --step %s. Otherwise work on it here.", n.ID)
		return b.String(), recommendHandoff
	}
	b.WriteString("\nWork on it here; hand off sub-steps if they are self-contained.")
	return b.String(), recommendHere
}

// waitingNotice is the notice when nothing is ready for the parent and
// children work: "[plan] waiting on step 2 (child 1); nothing else is
// ready." busy maps a step to its child's number.
func waitingNotice(busy [][2]string) string {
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

// ownStep is the parent's own [>] step: the one it was given (control.mine)
// while it is [>] and no child works it; else the first [>] step no child
// works (one the model marked by hand, or took back with agent stop). nil:
// none.
func (r *Harness) ownStep(pl *taskgraph.Graph) *taskgraph.Node {
	r.control.mu.Lock()
	mine := r.control.mine
	r.control.mu.Unlock()
	own := func(s *taskgraph.Node) bool {
		return s != nil && s.Status == taskgraph.Doing && !childOwned(s) && !r.stepHasChild(s.ID) && !r.stepPending(s.ID)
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

// base is the main role's level with no step: the session's (/effort's
// saved value, facets.main, the default) on the session's model, as
// sessionOpts reads it.
func (h *Harness) base() string { return h.mainLevel(h.baseValue()) }

// baseValue is the session's effort value (a scale value, or default)
// before it is mapped onto the model: what a released step restores.
func (h *Harness) baseValue() string {
	return h.resolver(context.Background()).main(RoleArg{}).Effort.Wanted
}

// assign makes step id the parent's: the level before it is saved (once:
// a switch from one step to another keeps the level from before both), and
// the effort event says the step's level. byModel: the model started it, so
// dun never moves it off.
func (r *Harness) assign(n *taskgraph.Node, byModel bool) {
	r.control.mu.Lock()
	if r.control.mine == "" {
		r.control.saved = r.baseValue()
	}
	r.control.mine, r.control.mineByModel = n.ID, byModel
	r.control.mineAt = r.control.rootRounds
	saved := r.control.saved
	r.control.mu.Unlock()
	r.effortNote(orStr(n.Effort, saved), effortFromStep, n.ID)
}

// release ends the parent's step (handed off, closed, blocked, dropped):
// the saved level is back.
func (r *Harness) release() {
	r.control.mu.Lock()
	had, saved := r.control.mine, r.control.saved
	r.control.mine, r.control.mineByModel = "", false
	r.control.mu.Unlock()
	if had != "" {
		r.effortNote(saved, effortFromRestore, "")
	}
}

// startByModel is the model's [>] on step id in the plan file (runMoves):
// the model's choice wins. A step
// dun gave the parent goes back to todo (a step the model started is never
// moved off); id becomes the parent's.
func (r *Harness) startByModel(id string) {
	r.control.mu.Lock()
	mine, byModel := r.control.mine, r.control.mineByModel
	r.control.mu.Unlock()
	if mine != "" && mine != id && !byModel {
		_ = r.planEdit(func(p *taskgraph.Graph) error {
			n := p.Get(mine)
			if n == nil || n.Status != taskgraph.Doing || childOwned(n) {
				return nil
			}
			if n.Owner == parentOwner {
				n.Owner = ""
			}
			return planfile.SetStatus(p, mine, taskgraph.Todo, "")
		})
	}
	// The model's own start: the step is no longer one dun gave it (owner
	// parent), so its dispatch fields lock for its duration (planguard.go).
	_ = r.planEdit(func(p *taskgraph.Graph) error {
		if n := p.Get(id); n != nil && n.Owner == parentOwner {
			n.Owner = ""
		}
		return nil
	})
	if n := r.currentPlan().Get(id); n != nil {
		r.assign(n, true)
	}
}

// parentOwner is the owner line of a step dun gave the parent.
const parentOwner = "parent"

// settlePlan runs after every plan change on the root: it follows the
// parent's own step (ended: the level is restored; another one [>] by hand:
// it is the parent's now), and when the parent has none, auto-advance gives
// it the next ready step, or says it waits on children.
func (r *Harness) settlePlan() {
	if r.parent != nil {
		return
	}
	defer r.goNotice() // last: after the assignment below (go.go)
	pl := r.currentPlan()
	// A step a dropped or blocked need holds, or a [>] step whose need was
	// reopened: said once per change, with the nothing-ready notice when
	// that one is said.
	stuck, said := r.stuckText(pl), false
	defer func() {
		if !said {
			r.stuckNotice(stuck)
		}
	}()
	own := r.ownStep(pl)
	r.control.mu.Lock()
	mine := r.control.mine
	r.control.mu.Unlock()
	switch {
	case own != nil && own.ID == mine:
		return
	case own != nil:
		r.assign(own, true)
		return
	case mine != "":
		r.release()
	}
	if r.conductOn() { // steps go to sub-agents, not to the parent (conduct.go)
		r.conductTick()
		return
	}
	if r.cfg.NoPlanAdvance || !r.nudgeOn(nudgePlanAdvance) {
		return
	}
	next := planfile.Next(pl)
	if next == nil {
		said = r.waiting(pl, stuck)
		return
	}
	id := next.ID
	err := r.planEdit(func(p *taskgraph.Graph) error {
		if err := planfile.SetStatus(p, id, taskgraph.Doing, ""); err != nil {
			return err
		}
		p.Get(id).Owner = parentOwner
		return nil
	})
	if err != nil {
		return
	}
	next = r.currentPlan().Get(id)
	r.assign(next, false)
	text, rec := advanceNotice(next, r.nudgeKnob(nudgePlanAdvance, "handoff") != 0)
	r.notice(text)
	r.fired(nudgePlanAdvance)
	if f := r.cfg.OnPlanAdvance; f != nil {
		f(PlanAdvanceNote{Step: id, Recommend: rec, Text: text})
	}
}

// waiting says, once per change, that nothing is ready for the parent
// while children work steps, or because steps are stuck (stuck, from
// stuckText, is then part of it). Reports whether it said stuck.
func (r *Harness) waiting(pl *taskgraph.Graph, stuck string) bool {
	var busy [][2]string
	for _, s := range pl.Nodes {
		if s.Status != taskgraph.Doing {
			continue
		}
		r.control.mu.Lock()
		num, ok := r.control.steps[s.ID]
		r.control.mu.Unlock()
		if ok && r.stepHasChild(s.ID) {
			busy = append(busy, [2]string{s.ID, strconv.Itoa(num)})
		}
	}
	var text string
	switch {
	case len(busy) > 0:
		text = waitingNotice(busy)
	case stuck != "":
		text = "[plan] nothing is ready."
	default:
		return false
	}
	if stuck == "" {
		r.notice(text)
		return false
	}
	r.control.mu.Lock()
	r.control.lastStuck = stuck
	r.control.mu.Unlock()
	r.notice(text + "\n" + stuck)
	return true
}

// stuckText is a line per stuck step (planfile.StuckSteps), with the
// child that works a [>] one; "" none.
func (r *Harness) stuckText(pl *taskgraph.Graph) string {
	var lines []string
	for _, s := range planfile.StuckSteps(pl) {
		who := ""
		if s.Doing && r.stepHasChild(s.ID) {
			r.control.mu.Lock()
			who = fmt.Sprintf("child %d", r.control.steps[s.ID])
			r.control.mu.Unlock()
		}
		lines = append(lines, s.Line(who))
	}
	return strings.Join(lines, "\n")
}

// stuckNotice says text (stuckText) when it changed and is not "".
func (r *Harness) stuckNotice(text string) {
	r.control.mu.Lock()
	same := text == r.control.lastStuck
	r.control.lastStuck = text
	r.control.mu.Unlock()
	if !same && text != "" {
		r.AsideWith(text, AsideOpts{Key: "plan-stuck", Tag: "plan"})
	}
}

// notice queues text for the model's next tool result (an aside: it
// never starts a turn), once: the same text twice in a row is said once.
func (r *Harness) notice(text string) {
	r.control.mu.Lock()
	same := text == r.control.lastNotice
	r.control.lastNotice = text
	r.control.mu.Unlock()
	if !same {
		r.AsideWith(text, AsideOpts{Key: "plan-advance", Tag: "plan"})
	}
}

// effortNote is the effort event: level clamped to the model, from
// source, for step. A change only; the root's only; with the person's
// /effort set, only its own.
func (h *Harness) effortNote(level, source, step string) {
	f := h.cfg.OnEffort
	if h.parent != nil || f == nil {
		return
	}
	if h.effortHere.Load() && source != effortFromUser {
		return
	}
	asked := level
	if level != "" {
		p := h.sessionRoleModel()
		if source == effortFromStep {
			// A step's effort, on the model's ladder; a bare integer (or no
			// effort: the saved value) is the session's level.
			if l := h.stepLevel(p, level); l != "" {
				level = l
			} else {
				level = h.base()
			}
		} else {
			level = h.mainLevel(level) // a scale value; a level as it is
		}
		level = efforts.Clamp(p, level).Effective
	}
	note := EffortNote{Level: level, Asked: asked, Source: source, Step: step}
	h.control.mu.Lock()
	same := note == h.control.lastEffort
	h.control.lastEffort = note
	h.control.mu.Unlock()
	if !same {
		f(note)
	}
}

// effortRefresh says the last effort event again when what it asked now
// sends another level: the record learned a refusal since (agentkit, after
// a 400), and the step's word maps elsewhere.
func (h *Harness) effortRefresh() {
	if h.parent != nil {
		return
	}
	h.control.mu.Lock()
	last := h.control.lastEffort
	h.control.mu.Unlock()
	if last.Asked != "" {
		h.effortNote(last.Asked, last.Source, last.Step)
	}
}
