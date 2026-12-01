package harness

import (
	"fmt"
	"slices"
	"strings"
)

// leantier.go: which child runs a plan step (Carl, 2026-11-30). A step's
// effort word is its complexity and picks the child's tier: low fast, medium
// work, high think (the tiers: tiers.go; their models: config.json's tiers).
// Per field, the call (dunctl agent run --tier, --model, --effort) beats the
// step beats the config:
//
//	tier   the call's --tier > the step's effort > "" (the default tier)
//	model  the call's --model > the tier's model > the child default
//	effort the call's --effort > the step's effort > the tier's effort
//
// With no tiers configured, a tier has no model: the spawn runs on the child
// default, as it did before this. The step's effort still goes to the chosen
// model's ladder (leanStepLevel), so a high step on think asks think's model
// for its highest level. The effort step-up (leaneffort.go) raises the level
// only; the tier is fixed at spawn, a stepped-up child stays on its model.

// leanTierOfEffort is the tier a step's effort word picks, "" for no word.
func leanTierOfEffort(effort string) string {
	switch effort {
	case EffortLow:
		return TierFast
	case EffortMedium:
		return TierWork
	case EffortHigh:
		return TierThink
	}
	return ""
}

// leanSpawnChoice is the tier, provider, model and effort a step's child is
// spawned with: d's call choices over the step's effort.
func (h *Harness) leanSpawnChoice(stepEffort string, d stepDispatch) (tier, provider, model, effort string) {
	tier = strings.ToLower(strings.TrimSpace(d.tier))
	if tier == "" {
		tier = leanTierOfEffort(stepEffort)
	}
	effort = orStr(d.effort, stepEffort)
	model = strings.TrimSpace(d.model)
	// "provider/model" when the head is a logged-in provider.
	if p, m, ok := strings.Cut(model, "/"); ok && slices.Contains(h.cfg.Providers, p) {
		provider, model = p, m
	}
	return
}

// leanCheckCall refuses a bad call choice before the step moves.
func leanCheckCall(d stepDispatch) error {
	if t := strings.ToLower(strings.TrimSpace(d.tier)); t != "" && !isTierName(t) {
		return fmt.Errorf("tier %q: want %s", d.tier, strings.Join(TierNames, ", "))
	}
	if d.effort != "" {
		if _, ok := NormalizeEffort(d.effort); !ok {
			return fmt.Errorf("effort %q: want %s", d.effort, EffortChoices)
		}
	}
	return nil
}
