package main

import (
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/modelperm"
	shim "github.com/iodesystems/openai-claude-api-shim"
)

// The session's data policy (internal/datapolicy; docs/dun-acp.md "The data
// policy"): resolved once at the engine's start (--data, else config.json's
// data_policy, else zdr) and carried by every client it builds; a change is
// a restart (proto.SwitchData), as a model switch is.

// engineData is the policy this engine runs under, for the settings event.
var engineData llm.DataPolicy

// honoursData is the harness's check before it builds a client: whether
// model on provider ("" the session's own, main) can take a request under
// p, or the person blessed it (its client is then built without it:
// clientCachePolicy's datapolicy.Under).
func honoursData(fc dunconfig.DunConfig, main dunconfig.ProviderConfig) func(provider, model string, p llm.DataPolicy) bool {
	return func(provider, model string, p llm.DataPolicy) bool {
		pc := main
		if provider != "" {
			named, ok := fc.Named(provider)
			if !ok {
				return true // not logged in: the client's build says so
			}
			pc = named
		}
		return datapolicy.Allowed(pc, model, p)
	}
}

// dataName is the settings event's Data: "" for off.
func dataName(p llm.DataPolicy) string { return string(p) }

// priceOf is the harness's PriceOf (harness/modelgate.go): provider ("" the
// session's own, main) and model's price per million tokens, from dun's
// price table (prices.json over the shim's list). A provider on the
// person's own machines has no per-token price: 0, known.
func priceOf(fc dunconfig.DunConfig, main dunconfig.ProviderConfig, prices shim.Prices) func(provider, model string) (modelperm.Price, bool) {
	return func(provider, model string) (modelperm.Price, bool) {
		pc := main
		if provider != "" {
			if named, ok := fc.Named(provider); ok {
				pc = named
			}
		}
		if pc.URL != "" && datapolicy.OwnHosts(pc.URL) {
			return modelperm.Price{}, true
		}
		p, ok := shim.PriceOf(prices, model)
		if !ok {
			return modelperm.Price{}, false
		}
		return modelperm.Price{Input: p.Input, Output: p.Output}, true
	}
}
