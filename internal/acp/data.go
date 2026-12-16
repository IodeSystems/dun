package acp

import (
	"encoding/json"
	"slices"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/proto"
)

// Zero data retention (docs/dun-acp.md "The data policy"): every request
// asks for it, and there is no option that turns it off (Carl 2026-12-15,
// "it's always confirm through"). The model option marks each model whose
// provider cannot honour it (_meta.dun.noZdr, and its description for an
// editor that reads no _meta). A switch to one is refused, "no ZDR route
// for <model>", unless the request confirms that pick
// (_meta.dun.withoutZdr: the desk's "Use it without ZDR"); then the new
// engine runs without it (proto.SwitchModel Data "off") until the next
// switch. The model option's own _meta.dun.data says which the session
// runs under now: "zdr", or "off" on a model the person confirmed.

// policy is the session's data policy as the engine last said it.
func (c config) policy() llm.DataPolicy {
	st := c.settings
	if st == nil {
		st = c.provisional
	}
	if st == nil {
		return datapolicy.Default
	}
	return llm.DataPolicy(st.Data)
}

// providerAt is the listed (or saved) provider at url.
func (c config) providerAt(url string) (proto.ModelProvider, bool) {
	for _, ps := range [][]proto.ModelProvider{c.providers, c.saved} {
		for _, p := range ps {
			if p.URL == url {
				return p, true
			}
		}
	}
	return proto.ModelProvider{}, false
}

// honoursAt says whether model of the provider at url can honour zero
// retention: any but one dun marked (noZDR). A provider dun has not
// described (no models event yet, an address from a flag, an engine older
// than the mark) is not refused here: the new engine asks for zero
// retention anyway, and its client (or the gateway's 403) refuses in the
// same words.
func (c config) honoursAt(url, model string) bool {
	mp, ok := c.providerAt(url)
	return !ok || !noZDR(mp, model)
}

// noZDR says model of p cannot honour zero retention: p cannot
// (NoZDR), or p's gateway marks that model (NoZDRIDs).
func noZDR(p proto.ModelProvider, model string) bool {
	return p.NoZDR || slices.Contains(p.NoZDRIDs, model)
}

// zdrMeta is the model option's _meta.dun: the policy the session runs
// under now.
type zdrMeta struct {
	Data string `json:"data"` // zdr, or off on a model the person confirmed
}

func (c config) dataMeta() sdk.Meta {
	b, _ := json.Marshal(zdrMeta{Data: datapolicy.Name(c.policy())})
	return sdk.Meta{"dun": json.RawMessage(b)}
}

// noZdrMeta is a model choice's mark when its provider cannot honour zero
// retention: what the desk shows and asks about before using it.
type noZdrMeta struct {
	NoZdr string `json:"noZdr"` // "no ZDR"
	Warn  string `json:"warn"`  // the question before using it without
}

// noZdrWarn is the question the person answers before a model of provider
// that cannot honour ZDR is used.
func noZdrWarn(model, provider string) string {
	return model + " can't honour zero data retention: " + provider + " may keep this session's data"
}

// markData marks o, a model of provider p, when it cannot honour zero
// retention (noZDR).
func (c config) markData(o sdk.SessionConfigSelectOption, p proto.ModelProvider) sdk.SessionConfigSelectOption {
	if !noZDR(p, o.Name) {
		return o
	}
	warn := noZdrWarn(o.Name, p.Name)
	b, _ := json.Marshal(noZdrMeta{NoZdr: "no ZDR", Warn: warn})
	o.Meta = sdk.Meta{"dun": json.RawMessage(b)}
	o.Description = sdk.Ptr("no ZDR: " + warn)
	return o
}

// withoutZDR reads a set_config_option's _meta.dun.withoutZdr: the
// person's confirmation of this pick without zero data retention.
func withoutZDR(m sdk.Meta) bool {
	raw, ok := m["dun"]
	if !ok {
		return false
	}
	var v struct {
		WithoutZdr bool `json:"withoutZdr"`
	}
	return json.Unmarshal(raw, &v) == nil && v.WithoutZdr
}
