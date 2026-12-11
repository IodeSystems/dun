package harness

// Effort per request (docs/sessions.md "Effort per request"): the
// main role's effort is the parent's own [>] step's (its decimal on the
// session model's ladder: stepLevel); no such step (planning, waiting on
// children): the session's level. A level
// the person set with /effort in this session wins; a saved level from
// before is the session's level. A child's is its step's, set at its
// spawn. Step-up: after 2 failed tool results in a row, one rung up the
// thinking budget (thinkbudget.go: a step's word one word up, outside a
// step or a step with no word doubled), at most maxThinkRungs and the
// budget's ceiling; back to none when the step changes. It does not move
// the effort level (USER 2026-12-07: raise the thinking, not the model's
// effort): the word barely changes how long the model thinks, the budget
// does, and a step-up to max went out on every request after a fail
// streak.

// effortLadder is the levels the model may take, in order
// (takenLadder).
var effortLadder = []string{EffortMinimal, EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax}

// maxThinkRungs is the most a step-up raises the thinking budget: a
// word step reaches high in two, plan's 6144 doubles to 98304 in four, and
// the ceiling (thinkRoom) holds both well before that.
const maxThinkRungs = 4

// stepUpAfter is how many failed results in a row raise the level.
const stepUpAfter = 2

// step is the step this harness's requests are for: a child's own; the
// root's own step (ownStep: the one it was given, else its first [>]
// step that no child works).
func (h *Harness) step() (id, effort string) {
	pl := h.currentPlan()
	if h.cfg.Step != "" {
		// A child: the effort its spawn named (the call's, or the step's
		// decimal), not the step's word, which picked its tier and leaves
		// the tier's default effort (tier.go).
		return h.cfg.Step, h.cfg.SpawnEffort
	}
	if s := h.ownStep(pl); s != nil {
		return s.ID, s.Effort
	}
	return "", ""
}

// requestEffort is the level this request wants, "" to leave the
// role's own (the person's /effort, or no step with an effort).
// A step-up does not change it (it raises the thinking budget).
func (h *Harness) requestEffort(base string) string {
	if h.effortHere.Load() {
		return "" // the person's /effort in this session wins
	}
	id, eff := h.step()
	h.control.mu.Lock()
	if id != h.control.bumpStep {
		h.control.bumpStep, h.control.bump, h.control.fails = id, 0, 0
	}
	h.control.mu.Unlock()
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
	for _, l := range effortLadder {
		if eff, _ := clampEffort(p, l); eff == l {
			out = append(out, l)
		}
	}
	return out
}

// noteResult counts a tool result for the step-up.
func (h *Harness) noteResult(failed bool) {
	// The effort-step-up nudge (nudges.go): off, no step-up; its notify
	// knob is not wired (the step-up is silent).
	st := h.nudgeAt(nudgeEffortStepUp)
	id, _ := h.step()
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	if id != h.control.bumpStep { // a new step: its own count
		h.control.bumpStep, h.control.bump, h.control.fails = id, 0, 0
	}
	if !failed || !st.On {
		h.control.fails = 0
		return
	}
	h.control.fails++
	if h.control.fails < st.Knob("after") {
		return
	}
	h.control.fails = 0
	h.stepUpLocked()
}

// forceStepUp raises the thinking one rung now, as failed results do:
// the near-loop's second note (nearloop.go). Nothing at the top rung, or
// with the nudge off.
func (h *Harness) forceStepUp() {
	if !h.nudgeOn(nudgeEffortStepUp) {
		return
	}
	id, _ := h.step()
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	if id != h.control.bumpStep {
		h.control.bumpStep, h.control.bump, h.control.fails = id, 0, 0
	}
	h.control.fails = 0
	h.stepUpLocked()
}

// stepUpLocked raises the thinking budget one rung, at most
// maxThinkRungs (no rung, no nudge fired). Caller holds h.control.mu.
func (h *Harness) stepUpLocked() {
	if h.control.bump >= maxThinkRungs {
		return
	}
	h.control.bump++
	h.fired(nudgeEffortStepUp)
}
