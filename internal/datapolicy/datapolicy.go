// Package datapolicy is a session's data policy as dun carries it (aw4
// i_1m9yt6q8eaxjja88apc7vs; docs/dun-acp.md "The data policy"): zero data
// retention on every request an engine sends, its sub-agents' and side
// calls' too, unless the person confirmed the session's model without it
// (Default). agentkit enforces it (llm.DataPolicy, Client.AccountZDR,
// ErrDataPolicyUnsupported); this package is dun's side of it: the values
// as the engine's --data flag spells them, which saved provider can honour
// which policy (the model list's marks), the address a shared provider is
// called on, and the refusal's words.
package datapolicy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// The values, as the ACP option `data`, the engine's --data flag and the
// settings event spell them. Off is llm.DataPolicyUnset.
const (
	Off     = "off"
	NoTrain = string(llm.DataPolicyNoTrain) // "no_train"
	ZDR     = string(llm.DataPolicyZDR)     // "zdr"
)

// Values are the policies from loosest to strictest.
var Values = []string{Off, NoTrain, ZDR}

// Default is the policy every request asks for: zero retention, always
// (Carl 2026-12-15: "There's no global ZDR on/off, it's always confirm
// through"). There is no setting that turns it off. The one way a request
// goes without it is the person confirming a model that cannot honour it
// when they pick it ("Use it without ZDR"): that engine's --data off, for
// that pick only; the next model switch asks for ZDR again. Never a
// model's, a spawn's or a fallback's choice. no_train is kept for
// agentkit's sake and is not offered: ZDR implies it.
const Default = llm.DataPolicyZDR

// Resolve is the policy an engine starts under: its --data flag ("" is
// Default). A value that is no policy is an error.
func Resolve(flag string) (llm.DataPolicy, error) {
	if strings.TrimSpace(flag) == "" {
		return Default, nil
	}
	return Parse(flag)
}

// Parse reads a policy as typed: off (none) → unset; no_train
// (no-train, notrain) → no training; zdr → zero retention.
func Parse(s string) (llm.DataPolicy, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case Off, "none", "unset":
		return llm.DataPolicyUnset, nil
	case NoTrain, "no-train", "notrain":
		return llm.DataPolicyNoTrain, nil
	case ZDR:
		return llm.DataPolicyZDR, nil
	}
	return "", fmt.Errorf("data policy %q: want %s", s, strings.Join(Values, ", "))
}

// Name is p as the option's value: off, no_train or zdr.
func Name(p llm.DataPolicy) string {
	if p == llm.DataPolicyUnset {
		return Off
	}
	return string(p)
}

// Label is p in the person's words: off, no training, zero retention.
func Label(p llm.DataPolicy) string {
	switch p {
	case llm.DataPolicyNoTrain:
		return "no training"
	case llm.DataPolicyZDR:
		return "zero retention"
	}
	return "off"
}

func rank(p llm.DataPolicy) int {
	switch p {
	case llm.DataPolicyUnset:
		return 0
	case llm.DataPolicyNoTrain:
		return 1
	}
	return 2
}

// Stricter is the stricter of a and b.
func Stricter(a, b llm.DataPolicy) llm.DataPolicy {
	if rank(b) > rank(a) {
		return b
	}
	return a
}

// Looser says p asks less than floor: a child's policy that would loosen
// its parent's.
func Looser(p, floor llm.DataPolicy) bool { return rank(p) < rank(floor) }

// Honours says whether a request under policy can go to provider p, by
// agentkit's own gate (llm/datapolicy.go, checkChatPolicy) and what dun
// vouches for it (vouched): any provider with no policy; one whose
// account the host vouches has ZDR (AccountZDR); a shared provider (its
// owner decides, and refuses what it cannot honour); one on the person's
// own machines (LocalNoRetention); OpenRouter, the one endpoint with a
// request flag, known by its address's host or its reasoning dialect named
// openrouter. Everything else is refused before a byte is sent.
func Honours(p dunconfig.ProviderConfig, policy llm.DataPolicy) bool {
	switch {
	case policy == llm.DataPolicyUnset, vouched(p):
		return true
	case strings.Contains(p.URL, "api.anthropic.com"):
		return false // the Messages API: no request flag, an org arrangement
	case p.Reasoning == "openrouter":
		return true
	case p.Reasoning == "":
		return openRouterHost(p.URL)
	}
	return false
}

// vouched says dun vouches for p's account as agentkit's AccountZDR: the
// person said so, the provider is shared (the owner's terms decide), or
// its address is on the person's own machines.
func vouched(p dunconfig.ProviderConfig) bool {
	return p.AccountZDR || p.Kind == dunconfig.ProviderPeer || LocalNoRetention(p.URL)
}

