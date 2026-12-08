package harness

// Effort per request in lean mode (docs/lean.md "Effort per request"): the
// main role's effort is the parent's own [>] step's (its decimal on the
// session model's ladder: stepLevel); no such step (planning, waiting on
// children): the session's level. A level
// the person set with /effort in this session wins; a saved level from
// before is the session's level. A child's is its step's, set at its
// spawn. Step-up: after 2 failed tool results in a row, one rung up the
// thinking budget (thinkbudget.go: a step's word one word up, outside a
// step or a step with no word doubled), at most leanMaxThinkRungs and the
// budget's ceiling; back to none when the step changes. It does not move
// the effort level (USER 2026-12-07: raise the thinking, not the model's
// effort): the word barely changes how long the model thinks, the budget
// does, and a step-up to max went out on every request after a fail
// streak.

// leanEffortLadder is the levels the model may take, in order
// (takenLadder).
var leanEffortLadder = []string{EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}

// leanMaxThinkRungs is the most a step-up raises the thinking budget: a
// word step reaches high in two, plan's 6144 doubles to 98304 in four, and
// the ceiling (thinkRoom) holds both well before that.
const leanMaxThinkRungs = 4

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
// role's own (lean off, the person's /effort, or no step with an effort).
// A step-up does not change it (it raises the thinking budget).
func (h *Harness) leanEffort(base string) string {
	if h.effortHere.Load() {
		return "" // the person's /effort in this session wins
	}
	id, eff := h.leanStep()
	h.lean.mu.Lock()
	if id != h.lean.bumpStep {
		h.lean.bumpStep, h.lean.bump, h.lean.fails = id, 0, 0
	}
	h.lean.mu.Unlock()
	if eff == "" {
		return ""
	}
	return h.stepLevel(h.sessionProfile(), eff)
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

// leanNoteResult counts a tool result for the step-up.
func (h *Harness) leanNoteResult(failed bool) {
	// The effort-step-up nudge (nudges.go): off, no step-up; its notify
	// knob is not wired (the step-up is silent).
	st := h.nudgeAt(nudgeEffortStepUp)
	id, _ := h.leanStep()
	h.lean.mu.Lock()
	defer h.lean.mu.Unlock()
	if id != h.lean.bumpStep { // a new step: its own count
		h.lean.bumpStep, h.lean.bump, h.lean.fails = id, 0, 0
	}
	if !failed || !st.On {
		h.lean.fails = 0
		return
	}
	h.lean.fails++
	if h.lean.fails < st.Knob("after") {
		return
	}
	h.lean.fails = 0
	h.stepUpLocked()
}

// leanForceStepUp raises the thinking one rung now, as failed results do:
// the near-loop's second note (nearloop.go). Nothing at the top rung, or
// with the nudge off.
func (h *Harness) leanForceStepUp() {
	if !h.nudgeOn(nudgeEffortStepUp) {
		return
	}
	id, _ := h.leanStep()
	h.lean.mu.Lock()
	defer h.lean.mu.Unlock()
	if id != h.lean.bumpStep {
		h.lean.bumpStep, h.lean.bump, h.lean.fails = id, 0, 0
	}
	h.lean.fails = 0
	h.stepUpLocked()
}

// stepUpLocked raises the thinking budget one rung, at most
// leanMaxThinkRungs (no rung, no nudge fired). Caller holds h.lean.mu.
func (h *Harness) stepUpLocked() {
	if h.lean.bump >= leanMaxThinkRungs {
		return
	}
	h.lean.bump++
	h.fired(nudgeEffortStepUp)
}
