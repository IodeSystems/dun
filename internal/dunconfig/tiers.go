package dunconfig

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/iodesystems/agentkit/llm"
)

// tiers.go: the three model tiers (USER 2026-11-18), low, medium and high
// (USER 2026-12-01; before, fast, work and think, still read as aliases). A
// sub-agent is started on a tier (a plan step's effort, dunctl agent run
// --tier) and each automatic side call has one (side_calls), so the parent
// names the kind of work, not a model id.
//
// The models live in $DUN_HOME/config.json only, beside facets:
//
//	"tiers": {"low": {"provider": "gw", "model": "m", "effort": "low", "use": "…"}, …}
//	"default_tier": "medium"
//	"side_calls": {"suggest": "session", "journal": "low", …}
//
// An old name (fast, work, think) is read wherever a tier is named: a key
// of tiers, default_tier, a side_calls value, --tier-fast, DUN_TIER_FAST.
// LoadConfigFile renames the keys, so a save writes the new names, and
// writes a tier's legacy effort word as its decimal (TierEffortFrac).
//
// A repo's dun.json may set a tier's use text and default_tier, nothing else
// (RepoTiers): a committed file does not pick what this machine pays for.
// Precedence, field by field as in facets.go: flag (--tier-<name>) > env
// (DUN_TIER_<NAME>, "[provider/]model"; the old name's var after the new
// one's) > config. default_tier: flag (--default-tier) > env
// (DUN_DEFAULT_TIER) > the repo's > config > medium.
// A tier with no model is unconfigured: its spawns run on the child default
// (facets.child, --child-model, else the session's model), as before tiers.

// The tiers, and the side-call value for the session's own model.
const (
	TierLow     = "low"
	TierMedium  = "medium"
	TierHigh    = "high"
	TierSession = "session"
)

// TierNames are the tiers in the order they are shown.
var TierNames = []string{TierLow, TierMedium, TierHigh}

// TierAliases are the tiers' old names (before USER 2026-12-01), read
// wherever a tier is named, never written.
var TierAliases = map[string]string{"fast": TierLow, "work": TierMedium, "think": TierHigh}

// DefaultTier is the tier a spawn that names none runs on, when neither the
// repo nor the config names another.
const DefaultTier = TierMedium

// CanonTier is name as a tier: trimmed, lower case, an old name as its new
// one. A name that is no tier is returned trimmed and lower case.
func CanonTier(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if t, ok := TierAliases[n]; ok {
		return t
	}
	return n
}

// IsTier says whether name is a tier, by its name or its old name.
func IsTier(name string) bool { return slices.Contains(TierNames, CanonTier(name)) }

// oldName is tier t's old name, "" none.
func oldName(t string) string {
	for o, n := range TierAliases {
		if n == t {
			return o
		}
	}
	return ""
}

// canonTiers renames tiers' old-name keys, default_tier and side_calls
// values to the new names (LoadConfigFile), so a save writes them.
func (c *DunConfig) canonTiers() {
	c.canonTierKeys()
	// A legacy level word as a tier's effort is written as its decimal.
	for n, t := range c.Tiers {
		if f, ok := LegacyTierEffortFrac(t.Effort); ok {
			t.Effort = TierEffortString(f)
			c.Tiers[n] = t
		} else if f, ok := TierEffortFrac(t.Effort); ok {
			t.Effort = TierEffortString(f)
			c.Tiers[n] = t
		}
	}
	if IsTier(c.DefaultTier) {
		c.DefaultTier = CanonTier(c.DefaultTier)
	}
	for k, v := range c.SideCalls {
		if IsTier(v) {
			c.SideCalls[k] = CanonTier(v)
		}
	}
}

// canonTierKeys renames tiers' old-name keys. A tier set under both names
// keeps the new one's fields, the old one's filling those it leaves empty.
func (c *DunConfig) canonTierKeys() {
	for old, n := range TierAliases {
		o, ok := c.Tiers[old]
		if !ok {
			continue
		}
		t := c.Tiers[n]
		t.Provider = FirstNonEmpty(t.Provider, o.Provider)
		t.Model = FirstNonEmpty(t.Model, o.Model)
		t.Effort = FirstNonEmpty(t.Effort, o.Effort)
		t.Use = FirstNonEmpty(t.Use, o.Use)
		delete(c.Tiers, old)
		c.Tiers[n] = t
	}
}

