package harness

import (
	"slices"
)

// Effort per request in lean mode (docs/lean.md "Effort per request"): the
// main role's effort is the parent's own [>] step's (its decimal on the
// session model's ladder: stepLevel); no such step (planning, waiting on
// children): the session's level. A level
// the person set with /effort in this session wins; a saved level from
// before is the session's level. A child's is its step's, set at its
// spawn. Step-up: after 2 failed tool results in a row, one level up, to
// the model's highest at most (the clamp); back to the step's own level
// when the step changes.

// leanEffortLadder is the levels a step-up climbs.
var leanEffortLadder = []string{EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}

// leanStepUpAfter is how many failed results in a row raise the level.
const leanStepUpAfter = 2

// leanStep is the step this harness's requests are for: a child's own; the
// root's own step (leanOwnStep: the one it was given, else its first [>]
// step that no child works).
func (h *Harness) leanStep() (id, effort string) {
	pl := h.leanPlanNow()
	if h.cfg.LeanStep != "" {
		// A child: the effort its spawn named (the call's, or the step's
		// decimal), not the step's word, which picked its tier and leaves
		// the tier's default effort (leantier.go).
		return h.cfg.LeanStep, h.cfg.LeanEffort
	}
	if s := h.leanOwnStep(pl); s != nil {
		return s.ID, s.Effort
	}
	return "", ""
}

// leanEffort is the level this request wants in lean mode, "" to leave the
// role's own (lean off, the person's /effort, or no step and no step-up).
func (h *Harness) leanEffort(base string) string {
	if h.effortHere.Load() {
		return "" // the person's /effort in this session wins
	}
	id, eff := h.leanStep()
	h.lean.mu.Lock()
	if id != h.lean.bumpStep {
		h.lean.bumpStep, h.lean.bump, h.lean.fails = id, 0, 0
	}
	bump := h.lean.bump
	h.lean.mu.Unlock()
	p := h.sessionProfile()
	if eff != "" {
		eff = h.stepLevel(p, eff)
	}
	if eff == "" {
		if bump == 0 {
			return ""
		}
		eff = base
	}
	return leanStepUp(p, eff, bump)
}

// stepLevel is a step's effort (the scale, effortscale.go) as a level on
// p's model: its decimal on the model's ladder (scaleLevel), for a child
// (its tier was its spawn's) and for the parent's own step alike (USER
// 2026-12-01: main takes the scale as a child does; its model is fixed for
// the session, so only the decimal applies). A bare integer names no level:
// "" (the session's own). A value off the scale is returned as it is.
func (h *Harness) stepLevel(p ModelProfile, eff string) string {
	tier, frac, err := parseScale(eff)
	switch {
	case err != nil || tier == "":
		return eff
	case frac < 0:
		return ""
	}
	return scaleLevel(p, frac)
}

// takenLadder is the ladder levels p's model takes as asked.
func takenLadder(p ModelProfile) []string {
	var out []string
	for _, l := range leanEffortLadder {
		if eff, _ := clampEffort(p, l); eff == l {
			out = append(out, l)
		}
	}
	return out
}

// leanStepUp is level raised n rungs of the ladder of levels p's model
// takes as asked (its clamp: agentkit's EffortFor on the record), at most the
// highest of them: a step-up never asks for a level the model refuses. A
// level the model does not take is first mapped onto one it does.
func leanStepUp(p ModelProfile, level string, n int) string {
	ladder := takenLadder(p)
	from := level
	if eff, _ := clampEffort(p, level); slices.Contains(ladder, eff) {
		from = eff
	}
	i := slices.Index(ladder, from)
	if i < 0 {
		return level // default, none, or no level taken as asked: left as it is
	}
	return ladder[min(i+n, len(ladder)-1)]
}

// leanNoteResult counts a tool result for the step-up.
func (h *Harness) leanNoteResult(failed bool) {
	// The effort-step-up nudge (nudges.go): off, no step-up; its notify
	// knob is not wired (the step-up is silent).
	st := h.nudgeAt(nudgeEffortStepUp)
	id, eff := h.leanStep()
	p := h.sessionProfile()
	if eff != "" {
		eff = h.stepLevel(p, eff)
	}
	if eff == "" {
		eff = h.leanBase()
	}
	h.lean.mu.Lock()
	if id != h.lean.bumpStep { // a new step: its own count
		h.lean.bumpStep, h.lean.bump, h.lean.fails = id, 0, 0
	}
	if !failed || !st.On {
		h.lean.fails = 0
		h.lean.mu.Unlock()
		return
	}
	h.lean.fails++
	if h.lean.fails < st.Knob("after") {
		h.lean.mu.Unlock()
		return
	}
	h.lean.fails = 0
	// At the model's highest level, no further rung (and no nudge fired).
	raised := leanStepUp(p, eff, h.lean.bump+1) != leanStepUp(p, eff, h.lean.bump)
	if raised {
		h.lean.bump++
		h.fired(nudgeEffortStepUp)
	}
	h.lean.mu.Unlock()
	if !raised {
		return
	}
	if w := h.leanEffort(h.leanBase()); w != "" {
		h.leanEffortNote(w, effortFromStepUp, id)
	}
}

// leanForceStepUp raises the level one rung now, as failed results do: the
// near-loop's second note (nearloop.go). Nothing at the model's highest, or
// with the nudge off.
func (h *Harness) leanForceStepUp() {
	if !h.nudgeOn(nudgeEffortStepUp) {
		return
	}
	id, eff := h.leanStep()
	p := h.sessionProfile()
	if eff != "" {
		eff = h.stepLevel(p, eff)
	}
	if eff == "" {
		eff = h.leanBase()
	}
	h.lean.mu.Lock()
	if id != h.lean.bumpStep {
		h.lean.bumpStep, h.lean.bump, h.lean.fails = id, 0, 0
	}
	h.lean.fails = 0
	raised := leanStepUp(p, eff, h.lean.bump+1) != leanStepUp(p, eff, h.lean.bump)
	if raised {
		h.lean.bump++
		h.fired(nudgeEffortStepUp)
	}
	h.lean.mu.Unlock()
	if !raised {
		return
	}
	if w := h.leanEffort(h.leanBase()); w != "" {
		h.leanEffortNote(w, effortFromStepUp, id)
	}
}
