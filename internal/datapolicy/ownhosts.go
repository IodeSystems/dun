package datapolicy

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// OwnHosts says u is on the person's own machines: its host is loopback
// (localhost, 127.0.0.0/8, ::1), or a private, link-local, overlay or
// unique-local address (10/8, 172.16/12, 192.168/16, 100.64/10,
// 169.254/16, fc00::/7, fe80::/10), or a name every address of which is
// one of those (llm.example.com → 192.168.1.160), asked once a few
// minutes (lookupLocal); a name that does not resolve is not.
//
// It no longer says zero retention holds (LocalNoRetention does, for this
// machine's plain servers only: a gateway on the LAN may serve a cloud
// model). It is what the price check reads: a model on the person's
// machines has no per-token price.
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