// SetTier sets tier name's provider, model and effort in config.json (its
// use text is kept); an empty pick removes them. An old-name key is
// dropped.
func (c *DunConfig) SetTier(name string, provider, model, effort string) {
	name = CanonTier(name)
	c.canonTierKeys()
	t := c.Tiers[name]
	t.Provider, t.Model, t.Effort = provider, model, effort
	if t == (Tier{}) {
		delete(c.Tiers, name)
		if len(c.Tiers) == 0 {
			c.Tiers = nil
		}
		return
	}
	if c.Tiers == nil {
		c.Tiers = map[string]Tier{}
	}
	c.Tiers[name] = t
}

// Tier is one tier in config.json. Use is the guidance the agent tool shows
// for it; empty is DefaultTierUse.
type Tier struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Use      string `json:"use,omitempty"`
}

// DefaultTierUse is each tier's use text when no file sets one.
var DefaultTierUse = map[string]string{
	TierLow:    "mechanical work (renames, formatting, file operations, summarizing given text; no judgment)",
	TierMedium: "scoped research, code reading, single-area fixes",
	TierHigh:   "planning, tradeoffs, architecture, review",
}

// RepoTiers is what a repo's dun.json says of tiers (mcpserver.LoadTiers):
// use texts and default_tier. Ignored names each field it set that only
// config.json may set (tiers.low.model), for doctor to warn about.
type RepoTiers struct {
	Use     map[string]string
	Default string
	Ignored []string
}

// TierFlags are the tier flags given: a "[provider/]model" by tier, and
// --default-tier.
type TierFlags struct {
	Picks   map[string]string
	Default string
}

// TierPick is one tier as it is served.
type TierPick struct {
	Name            string
	Provider, Model string // Provider "" is the session's
	Effort          string // "" leaves the child default's
	Use             string
	Source          string // the layer Model came from; "" when none names one
	// Off is why the tier cannot be served (its provider is not saved).
	Off string
}

// On says the tier names a model: a spawn on it runs there, not on the
// child default.
func (t TierPick) On() bool { return t.Model != "" }

// What is the tier's model in words: "m on gw, effort low", or what an
// unconfigured tier runs on.
func (t TierPick) What() string {
	if !t.On() {
		return "the child default (no model set)"
	}
	w := t.Model
	if t.Provider != "" {
		w += " on " + t.Provider
	}
	if t.Effort != "" {
		w += ", effort " + t.Effort
	}
	if t.Off != "" {
		w += ": off (" + t.Off + ")"
	}
	return w
}

// Line is the tier in one line, as /model and dun doctor show it.
func (t TierPick) Line() string {
	l := fmt.Sprintf("%-6s %s", t.Name, t.What())
	if t.Source != "" {
		l += " · " + t.Source
	}
	return l + " — " + t.Use
}

// TierSet is every tier, resolved, and the default.
type TierSet struct {
	Tiers         []TierPick // TierNames order
	Default       string
	DefaultSource string
	// Warnings are what doctor and /model say about the files: a repo that
	// names a model, an unknown tier, a bad default_tier.
	Warnings []string
}

// Get is tier name (or its old name); false when name is no tier.
func (s TierSet) Get(name string) (TierPick, bool) {
	name = CanonTier(name)
	for _, t := range s.Tiers {
		if t.Name == name {
			return t, true
		}
	}
	return TierPick{}, false
}

// Any says some tier names a model. With none, the agent tool is as it
// was before tiers.
func (s TierSet) Any() bool {
	for _, t := range s.Tiers {
		if t.On() {
			return true
		}
	}
	return false
}

// tierEnv is the env var of tier name: DUN_TIER_LOW.
func tierEnv(name string) string { return "DUN_TIER_" + strings.ToUpper(name) }

// byTier is m's value for tier name: under the name, else its old name.
func byTier[V comparable](m map[string]V, name string) V {
	var zero V
	if v, ok := m[name]; ok && v != zero {
		return v
	}
	return m[oldName(name)]
}

