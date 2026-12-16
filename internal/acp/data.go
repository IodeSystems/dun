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
//
// A model the person blessed (the provider, or that model: dunconfig's
// bless) that cannot honour ZDR is still marked, "no ZDR · blessed"
// (_meta.dun.blessed true), and a switch to it needs no confirmation: it
// runs without ZDR (Data "off"), as a confirmed pick does.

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

// blessed says the person blessed model of p (Blessed, BlessedIDs).
func blessed(p proto.ModelProvider, model string) bool {
	return p.Blessed || slices.Contains(p.BlessedIDs, model)
}

// blessedAt says model of the provider at url cannot honour zero
// retention and the person blessed it: a switch to it goes without ZDR,
// unasked.
func (c config) blessedAt(url, model string) bool {
	mp, ok := c.providerAt(url)
	return ok && noZDR(mp, model) && blessed(mp, model)
}

// zdrMeta is the model option's _meta.dun: the policy the session runs
// under now.
type zdrMeta struct {
	Data string `json:"data"` // zdr, or off on a model the person confirmed or blessed
	// Blessed: off because the person blessed the model in use.
	Blessed bool `json:"blessed,omitempty"`
}

func (c config) dataMeta() sdk.Meta {
	m := zdrMeta{Data: datapolicy.Name(c.policy())}
	if st := c.settings; st != nil && m.Data == datapolicy.Off {
		m.Blessed = c.blessedAt(st.URL, st.Model)
	}
	b, _ := json.Marshal(m)
	return sdk.Meta{"dun": json.RawMessage(b)}
}

// noZdrMeta is a model choice's mark when its provider cannot honour zero
// retention: what the desk shows and asks about before using it.
type noZdrMeta struct {
	NoZdr string `json:"noZdr"` // "no ZDR", or "no ZDR · blessed"
	Warn  string `json:"warn"`  // the question before using it without; on a blessed one, what it means
	// Blessed: the person blessed it, so it is used without the question.
	Blessed bool `json:"blessed,omitempty"`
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
	mark := noZdrMeta{NoZdr: datapolicy.NoZDRMark, Warn: noZdrWarn(o.Name, p.Name)}
	if blessed(p, o.Name) {
		mark = noZdrMeta{NoZdr: datapolicy.NoZDRBlessedMark, Blessed: true,
			Warn: o.Name + " can't honour zero data retention; you blessed it, so it runs without ZDR and without asking"}
	}
	b, _ := json.Marshal(mark)
	o.Meta = sdk.Meta{"dun": json.RawMessage(b)}
	o.Description = sdk.Ptr(mark.NoZdr + ": " + mark.Warn)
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
