package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// /model for a client with no window (an ACP editor, dun-acp): bare,
// the TUI's roles window (internal/tui/roles.go) as one reply's text; the
// typed forms that set a model, as the TUI's /model takes them (tui
// model.go modelSlash). The save is dunconfig.ApplyProviderOp, the TUI's
// too; a switch of main is a MoveRequest with the model, which dund
// carries out at the engine's next idle as it does SwitchModel (Carl
// 2026-12-09). An editor's model select (internal/acp/config.go) is the
// session-only switch, SwitchModel; it follows the settings either one
// leaves.

// engineMainSource is where main's model came from at this engine's start
// (a flag, the environment, the config, a tier), for the bare /model.
var engineMainSource string

// modelControl answers the engine's "model" control: bare, every role's
// model; caps and probe, capscmd.go; the rest sets a model. A switch of
// main comes back as the MoveRequest to emit after the answer.
func modelControl(ctx context.Context, h *harness.Harness, action string) (string, *proto.MoveRequest) {
	f := strings.Fields(action)
	persist := !slices.Contains(f, "--session")
	f = slices.DeleteFunc(f, func(a string) bool { return a == "--session" })
	low := strings.ToLower(strings.Join(f, " "))
	switch {
	case len(f) == 0:
		return modelView(h), nil
	case low == "caps" || low == "probe",
		len(f) == 2 && strings.EqualFold(f[0], "probe") && dunconfig.IsFacet(strings.ToLower(f[1])):
		return capsControl(ctx, low), nil
	case len(f) >= 1 && (strings.EqualFold(f[0], "bless") || strings.EqualFold(f[0], "unbless")):
		return blessControl(f), nil
	}
	return modelSet(dunconfig.LoadConfig(), f, persist)
}

// blessControl is /model bless <provider>[/<model-id>] and /model unbless
// …: the person's blessing for zero data retention (docs/dun-acp.md "The
// data policy"), through the one writer the TUI and the gateway use. A
// slash command is the person's (typed in a client); the models event
// after it carries the marks.
func blessControl(f []string) string {
	if len(f) != 2 {
		return "usage: /model bless <provider>[/<model-id>] · /model unbless <provider>[/<model-id>]"
	}
	provider, model, _ := strings.Cut(f[1], "/")
	op := dunconfig.ProviderOp{Op: strings.ToLower(f[0]), Name: provider, Model: model}
	providersMu.Lock()
	defer providersMu.Unlock()
	msg, err := dunconfig.ApplyProviderOp(op)
	if err != nil {
		return "model: " + err.Error()
	}
	return msg
}

const modelUsage = "usage: /model [provider] <name> [--session] | use [<role>] <provider>/<id> [--session] | caps | probe [role] | bless|unbless <provider>[/<id>]"

// isTier says whether name is a tier by its new name, as the TUI's roles
// window takes it.
func isTier(name string) bool { return slices.Contains(dunconfig.TierNames, name) }

// modelSet is /model's forms that set a model (the TUI's modelSlash):
//
//	<name>                    main to that model on the session's provider
//	<provider> <name>         main to that model on that provider
//	use <provider> <id>       the same, by id
//	use [<role>] <provider>/<id>   a role's model (main when none is named)
//
// Saved as the default; --session (main only) keeps it to this session.
func modelSet(cfg dunconfig.DunConfig, f []string, persist bool) (string, *proto.MoveRequest) {
	use := len(f) > 0 && strings.EqualFold(f[0], "use")
	switch {
	case use && len(f) == 3 && (dunconfig.IsFacet(strings.ToLower(f[1])) || isTier(strings.ToLower(f[1]))):
		return setRoleModel(cfg, strings.ToLower(f[1]), f[2], persist)
	case use && len(f) == 2:
		return setRoleModel(cfg, dunconfig.FacetMain, f[1], persist)
	case use:
		if len(f) != 3 {
			return modelUsage, nil
		}
		p, ok := cfg.Named(f[1])
		if !ok {
			return "model: not logged in to " + f[1] + " — /login " + f[1], nil
		}
		return switchMain(p, f[2], persist)
	case len(f) == 2:
		p, ok := runningProvider(cfg, f[0])
		if !ok {
			return "model: not logged in to " + f[0] + " — /login " + f[0], nil
		}
		return switchMain(p, f[1], persist)
	case len(f) == 1:
		if engineURL == "" {
			return "model: " + dunconfig.ErrNoLogin.Error(), nil
		}
		p, _ := runningProvider(cfg, "")
		return switchMain(p, f[0], persist)
	}
	return modelUsage, nil
}

// runningProvider is the provider called name, or this engine's when name
// is "" or its name: a saved one, else the address it was started on (a
// flag or the environment), under its host name.
func runningProvider(cfg dunconfig.DunConfig, name string) (dunconfig.ProviderConfig, bool) {
	if name != "" {
		if p, ok := cfg.Named(name); ok {
			return p, true
		}
	}
	if p, ok := cfg.ProviderAt(engineURL); ok && (name == "" || name == p.Name) {
		return p, true
	}
	run := dunconfig.ProviderConfig{Name: dunconfig.FirstNonEmpty(engineProvider, dunconfig.HostName(engineURL)), URL: engineURL, Key: modelFlags[dunconfig.FacetMain].Key}
	if engineURL == "" || (name != "" && name != run.Name) {
		return dunconfig.ProviderConfig{}, false
	}
	return run, true
}

