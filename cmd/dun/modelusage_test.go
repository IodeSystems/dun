package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// /model and /usage are the engine's, so an ACP editor is offered them
// (Carl 2026-12-09).
func TestCommandList_ModelUsage(t *testing.T) {
	want := map[string]string{
		"model": "use,caps,probe",
		"usage": "spend,spend budget,spend reconcile,spend login,repairs,perf",
	}
	for _, c := range enginecmd.CommandList(nil, "").Items {
		w, ok := want[c.Name]
		if !ok {
			continue
		}
		var vals []string
		for _, ch := range c.Choices {
			vals = append(vals, ch.Value)
		}
		if strings.Join(vals, ",") != w || c.Help == "" {
			t.Errorf("/%s: choices %v", c.Name, vals)
		}
		delete(want, c.Name)
	}
	for n := range want {
		t.Errorf("/%s is not in the engine's command list", n)
	}
}

// The engine routes /model (the line as typed: an id keeps its case) and
// /usage (spend with an action to the spend control; the rest to usage).
func TestRouteSlash_ModelUsage(t *testing.T) {
	type call struct{ kind, a, b string }
	var calls []call
	r := slashRoutes{
		server:  func(a, b string) { calls = append(calls, call{"server", a, b}) },
		control: func(a, b string) { calls = append(calls, call{"control", a, b}) },
		reset:   func(clearChoice) { calls = append(calls, call{"reset", "", ""}) },
		reply:   func(m string) { calls = append(calls, call{"reply", m, ""}) },
	}
	for line, want := range map[string]call{
		"/model":                        {"control", "model", ""},
		"/model caps":                   {"control", "model", "caps"},
		"model probe embed":             {"control", "model", "probe embed"},
		"/model gw Qwen3-Big --session": {"control", "model", "gw Qwen3-Big --session"},
		"/model use high gw/Big":        {"control", "model", "use high gw/Big"},
		"/usage":                        {"control", "usage", ""},
		"/usage spend":                  {"control", "usage", "spend"},
		"/usage Repairs":                {"control", "usage", "repairs"},
		"usage perf":                    {"control", "usage", "perf"},
		"/usage spend budget 50":        {"control", "spend", "budget 50"},
		"/usage spend BUDGET off":       {"control", "spend", "budget off"},
		"/usage spend reconcile 12.40":  {"control", "spend", "reconcile 12.40"},
		"/usage spend login":            {"control", "spend", "login"},
	} {
		calls = nil
		routeSlash(line, r)
		if len(calls) != 1 || calls[0] != want {
			t.Errorf("%q: %v, want %v", line, calls, want)
		}
	}
	calls = nil
	routeSlash("usage frob", r)
	if len(calls) != 1 || calls[0].kind != "reply" || !strings.HasPrefix(calls[0].a, "usage: /usage") {
		t.Errorf("usage frob: %v", calls)
	}
}

