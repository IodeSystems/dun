package dundcli

// Sharing providers and MCP servers with the other hosts
// (internal/hostshare; docs/multi-host.md "Sharing providers and MCP
// servers"): what this dund offers comes from this host's own config, and
// what it uses lands in it.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/internal/hostshare"
)

// openShare starts this dund's sharing on peers (before peers.Start, so
// the first hello says it) and its loopback listener. A listener that
// does not open costs only itself: the dund runs on.
func openShare(home string, peers *dundpeer.Manager) (*hostshare.Host, error) {
	cfgPath := filepath.Join(home, "config.json")
	h, err := hostshare.New(hostshare.Config{Peers: peers, Dir: filepath.Join(home, "dund"),
		Provider: func(name string) (hostshare.Upstream, bool) {
			p, ok := dunconfig.LoadConfigFile(cfgPath).Named(name)
			if !ok || p.Kind == dunconfig.ProviderPeer { // what was shared with this host is not this host's to share
				return hostshare.Upstream{}, false
			}
			return hostshare.Upstream{URL: p.URL, Key: p.Key, ZDR: zdrTerms(p)}, true
		},
		MCP: func(id string) (hostshare.MCPDef, bool) {
			for _, f := range []string{filepath.Join(gatewayHome(), "mcp.json"), filepath.Join(home, "mcp.json")} {
				if d, ok := mcpDef(f, id); ok {
					return d, true
				}
			}
			return hostshare.MCPDef{}, false
		},
		UseProvider: func(host, name string, on bool) error {
			if home != dunconfig.DunHome() {
				return fmt.Errorf("dund runs with --home %s; dun's config is %s", home, dunconfig.DunHome())
			}
			c := dunconfig.LoadConfigFile(cfgPath)
			id := host + ":" + name
			if on {
				c.PutProvider(dunconfig.PeerProvider(host, name))
			} else if !c.RemoveProvider(id) {
				return nil
			} else if c.Provider == id {
				c.Provider, c.URL, c.Key = "", "", ""
			}
			return dunconfig.SaveConfig(c)
		},
		System: systemOffers(filepath.Join(gatewayHome(), acpsys.LogFile)),
		Used: func() []string {
			var out []string
			for _, p := range dunconfig.LoadConfigFile(cfgPath).Providers {
				if p.Kind == dunconfig.ProviderPeer {
					out = append(out, p.Name)
				}
			}
			return out
		},
	})
	if err != nil {
		return nil, err
	}
	if err := h.Listen(""); err != nil {
		fmt.Fprintf(os.Stderr, "dund: share listener: %v (nothing other hosts share is reachable here)\n", err)
	}
	return h, nil
}

// gatewayHome is dun-acp's home (acpgw.DefaultDir, not linked here):
// $DUN_ACP_HOME, else $XDG_CONFIG_HOME/dun-acp, else ~/.config/dun-acp.
func gatewayHome() string {
	if d := os.Getenv("DUN_ACP_HOME"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "dun-acp")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", "dun-acp")
}

type mcpEntry struct {
	hostshare.MCPDef
	ID       string `json:"id"`
	Disabled bool   `json:"disabled"`
	On       *bool  `json:"on"`
}

// mcpDef is id's definition in an mcp.json (dun's, or the gateway's
// global scope: the same names); a switch-only entry or a disabled one is
// none.
func mcpDef(path, id string) (hostshare.MCPDef, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return hostshare.MCPDef{}, false
	}
	var f struct {
		Servers []mcpEntry `json:"servers"`
	}
	if json.Unmarshal(b, &f) != nil {
		return hostshare.MCPDef{}, false
	}
	i := slices.IndexFunc(f.Servers, func(s mcpEntry) bool { return s.ID == id })
	if i < 0 {
		return hostshare.MCPDef{}, false
	}
	s := f.Servers[i]
	if s.Disabled || (s.On != nil && !*s.On) || (s.Command == "" && s.URL == "" && s.Image == "") {
		return hostshare.MCPDef{}, false
	}
	return s.MCPDef, true
}

// systemOffers reads the system's log where this host's gateway keeps it
// (system-log.json in its home; the gateway gossips it with the system's
// other hosts and tells dund when it changes, POST /share/system) and
// folds it: the offers in it, and whether this host is in a system. No
// file: in no system. The fold is kept while the file's size and time
// stay the same; a file that does not read keeps the last fold (and
// the host in a system: nothing is offered locally past a bad log).
func systemOffers(path string) func() (map[string][]byte, bool, error) {
	var (
		mu     sync.Mutex
		size   int64
		mod    time.Time
		offers map[string][]byte
		in     bool
		read   bool
	)
	return func() (map[string][]byte, bool, error) {
		mu.Lock()
		defer mu.Unlock()
		fi, err := os.Stat(path)
		if os.IsNotExist(err) {
			read, in, offers = false, false, nil
			return nil, false, nil
		}
		if err != nil {
			return offers, true, err
		}
		if read && fi.Size() == size && fi.ModTime().Equal(mod) {
			return offers, in, nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return offers, true, err
		}
		var c acpsys.LogCopy
		if err := json.Unmarshal(b, &c); err != nil {
			return offers, true, fmt.Errorf("%s: %w", path, err)
		}
		l, err := c.Open()
		if err != nil {
			return offers, true, fmt.Errorf("%s: %w", path, err)
		}
		offers, in, read, size, mod = l.State().Offers, true, true, fi.Size(), fi.ModTime()
		return offers, in, nil
	}
}

// zdrTerms is the owner's ZDR answer for its provider p, by dun's rules
// on this host's config (datapolicy): how it honours ZDR, whether a call
// asking for it gets the field added (OpenRouter, a gateway), its
// gateway's per-model marks (from a list kept, when one is), and the
// person's blessings.
func zdrTerms(p dunconfig.ProviderConfig) hostshare.ZDRTerms {
	how := datapolicy.HowOf(p)
	z := hostshare.ZDRTerms{How: how, Field: how == datapolicy.HowOpenRouter || how == datapolicy.HowGateway,
		Blessed: p.Blessed || p.AccountZDR, BlessedIDs: p.BlessedModels}
	if how == datapolicy.HowGateway {
		if f, ok := dunconfig.FactsAt(p.URL); ok {
			for id := range f.NoZDR {
				z.NoZDR = append(z.NoZDR, id)
			}
			slices.Sort(z.NoZDR)
		}
	}
	return z
}
