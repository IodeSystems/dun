package dunconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func tierCfg() DunConfig {
	c := facetCfg()
	c.Tiers = map[string]Tier{
		TierLow:  {Provider: "far", Model: "small", Effort: "low", Use: "config fast"},
		TierHigh: {Model: "big"},
	}
	return c
}

// flag > env > config for the model, field by field; use: repo > config >
// the shipped text.
func TestResolveTiers(t *testing.T) {
	c := tierCfg()
	set := c.ResolveTiers(TierFlags{}, nil, RepoTiers{})
	fast, _ := set.Get(TierLow)
	if fast.Model != "small" || fast.Provider != "far" || fast.Effort != "low" || fast.Source != SourceConfig || fast.Use != "config fast" || !fast.On() {
		t.Fatalf("config: %+v", fast)
	}
	work, _ := set.Get(TierMedium)
	if work.On() || work.Use != DefaultTierUse[TierMedium] || work.What() != "the child default (no model set)" {
		t.Fatalf("unconfigured work: %+v", work)
	}
	if set.Default != TierMedium || set.DefaultSource != SourceDefault || len(set.Warnings) != 0 {
		t.Fatalf("default: %+v", set)
	}

	env := envOf(map[string]string{"DUN_TIER_FAST": "env-small", "DUN_TIER_WORK": "gw/env-work", "DUN_DEFAULT_TIER": "fast"})
	set = c.ResolveTiers(TierFlags{}, env, RepoTiers{Use: map[string]string{TierLow: "repo fast"}, Default: TierHigh})
	fast, _ = set.Get(TierLow)
	if fast.Model != "env-small" || fast.Source != SourceEnv || fast.Provider != "far" || fast.Use != "repo fast" {
		t.Fatalf("env model keeps the config's provider, the repo's use wins: %+v", fast)
	}
	work, _ = set.Get(TierMedium)
	if work.Model != "env-work" || work.Provider != "gw" {
		t.Fatalf("env provider/model: %+v", work)
	}
	if set.Default != TierLow || set.DefaultSource != SourceEnv {
		t.Fatalf("env default beats the repo's: %+v", set)
	}

	set = c.ResolveTiers(TierFlags{Picks: map[string]string{TierHigh: "flag-big"}, Default: TierMedium}, env, RepoTiers{Default: TierHigh})
	think, _ := set.Get(TierHigh)
	if think.Model != "flag-big" || think.Source != SourceFlag || set.Default != TierMedium || set.DefaultSource != SourceFlag {
		t.Fatalf("flag: %+v %+v", think, set)
	}
	set = c.ResolveTiers(TierFlags{}, nil, RepoTiers{Default: TierHigh})
	if set.Default != TierHigh || set.DefaultSource != "repo" {
		t.Fatalf("repo default beats config's: %+v", set)
	}
}

// What a repo may not set is ignored and said; so is a bad name or a
// default that is no tier, and a provider not logged in is off.
func TestResolveTiers_Warnings(t *testing.T) {
	c := tierCfg()
	c.Tiers["huge"] = Tier{Model: "x"}
	c.Tiers[TierMedium] = Tier{Effort: "high"} // effort with no model
	c.Tiers[TierHigh] = Tier{Provider: "nowhere", Model: "big"}
	c.DefaultTier = "huge"
	set := c.ResolveTiers(TierFlags{}, nil, RepoTiers{
		Use:     map[string]string{"tiny": "x"},
		Ignored: []string{"tiers.fast.model (/r/dun.json)"},
	})
	got := strings.Join(set.Warnings, "\n")
	for _, want := range []string{
		"tiers.huge in", "the repo's tiers.tiny is not a tier",
		"the repo's tiers.fast.model (/r/dun.json) is ignored",
		"tiers.medium sets no model", `default_tier in`, `"huge" is not a tier`,
		"tier high is unavailable (no saved provider nowhere): its spawns run on the child default",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("warnings lack %q:\n%s", want, got)
		}
	}
	if set.Default != TierMedium {
		t.Errorf("a bad default_tier falls back to work: %q", set.Default)
	}
	fast, _ := set.Get(TierLow)
	if fast.Model != "small" {
		t.Errorf("the repo's model field must not reach the tier: %+v", fast)
	}
	think, _ := set.Get(TierHigh)
	if think.Off == "" || !strings.Contains(think.Line(), "off (no saved provider nowhere)") {
		t.Errorf("unsaved provider: %+v", think)
	}
}

