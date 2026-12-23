package harness

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
)

// Each level's knobs on a request, and the level saved for the next
// session (USER 2026-10-26: a server with thinking off by default showed
// none; dun sent nothing to ask for it).
func TestEffort(t *testing.T) {
	testHome(t)
	// dun's names to agentkit's (effortclamp.go): default is unset, off the
	// old name of none, the rest the same; a round's window budget is not
	// sent, as before.
	for level, want := range map[string]llm.Effort{
		EffortDefault: llm.EffortUnset,
		"off":         llm.EffortNone,
		EffortOff:     llm.EffortNone,
		EffortMinimal: llm.EffortMinimal,
		EffortLow:     llm.EffortLow,
		EffortMedium:  llm.EffortMedium,
		EffortHigh:    llm.EffortHigh,
		EffortXHigh:   llm.EffortXHigh,
		EffortMax:     llm.EffortMax,
	} {
		n := 9000
		o := &llm.ChatOpts{Effort: llm.EffortHigh, ReasoningBudgetTokens: &n} // a level before, cleared by the next
		efforts.Apply(o, level)
		if o.Effort != want || o.ReasoningBudgetTokens != nil {
			t.Errorf("%s: effort %q budget %v", level, o.Effort, o.ReasoningBudgetTokens)
		}
	}
	h := &Harness{}
	if h.Effort() != EffortDefault || LoadEffort() != EffortDefault {
		t.Fatal("not default before one is set")
	}
	// The main session's /effort is the scale (USER 2026-12-01): a value,
	// a named point (kept as its number), a bare integer, default.
	for in, want := range map[string]string{"2.5": "2.5", "HIGH": "3.5", "low-high": "1.9", "highest": "3.9", "2": "2", "default": EffortDefault} {
		if err := h.SetEffort(in); err != nil || h.Effort() != want || LoadEffort() != want {
			t.Errorf("set %q: %v %s %s, want %s", in, err, h.Effort(), LoadEffort(), want)
		}
	}
	// A provider level word is refused, pointing to the scale; so is a
	// value off it.
	for _, bad := range []string{"xhigh", "none", "off", "minimal", "max", "huge", "4", "2.55"} {
		if err := h.SetEffort(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	if err := h.SetEffort("xhigh"); err == nil || !strings.Contains(err.Error(), "scale") {
		t.Errorf("xhigh: %v", err)
	}
}

// A level saved before the scale reads as its point on the default tier
// (medium) until the session's start migrates it (MigrateSavedEffort);
// default stays default.
func TestSavedEffort_OldValues(t *testing.T) {
	testHome(t)
	if err := os.MkdirAll(DunHome(), 0o700); err != nil {
		t.Fatal(err)
	}
	for saved, want := range map[string]string{"off": "2.0", "none": "2.0", "lowest": "2.0", "low": "2.1", "minimal": "2.1", "medium": "2.3", "high": "2.5", "xhigh": "2.7", "max": "2.9", "default": EffortDefault, "3.5": "3.5"} {
		if err := os.WriteFile(effortFile(), []byte(`{"level":"`+saved+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, ok := SavedEffort(); !ok || got != want {
			t.Errorf("saved %q: read %q %v", saved, got, ok)
		}
	}
	// The migration writes the point on the session's tier, once.
	if err := os.WriteFile(effortFile(), []byte(`{"level":"xhigh"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if from, to, ok := MigrateSavedEffort("high"); !ok || from != "xhigh" || to != "3.7" {
		t.Errorf("migrate: %q %q %v", from, to, ok)
	}
	if got := LoadEffort(); got != "3.7" {
		t.Errorf("after: %q", got)
	}
	if _, _, ok := MigrateSavedEffort("low"); ok {
		t.Error("a scale value was migrated again")
	}
	for _, keep := range []string{"default", "2.5"} {
		if err := os.WriteFile(effortFile(), []byte(`{"level":"`+keep+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, ok := MigrateSavedEffort("low"); ok {
			t.Errorf("%s was migrated", keep)
		}
	}
}

// A value saved at .0 before .0 was off (Carl 2026-12-09) keeps its value
// and is named once; effort.json is marked so nothing is said again, and a
// value written since needs no word.
func TestZeroOffNotice(t *testing.T) {
	testHome(t)
	if err := os.MkdirAll(DunHome(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(effortFile(), []byte(`{"level":"1.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	n := ZeroOffNotice(map[string]string{"tiers.low.effort": ".0", "tiers.high.effort": ".5", "facets.main.effort": "2.1"})
	if !strings.Contains(n, "/effort 1.0, tiers.low.effort .0 ") || strings.Contains(n, "high") || strings.Contains(n, "2.1") {
		t.Errorf("notice %q", n)
	}
	if got := LoadEffort(); got != "1.0" {
		t.Errorf("value changed: %q", got)
	}
	if n := ZeroOffNotice(map[string]string{"tiers.low.effort": ".0"}); n != "" {
		t.Errorf("said again: %q", n)
	}
	// No file and nothing at .0: no word, and the mark is written.
	testHome(t)
	if n := ZeroOffNotice(map[string]string{"tiers.low.effort": ".3"}); n != "" || savedScale() != effortScaleOff {
		t.Errorf("nothing at .0: %q, scale %d", n, savedScale())
	}
	if _, saved := SavedEffort(); saved {
		t.Error("the mark reads as a saved value")
	}
}

// Main's value on its model (mainLevel): the decimal on the model's
// ladder whatever the tier; a bare integer the tier's default effort
// (tiers.<t>.effort, else its built-in; medium's sends nothing); default
// and a provider level (a child's) as they are.
func TestMainLevel(t *testing.T) {
	parallel(t)
	r := RoleResolver{Cfg: Config{Tiers: []Tier{{Name: TierHigh, Model: "big", Effort: ".9"}}}}
	p := RoleModel{} // the default ladder: low medium high xhigh
	for in, want := range map[string]string{
		"1.0": "none", "1.1": "low", "2.5": "high", "3.5": "high", "1.9": "xhigh", "2.3": "medium",
		"3": "xhigh", "1": EffortLowest, "2": EffortDefault,
		EffortDefault: EffortDefault, "high": "high", "low": "low", "xhigh": "xhigh",
	} {
		if got := r.mainLevel(p, in); got != want {
			t.Errorf("mainLevel(%q) = %q, want %q", in, got, want)
		}
	}
	// The main role: wanted is the value, sent its level on the model.
	r.MainEffort, r.MainSource = "2.7", srcEffort
	c := r.Resolve(RoleMain, RoleArg{})
	if c.Effort.Wanted != "2.7" || c.Effort.Effective != "xhigh" || c.EffortSource != srcEffort {
		t.Errorf("main role: %+v %s", c.Effort, c.EffortSource)
	}
	// A child with no effort inherits the saved value's decimal on its
	// model.
	r.Saved = "1.5"
	if c := r.Resolve(ChildRole(TierMedium), RoleArg{}); c.Effort.Effective != "high" {
		t.Errorf("child inherits: %+v", c.Effort)
	}
	// Main's model from a tier: the role says which.
	r.Cfg.MainSource = "tiers.high"
	if c := r.Resolve(RoleMain, RoleArg{}); c.Tier != TierHigh || c.ModelSource != "tiers.high" {
		t.Errorf("main on a tier: %+v", c)
	}
}

func ptr[T any](v T) *T { return &v }

// corrallm states what a request that sends no thinking settings gets
// (thinking_* beside context_length); /effort default says it, and says
// "the server decides" when the list does not (USER 2026-10-30).
func TestServerThinking_DefaultInWords(t *testing.T) {
	parallel(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"data":[{"id":"chat","context_length":86016,"thinking_default":"on","thinking_modes":["off","on"],
			"thinking_effort":"medium","thinking_budget":{"fraction_of_remaining":0.2,"min":2048,"max":8192}},
			{"id":"quiet","thinking_default":"off"},{"id":"fw","context_length":1048576}]}`))
	}))
	defer srv.Close()
	for model, want := range map[string]string{
		"chat":  "nothing sent: the server thinks at medium, up to 20% of what is left (2k–8k tokens)",
		"quiet": "nothing sent: the server does not think",
		"fw":    EffortAbout[EffortDefault],
	} {
		h := &Harness{cfg: Config{Endpoint: Endpoint{URL: srv.URL + "/v1", Model: model}}}
		h.LearnServerThinking(context.Background())
		if got := h.EffortWords(EffortDefault); got != want {
			t.Errorf("%s: %q, want %q", model, got, want)
		}
		if got := h.EffortWords(EffortHigh); got != EffortAbout[EffortHigh] {
			t.Errorf("%s: high is %q", model, got)
		}
	}
}

// Main on a tier's model, /effort naming another tier: that tier's model
// is the move; a tier with no model or off keeps this one, with the reason;
// the same tier, or main's own model, moves nothing.
func TestMainTierMove(t *testing.T) {
	parallel(t)
	cfg := Config{
		Endpoint:   Endpoint{Model: "mid"},
		MainSource: "tiers.medium",
		Tiers: []Tier{
			{Name: TierLow, Model: "small"},
			{Name: TierMedium, Model: "mid"},
			{Name: TierHigh, Model: "big", Off: "not logged in"},
		},
	}
	h := &Harness{cfg: cfg}
	if to, m, keep := h.MainTierMove("1.5"); to != TierLow || m != "small" || keep != "" {
		t.Errorf("low: %q %q %q", to, m, keep)
	}
	if to, m, keep := h.MainTierMove("2.9"); to != "" || m != "" || keep != "" {
		t.Errorf("same tier: %q %q %q", to, m, keep)
	}
	if to, m, keep := h.MainTierMove("3.5"); to != "" || m != "" || !strings.Contains(keep, "staying on tier medium's mid") {
		t.Errorf("off tier: %q %q %q", to, m, keep)
	}
	cfg.Tiers = cfg.Tiers[:2]
	h = &Harness{cfg: cfg}
	if _, m, keep := h.MainTierMove("3"); m != "" || keep == "" {
		t.Errorf("no model: %q %q", m, keep)
	}
	cfg.MainSource = "flag"
	h = &Harness{cfg: cfg}
	if to, m, keep := h.MainTierMove("1.5"); to != "" || m != "" || keep != "" {
		t.Errorf("own model: %q %q %q", to, m, keep)
	}
}
