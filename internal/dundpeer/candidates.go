package dundpeer

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/iodesystems/dun/internal/fsutil"
)

// Candidates (docs/multi-host.md): the paths by which a dund can be
// dialled. Each dund announces its own in peer.hello (again when they
// change), keeps each peer's last-known in peers.json, and dials any of a
// peer's dialable ones, best rank first.

// Candidate kinds, best first.
const (
	KindLAN     = "lan"     // a private address on a local interface
	KindPublic  = "public"  // a global address on a local interface
	KindOverlay = "overlay" // Tailscale, ZeroTier, WireGuard, Nebula: an address on its interface
	KindTunnel  = "tunnel"  // a name the person set up (hz, cloudflared, ssh -L), or the address connect dialled
	KindHub     = "hub"     // forwarded by a peer both ends are linked to
	KindRelay   = "relay"   // forwarded by a relay: a host's claim binds its relay URL here
)

var kindRank = map[string]int{KindLAN: 0, KindPublic: 1, KindOverlay: 2, KindTunnel: 3, KindHub: 4, KindRelay: 5}

// Rank orders kinds: lower is better; an unknown kind is last.
func Rank(kind string) int {
	if r, ok := kindRank[kind]; ok {
		return r
	}
	return len(kindRank)
}

// Candidate is one way to reach a dund. Addr is a host:port or URL for
// the direct kinds; Via is the hub's (or relay's) key for the forwarded
// ones. Dialable: reachable from outside this host (a listener on loopback
// is not announced at all).
type Candidate struct {
	Kind     string `json:"kind"`
	Addr     string `json:"addr,omitempty"`
	Via      string `json:"via,omitempty"`
	Dialable bool   `json:"dialable"`
}

func (c Candidate) String() string {
	s := c.Kind + " " + c.Addr
	if c.Via != "" {
		if pub := (Peer{Key: c.Via}).PubKey(); pub != nil {
			s = c.Kind + " via " + Fingerprint(pub)
		}
	}
	if !c.Dialable {
		s += " (not dialable)"
	}
	return strings.TrimSpace(s)
}

// RelayAddress resolves the peer's relay address from the claim the peer
// made (the KindRelay candidate its hello bound): docs/multi-host.md "Relay", Invite
// gate. ok is false when the peer's claim binds no relay URL.
func (p Peer) RelayAddress() (string, bool) {
	for _, c := range p.Candidates {
		if c.Kind == KindRelay && c.Addr != "" {
			return c.Addr, true
		}
	}
	return "", false
}

func sortCandidates(cs []Candidate) {
	sort.SliceStable(cs, func(i, j int) bool { return Rank(cs[i].Kind) < Rank(cs[j].Kind) })
}

func sameCandidates(a, b []Candidate) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// IfAddr is one address on a local interface.
type IfAddr struct {
	Iface string
	IP    netip.Addr
}

// SystemAddrs is every address on this host's interfaces that are up.
func SystemAddrs() ([]IfAddr, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []IfAddr
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 {
			continue
		}
		as, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				out = append(out, IfAddr{Iface: i.Name, IP: p.Addr().Unmap()})
			}
		}
	}
	return out, nil
}

var (
	tailscale4 = netip.MustParsePrefix("100.64.0.0/10")
	tailscale6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// overlayIface: interface names of the overlays dun knows (it embeds none:
// it only notices their addresses).
func overlayIface(name string) bool {
	for _, p := range []string{"tailscale", "ts", "zt", "wg", "nebula", "utun"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// classify is the kind of an interface address; "" when it is not
// announced (loopback, link-local, multicast).
func classify(a IfAddr) string {
	ip := a.IP
	switch {
	case !ip.IsValid() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified():
		return ""
	case tailscale4.Contains(ip) || tailscale6.Contains(ip) || overlayIface(a.Iface):
		return KindOverlay
	case ip.IsPrivate():
		return KindLAN
	case ip.IsGlobalUnicast():
		return KindPublic
	}
	return ""
}

// listenCandidates is what a listener on addr (host:port) offers: on a
// wildcard address, every interface's; on one address, that one; on
// loopback, nothing (a tunnel to it is an address the person sets).
func listenCandidates(addr string, ifs []IfAddr) []Candidate {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil
	}
	var out []Candidate
	add := func(a IfAddr) {
		if k := classify(a); k != "" {
			out = append(out, Candidate{Kind: k, Addr: net.JoinHostPort(a.IP.String(), port), Dialable: true})
		}
	}
	ip, err := netip.ParseAddr(host)
	switch {
	case host == "" || err == nil && ip.IsUnspecified():
		for _, a := range ifs {
			if a.IP.Is4() || !(err == nil && ip.Is4()) { // 0.0.0.0 is v4 only; "" and :: are both
				add(a)
			}
		}
	case err == nil:
		iface := ""
		for _, a := range ifs {
			if a.IP == ip.Unmap() {
				iface = a.Iface
			}
		}
		add(IfAddr{Iface: iface, IP: ip.Unmap()})
	}
	return out
}

// ── configured addresses: dun dund address ─────────────────────────

func addressesPath(dir string) string { return filepath.Join(dir, "addresses") }

// LoadAddresses is the addresses set with `dun dund address add`: one URL
// or host:port a line.
func LoadAddresses(dir string) ([]string, error) {
	b, err := os.ReadFile(addressesPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out, nil
}

// EditAddresses adds or removes one address (op "add", "remove"); it
// returns the list after.
func EditAddresses(dir, op, addr string) ([]string, error) {
	addr = strings.TrimSpace(addr)
	if _, err := peerURL(addr); err != nil {
		return nil, err
	}
	as, err := LoadAddresses(dir)
	if err != nil {
		return nil, err
	}
	i := -1
	for j, a := range as {
		if a == addr {
			i = j
		}
	}
	switch op {
	case "add":
		if i >= 0 {
			return as, nil
		}
		as = append(as, addr)
	case "remove", "rm":
		if i < 0 {
			return as, fmt.Errorf("no address %q (dun dund address lists them)", addr)
		}
		as = append(as[:i], as[i+1:]...)
	default:
		return as, fmt.Errorf("address: no op %q (add, remove)", op)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return as, fsutil.WriteAtomic(addressesPath(dir), []byte(strings.Join(as, "\n")+"\n"), 0o600)
}

// localCandidates is this dund's announcement: its configured addresses
// (tunnel), and its listeners' interface addresses; none when it has no
// listener and no address (a laptop: it only dials out).
func localCandidates(addrs, listen []string, ifs []IfAddr) []Candidate {
	var out []Candidate
	seen := map[Candidate]bool{}
	for _, l := range listen {
		for _, c := range listenCandidates(l, ifs) {
			if !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	for _, a := range addrs {
		c := Candidate{Kind: KindTunnel, Addr: a, Dialable: true}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sortCandidates(out)
	return out
}