func TestSideCallTiers(t *testing.T) {
	var c DunConfig
	got, warn := c.SideCallTiers()
	if len(warn) != 0 || len(got) != len(SideCallKinds) {
		t.Fatalf("defaults: %v %v", got, warn)
	}
	// The ones on the session's prompt cache stay on the session's model.
	for _, k := range []string{"suggest", "remember"} {
		if got[k] != TierSession {
			t.Errorf("%s defaults to %q, want session", k, got[k])
		}
	}
	// The summarizers run on low, at its lowest thinking (USER 2026-12-01).
	if got["fold"] != TierLow || got["rescue"] != TierLow {
		t.Errorf("fold and rescue default to %q and %q, want low", got["fold"], got["rescue"])
	}
	if got["plan_summary"] != TierLow || got["journal"] != TierLow {
		t.Errorf("summaries: %v", got)
	}
	c.SideCalls = map[string]string{"fold": "work", "suggest": "fast", "nope": "fast", "journal": "huge"}
	got, warn = c.SideCallTiers()
	if got["fold"] != TierMedium || got["suggest"] != TierLow || got["journal"] != TierLow {
		t.Errorf("overrides: %v", got)
	}
	w := strings.Join(warn, "\n")
	if !strings.Contains(w, "side_calls.nope is not a side call") || !strings.Contains(w, `side_calls.journal "huge" is not a tier`) {
		t.Errorf("warnings: %v", warn)
	}
	// A window-sized call put on a tier is warned about, each one.
	for _, k := range []string{"fold", "suggest"} {
		if !strings.Contains(w, "side_calls."+k+` "`) || !strings.Contains(w, k+" sends up to the session's window") {
			t.Errorf("no window warning for %s: %v", k, warn)
		}
	}
	c.SideCalls = map[string]string{"rescue": TierSession, "journal": TierLow}
	if _, warn = c.SideCallTiers(); len(warn) != 0 {
		t.Errorf("session and a small call on fast are fine: %v", warn)
	}
	// Each kind lists in SideCallKinds once.
	for _, k := range SideCallKinds {
		if !IsSideCall(k) {
			t.Errorf("%s has no default", k)
		}
	}
	set := tierCfg().ResolveTiers(TierFlags{}, nil, RepoTiers{})
	if l := SideCallLine("journal", TierLow, set); !strings.Contains(l, "small on far") {
		t.Errorf("line %q", l)
	}
	if l := SideCallLine("commit", TierMedium, set); !strings.Contains(l, "the session's model (medium has no model)") {
		t.Errorf("line %q", l)
	}
}

