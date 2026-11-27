package harness

// Effort per request in lean mode (docs/lean.md "Effort per request"): the
// main role's effort is the parent's own [>] step's (low, medium, high: the
// model's levels of those names, clamped by sessionOpts like any level); no
// such step (planning, waiting on children): the session's level. A level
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
		if s := pl.Get(h.cfg.LeanStep); s != nil {
			return s.ID, s.Effort
		}
		return h.cfg.LeanStep, ""
	}
	if s := h.leanOwnStep(pl); s != nil {
		return s.ID, s.Effort
	}
	return "", ""
}

// leanEffort is the level this request wants in lean mode, "" to leave the
// role's own (lean off, the person's /effort, or no step and no step-up).
func (h *Harness) leanEffort(base string) string {
	if !h.cfg.Lean {
		return ""
	}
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
	if eff == "" {
		if bump == 0 {
			return ""
		}
		eff = base
	}
	return leanStepUp(eff, bump)
}

// leanStepUp is level raised n rungs of the ladder, at most the top.
func leanStepUp(level string, n int) string {
	i := -1
	for k, l := range leanEffortLadder {
		if l == level {
			i = k
		}
	}
	if i < 0 {
		return level // default, none: not on the ladder, left as it is
	}
	return leanEffortLadder[min(i+n, len(leanEffortLadder)-1)]
}

// leanNoteResult counts a tool result for the step-up.
func (h *Harness) leanNoteResult(failed bool) {
	if !h.cfg.Lean {
		return
	}
	// The effort-step-up nudge (nudges.go): off, no step-up; its notify
	// knob is not wired (the step-up is silent).
	st := h.nudgeAt(nudgeEffortStepUp)
	id, _ := h.leanStep()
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
	if h.lean.bump < len(leanEffortLadder) {
		h.lean.bump++
		h.fired(nudgeEffortStepUp)
	}
	h.lean.mu.Unlock()
	if w := h.leanEffort(h.leanBase()); w != "" {
		h.leanEffortNote(w, effortFromStepUp, id)
	}
}
