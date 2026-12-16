package datapolicy

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundpeer"
)

// OwnHosts says u is on the person's own machines: its host is loopback
// (localhost, 127.0.0.0/8, ::1), or a private, link-local, overlay or
// unique-local address (10/8, 172.16/12, 192.168/16, 100.64/10,
// 169.254/16, fc00::/7, fe80::/10), or a name every address of which is
// one of those (llm.example.com → 192.168.1.160), asked once a few
// minutes (lookupLocal); a name that does not resolve is not.
//
// LocalNoRetention reads it (a plain server there honours zero
// retention; a gateway there is a gateway), and so does the price check:
// a model on the person's machines has no per-token price.
func OwnHosts(u string) bool {
	pu, err := url.Parse(u)
	if err != nil {
		return false
	}
	h := strings.TrimSuffix(strings.ToLower(pu.Hostname()), ".")
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return localAddr(ip)
	}
	return lookupLocal(h)
}

func localAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip)
}

// resolve is a name's addresses (net.DefaultResolver; a variable for
// tests).
var resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

type localAnswer struct {
	local bool
	at    time.Time
}

var (
	localMu    sync.Mutex
	localCache = map[string]localAnswer{}
)

// localTTL is how long a name's answer is kept.
const localTTL = 5 * time.Minute

// lookupLocal says every address host resolves to is local.
func lookupLocal(host string) bool {
	localMu.Lock()
	a, ok := localCache[host]
	localMu.Unlock()
	if ok && time.Since(a.at) < localTTL {
		return a.local
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ips, err := resolve(ctx, host)
	local := err == nil && len(ips) > 0
	for _, ip := range ips {
		local = local && localAddr(ip)
	}
	localMu.Lock()
	localCache[host] = localAnswer{local: local, at: time.Now()}
	localMu.Unlock()
	return local
}

// cgnat is 100.64.0.0/10, the shared address space an overlay (Tailscale)
// gives the person's hosts.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// SystemHost says u's host is one of the person's system's hosts: the
// address a paired dund was last reached at or announced (peers.json in
// <dun home>/dund, its addr and candidates), by name or address. Read
// again a few minutes after the last read (systemHosts).
func SystemHost(u string) bool {
	pu, err := url.Parse(u)
	if err != nil {
		return false
	}
	h := strings.TrimSuffix(strings.ToLower(pu.Hostname()), ".")
	if h == "" {
		return false
	}
	return systemHosts()[h]
}

// systemPeers is the paired dunds' addresses, "host:port" (a variable for
// tests).
var systemPeers = func() []string {
	ps, _ := dundpeer.LoadPeers(filepath.Join(dunconfig.DunHome(), "dund"))
	var out []string
	for _, p := range ps {
		if p.Dial && p.Addr != "" {
			out = append(out, p.Addr)
		}
		for _, c := range p.Candidates {
			if c.Addr != "" && c.Via == "" {
				out = append(out, c.Addr)
			}
		}
	}
	return out
}

var (
	sysMu    sync.Mutex
	sysHosts map[string]bool
	sysAt    time.Time
)

func systemHosts() map[string]bool {
	sysMu.Lock()
	defer sysMu.Unlock()
	if sysHosts != nil && time.Since(sysAt) < localTTL {
		return sysHosts
	}
	m := map[string]bool{}
	for _, a := range systemPeers() {
		h := a
		if hh, _, err := net.SplitHostPort(a); err == nil {
			h = hh
		}
		if h = strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), "."); h != "" {
			m[h] = true
		}
	}
	sysHosts, sysAt = m, time.Now()
	return m
}

// forgetSystemHosts drops what systemHosts read (a test's fresh start).
func forgetSystemHosts() {
	sysMu.Lock()
	sysHosts = nil
	sysMu.Unlock()
}
