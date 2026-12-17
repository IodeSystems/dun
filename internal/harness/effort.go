package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
)

// Effort: how much the model thinks before it answers, set with /effort
// (USER 2026-10-26). dun used to send nothing, so the server's default
// decided; a server launched with thinking off showed no thinking at all.
// A level asks for it on every request: agentkit's ChatOpts.Effort (since
// v0.35.0), which writes each dialect's fields and clamps the level to the
// capability record (effortclamp.go):
//
//	default        nothing sent: the server's default (what dun did before;
//	               an OpenRouter model may then think and send none of it back)
//	none           thinking off; off, the old name, is read as it
//	minimal … max  agentkit's levels, lowest first (llm.Efforts)
//
// The levels are provider levels: what a request sends. The main
// session's /effort is on the scale (below, SetEffort) and maps onto them.
// The value is saved in $DUN_HOME/effort.json and is every session's.
const (
	EffortDefault = "default"
	EffortOff     = "none" // thinking off; "off" is read as it (NormalizeEffort)
	EffortMinimal = "minimal"
	EffortLow     = "low"
	EffortMedium  = "medium"
	EffortHigh    = "high"
	EffortXHigh   = "xhigh"
	EffortMax     = "max"
)

// effortAlias is off, the name dun saved before agentkit's scale.
const effortAlias = "off"

// EffortLevels are the levels, in the order a picker shows them: default,
// then agentkit's.
var EffortLevels = func() []string {
	out := []string{EffortDefault}
	for _, e := range llm.Efforts {
		out = append(out, string(e))
	}
	return out
}()

// EffortAbout is each level in words, for a picker.
var EffortAbout = func() map[string]string {
	out := map[string]string{EffortDefault: "the server decides (nothing sent)"}
	for _, e := range llm.Efforts {
		out[string(e)] = llm.EffortAbout[e]
	}
	out[EffortOff] = "no thinking: fastest"
	return out
}()

// NormalizeEffort is l as a level: trimmed, lower case, off read as none.
// lowest (a role intent, effortclamp.go) is taken too: the flags, the
// config and the agent tool offer it. False when it is neither.
func NormalizeEffort(l string) (string, bool) {
	l = strings.ToLower(strings.TrimSpace(l))
	if l == effortAlias {
		l = EffortOff
	}
	return l, validEffort(l) || l == EffortLowest
}

// loadedEffort is a child's effort as its sidecar kept it (agentRecord),
// normalized: an older sidecar's off is none, so the child's rounds and its
// /effort none note see it. A value that is no level is the saved level
// (""), logged.
func loadedEffort(l string) string {
	if l == "" {
		return ""
	}
	n, ok := NormalizeEffort(l)
	if !ok {
		log.Printf("dun: a sub-agent's saved effort %q is no level (%s); it resumes on the saved /effort level", l, EffortChoices)
		return ""
	}
	return n
}

// EffortChoices names what NormalizeEffort takes, for an error.
var EffortChoices = strings.Join(EffortLevels, ", ") + ", lowest (off is none)"

// effortFile is where the level is kept.
func effortFile() string { return filepath.Join(DunHome(), "effort.json") }

// The main session's effort is on the scale (USER 2026-12-01, option b;
// effortscale.go): N.F picks a tier and a thinking level, as a child's
// does, kept as the scale writes it ("2.5", "2"; CanonMainEffort), or
// default (nothing sent). effort.json and facets.main hold that value; a
// provider level word saved before is migrated (MigrateSavedEffort).

// LoadEffort is the saved value; default when none is saved.
func LoadEffort() string {
	l, _ := SavedEffort()
	return l
}

// SavedEffort is the saved value, and whether one is saved (else default):
// facets.main's effort applies only when /effort has saved none. A legacy
// level word not yet migrated (MigrateSavedEffort, at the session's start)
// reads as its point on the default tier: low, medium and high too, as
// provider levels (a value SetEffort saves is a number).
func SavedEffort() (string, bool) {
	raw, ok := savedEffortRaw()
	if !ok {
		return EffortDefault, false
	}
	if v, ok := dunconfig.MainEffortScale(raw, dunconfig.DefaultTier); ok {
		return v, true
	}
	if v, err := CanonMainEffort(raw); err == nil {
		return v, true
	}
	return EffortDefault, false
}

// savedEffortRaw is effort.json's level as written.
func savedEffortRaw() (string, bool) {
	var f struct {
		Level string `json:"level"`
	}
	b, err := os.ReadFile(effortFile())
	if err != nil || json.Unmarshal(b, &f) != nil || strings.TrimSpace(f.Level) == "" {
		return "", false
	}
	return strings.TrimSpace(f.Level), true
}

