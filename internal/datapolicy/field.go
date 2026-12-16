package datapolicy

import (
	"encoding/json"
	"strings"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// The ZDR fields on a gateway's requests (docs/dun-acp.md "The data
// policy (as built)"). agentkit v0.52 writes OpenRouter's `provider:
// {"zdr": true, "data_collection": "deny"}` on a chat request (and on
// DiscoverContext's probes) under a policy when the client names the
// gateway: Client.Gateway = llm.GatewayCorrallm or
// llm.GatewayProviderFields. dun names it here and only here (gatewayFor);
// the gateway enforces the fields (corrallm filters a lane to its
// ZDR-eligible members, else 403 zdr_unavailable: *llm.DataPolicyError
// with Reason llm.ReasonZDRUnavailable). A client whose policy is off (the
// person's confirmed "Use it without ZDR", a blessed model) sends no
// fields: agentkit sends them only under a policy. Gateway is not
// AccountZDR: that is the account's (or a plain local server's) promise,
// and sends nothing.

// gatewayFor is the llm.Client.Gateway a client for p is built with: the
// gateway p is named or known to be, asked again when a failed ask is all
// that is kept (gatewayAnswered), so a corrallm that is up by now is
// known. One on the person's own hosts that still does not answer is
// named llm.GatewayProviderFields: it may be a corrallm that is down, and
// a client built now must not reach it, once it is up, without the
// fields (a plain server ignores them). "" none: a shared provider (its
// owner's /p-zdr/ route asks), Anthropic's API, anything else.
func gatewayFor(p dunconfig.ProviderConfig) string {
	if p.Kind == dunconfig.ProviderPeer || strings.Contains(p.URL, "api.anthropic.com") {
		return ""
	}
	g, _ := dunconfig.ParseGateway(p.Gateway)
	if g == "" {
		if f, ok := dunconfig.FactsAt(p.URL); ok && !f.Unanswered {
			g = corrallmIf(f.Gateway)
		} else if OwnHosts(p.URL) {
			g = corrallmIf(gatewayAnswered(p.URL, p.Key))
			if f, ok := dunconfig.FactsAt(p.URL); g == "" && ok && f.Unanswered {
				g = dunconfig.GatewayProviderFields
			}
		}
	}
	switch g {
	case dunconfig.GatewayCorrallm:
		return llm.GatewayCorrallm
	case dunconfig.GatewayProviderFields:
		return llm.GatewayProviderFields
	}
	return ""
}

// AddField puts the field for policy on body, a JSON object: `provider`'s
// data_collection "deny", and zdr true under ZDR, merged into what
// `provider` already holds (tightening only). A body that is not a JSON
// object, or a policy of off, is left as it is (false).
func AddField(body []byte, policy llm.DataPolicy) ([]byte, bool) {
	if policy == llm.DataPolicyUnset {
		return body, false
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return body, false
	}
	prov := map[string]any{}
	if raw, ok := top["provider"]; ok {
		_ = json.Unmarshal(raw, &prov)
		if prov == nil {
			prov = map[string]any{}
		}
	}
	prov["data_collection"] = "deny"
	if policy == llm.DataPolicyZDR {
		prov["zdr"] = true
	}
	pb, err := json.Marshal(prov)
	if err != nil {
		return body, false
	}
	top["provider"] = pb
	nb, err := json.Marshal(top)
	if err != nil {
		return body, false
	}
	return nb, true
}