// The effort values the config and the flags take: agentkit's levels,
// default, off (the old name of none) and lowest; a tier's other value is
// ignored with a warning.
func TestValidEffort(t *testing.T) {
	for _, ok := range []string{"default", "off", "none", "minimal", "low", "Medium", "high", "xhigh", "max", "lowest"} {
		if !ValidEffort(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "huge", "on"} {
		if ValidEffort(bad) {
			t.Errorf("%q taken", bad)
		}
	}
	c := tierCfg()
	c.Tiers[TierHigh] = Tier{Model: "big", Effort: "huge"}
	set := c.ResolveTiers(TierFlags{}, nil, RepoTiers{})
	if th, _ := set.Get(TierHigh); th.Effort != "" || !strings.Contains(strings.Join(set.Warnings, "\n"), `tiers.high.effort "huge" is not a thinking decimal`) {
		t.Errorf("think %+v, warnings %q", th, set.Warnings)
	}
}

// The old names (USER 2026-12-01: fast, work, think are low, medium, high)
// are read wherever a tier is named; the new name wins over the old.
func TestTierAliases(t *testing.T) {
	for old, n := range map[string]string{"fast": TierLow, "work": TierMedium, "Think": TierHigh, " low ": TierLow} {
		if CanonTier(old) != n || !IsTier(old) {
			t.Errorf("CanonTier(%q) = %q", old, CanonTier(old))
		}
	}
	if IsTier("huge") || IsTier(TierSession) {
		t.Error("huge and session are no tiers")
	}
	c := facetCfg()
	c.Tiers = map[string]Tier{"fast": {Model: "old-small", Use: "old use"}, TierLow: {Model: "new-small"}, "think": {Model: "big"}}
	c.DefaultTier = "fast"
	c.SideCalls = map[string]string{"journal": "work", "fold": "session"}
	env := envOf(map[string]string{"DUN_TIER_WORK": "env-work"})
	set := c.ResolveTiers(TierFlags{Picks: map[string]string{"think": "flag-big"}}, env, RepoTiers{Use: map[string]string{"work": "repo work"}, Default: "think"})
	low, _ := set.Get("fast")
	med, _ := set.Get(TierMedium)
	high, _ := set.Get(TierHigh)
	if low.Model != "new-small" || low.Use != "old use" || med.Model != "env-work" || med.Use != "repo work" || high.Model != "flag-big" {
		t.Fatalf("aliases: %+v %+v %+v", low, med, high)
	}
	if set.Default != TierHigh || len(set.Warnings) != 0 {
		t.Fatalf("default %q, warnings %v", set.Default, set.Warnings)
	}
	if _, ok := c.Tiers["fast"]; !ok {
		t.Error("ResolveTiers must not change the caller's map")
	}
	sides, warn := c.SideCallTiers()
	if sides["journal"] != TierMedium || len(warn) != 0 {
		t.Errorf("side_calls alias: %v %v", sides, warn)
	}
	// A load writes the new names on the next save.
	c.canonTiers()
	if _, ok := c.Tiers["fast"]; ok || c.Tiers[TierLow].Model != "new-small" || c.Tiers[TierHigh].Model != "big" ||
		c.DefaultTier != TierLow || c.SideCalls["journal"] != TierMedium || c.SideCalls["fold"] != TierSession {
		t.Errorf("canon: %+v %q %v", c.Tiers, c.DefaultTier, c.SideCalls)
	}
	// SetTier keeps the use text and drops the old key; empty removes.
	c.Tiers["work"] = Tier{Use: "u"}
	c.SetTier("work", "gw", "m", "high")
	if _, ok := c.Tiers["work"]; ok || c.Tiers[TierMedium] != (Tier{Provider: "gw", Model: "m", Effort: "high", Use: "u"}) {
		t.Errorf("SetTier: %+v", c.Tiers)
	}
	c.SetTier(TierLow, "", "", "")
	if c.Tiers[TierLow] != (Tier{Use: "old use"}) {
		t.Errorf("SetTier empty: %+v", c.Tiers)
	}
}

// A tier's effort is the decimal within the tier (USER 2026-12-01); a
// legacy level word is read and written as its decimal.
func TestTierEffortDecimal(t *testing.T) {
	for in, want := range map[string]int{".5": 5, "0.7": 7, " .0 ": 0, ".9": 9} {
		if f, ok := TierEffortFrac(in); !ok || f != want {
			t.Errorf("%q: %d %v", in, f, ok)
		}
	}
	for _, bad := range []string{"", "5", ".55", "1.5", "high", ".x"} {
		if _, ok := TierEffortFrac(bad); ok {
			t.Errorf("%q taken", bad)
		}
	}
	c := facetCfg()
	c.Tiers = map[string]Tier{"fast": {Model: "s", Effort: "low"}, TierMedium: {Model: "m", Effort: "0.3"}, TierHigh: {Model: "b", Effort: "xhigh"}}
	c.canonTiers()
	if c.Tiers[TierLow].Effort != ".1" || c.Tiers[TierMedium].Effort != ".3" || c.Tiers[TierHigh].Effort != ".7" {
		t.Errorf("legacy written as decimals: %+v", c.Tiers)
	}
	set := c.ResolveTiers(TierFlags{}, nil, RepoTiers{})
	if h, _ := set.Get(TierHigh); h.Effort != ".7" || len(set.Warnings) != 0 {
		t.Errorf("resolved %+v %v", h, set.Warnings)
	}
}

// facets.main.effort is on the scale (USER 2026-12-01): a legacy level
// word is read as its point on the session's tier (the tier whose model is
// main's, else default_tier, else medium), so a save writes the scale; a
// scale value and default are kept.
func TestMainEffortMigration(t *testing.T) {
	for _, tc := range []struct{ word, tier, want string }{
		{"xhigh", TierMedium, "2.7"}, {"high", TierHigh, "3.5"}, {"none", TierLow, "1.0"},
		{"minimal", "think", "3.1"}, {"max", "", "2.9"}, {"medium", "bogus", "2.3"},
		{"lowest", TierMedium, "2.0"}, {"low", TierMedium, "2.1"},
	} {
		if got, ok := MainEffortScale(tc.word, tc.tier); !ok || got != tc.want {
			t.Errorf("%s on %q: %q %v, want %s", tc.word, tc.tier, got, ok, tc.want)
		}
	}
	for _, keep := range []string{"", "default", "2.5", "3", "bogus"} {
		if _, ok := MainEffortScale(keep, TierMedium); ok {
			t.Errorf("%q migrated", keep)
		}
	}
	set := TierSet{Tiers: []TierPick{{Name: TierLow, Provider: "gw", Model: "s"}, {Name: TierHigh, Model: "b"}}}
	for _, tc := range []struct{ provider, model, def, want string }{
		{"gw", "s", "", TierLow}, {"", "s", "", TierLow}, {"other", "s", TierHigh, TierHigh},
		{"x", "b", "", TierHigh}, {"", "m", "", TierMedium}, {"", "", "fast", TierLow},
	} {
		if got := SessionTier(set, tc.provider, tc.model, tc.def); got != tc.want {
			t.Errorf("%+v: %s", tc, got)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"facets":{"main":{"model":"b","effort":"xhigh"}},"tiers":{"high":{"model":"b"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfigFile(path); c.Facets[FacetMain].Effort != "3.7" {
		t.Errorf("loaded %+v", c.Facets[FacetMain])
	}
	if err := os.WriteFile(path, []byte(`{"facets":{"main":{"model":"m","effort":"2.5"}},"default_tier":"low"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfigFile(path); c.Facets[FacetMain].Effort != "2.5" {
		t.Errorf("a scale value changed: %+v", c.Facets[FacetMain])
	}
	if err := os.WriteFile(path, []byte(`{"facets":{"main":{"model":"m","effort":"low"}},"default_tier":"low"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfigFile(path); c.Facets[FacetMain].Effort != "1.1" {
		t.Errorf("default_tier's point: %+v", c.Facets[FacetMain])
	}
}