// MigrateSavedEffort rewrites a legacy level word in effort.json as its
// point on tier (the session's: dunconfig.SessionTier): xhigh on medium is
// 2.7. It returns the word and the point when it rewrote one. Kept
// 2026-12-17: every release since 2026-12-01 runs it at session start, so a
// supported dun's file is numbers already; it goes with the next change to
// effort.json's form.
func MigrateSavedEffort(tier string) (from, to string, ok bool) {
	raw, saved := savedEffortRaw()
	if !saved {
		return "", "", false
	}
	// A level word, low, medium and high too: the file holds the scale as
	// numbers (SetEffort), so a word in it is from before.
	to, ok = dunconfig.MainEffortScale(raw, tier)
	if !ok {
		return "", "", false
	}
	if writeEffort(to) != nil {
		return "", "", false
	}
	return raw, to, true
}

// effortScaleOff is effort.json's scale version since .0 is thinking off
// (Carl 2026-12-09). A file without it was written when .0 was the lowest
// thinking level.
const effortScaleOff = 2

// savedScale is effort.json's scale version, 0 for none.
func savedScale() int {
	var f struct {
		Scale int `json:"scale"`
	}
	b, err := os.ReadFile(effortFile())
	if err != nil || json.Unmarshal(b, &f) != nil {
		return 0
	}
	return f.Scale
}

// ZeroOffNotice says, once per $DUN_HOME, which values saved before .0 was
// thinking off are at .0: effort.json's, and config's (name to value:
// facets.main.effort "1.0", tiers.low.effort ".0"). Each keeps its value,
// which now turns thinking off where the model can. It marks effort.json
// (scale 2), so it says nothing again. "" when none is at .0.
func ZeroOffNotice(config map[string]string) string {
	if savedScale() >= effortScaleOff {
		return ""
	}
	raw, _ := savedEffortRaw()
	var at []string
	if atZero(raw) {
		at = append(at, "/effort "+raw)
	}
	names := make([]string, 0, len(config))
	for k := range config {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		if atZero(config[k]) {
			at = append(at, k+" "+strings.TrimSpace(config[k]))
		}
	}
	if writeEffort(raw) != nil || len(at) == 0 {
		return ""
	}
	return "dun: effort .0 is thinking off now, where the model can turn it off (it was the lowest thinking level; .1 is that now): " +
		strings.Join(at, ", ") + " (docs/sessions.md \"The main session's effort\")"
}

// atZero says whether v is a scale value (2.0) or a tier's decimal (.0)
// at .0.
func atZero(v string) bool {
	if f, ok := dunconfig.TierEffortFrac(v); ok {
		return f == 0
	}
	if !isScaleValue(v) {
		return false
	}
	_, frac, _ := parseScale(v)
	return frac == 0
}

// writeEffort saves v as effort.json's level, at the scale's version.
func writeEffort(v string) error {
	b, _ := json.Marshal(struct {
		Level string `json:"level"`
		Scale int    `json:"scale"`
	}{v, effortScaleOff})
	if err := os.MkdirAll(DunHome(), 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomic(effortFile(), append(b, '\n'), 0o600)
}

// MainEffortWords names what /effort takes.
const MainEffortWords = "default (nothing sent), or the scale: " + planfile.EffortScaleWords

// CanonMainEffort is v as the main session keeps it: default, or the
// scale as it writes it ("medium" is "2.5"). A provider level word (xhigh,
// none) is refused, pointing to the scale, as for a child.
func CanonMainEffort(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" || v == EffortDefault {
		return EffortDefault, nil
	}
	if err := checkScale(v); err != nil {
		return "", fmt.Errorf("%w; or default (nothing sent)", err)
	}
	return planfile.CanonEffort(v)
}

// SetEffort sets the main session's effort (a scale value, a named point,
// or default) for this harness's next request and saves it.
func (h *Harness) SetEffort(v string) error {
	v, err := CanonMainEffort(v)
	if err != nil {
		return err
	}
	if err := writeEffort(v); err != nil {
		return err
	}
	h.effort.Store(v)
	h.effortSrc.Store(srcEffort)
	h.effortHere.Store(true)
	h.writeHarnessInfo()
	h.effortNote(v, effortFromUser, "")
	return nil
}