// The bare /model's text says what the TUI's roles window says: every
// role's model and where it came from, and what each request runs on now.
func TestModelText(t *testing.T) {
	run := dunconfig.Resolved{Facet: dunconfig.FacetMain, Provider: "gw", URL: "http://gw:4000", Model: "qwen3-big", Source: dunconfig.SourceFlag}
	saved := dunconfig.Resolved{Facet: dunconfig.FacetMain, Provider: "gw", URL: "http://gw:4000", Model: "qwen3-small", Source: dunconfig.SourceConfig}
	tiers := dunconfig.TierSet{Tiers: []dunconfig.TierPick{
		{Name: dunconfig.TierLow, Model: "tiny", Provider: "gw", Source: "tiers.low"},
		{Name: dunconfig.TierHigh, Model: "huge", Provider: "far", Effort: ".7", Source: "tiers.high"}}}
	resolved := []dunconfig.Resolved{
		{Facet: dunconfig.FacetVision, Provider: "gw", Model: "vl", Source: dunconfig.SourceConfig},
		{Facet: dunconfig.FacetEmbed, Source: dunconfig.SourceDefault},
	}
	roles := []harness.RoleChoice{{Role: "main", ModelSource: "flag", Effort: harness.EffortChoice{Wanted: "high", Effective: "high"}, EffortSource: "effort.json"}}
	got := modelText(run, saved, tiers, resolved, roles)
	t.Log("\n" + got)
	for _, want := range []string{
		"main      qwen3-big on gw · flag",
		"this session only; the saved default is qwen3-small on gw",
		"high      huge on far, effort .7 · tiers.high",
		"medium    the child default (no model set) · default",
		"low       tiny on gw · tiers.low",
		"vision    vl on gw · config",
		"embed     off · default",
		"main         qwen3-big",
		"change: /model <provider> <name> [--session]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
	// Main on the saved default: its source is the config's, no note.
	got = modelText(saved, saved, tiers, nil, nil)
	if !strings.Contains(got, "main      qwen3-small on gw · config") || strings.Contains(got, "this session only") {
		t.Errorf("saved:\n%s", got)
	}
}

// /model's forms that set a model, from an editor: saved through the
// TUI's writer (dunconfig.ApplyProviderOp), and a switch of main is a
// MoveRequest dund restarts the engine on.
func TestModelSet(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	cfg := dunconfig.DunConfig{Provider: "gw", URL: "http://gw:4000", Model: "small",
		Providers: []dunconfig.ProviderConfig{{Name: "gw", URL: "http://gw:4000"}, {Name: "far", URL: "https://far"}}}
	if err := dunconfig.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	oldM, oldU, oldP := engineModel, engineURL, engineProvider
	engineModel, engineURL, engineProvider = "small", "http://gw:4000", "gw"
	t.Cleanup(func() { engineModel, engineURL, engineProvider = oldM, oldU, oldP })
	ctx := context.Background()

	msg, mv := modelControl(ctx, nil, "far Big-One --session")
	if mv == nil || mv.URL != "https://far" || mv.Model != "Big-One" || !strings.Contains(msg, "this session only") {
		t.Fatalf("--session: %q %+v", msg, mv)
	}
	if c := dunconfig.LoadConfig(); c.Model != "small" {
		t.Fatalf("--session saved: %q", c.Model)
	}
	msg, mv = modelControl(ctx, nil, "big")
	if mv == nil || mv.URL != "http://gw:4000" || mv.Model != "big" || !strings.Contains(msg, "saved as default") {
		t.Fatalf("bare name: %q %+v", msg, mv)
	}
	if c := dunconfig.LoadConfig(); c.Model != "big" || c.Facets[dunconfig.FacetMain].Provider != "gw" {
		t.Fatalf("saved: %+v", c)
	}
	msg, mv = modelControl(ctx, nil, "use far/huge")
	if mv == nil || mv.URL != "https://far" || mv.Model != "huge" {
		t.Fatalf("use main: %q %+v", msg, mv)
	}
	msg, mv = modelControl(ctx, nil, "use embed far/e5")
	if mv != nil || !strings.Contains(msg, "embed: e5 on far") {
		t.Fatalf("use embed: %q %+v", msg, mv)
	}
	if f := dunconfig.LoadConfig().Facets[dunconfig.FacetEmbed]; f.Model != "e5" || f.Provider != "far" {
		t.Fatalf("embed: %+v", f)
	}
	if msg, mv = modelControl(ctx, nil, "use high gw/big --session"); mv != nil || !strings.Contains(msg, "only main has a session-only pick") {
		t.Fatalf("tier --session: %q", msg)
	}
	if msg, mv = modelControl(ctx, nil, "use high gw/big"); mv != nil || !strings.Contains(msg, "high: big on gw") {
		t.Fatalf("tier: %q", msg)
	}
	if msg, _ = modelControl(ctx, nil, "nope big"); !strings.Contains(msg, "not logged in to nope") {
		t.Fatalf("unknown provider: %q", msg)
	}
	// The model it runs already: said, no restart.
	if msg, mv = modelControl(ctx, nil, "gw small --session"); mv != nil || !strings.Contains(msg, "already using small") {
		t.Fatalf("same: %q %+v", msg, mv)
	}
}

// The bare /usage's text says what the TUI's Usage tab says: the session's
// tokens, side calls, cache, cost and limits, and the month's spend.
func TestUsageView(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	f := func(v float64) *float64 { return &v }
	i := func(v int64) *int64 { return &v }
	sp := &proto.Spend{Currency: "USD", Session: f(1.2345), SessionToday: f(0.5), Calls: 40, CostedCalls: 38, LastTurn: f(0.04),
		Key:    &proto.KeyBudget{Spend: 12.5, Limit: f(50), Remaining: f(37.5), ResetAt: "2027-01-01T00:00:00Z"},
		Limits: []proto.RateLimit{{Name: "requests", Limit: i(1000), Remaining: i(990), ResetAt: "2026-12-09T12:01:00Z"}}}
	side := map[string]map[string]any{"suggest": {"calls": 3, "processed": 900, "cached": 600, "generated": 30, "cost": 0.002, "cur": "USD", "cost_calls": 3}}
	cache := map[string]any{"rounds": 14, "hit_pct": 82.0, "cached": 820000, "processed": 1000000, "builds": 14, "append_only": 12}
	got := usageText(agent.TokenUsage{Total: 1052000, Active: 61000, Cached: 820000, Processed: 1000000, Generated: 52000, Turns: 7},
		side, cache, sp, "$41.20 billed since Dec 1 (org-wide, usually within 5 minutes) · $58.80 left of your $100.00 budget", now)
	t.Log("\n" + got)
	for _, want := range []string{
		"processed:      1,000,000",
		"active:         61,000 (the last turn's window)",
		"turns:          7",
		"suggest:        3 calls · 900 proc / 600 cached / 30 gen · $0.0020",
		"rounds:         14 · 82% hit",
		"session spend:  $1.2345 · 38 of 40 calls priced",
		"last turn:      $0.0400",
		"key budget:     $12.5000 of $50.0000 · $37.5000 left · resets 2027-01-01 00:00 UTC",
		"requests left:  990 of 1,000 · resets in 1m0s",
		"$58.80 left of your $100.00 budget",
		"more: /usage spend",
	} {
		if sq := func(s string) string { return strings.Join(strings.Fields(s), " ") }; !strings.Contains(sq(got), sq(want)) {
			t.Errorf("missing %q", want)
		}
	}
	// Nothing reported yet: said, not shown as zero.
	got = usageText(agent.TokenUsage{}, nil, nil, nil, "~$0.00 est this month", now)
	if !strings.Contains(got, "not reported (0 calls, none priced)") || !strings.Contains(got, "key budget:    not reported") {
		t.Errorf("nothing yet:\n%s", got)
	}
}

// repairs and perf answer with the ledger's text; an unknown action, the
// usage line.
func TestUsageControlLedger(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ctx := context.Background()
	if got := usageControl(ctx, nil, "repairs"); !strings.Contains(got, "dun --usage --repairs") {
		t.Errorf("repairs: %q", got)
	}
	if got := usageControl(ctx, nil, "perf"); !strings.Contains(got, "round latency by model") || !strings.Contains(got, "/usage perf in the TUI") {
		t.Errorf("perf: %q", got)
	}
	if got := usageControl(ctx, nil, "frob"); !strings.HasPrefix(got, "usage: /usage") {
		t.Errorf("frob: %q", got)
	}
}