// ResolveTiers is every tier as flags, env, the repo and the config give it.
func (c DunConfig) ResolveTiers(flags TierFlags, env func(string) string, repo RepoTiers) TierSet {
	if env == nil {
		env = func(string) string { return "" }
	}
	var set TierSet
	c.Tiers = maps.Clone(c.Tiers)
	c.canonTierKeys()
	for _, name := range TierNames {
		f := c.Tiers[name]
		t := TierPick{Name: name, Use: DefaultTierUse[name]}
		if u := strings.TrimSpace(f.Use); u != "" {
			t.Use = u
		}
		if u := strings.TrimSpace(byTier(repo.Use, name)); u != "" {
			t.Use = u
		}
		layers := []struct {
			src string
			p   Pick
		}{
			{SourceFlag, c.pickOf(byTier(flags.Picks, name))},
			{SourceEnv, c.pickOf(FirstNonEmpty(env(tierEnv(name)), env(tierEnv(oldName(name)))))},
			{SourceConfig, Pick{Provider: strings.TrimSpace(f.Provider), Model: strings.TrimSpace(f.Model)}},
		}
		for _, l := range layers {
			if t.Model == "" && l.p.Model != "" {
				t.Model, t.Source = l.p.Model, l.src
			}
			if t.Provider == "" && l.p.Provider != "" {
				t.Provider = l.p.Provider
			}
		}
		if t.Model != "" {
			t.Effort = strings.TrimSpace(f.Effort)
			if f, ok := TierEffortFrac(t.Effort); ok {
				t.Effort = TierEffortString(f)
			} else if t.Effort != "" && !ValidEffort(t.Effort) {
				set.Warnings = append(set.Warnings, fmt.Sprintf("tiers.%s.effort %q is not a thinking decimal (%s); ignored", name, t.Effort, TierEffortWords))
				t.Effort = ""
			}
			if t.Provider != "" {
				if _, ok := c.Named(t.Provider); !ok {
					t.Off = "no saved provider " + t.Provider
					set.Warnings = append(set.Warnings, "tier "+name+" is unavailable ("+t.Off+"): its spawns run on the child default, its side calls on the session's model")
				}
			}
		} else if f.Provider != "" || f.Effort != "" {
			set.Warnings = append(set.Warnings, "tiers."+name+" sets no model; its provider and effort are ignored")
		}
		set.Tiers = append(set.Tiers, t)
	}
	for _, n := range sortedKeys(c.Tiers) {
		if !IsTier(n) {
			set.Warnings = append(set.Warnings, "tiers."+n+" in "+ConfigPath()+" is not a tier ("+strings.Join(TierNames, ", ")+"); ignored")
		}
	}
	for _, n := range sortedKeys(repo.Use) {
		if !IsTier(n) {
			set.Warnings = append(set.Warnings, "the repo's tiers."+n+" is not a tier ("+strings.Join(TierNames, ", ")+"); ignored")
		}
	}
	for _, f := range repo.Ignored {
		set.Warnings = append(set.Warnings, "the repo's "+f+" is ignored: a repo sets only use and default_tier; models live in "+ConfigPath())
	}
	set.Default, set.DefaultSource = DefaultTier, SourceDefault
	for _, l := range []struct{ src, v, what string }{
		{SourceFlag, flags.Default, "--default-tier"},
		{SourceEnv, env("DUN_DEFAULT_TIER"), "DUN_DEFAULT_TIER"},
		{"repo", repo.Default, "the repo's default_tier"},
		{SourceConfig, c.DefaultTier, "default_tier in " + ConfigPath()},
	} {
		v := strings.TrimSpace(l.v)
		if v == "" {
			continue
		}
		if !IsTier(v) {
			set.Warnings = append(set.Warnings, fmt.Sprintf("%s %q is not a tier (%s); ignored", l.what, v, strings.Join(TierNames, ", ")))
			continue
		}
		set.Default, set.DefaultSource = CanonTier(v), l.src
		break
	}
	return set
}

