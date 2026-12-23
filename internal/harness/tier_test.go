package harness

import (
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// tierHarness is a session whose ClientFor records what a child
// was asked for; tiers are cfg.Tiers.
func tierHarness(t *testing.T, tiers []Tier) (*Harness, *[]askedFor, *sync.Mutex) {
	t.Helper()
	var asked []askedFor
	mu := &sync.Mutex{}
	h, _ := harness(t, func(c *Config) {
		c.Tiers = tiers
		c.Providers = []string{"local"}
		c.ClientFor = func(provider, model string) (ChildClient, error) {
			mu.Lock()
			asked = append(asked, askedFor{provider, model})
			mu.Unlock()
			return ChildClient{Runner: &scriptRunner{rounds: []roundFn{textRound("done")}}, Endpoint: Endpoint{URL: "http://x.test/v1", Model: model}}, nil
		}
	})
	return h, &asked, mu
}

func runStep(t *testing.T, h *Harness, effort string, extra map[string]any) {
	t.Helper()
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "s", "effort": effort, "agent": "sub", "done_when": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	params := map[string]any{"step": "1"}
	for k, v := range extra {
		params[k] = v
	}
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", params); msg != "" {
		t.Fatalf("agent run: %q %q", out, msg)
	}
}

func askedOnce(t *testing.T, asked *[]askedFor, mu *sync.Mutex) []askedFor {
	t.Helper()
	testwait.Within(5*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(*asked) > 0
	})
	mu.Lock()
	defer mu.Unlock()
	return append([]askedFor(nil), *asked...)
}

// A low step runs on low's model; a high one on high's; 3.2 on high's too.
func TestTier_StepEffortPicksTheTier(t *testing.T) {
	parallel(t)
	for effort, want := range map[string]askedFor{"low": {"local", "small"}, "1": {"local", "small"}, "high": {"", "big-think"}, "3.2": {"", "big-think"}} {
		h, asked, mu := tierHarness(t, tierSet())
		runStep(t, h, effort, nil)
		if got := askedOnce(t, asked, mu); len(got) != 1 || got[0] != want {
			t.Errorf("%s step: ClientFor asked %v, want %v", effort, got, want)
		}
	}
}

// No tiers: the child default, as before (no model named).
func TestTier_NoTiersUnchanged(t *testing.T) {
	parallel(t)
	h, asked, mu := tierHarness(t, nil)
	runStep(t, h, "high", nil)
	// The child's report saved: whatever it asked for is asked by then (it
	// may ask nothing: askedOnce would wait out its limit for it).
	testwait.Until(t, "the child's report saved", 10*time.Second, func() bool { return h.currentPlan().Get("1").Result != "" })
	mu.Lock()
	got := append([]askedFor(nil), *asked...)
	mu.Unlock()
	for _, a := range got {
		if a.model != "" {
			t.Errorf("no tiers: a model %v was asked for", a)
		}
	}
}

// The call beats the step beats the config.
func TestTier_Precedence(t *testing.T) {
	parallel(t)
	h := &Harness{cfg: Config{Providers: []string{"local"}}}
	for _, c := range []struct {
		name                       string
		stepEffort                 string
		d                          stepDispatch
		tier, provider, model, eff string
	}{
		{"step word: its tier, its point", "low", stepDispatch{}, TierLow, "", "", "low"},
		{"medium", "medium-high", stepDispatch{}, TierMedium, "", "", "medium-high"},
		{"bare integer: the tier's default", "3", stepDispatch{}, TierHigh, "", "", ""},
		{"decimal: tier and level", "2.5", stepDispatch{}, TierMedium, "", "", "2.5"},
		{"no effort: config", "", stepDispatch{}, "", "", "", ""},
		{"call tier over step", "low", stepDispatch{tier: "high"}, TierHigh, "", "", "low"},
		{"call tier keeps the step's decimal", "1.9", stepDispatch{tier: "high"}, TierHigh, "", "", "1.9"},
		{"call effort over step, its tier too", "low", stepDispatch{effort: "high"}, TierHigh, "", "", "high"},
		{"call scale effort picks the tier", "low", stepDispatch{effort: "3.0"}, TierHigh, "", "", "3.0"},
		{"call tier over call scale", "", stepDispatch{tier: "low", effort: "3.9"}, TierLow, "", "", "3.9"},
		{"call model", "3", stepDispatch{model: "m1"}, TierHigh, "", "m1", ""},
		{"call provider/model", "3", stepDispatch{model: "local/m1"}, TierHigh, "local", "m1", ""},
		{"unknown head stays whole", "", stepDispatch{model: "org/m1"}, "", "", "org/m1", ""},
		{"all three", "low", stepDispatch{tier: "medium", model: "m", effort: "lowest"}, TierMedium, "", "m", "lowest"},
	} {
		tier, prov, model, eff := h.spawnChoice(c.stepEffort, c.d)
		if tier != c.tier || prov != c.provider || model != c.model || eff != c.eff {
			t.Errorf("%s: got %q %q %q %q, want %q %q %q %q", c.name, tier, prov, model, eff, c.tier, c.provider, c.model, c.eff)
		}
	}
}

// A bad call choice is refused before the step moves.
func TestTier_BadCallRefused(t *testing.T) {
	parallel(t)
	h, _, _ := tierHarness(t, tierSet())
	// agent: sub so the refusal under test is the call's, not the gate's.
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "s", "effort": "low", "agent": "sub", "done_when": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	for _, p := range []map[string]any{{"step": "1", "tier": "huge"}, {"step": "1", "effort": "loud"}, {"step": "1", "effort": "4.2"}, {"step": "1", "effort": "2.55"}, {"step": "1", "effort": "0.5"}, {"step": "1", "effort": "xhigh"}, {"step": "1", "effort": "minimal"}} {
		if _, msg := ctlCall(t, h, h.control.token, "agent.run", p); msg == "" {
			t.Errorf("%v: no refusal", p)
		}
	}
}
