package main

import (
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
)

// The session's data policy (internal/datapolicy; docs/dun-acp.md "The data
// policy"): resolved once at the engine's start (--data, else config.json's
// data_policy, else zdr) and carried by every client it builds; a change is
// a restart (proto.SwitchData), as a model switch is.

// engineData is the policy this engine runs under, for the settings event.
var engineData llm.DataPolicy

// honoursData is the harness's check before it builds a client: whether
// provider ("" the session's own, main) can take a request under p.
func honoursData(fc dunconfig.DunConfig, main dunconfig.ProviderConfig) func(provider string, p llm.DataPolicy) bool {
	return func(provider string, p llm.DataPolicy) bool {
		pc := main
		if provider != "" {
			named, ok := fc.Named(provider)
			if !ok {
				return true // not logged in: the client's build says so
			}
			pc = named
		}
		return datapolicy.Honours(pc, p)
	}
}

// dataName is the settings event's Data: "" for off.
func dataName(p llm.DataPolicy) string { return string(p) }
