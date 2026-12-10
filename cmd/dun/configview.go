package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/enginecmd"
)

// /config for a client with no TUI (an ACP editor, the web app): bare, the
// session's model settings as text, what the TUI's /config appends
// (internal/tui/tui_context.go showConfig); reset <role> and effort <tier>
// <value>, the TUI roles window's x and e, saved through the same writer,
// dunconfig.ApplyProviderOp (Carl 2026-12-09).

// engineKeySet says whether main's model is reached with a key, for the
// bare /config. Set once at start, beside engineModel.
var engineKeySet bool

// configControl answers the engine's "config" control.
func configControl(action string) string {
	f := strings.Fields(strings.ToLower(action))
	switch {
	case len(f) == 0:
		return configText(engineProvider, engineURL, engineModel, engineKeySet, dunconfig.ConfigPath())
	case len(f) == 2 && f[0] == "reset":
		msg, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "reset", Facet: f[1]})
		switch {
		case errors.Is(err, dunconfig.ErrAlreadyDefault):
			return "config: " + err.Error() + " — nothing saved to reset"
		case err != nil:
			return "config: " + err.Error()
		}
		return "config: " + msg + " · saved (used by what starts next; the retrieval roles after dund restarts)"
	case len(f) == 3 && f[0] == "effort":
		msg, err := dunconfig.ApplyProviderOp(dunconfig.ProviderOp{Op: "effort", Facet: f[1], Effort: f[2]})
		switch {
		case errors.Is(err, dunconfig.ErrTierNoModel):
			t := dunconfig.CanonTier(f[1])
			return "config: " + t + " has no model, so an effort would be ignored — /model use " + t + " <provider>/<id> first"
		case err != nil:
			return "config: " + err.Error()
		}
		return "config: " + msg + " · saved (sub-agents started from now)"
	}
	return enginecmd.ConfigUsage
}

// configText renders the bare /config: the TUI's rows, plain.
func configText(provider, url, model string, keySet bool, saved string) string {
	var b strings.Builder
	row := func(label, value string) { fmt.Fprintf(&b, "\n  %-9s %s", label+":", value) }
	b.WriteString("model settings (this session)")
	row("provider", dunconfig.FirstNonEmpty(provider, dunconfig.HostName(url), "none"))
	row("url", dunconfig.FirstNonEmpty(url, "none — /login"))
	row("model", dunconfig.FirstNonEmpty(model, "none yet — /model"))
	key := "(none)"
	if keySet {
		key = "set"
	}
	row("key", key)
	row("saved", saved)
	b.WriteString("\n\nchange: /model to switch models · /config reset <role> · /config effort <tier> <value> · `dun --setup` in a terminal reconfigures")
	return b.String()
}
