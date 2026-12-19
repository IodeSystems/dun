package main

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// /config and /status are the engine's, so an ACP editor is offered them
// (Carl 2026-12-09).
func TestCommandList_ConfigStatus(t *testing.T) {
	want := map[string]string{"config": "reset,effort", "status": ""}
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

// The engine routes /config (reset and effort lower-cased) and /status;
// another form is answered with the usage line.
func TestRouteSlash_ConfigStatus(t *testing.T) {
	type call struct{ kind, a, b string }
	var calls []call
	r := slashRoutes{
		server:  func(a, b string) { calls = append(calls, call{"server", a, b}) },
		control: func(a, b string) { calls = append(calls, call{"control", a, b}) },
		reset:   func(clearChoice) { calls = append(calls, call{"reset", "", ""}) },
		reply:   func(m string) { calls = append(calls, call{"reply", m, ""}) },
	}
	for line, want := range map[string]call{
		"/config":                 {"control", "config", ""},
		"config":                  {"control", "config", ""},
		"/config reset Vision":    {"control", "config", "reset vision"},
		"/config effort high .5":  {"control", "config", "effort high .5"},
		"/config EFFORT low High": {"control", "config", "effort low high"},
		"/status":                 {"control", "status", ""},
		"status":                  {"control", "status", ""},
		"/config frob":            {"reply", enginecmd.ConfigUsage, ""},
		"/config reset":           {"reply", enginecmd.ConfigUsage, ""},
		"/config effort high":     {"reply", enginecmd.ConfigUsage, ""},
		"/status now":             {"reply", "usage: /status", ""},
	} {
		calls = nil
		routeSlash(line, r)
		if len(calls) != 1 || calls[0] != want {
			t.Errorf("%q: %v, want %v", line, calls, want)
		}
	}
}

// The bare /config says what the TUI's /config says: the provider, its
// address, the model, the key (set or not) and the file.
func TestConfigText(t *testing.T) {
	got := configText("gw", "http://gw:4000", "qwen3-big", true, "/home/sam/.dun/config.json")
	t.Log("\n" + got)
	for _, want := range []string{
		"model settings (this session)",
		"provider:  gw",
		"url:       http://gw:4000",
		"model:     qwen3-big",
		"key:       set",
		"saved:     /home/sam/.dun/config.json",
		"/config reset <role>",
		"`dun --setup`",
	} {
		if !strings.Contains(squash(got), squash(want)) {
			t.Errorf("missing %q", want)
		}
	}
	got = squash(configText("", "", "", false, "/x"))
	if !strings.Contains(got, "url: none — /login") || !strings.Contains(got, "model: none yet — /model") || !strings.Contains(got, "key: (none)") {
		t.Errorf("nothing set:\n%s", got)
	}
}

// /config reset and effort from an editor save through the roles window's
// writer (dunconfig.ApplyProviderOp) and say what they did.
func TestConfigControl(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	cfg := dunconfig.DunConfig{Provider: "gw", URL: "http://gw:4000", Model: "small",
		Providers: []dunconfig.ProviderConfig{{Name: "gw", URL: "http://gw:4000"}}}
	cfg.SetTier(dunconfig.TierHigh, "gw", "big", "")
	cfg.SetFacet(dunconfig.FacetEmbed, dunconfig.Facet{Provider: "gw", Model: "e5"})
	if err := dunconfig.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	oldM, oldU, oldP, oldK := engineModel, engineURL, engineProvider, engineKeySet
	engineModel, engineURL, engineProvider, engineKeySet = "small", "http://gw:4000", "gw", false
	t.Cleanup(func() { engineModel, engineURL, engineProvider, engineKeySet = oldM, oldU, oldP, oldK })

	if got := squash(configControl("")); !strings.Contains(got, "model: small") || !strings.Contains(got, "key: (none)") {
		t.Errorf("bare:\n%s", got)
	}
	for action, want := range map[string]string{
		"effort high xhigh": "config: high: effort .7 · saved",
		"effort low .5":     "config: low has no model, so an effort would be ignored — /model use low <provider>/<id> first",
		"effort high lots":  "config: a tier's effort is .0 to .9",
		"reset embed":       "config: embed reset to its default · saved",
		"reset typo":        "config: no role typo",
		"frob":              enginecmd.ConfigUsage,
	} {
		got := configControl(action)
		t.Logf("%s → %s", action, got)
		if !strings.HasPrefix(got, want) {
			t.Errorf("%q: %q, want %q", action, got, want)
		}
	}
	if got := configControl("reset embed"); !strings.Contains(got, "embed already uses its default") {
		t.Errorf("reset again: %q", got)
	}
	got := dunconfig.LoadConfig()
	if got.Tiers[dunconfig.TierHigh].Effort != ".7" || got.Facets[dunconfig.FacetEmbed].Model != "" {
		t.Errorf("saved: %+v %+v", got.Tiers, got.Facets)
	}
}

// The bare /status says what the TUI's /status says: the build, the
// workspace, the model and effort, the tools, the context, the spend, then
// each server, skill and rules file.
func TestStatusText(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	in := statusInfo{build: "v1.2.3", workspace: "/home/sam/src/greet",
		provider: "gw", url: "http://gw:4000", model: "qwen3-big",
		effort: ".5", effortWords: "think: a few steps", effortSent: "medium", effortReason: "the model's top level",
		tools: 42, toolTokens: 36000, exact: true,
		servers:      []harness.ServerState{{ID: "shell", Running: true, Tools: 5}, {ID: "rag"}, {ID: "lsp", Missing: true, Err: "no gopls"}},
		serverTokens: map[string]int{"shell": 3100},
		skills:       []harness.Skill{{Name: "deploy", Description: "ship it"}, {Name: "secret", UserOnly: true}},
		rules:        []harness.ContextPart{{Name: "AGENTS.md", Tokens: 1200}},
		window:       harness.WindowBudget{Window: 128000}, system: 40000,
		spend: &proto.Spend{Currency: "USD", Session: f(1.25), Calls: 40, CostedCalls: 38}}
	got := statusText(in)
	t.Log("\n" + got)
	for _, want := range []string{
		"build:        v1.2.3",
		"workspace:    /home/sam/src/greet",
		"model:        qwen3-big on gw",
		"effort:       .5 — think: a few steps · sent as medium: the model's top level",
		"tools:        42 (36.0k in every request)",
		"context:      40.0k tokens before you type, of 128.0k (31%)",
		"spend:        $1.2500 this session · 38 of 40 calls priced",
		"shell:        running · 5 tools · 3.1k",
		"rag:          off",
		"lsp:          not installed",
		"deploy:       ~",
		"secret:       /skill only",
		"AGENTS.md:    ~1.2k",
		"more: /model",
	} {
		if sq := func(s string) string { return strings.Join(strings.Fields(s), " ") }; !strings.Contains(sq(got), sq(want)) {
			t.Errorf("missing %q", want)
		}
	}
	// Nothing yet: said, not shown as zero.
	got = statusText(statusInfo{effort: "default"})
	for _, want := range []string{"model:       none yet — /login", "context:     not measured yet", "spend:       none yet"} {
		if !strings.Contains(got, want) {
			t.Errorf("nothing yet: missing %q in\n%s", want, got)
		}
	}
}

// squash is s with each run of spaces one space: a column's padding.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// /file reaches fileCmd with every verb it has, the path's case kept: a
// client that is not the TUI (the ACP bridge; the gateway's session
// review, which sends /file mode . read) gets what /file's status line
// offers, not the usage line.
func TestRouteSlash_File(t *testing.T) {
	type call struct{ kind, a, b string }
	var calls []call
	r := slashRoutes{
		server:  func(a, b string) { calls = append(calls, call{"server", a, b}) },
		control: func(a, b string) { calls = append(calls, call{"control", a, b}) },
		reset:   func(clearChoice) { calls = append(calls, call{"reset", "", ""}) },
		reply:   func(m string) { calls = append(calls, call{"reply", m, ""}) },
	}
	for line, want := range map[string]call{
		"/file":                           {"control", "files", ""},
		"/file add /Tmp/X.md --no-index":  {"control", "files", "add /Tmp/X.md --no-index"},
		"/file remove /Tmp/X.md":          {"control", "files", "remove /Tmp/X.md"},
		"/file mode . read":               {"control", "files", "mode . read"},
		"/file mode /Src write --project": {"control", "files", "mode /Src write --project"},
		"/file index /Src off":            {"control", "files", "index /Src off"},
		"/file off /Src":                  {"control", "files", "off /Src"},
		"/file on /Src":                   {"control", "files", "on /Src"},
		"/file unset /Src":                {"control", "files", "unset /Src"},
		"/file frob /Src":                 {"reply", "usage: " + fileUsage, ""},
		"/file mode":                      {"reply", "usage: " + fileUsage, ""},
	} {
		calls = nil
		routeSlash(line, r)
		if len(calls) != 1 || calls[0] != want {
			t.Errorf("%q: %v, want %v", line, calls, want)
		}
	}
}
