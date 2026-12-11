package acpgw

import (
	"os"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// dunNeedsModel is dun's own check (dun doctor's "provider" and "model"),
// on the config of the user the gateway runs as, the one its dun reads:
// what to tell the person when dun cannot talk to a model yet, else "".
// Setting it up in the desk is aw4's issue; for now it says how on the
// host.
func dunNeedsModel() string {
	cfg := dunconfig.LoadConfig()
	if len(cfg.ProviderList()) == 0 {
		return "dun needs a model: run `dun --setup` on the host (or /login in dun's TUI)"
	}
	if cfg.Resolve(dunconfig.FacetMain, nil, os.Getenv).Model == "" {
		return "dun needs a model: run `dun --setup` on the host (or /model in dun's TUI)"
	}
	return ""
}
