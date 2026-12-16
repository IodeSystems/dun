package tui

import (
	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
)

// A model that cannot honour zero data retention (aw4
// i_1m9yvy5ckc4bsps5trt7m8; docs/dun-acp.md "The data policy"): every
// engine asks for ZDR, and a model whose provider cannot honour it runs
// only when the person confirms that pick, as the desk's "Use it without
// ZDR" does. /model marks such a model's rows "no ZDR"; picking one (from
// the list, or /model <name>) asks on the status line, Cancel on the left
// and Use it on the right, and the yes restarts the engine with --data
// off (TuiOpts.Data). The next switch to any model asks for ZDR again.

// noZDRMark is the picker's mark on a model that cannot honour ZDR, as
// the desk's (ACP _meta.dun.noZdr).
const noZDRMark = "no ZDR"

// providerNoZDR says whether p's models cannot honour zero retention. It
// may ask p for its model list (datapolicy.Gateway), so the picker asks
// it with the model list, off the update loop.
func providerNoZDR(p dunconfig.ProviderConfig) bool {
	return !datapolicy.Honours(p, datapolicy.Default)
}

// modelsNoZDR is the models of ids a gateway's list marks as unable to
// honour zero retention, when provider p can (noZDR false: a provider that
// cannot marks every model already).
func modelsNoZDR(p dunconfig.ProviderConfig, noZDR bool, ids []string) []string {
	if noZDR {
		return nil
	}
	return dunconfig.NoZDRModels(p.URL, ids)
}

// setModelNoZDRIDs keeps provider's per-model marks for the picker.
func (m *tuiModel) setModelNoZDRIDs(provider string, ids []string) {
	if m.modelNoZDRID == nil {
		m.modelNoZDRID = map[string]map[string]bool{}
	}
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	m.modelNoZDRID[provider] = set
}

// noZDR is providerNoZDR for a pick: the picker's answer when it has one,
// else asked now. The saved provider is asked, with its account_zdr; the
// one p names is when it is not saved.
func (m tuiModel) noZDR(p dunconfig.ProviderConfig) bool {
	if v, ok := m.modelNoZDR[p.Name]; ok {
		return v
	}
	if saved, ok := dunconfig.LoadConfig().Named(p.Name); ok {
		p = saved
	}
	return providerNoZDR(p)
}

// confirmNoZDR asks before switching to model on p, which cannot honour
// zero retention: enter uses it without (--data off), esc (or any other
// key) keeps the model in use.
func (m *tuiModel) confirmNoZDR(p dunconfig.ProviderConfig, model string, persist bool) {
	q := model + " can't honour zero data retention: " + p.Name + " may keep this session's data  ·  esc cancel · enter use it"
	m.askChoice(q, map[string]func(*tuiModel){
		"enter": func(m *tuiModel) {
			m.switchModelData(p, model, persist, datapolicy.Off)
			if m.switchNote != "" {
				m.switchNote += " · without zero data retention"
			}
		},
	})
}
