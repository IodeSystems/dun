package harness

import (
	"fmt"
	"slices"
	"strings"
)

// leantier.go: which child runs a plan step (Carl, 2026-11-30; the scale
// USER 2026-12-01, effortscale.go). A step's effort is on the scale N.F
// (or a named point: low 1.5, high-high 3.9): N picks the child's tier,
// low, medium or high; F the thinking level on that tier's model (the
// tiers: tiers.go; their models: config.json's tiers). Per field, the call
// (dunctl agent run --tier, --model, --effort) beats the step beats the
// config:
//
//	tier   the call's --tier > the call's --effort > the step's effort > "" (the default tier)
//	model  the call's --model > the tier's model > the child default
//	effort the call's --effort > the step's decimal > the tier's effort
//
// A bare integer (or no effort) names no level: the child runs at its
// tier's default effort (tiers.<t>.effort, else the tier's built-in). With
// no tiers configured, a tier has no model: the spawn runs on the child
// default; a decimal is then on the child default's model's ladder. The
// effort step-up (leaneffort.go) raises the level only; the tier is fixed
// at spawn.

// leanTierOfEffort is the tier a step's effort picks, "" for none (or a
// value that is no effort).
func leanTierOfEffort(effort string) string {
	t, _, err := parseScale(effort)
	if err != nil {
		return ""
	}
	return t
}

// leanSpawnChoice is the tier, provider, model and effort a step's child is
// spawned with: d's call choices over the step's effort. effort is the
// call's, else the step's when it names a decimal, else "" (the tier's
// default); spawnAgentFor maps it onto the model the child gets.
func (h *Harness) leanSpawnChoice(stepEffort string, d stepDispatch) (tier, provider, model, effort string) {
	tier = canonTier(d.tier)
	effort = strings.ToLower(strings.TrimSpace(d.effort))
	if tier == "" {
		tier = leanTierOfEffort(effort)
	}
	if tier == "" {
		tier = leanTierOfEffort(stepEffort)
	}
	if effort == "" {
		if _, frac, err := parseScale(stepEffort); err == nil && frac >= 0 {
			effort = strings.TrimSpace(stepEffort)
		}
	}
	model = strings.TrimSpace(d.model)
	// "provider/model" when the head is a logged-in provider.
	if p, m, ok := strings.Cut(model, "/"); ok && slices.Contains(h.cfg.Providers, p) {
		provider, model = p, m
	}
	return
}

// leanCheckCall refuses a bad call choice before the step moves.
func leanCheckCall(d stepDispatch) error {
	if t := strings.TrimSpace(d.tier); t != "" && !isTierName(t) {
		return fmt.Errorf("tier %q: want %s", d.tier, strings.Join(TierNames, ", "))
	}
	return checkScale(d.effort)
}
