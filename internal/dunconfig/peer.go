package dunconfig

import (
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/shareroute"
)

// ProviderPeer is a provider another host shares with this one
// (docs/multi-host.md "Sharing providers and MCP servers"): named
// "<host>:<provider>" (desktop:corrallm), it runs on that host with that
// host's key. The saved entry holds no URL or key: both are resolved when
// the config is read, to this host's dund share listener and its local
// token (shareroute), which carry each call to the owner over the peer
// link. The owner's key never comes here.
const ProviderPeer = "peer"

// PeerProvider is the saved entry for host's shared provider name.
func PeerProvider(host, name string) ProviderConfig {
	return ProviderConfig{Name: host + ":" + name, Kind: ProviderPeer}
}

// resolvePeers fills in each peer provider's URL and key from the share
// listener of the dun home home. With no listener (dund is not running)
// the URL names that, so a call fails saying where the provider is.
func (c *DunConfig) resolvePeers(home string) {
	f, err := shareroute.Load(home)
	for i := range c.Providers {
		p := &c.Providers[i]
		if p.Kind != ProviderPeer {
			continue
		}
		host, name, ok := shareroute.Split(p.Name)
		switch {
		case !ok:
			p.URL, p.Key = "http://not-a-shared-provider.invalid", ""
		case err != nil:
			p.URL, p.Key = "http://dund-is-not-running.invalid/p/"+host+"/"+name, ""
		default:
			p.URL, p.Key = f.ProviderURL(host, name, false), f.Token
		}
		if c.Provider == p.Name {
			c.URL, c.Key = p.URL, p.Key
		}
	}
}

// unresolvePeers is c as it is saved: a peer provider's URL and key are
// the listener's, worked out on every read, so they are not kept.
func (c DunConfig) unresolvePeers() DunConfig {
	if len(c.Providers) == 0 {
		return c
	}
	ps := make([]ProviderConfig, len(c.Providers))
	copy(ps, c.Providers)
	for i := range ps {
		if ps[i].Kind == ProviderPeer {
			if c.Provider == ps[i].Name || strings.TrimRight(c.URL, "/") == strings.TrimRight(ps[i].URL, "/") {
				c.URL, c.Key = "", ""
			}
			ps[i].URL, ps[i].Key = "", ""
		}
	}
	c.Providers = ps
	return c
}

func homeOf(configPath string) string { return filepath.Dir(configPath) }
