package harness

import (
	"errors"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/datapolicy"
)

// Zero data retention (aw4 i_1m9yt6q8eaxjja88apc7vs; docs/dun-acp.md "The
// data policy"): Config.DataPolicy is what every client this harness builds
// asks for, zero retention (cmd/dun), on every request: tier models, side
// calls on them, sub-agents on other models. Config.Client, the session's
// own model, carries the engine's --data: zero retention too, unless the
// person confirmed that model without it when they picked it. agentkit
// refuses a request the endpoint cannot be asked for before a byte is sent
// (llm.ErrDataPolicyUnsupported); dun checks first where it can say why
// (HonoursData) and words every refusal "no ZDR route for <model>".
//
// Nothing here loosens it. A sub-agent on the session's own model shares
// its client (the person's pick); on any other model its client is built
// under Config.DataPolicy, and a model that cannot honour it is refused.
// A tier that cannot honour it falls to the child default under the same
// policy, which is refused in turn if it cannot either. A side call whose
// tier cannot is on the session's model, as any tier failure is. A
// sub-agent's model without ZDR is asked about as a model approval
// (modelgate.go): refused without the person's yes.

// DataPolicy is the policy this harness's requests carry.
func (h *Harness) DataPolicy() llm.DataPolicy { return h.cfg.DataPolicy }

// canBuildClients says whether h can build a client for a named model.
func (h *Harness) canBuildClients() bool {
	return h.cfg.ClientForPolicy != nil || h.cfg.ClientFor != nil
}

// buildClient is a client for provider and model under h's policy.
func (h *Harness) buildClient(provider, model string) (ChildClient, error) {
	return h.buildClientUnder(provider, model, h.cfg.DataPolicy)
}

// buildClientUnder is a client for provider and model under p: refused,
// with dun's words, when the provider cannot honour p.
func (h *Harness) buildClientUnder(provider, model string, p llm.DataPolicy) (ChildClient, error) {
	if !h.honours(provider, model, p) {
		return ChildClient{}, &datapolicy.Error{Policy: p, Model: model}
	}
	if h.cfg.ClientForPolicy != nil {
		return h.cfg.ClientForPolicy(provider, model, p)
	}
	if h.cfg.ClientFor == nil {
		return ChildClient{}, errors.New("this session builds no client for another model")
	}
	if p != h.cfg.DataPolicy {
		// ClientFor's clients carry the session's policy: a stricter one
		// cannot be had from it.
		return ChildClient{}, &datapolicy.Error{Policy: p, Model: model}
	}
	return h.cfg.ClientFor(provider, model)
}

// honours says whether model on provider ("" this session's) can take a
// request under p: it honours p, or the person blessed it (its client is
// then built without the policy: datapolicy.Under).
func (h *Harness) honours(provider, model string, p llm.DataPolicy) bool {
	if p == llm.DataPolicyUnset || h.cfg.HonoursData == nil {
		return true
	}
	return h.cfg.HonoursData(provider, model, p)
}

// dataRefusal is err in dun's words when it is a data policy refusal, else
// nil.
func (h *Harness) dataRefusal(err error, model string) error {
	if !datapolicy.IsRefusal(err) {
		return nil
	}
	var mine *datapolicy.Error
	if errors.As(err, &mine) {
		return err
	}
	p := h.cfg.DataPolicy
	var dp *llm.DataPolicyError
	if errors.As(err, &dp) && dp.Asked != "" {
		p = dp.Asked
	}
	if p == llm.DataPolicyUnset {
		p = llm.DataPolicyZDR // a refusal from the account's own settings
	}
	return &datapolicy.Error{Policy: p, Model: model, Err: err}
}
