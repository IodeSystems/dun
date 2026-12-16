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
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strings"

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
// owner decides, and refuses what it cannot honour); OpenRouter, the one
// endpoint with a request flag, known by its address's host or its
// reasoning dialect named openrouter; a ZDR gateway (Gateway: it takes
// OpenRouter's field and enforces it, refusing a model that cannot); a
// plain model server on this machine (LocalNoRetention). Everything else
// is refused before a byte is sent.
func Honours(p dunconfig.ProviderConfig, policy llm.DataPolicy) bool {
	switch {
	case policy == llm.DataPolicyUnset, p.AccountZDR, p.Kind == dunconfig.ProviderPeer:
		return true
	case strings.Contains(p.URL, "api.anthropic.com"):
		return false // the Messages API: no request flag, an org arrangement
	case p.Reasoning == "openrouter", p.Reasoning == "" && openRouterHost(p.URL):
		return true
	}
	return Gateway(p) || LocalNoRetention(p)
}

// vouched says dun vouches for p's account as agentkit's AccountZDR: the
// person said so, the provider is shared (the owner's terms decide), it is
// a ZDR gateway (it enforces what the field asks), or it is a plain model
// server on this machine.
func vouched(p dunconfig.ProviderConfig) bool {
	return p.AccountZDR || p.Kind == dunconfig.ProviderPeer || Gateway(p) || LocalNoRetention(p)
}

// Gateway says p is a ZDR gateway (GatewayOf).
func Gateway(p dunconfig.ProviderConfig) bool { return GatewayOf(p) != "" }

// GatewayOf is the kind of ZDR gateway p is, "" none: one that takes
// OpenRouter's fields provider.zdr and provider.data_collection and
// enforces them. Named on the provider (gateway: corrallm or
// provider-fields), or corrallm known by its /v1/models (owned_by
// "corrallm"): from a model list this process fetched (the picker, the
// models event, a login's check; kept five minutes), or, for a provider on
// the person's own hosts (OwnHosts) with no list kept, asked (gatewayAt).
// A cloud API is never probed with its key to find out, so a gateway at a
// public address no list has shown yet is the gateway setting's to name.
// A request under a policy to a gateway carries the fields (Client,
// field.go), so it honours ZDR because it enforces it, wherever it runs. A
// shared provider is not one here: its owner's route decides.
func GatewayOf(p dunconfig.ProviderConfig) string {
	if p.Kind == dunconfig.ProviderPeer || strings.Contains(p.URL, "api.anthropic.com") {
		return ""
	}
	if g, _ := dunconfig.ParseGateway(p.Gateway); g != "" {
		return g
	}
	if f, ok := dunconfig.FactsAt(p.URL); ok {
		return corrallmIf(f.Gateway)
	}
	return corrallmIf(OwnHosts(p.URL) && gatewayAt(p.URL, p.Key))
}

// gatewayLive is Gateway for a request about to go: a failed ask is not
// taken for an answer (gatewayAnswered), so a corrallm that was down when
// its client was built gets the fields once it is up.
func gatewayLive(p dunconfig.ProviderConfig) bool {
	if p.Kind == dunconfig.ProviderPeer || strings.Contains(p.URL, "api.anthropic.com") {
		return false
	}
	if g, _ := dunconfig.ParseGateway(p.Gateway); g != "" {
		return true
	}
	if f, ok := dunconfig.FactsAt(p.URL); ok && !f.Unanswered {
		return f.Gateway
	}
	return OwnHosts(p.URL) && gatewayAnswered(p.URL, p.Key)
}

func corrallmIf(b bool) string {
	if b {
		return dunconfig.GatewayCorrallm
	}
	return ""
}

// gatewayAt and gatewayAnswered ask base's model list whether it is
// corrallm (variables for tests).
var (
	gatewayAt       = dunconfig.GatewayAt
	gatewayAnswered = dunconfig.GatewayAnswered
)

// LocalCounts is whether a plain model server on this machine (a
// llama-server, an ollama on loopback) counts as honouring zero retention
// without AccountZDR: one switch, here; LocalNoRetention, the model list's
// marks and every client follow. Narrowed 2026-12-15 (decisions.md "Zero
// data retention, always asked"): an address on the person's other
// machines no longer counts by itself, since a gateway there (corrallm on
// the LAN) may serve a cloud model that keeps data; a gateway counts by
// enforcing (Gateway), anything else on the LAN by account_zdr.
const LocalCounts = true

// LocalNote is what the model list says of such a provider.
const LocalNote = "local: a model server on this machine"

// GatewayNote is what the model list says of a ZDR gateway.
const GatewayNote = "gateway: serves ZDR models only"

// LocalNoRetention says p is a plain model server on this machine, which
// cannot take the ZDR field and keeps nothing outside it (LocalCounts):
// its host is loopback (localhost, *.localhost, 127.0.0.0/8, ::1) and it
// is not a gateway (a corrallm on loopback may serve a cloud model: it
// counts as a gateway, with the field).
func LocalNoRetention(p dunconfig.ProviderConfig) bool {
	return LocalCounts && Loopback(p.URL) && !Gateway(p)
}

// Loopback says u's host is this machine: localhost, *.localhost, or a
// loopback address.
func Loopback(u string) bool {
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
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.Unmap().IsLoopback()
}

// Why is what the model list says of how p honours zero retention, ""
// when it cannot.
func Why(p dunconfig.ProviderConfig) string {
	switch {
	case p.AccountZDR:
		return "this account has ZDR"
	case p.Kind == dunconfig.ProviderPeer:
		return "shared: its owner decides"
	case Gateway(p):
		return GatewayNote
	case LocalNoRetention(p):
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
// terms decide there), a ZDR gateway or a plain local server. A gateway's
// requests under a policy carry the field (withField); when the field
// cannot be put on c, a gateway is not vouched for, and agentkit refuses
// rather than send a request that does not ask.
func Client(c *llm.Client, p dunconfig.ProviderConfig, policy llm.DataPolicy) {
	c.DataPolicy = policy
	fielded := setGateway(c, p)
	// AccountZDR keeps its meaning (the account, or a plain local server,
	// keeps nothing; no fields), with one stand-in: agentkit v0.51 has no
	// Client.Gateway, and refuses a gateway's request without AccountZDR,
	// so a gateway whose fields the seam puts on is vouched for here. That
	// term goes with setGateway when agentkit's option lands.
	c.AccountZDR = p.AccountZDR || p.Kind == dunconfig.ProviderPeer || LocalNoRetention(p) ||
		(fielded && Gateway(p))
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
// policy: *llm.DataPolicyError), a sharing owner's 403 zdr_not_honoured,
// or a ZDR gateway's 403 zdr_unavailable (corrallm: the model cannot
// serve a ZDR request; nothing was sent upstream).
func IsRefusal(err error) bool {
	if err == nil {
		return false
	}
	var dp *llm.DataPolicyError
	return errors.Is(err, llm.ErrDataPolicyUnsupported) || errors.As(err, &dp) ||
		strings.Contains(err.Error(), "zdr_not_honoured") || strings.Contains(err.Error(), "zdr_unavailable")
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
