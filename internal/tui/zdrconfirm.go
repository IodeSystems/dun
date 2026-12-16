package tui

import (
	"strings"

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

// A blessing (dunconfig's bless; docs/dun-acp.md "The data policy") is the
// person's word that a provider, or one model of it, may run without ZDR:
// its no-ZDR models are still marked, "no ZDR · blessed", and a pick of
// one switches at once, with --data off, unasked. Only the person
// blesses: /model bless <provider>[/<model>], /model unbless …, or ctrl+b
// on the picker's row.

// setModelBlessed keeps provider's blessings for the picker.
func (m *tuiModel) setModelBlessed(provider string, whole bool, ids []string) {
	if m.modelBlessed == nil {
		m.modelBlessed = map[string]bool{}
	}
	if m.modelBlessedID == nil {
		m.modelBlessedID = map[string]map[string]bool{}
	}
	m.modelBlessed[provider] = whole
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	m.modelBlessedID[provider] = set
}

// rowBlessed says the picker's row r is blessed.
func (m tuiModel) rowBlessed(r modelRow) bool {
	return m.modelBlessed[r.provider] || m.modelBlessedID[r.provider][r.id]
}

// blessedPick says model on p is blessed: by the picker's answer, or the
// saved config now (a blessing made since the list came).
func (m tuiModel) blessedPick(p dunconfig.ProviderConfig, model string) bool {
	if m.rowBlessed(modelRow{p.Name, model}) {
		return true
	}
	if saved, ok := dunconfig.LoadConfig().Named(p.Name); ok {
		p = saved
	}
	return datapolicy.Blessed(p, model)
}

// toggleBless blesses the picker's row r, or unblesses it when blessed by
// itself (a model of a provider blessed whole is unblessed with the
// provider: /model unbless <provider>).
func (m *tuiModel) toggleBless(r modelRow) {
	if m.modelBlessed[r.provider] {
		m.blessNote(r.provider+" is blessed whole — /model unbless "+r.provider+" for the normal rules", false)
		return
	}
	m.bless(r.provider, r.id, !m.modelBlessedID[r.provider][r.id])
}

// bless saves provider's (or its model's) blessing through the one
// writer, and the picker's marks follow.
func (m *tuiModel) bless(provider, model string, on bool) {
	op := dunconfig.ProviderOp{Op: "unbless", Name: provider, Model: model}
	if on {
		op.Op = "bless"
	}
	msg, err := dunconfig.ApplyProviderOp(op)
	if err != nil {
		m.blessNote(err.Error(), true)
		return
	}
	if p, ok := dunconfig.LoadConfig().Named(provider); ok {
		ids := p.BlessedModels
		if p.Kind == dunconfig.ProviderPeer {
			ids = append(ids, datapolicy.MarksOf(p, nil).BlessedIDs...)
		}
		m.setModelBlessed(provider, p.Blessed, ids)
	}
	m.blessNote(msg, false)
}

// blessNote says what a blessing did: on the status line while the
// picker is open, else in the conversation.
func (m *tuiModel) blessNote(msg string, bad bool) {
	if bad {
		m.append(StErr.Render(msg))
		return
	}
	m.appendNotice(convoEntry{collapsed: okNotice(msg)})
}

// blessSlash is /model bless <provider>[/<model>] and /model unbless ….
func (m *tuiModel) blessSlash(args []string) {
	if len(args) != 2 {
		m.append(StErr.Render("usage: /model bless <provider>[/<model-id>] · /model unbless <provider>[/<model-id>] (unbless <provider> takes back all of it)"))
		return
	}
	provider, model, _ := strings.Cut(args[1], "/")
	m.bless(provider, model, args[0] == "bless")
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
