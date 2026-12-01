package harness

import "slices"

// Effort per request in lean mode (docs/lean.md "Effort per request"): the
// main role's effort is the parent's own [>] step's (low, medium, high, on
// the model's own ladder: leanStepLevel); no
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
	if eff == "" {
		if bump == 0 {
			return ""
		}
		eff = base
	} else {
		eff = leanStepLevel(p, eff)
	}
	return leanStepUp(p, eff, bump)
}

// leanStepLevel is a step's word (low, medium, high) on p's model's own
// ladder (Carl, 2026-11-28): low its lowest level above off, medium its
// middle, high its highest. The ladder is the levels the model takes as
// asked (agentkit's clamp on the capability record, minimal … max), once the
// record knows a refused level; before that, and for any other word, the
// word is the level of that name (agentkit's clamp then applies as to any
// level). On low, medium, xhigh: low, medium, xhigh; on minimal … xhigh:
// minimal, medium, xhigh.
//
// A scale value (effortscale.go): a decimal is its rung of the model's
// ladder (scaleLevel); a bare integer is its tier's word.
func leanStepLevel(p ModelProfile, word string) string {
	if _, frac, err := parseScale(word); err == nil && frac >= 0 {
		return scaleLevel(p, frac)
	} else if err == nil && isScale(word) {
		word = leanTierOfEffort(word) // 1 low, 2 medium, 3 high
	}
	if word != EffortLow && word != EffortMedium && word != EffortHigh || p.client == nil {
		return word
	}
	if refused, _ := p.client.Capabilities().RefusedEfforts(); len(refused) == 0 {
		return word
	}
	ladder := takenLadder(p)
	if len(ladder) == 0 {
		return word
	}
	switch word {
	case EffortLow:
		return ladder[0]
	case EffortMedium:
		return ladder[(len(ladder)-1)/2]
	}
	return ladder[len(ladder)-1]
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
	if eff == "" {
		eff = h.leanBase()
	} else {
		eff = leanStepLevel(p, eff)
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