// A tier's default effort (USER 2026-12-01) is the thinking decimal within
// the tier, as a string: ".0" thinking off (its model's lowest level where
// it cannot turn thinking off), ".1" its lowest level … ".9" its highest
// (the decimal of the scale N.F; harness effortscale.go maps it onto the
// model's ladder). "0.5" is read as ".5"; a save writes ".5". A provider
// level word (low, xhigh: the form before) is read as legacy, sent as that
// level; /model writes the decimal in its place (LegacyTierEffortFrac).

// TierEffortWords names the values a tier's effort takes.
const TierEffortWords = ".0 (thinking off), .1 (its model's lowest level) to .9 (its highest)"

// TierEffortFrac reads a tier's effort decimal: ".5" or "0.5" is 5.
func TierEffortFrac(s string) (int, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "0")
	if len(s) == 2 && s[0] == '.' && s[1] >= '0' && s[1] <= '9' {
		return int(s[1] - '0'), true
	}
	return 0, false
}

// TierEffortString is decimal f as written: ".5".
func TierEffortString(f int) string { return fmt.Sprintf(".%d", f) }

// LegacyTierEffortFrac is the decimal a legacy level word is written as:
// its place on the ladder low, medium, high, xhigh (none, off and lowest
// .0, off where the model can; minimal and low .1; medium .3, high .5,
// xhigh .7, max .9). false: not a level.
func LegacyTierEffortFrac(s string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "none", "off", "lowest":
		return 0, true
	case "minimal", "low":
		return 1, true
	case "medium":
		return 3, true
	case "high":
		return 5, true
	case "xhigh":
		return 7, true
	case "max":
		return 9, true
	}
	return 0, false
}

// EffortWords names the effort values config.json and the flags take.
const EffortWords = "default, none (or off), minimal, low, medium, high, xhigh, max, lowest"

// ValidEffort says whether s is an effort a tier, a facet or a flag may set:
// default, agentkit's levels (llm.ParseEffort), off (the old name of none),
// or lowest (the lowest level the model takes).
func ValidEffort(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "default", "off", "lowest":
		return true
	case "":
		return false
	}
	_, err := llm.ParseEffort(s)
	return err == nil
}

// pickOf reads a flag or env value, "[provider/]model".
func (c DunConfig) pickOf(s string) Pick {
	p, m := c.ParsePick(s)
	return Pick{Provider: p, Model: m}
}

// The side calls: dun's own automatic calls outside the conversation, by
// their noteSideCall kind. vision is not one of them: it has its facet.
var SideCallKinds = []string{
	"suggest", "fold", "remember", "rescue", "plan_summary", "journal",
	"commit", "rephrase", "rules", "learn", "repaint", "until", "review",
}

// WindowSideCalls are the side calls whose input is sized from the
// session's window: suggest, fold and remember send the session's history
// (and its prompt-cache prefix, which hits only on the model that wrote
// it); rescue sends up to half the window to recover a session that is
// over it. A smaller tier model may refuse them, so suggest and remember default to the
// session's model, and a side_calls entry that puts one on a tier is
// warned about.
var WindowSideCalls = []string{"suggest", "fold", "remember", "rescue"}

// DefaultSideCalls is the tier of each side call no side_calls entry
// names: suggest and remember (WindowSideCalls) on the session's model; fold
// and rescue on low, at its lowest thinking (USER 2026-12-01: summarizers
// run at scale 1.0; with no low model, they run on the session's, same
// effort; a tier whose window cannot hold the input falls back to the
// session's model, tierRetry); the ones that send a prompt of their own on low (learn too: skill extraction is a draft the
// user reviews, so it runs cheap), but until, which judges, and repaint on
// medium; review (/session-review: the person's, judging a whole session,
// its input bounded to half the session's window) on the session's model.
// A tier with no model is the session's model, as before tiers; a
// tier call that fails is asked once more on the session's model.
var DefaultSideCalls = map[string]string{
	"suggest":      TierSession,
	"fold":         TierLow,
	"remember":     TierSession,
	"rescue":       TierLow,
	"plan_summary": TierLow,
	"journal":      TierLow,
	"commit":       TierLow,
	"rephrase":     TierLow,
	"rules":        TierLow,
	"learn":        TierLow,
	"repaint":      TierMedium,
	"until":        TierMedium,
	"review":       TierSession,
}