// EffortPick is one row of the /effort picker: a value and what it does on
// this session (its tier, and the level it sends to the session's model).
type EffortPick struct {
	Level, About, Unavailable string
}

// EffortPicker is the /effort picker's rows: default, then the named
// points (planfile.MainPoints), each with the level it sends now.
func (h *Harness) EffortPicker() []EffortPick {
	out := []EffortPick{{Level: EffortDefault, About: h.EffortWords(EffortDefault)}}
	for _, p := range planfile.MainPoints {
		out = append(out, EffortPick{Level: p.Value, About: p.Name + ": " + h.EffortWords(p.Value)})
	}
	return out
}

// EffortSent is what the session's rounds send for the value in force, on
// its model now, and why it differs from the level the value names (the
// main role's clamp).
func (h *Harness) EffortSent() (effective, reason string) {
	p := h.sessionRoleModel()
	c := efforts.Clamp(p, h.resolver(context.Background()).mainLevel(p, h.Effort()))
	return c.Effective, c.Reason
}

// Effort is the value in force: a scale value, default, or (a child
// spawned with one) a provider level.
func (h *Harness) Effort() string {
	if l, ok := h.effort.Load().(string); ok && l != "" {
		return l
	}
	return EffortDefault
}

// ServerThinking is what the model list says the session's model does when
// a request sends no thinking settings: corrallm's thinking_* fields beside
// context_length (USER 2026-10-30: report the default effort). Each is
// absent when the server does not know; Default "" is "not stated".
type ServerThinking struct {
	Default string   `json:"thinking_default"` // on | off
	Modes   []string `json:"thinking_modes"`
	Effort  string   `json:"thinking_effort"`
	// Budget applies to a thinking request that sends no budget.
	Budget *struct {
		Fraction float64 `json:"fraction_of_remaining"`
		Min      int     `json:"min"`
		Max      int     `json:"max"`
	} `json:"thinking_budget"`
}

// listedThinking is e's model's entry's thinking fields in /models.
func listedThinking(ctx context.Context, e Endpoint) (ServerThinking, bool) {
	if e.URL == "" || e.Model == "" {
		return ServerThinking{}, false
	}
	var models struct {
		Data []struct {
			ID string `json:"id"`
			ServerThinking
		} `json:"data"`
	}
	if !getModels(ctx, e, &models) {
		return ServerThinking{}, false
	}
	for _, m := range models.Data {
		if m.ID == e.Model {
			t := m.ServerThinking
			return t, t.Default != "" || t.Effort != "" || t.Budget != nil
		}
	}
	return ServerThinking{}, false
}

// LearnServerThinking asks the model list what the default effort does;
// it reports whether the server said. Off the turn path: one GET.
func (h *Harness) LearnServerThinking(ctx context.Context) bool {
	cctx, cancel := context.WithTimeout(ctx, contextWindowTimeout)
	defer cancel()
	t, ok := listedThinking(cctx, h.cfg.Endpoint)
	if ok {
		h.thinking.Store(&t)
		h.declareThinkingOnly(t)
	}
	return ok
}

// EffortWords is level in words; for default, what the server does when
// its model list says (else EffortAbout's "the server decides").
func (h *Harness) EffortWords(level string) string {
	if t := h.thinking.Load(); level == EffortDefault && t != nil {
		return t.words()
	}
	if isScaleValue(level) {
		return h.scaleWords(level)
	}
	return EffortAbout[level]
}

// words is the server's default, e.g. "nothing sent: the server thinks at
// medium, up to 20% of what is left (2k–8k tokens)".
func (t ServerThinking) words() string {
	switch t.Default {
	case "off":
		return "nothing sent: the server does not think"
	case "":
		return EffortAbout[EffortDefault]
	}
	w := "nothing sent: the server thinks"
	if t.Effort != "" {
		w += " at " + t.Effort
	}
	if b := t.Budget; b != nil && b.Fraction > 0 {
		w += fmt.Sprintf(", up to %d%% of what is left", int(b.Fraction*100+0.5))
		if b.Min > 0 && b.Max > 0 {
			w += fmt.Sprintf(" (%s–%s tokens)", tokK(b.Min), tokK(b.Max))
		}
	}
	return w
}

// tokK is a token count the way the levels say it: 2048 is "2k".
func tokK(n int) string {
	if n >= 1024 && n%1024 == 0 {
		return fmt.Sprintf("%dk", n/1024)
	}
	return fmt.Sprint(n)
}

func validEffort(l string) bool {
	for _, x := range EffortLevels {
		if x == l {
			return true
		}
	}
	return false
}