// setRoleModel is use [<role>] <provider>/<id>: main switches the session
// (switchMain); another role, or a tier, is saved and used by what starts
// next.
func setRoleModel(cfg dunconfig.DunConfig, role, pick string, persist bool) (string, *proto.MoveRequest) {
	provider, model := cfg.ParsePick(pick)
	if model == "" || strings.ContainsAny(model, " \t") {
		return "model: a model id is one word: /model use " + role + " <provider>/<model-id>", nil
	}
	if role == dunconfig.FacetMain {
		if provider == "" {
			return "model: no saved provider in " + pick + " — /model use <provider>/<model-id>; /provider lists them", nil
		}
		p, _ := cfg.Named(provider)
		return switchMain(p, model, persist)
	}
	if !persist {
		return "model: only main has a session-only pick: /model use " + role + " " + pick + " saves it", nil
	}
	msg, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "use", Name: provider, Model: model, Facet: role})
	if err != nil {
		return "model: " + err.Error(), nil
	}
	return "model: " + msg + " · saved (new sessions; the retrieval roles after dund restarts)", nil
}

// switchMain switches the session's model to model on p: saved as the
// default first unless only for this session, then a MoveRequest that has
// dund restart the engine on it, on this conversation, at its next idle.
func switchMain(p dunconfig.ProviderConfig, model string, persist bool) (string, *proto.MoveRequest) {
	if model == "" || strings.ContainsAny(model, " \t") {
		return "model: a model id is one word", nil
	}
	scope := " · this session only"
	if persist {
		if _, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "use", Name: p.Name, URL: p.URL, Key: p.Key, Model: model}); err != nil {
			return "model: " + err.Error(), nil
		}
		scope = " · saved as default"
	}
	if model == engineModel && strings.TrimRight(p.URL, "/") == strings.TrimRight(engineURL, "/") {
		return "model: already using " + model + " on " + p.Name + scope, nil
	}
	return "model: using " + model + " on " + p.Name + scope + " · the engine restarts on it, on this conversation, once nothing is running",
		&proto.MoveRequest{Why: "/model: switching main to " + model + " on " + p.Name, URL: p.URL, Model: model}
}

// modelView is the bare /model's reply.
func modelView(h *harness.Harness) string {
	cfg := dunconfig.LoadConfig()
	var roles []harness.RoleChoice
	if h != nil {
		roles = h.Roles()
	}
	run := dunconfig.Resolved{Facet: dunconfig.FacetMain, Provider: engineProvider, URL: engineURL, Model: engineModel,
		Source: dunconfig.FirstNonEmpty(engineMainSource, dunconfig.SourceDefault)}
	if run.Provider == "" && run.URL != "" {
		run.Provider = dunconfig.HostName(run.URL)
	}
	saved := cfg.Resolve(dunconfig.FacetMain, nil, os.Getenv)
	return modelText(run, saved, engineTiers, cfg.ResolveAll(modelFlags, os.Getenv), roles)
}

// modelText renders the reply: every role (the TUI's roleOrder) and where
// its model came from, then what each request runs on now. Separate from
// the engine's state for its test.
func modelText(run, saved dunconfig.Resolved, tiers dunconfig.TierSet, resolved []dunconfig.Resolved, roles []harness.RoleChoice) string {
	var b strings.Builder
	b.WriteString("models by role")
	if saved.Model == run.Model && strings.TrimRight(saved.URL, "/") == strings.TrimRight(run.URL, "/") {
		run.Source = saved.Source
	}
	b.WriteString("\n  " + run.Line())
	if run.Model != "" && saved.Model != "" && (saved.Model != run.Model || strings.TrimRight(saved.URL, "/") != strings.TrimRight(run.URL, "/")) {
		on := dunconfig.FirstNonEmpty(saved.Provider, dunconfig.HostName(saved.URL))
		b.WriteString("\n            this session only; the saved default is " + saved.Model + " on " + on)
	}
	for _, n := range []string{dunconfig.TierHigh, dunconfig.TierMedium, dunconfig.TierLow} {
		t, ok := tiers.Get(n)
		if !ok {
			t = dunconfig.TierPick{Name: n}
		}
		fmt.Fprintf(&b, "\n  %-9s %s · %s", n, t.What(), dunconfig.FirstNonEmpty(t.Source, dunconfig.SourceDefault))
	}
	for _, n := range []string{dunconfig.FacetVision, dunconfig.FacetEmbed, dunconfig.FacetSegment, dunconfig.FacetIdentity} {
		for _, r := range resolved {
			if r.Facet == n {
				b.WriteString("\n  " + r.Line())
			}
		}
	}
	if len(roles) > 0 {
		b.WriteString("\n\nwhat each request runs on now (effort wanted, sent; why · model / effort from)")
		for _, r := range roles {
			fmt.Fprintf(&b, "\n  %-12s %-28s %-6s %-6s %s · %s / %s", r.Role, r.ModelName(run.Model),
				dunconfig.FirstNonEmpty(r.Effort.Wanted, "unset"), dunconfig.FirstNonEmpty(r.Effort.Effective, "-"),
				dunconfig.FirstNonEmpty(r.Why(), "-"), dunconfig.FirstNonEmpty(r.ModelSource, "-"), dunconfig.FirstNonEmpty(r.EffortSource, "-"))
		}
	}
	b.WriteString("\n\nchange: /model <provider> <name> [--session] · /model use <role> <provider>/<id> · /model caps · /model probe [role]")
	return b.String()
}