// IsSideCall says whether kind is a side call.
func IsSideCall(kind string) bool {
	_, ok := DefaultSideCalls[kind]
	return ok
}

// SideCallTiers is the tier (or TierSession) of every side call: side_calls
// over DefaultSideCalls. The warnings name an entry that is ignored.
func (c DunConfig) SideCallTiers() (map[string]string, []string) {
	out := make(map[string]string, len(DefaultSideCalls))
	for k, v := range DefaultSideCalls {
		out[k] = v
	}
	var warn []string
	for _, k := range sortedKeys(c.SideCalls) {
		v := strings.TrimSpace(c.SideCalls[k])
		if IsTier(v) {
			v = CanonTier(v)
		}
		switch {
		case !IsSideCall(k):
			warn = append(warn, fmt.Sprintf("side_calls.%s is not a side call (%s); ignored", k, strings.Join(SideCallKinds, ", ")))
		case v != TierSession && !IsTier(v):
			warn = append(warn, fmt.Sprintf("side_calls.%s %q is not a tier (%s, or %s); ignored", k, v, strings.Join(TierNames, ", "), TierSession))
		default:
			out[k] = v
			if v != TierSession && v != DefaultSideCalls[k] && slices.Contains(WindowSideCalls, k) {
				warn = append(warn, fmt.Sprintf("side_calls.%s %q: %s sends up to the session's window, and runs on %s only when its model's window holds the input (else on the session's model, logged); it loses the session's prompt cache, and a refusal is asked again on the session's model", k, v, k, v))
			}
		}
	}
	return out, warn
}

// SideCallLine is one side call as doctor shows it: its tier and the model
// that runs on (a side call takes the tier's model, not its effort).
func SideCallLine(kind, tier string, set TierSet) string {
	what := "the session's model"
	if t, ok := set.Get(tier); ok && t.On() {
		what = t.Model
		if t.Provider != "" {
			what += " on " + t.Provider
		}
	} else if tier != TierSession {
		what += " (" + tier + " has no model)"
	}
	return fmt.Sprintf("%-12s %-7s %s", kind, tier, what)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The main session's effort is on the scale too (USER 2026-12-01, option
// b): N.F picks a tier and a thinking level, as a child's does. A provider
// level word saved before (effort.json's /effort level, facets.main.effort)
// is legacy: it is read as the point on the session's tier (SessionTier)
// whose decimal is the word's place on the ladder (LegacyTierEffortFrac):
// high on the medium tier is 2.5, xhigh 2.7, minimal and low 2.1, none and lowest 2.0.
// default (nothing sent) is no word to migrate: it stays default.

// MainEffortScale is legacy level word w as a point on tier: "2.7". false
// when w is no legacy level (a scale value, default, or nothing).
func MainEffortScale(w, tier string) (string, bool) {
	f, ok := LegacyTierEffortFrac(w)
	if !ok {
		return "", false
	}
	n := slices.Index(TierNames, CanonTier(tier)) + 1
	if n == 0 {
		n = slices.Index(TierNames, DefaultTier) + 1
	}
	return fmt.Sprintf("%d.%d", n, f), true
}

// SessionTier is the tier the main session is on, for the migration of a
// legacy effort word: the tier whose model is main's (model, and provider
// when both name one), else def (the default tier; "" medium).
func SessionTier(set TierSet, provider, model, def string) string {
	if model != "" {
		for _, t := range set.Tiers {
			if t.Model == model && (t.Provider == "" || provider == "" || t.Provider == provider) {
				return t.Name
			}
		}
	}
	if IsTier(def) {
		return CanonTier(def)
	}
	return DefaultTier
}

// canonMainEffort writes a legacy facets.main.effort as a scale point
// (LoadConfigFile), so a save writes the scale.
func (c *DunConfig) canonMainEffort() {
	f, ok := c.Facets[FacetMain]
	if !ok {
		return
	}
	model := FirstNonEmpty(f.Model, c.Model)
	tier := SessionTier(c.ResolveTiers(TierFlags{}, nil, RepoTiers{}), f.Provider, model, c.DefaultTier)
	if v, ok := MainEffortScale(f.Effort, tier); ok {
		f.Effort = v
		c.Facets[FacetMain] = f
	}
}