// LocalCounts is whether a provider on the person's own machines counts
// as honouring zero retention without AccountZDR (Carl 2026-12-15,
// decisions.md "Zero retention by default"): one switch, here;
// LocalNoRetention, the model list's marks and every client follow.
const LocalCounts = true

// LocalNote is what the model list says of such a provider.
const LocalNote = "local: no retention outside your hosts"

// LocalNoRetention says u's data never leaves the person's machines, so
// zero retention holds by default (LocalCounts): its host is loopback
// (localhost, 127.0.0.0/8, ::1), or a private, link-local, overlay or
// unique-local address (10/8, 172.16/12, 192.168/16, 100.64/10,
// 169.254/16, fc00::/7, fe80::/10): a gateway on one of their hosts
// (corrallm on the LAN). A name counts when every address it resolves to
// is one of those (llm.example.com → 192.168.1.160), asked once a few
// minutes (lookupLocal); a name that does not resolve does not count.
func LocalNoRetention(u string) bool {
	if !LocalCounts {
		return false
	}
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

// Why is what the model list says of how p honours zero retention, ""
// when it cannot.
func Why(p dunconfig.ProviderConfig) string {
	switch {
	case p.AccountZDR:
		return "this account has ZDR"
	case p.Kind == dunconfig.ProviderPeer:
		return "shared: its owner decides"
	case LocalNoRetention(p.URL):
		return LocalNote
	case Honours(p, llm.DataPolicyZDR):
		return "OpenRouter: ZDR endpoints only"
	}
	return ""
}

// Can is the policies other than off provider p can honour, loosest
// first: the models event's marks (proto.ModelProvider.Data).
func Can(p dunconfig.ProviderConfig) []string {
	var out []string
	for _, v := range []llm.DataPolicy{llm.DataPolicyNoTrain, llm.DataPolicyZDR} {
		if Honours(p, v) {
			out = append(out, string(v))
		}
	}
	return out
}

// CanName says whether a provider's marks (Can's list) include policy.
func CanName(can []string, policy llm.DataPolicy) bool {
	if policy == llm.DataPolicyUnset {
		return true
	}
	for _, c := range can {
		if c == string(policy) {
			return true
		}
	}
	return false
}

func openRouterHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	return h == "openrouter.ai" || strings.HasSuffix(h, ".openrouter.ai")
}

// Client sets policy on c, a client for provider p: the policy every
// request carries, and AccountZDR when dun vouches for the account
// (vouched): the person said so, the provider is shared (the owner's
// terms decide there) or local.
func Client(c *llm.Client, p dunconfig.ProviderConfig, policy llm.DataPolicy) {
	c.DataPolicy = policy
	c.AccountZDR = vouched(p)
}

// RouteURL is the address a client for provider p at u calls under
// policy: a shared provider's calls go on the share listener's /p-zdr/
// route, which asks its owner for zero retention, under either policy
// (the owner's one term is zdr, and it is the stricter: a call asking
// for no training is not sent where it may be kept). Any other address
// is u.
func RouteURL(p dunconfig.ProviderConfig, u string, policy llm.DataPolicy) string {
	if p.Kind != dunconfig.ProviderPeer || policy == llm.DataPolicyUnset {
		return u
	}
	pu, err := url.Parse(u)
	if err != nil || !strings.HasPrefix(pu.Path, "/p/") {
		return u
	}
	pu.Path = "/p-zdr/" + strings.TrimPrefix(pu.Path, "/p/")
	if pu.RawPath != "" {
		pu.RawPath = "/p-zdr/" + strings.TrimPrefix(pu.RawPath, "/p/")
	}
	return pu.String()
}

// Refusal is what a person reads when a request cannot honour policy on
// model: "no ZDR route for <model>" (no training: "no no-training route
// for <model>").
func Refusal(policy llm.DataPolicy, model string) string {
	if model == "" {
		model = "the model"
	}
	if policy == llm.DataPolicyNoTrain {
		return "no no-training route for " + model
	}
	return "no ZDR route for " + model
}

// IsRefusal says err is a data policy refusal: agentkit's before sending
// (ErrDataPolicyUnsupported), OpenRouter's (no endpoint matches the
// policy: *llm.DataPolicyError), or a sharing owner's 403
// zdr_not_honoured.
func IsRefusal(err error) bool {
	if err == nil {
		return false
	}
	var dp *llm.DataPolicyError
	return errors.Is(err, llm.ErrDataPolicyUnsupported) || errors.As(err, &dp) ||
		strings.Contains(err.Error(), "zdr_not_honoured")
}

// Error is a data policy refusal with dun's words; Unwrap keeps
// errors.Is and errors.As on what refused it.
type Error struct {
	Policy llm.DataPolicy
	Model  string
	Err    error
}

func (e *Error) Error() string { return Refusal(e.Policy, e.Model) }
func (e *Error) Unwrap() error { return e.Err }
