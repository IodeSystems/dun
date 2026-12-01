package harness

import (
	"fmt"
	"slices"
	"strings"
)

// leantier.go: which child runs a plan step (Carl, 2026-11-30; the scale
// USER 2026-12-01, effortscale.go). A step's effort is its complexity and
// picks the child's tier: low (1), medium (2), high (3); a decimal (2.5)
// also picks the thinking level on that tier's model (the tiers: tiers.go;
// their models: config.json's tiers). Per field, the call (dunctl agent run
// --tier, --model, --effort) beats the step beats the config:
//
//	tier   the call's --tier > the call's scale --effort > the step's effort > "" (the default tier)
//	model  the call's --model > the tier's model > the child default
//	effort the call's --effort > the step's decimal > the tier's effort
//
// A word or a bare integer names no level: the child runs at its tier's
// default effort (tiers.<t>.effort, else the tier's built-in). The call's
// --effort is the scale when it starts with a digit, else a raw level
// (high, xhigh) as before the scale. With no tiers configured, a tier has
// no model: the spawn runs on the child default, as it did before tiers; a
// decimal is then on the child default's model's ladder. The effort step-up
// (leaneffort.go) raises the level only; the tier is fixed at spawn.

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
// call's (a raw level or a scale value), else the step's when it has a
// decimal, else "" (the tier's default); spawnAgentFor maps a scale value
// onto the model the child gets.
func (h *Harness) leanSpawnChoice(stepEffort string, d stepDispatch) (tier, provider, model, effort string) {
	tier = canonTier(d.tier)
	effort = strings.ToLower(strings.TrimSpace(d.effort))
	if tier == "" && isScale(effort) {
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
	return checkSpawnEffort(d.effort)
}

// checkSpawnEffort refuses an effort a spawn cannot take: a scale value
// (it starts with a digit) out of 1.0-3.9 or malformed, or a word that is
// no level.
func checkSpawnEffort(e string) error {
	e = strings.TrimSpace(e)
	switch {
	case e == "":
		return nil
	case isScale(e):
		_, _, err := parseScale(e)
		return err
	}
	if _, ok := NormalizeEffort(e); !ok {
		return fmt.Errorf("effort %q: want %s, or the scale 1.0-3.9", e, EffortChoices)
	}
	return nil
}
