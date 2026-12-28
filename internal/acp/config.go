package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/sandbox"
	"github.com/iodesystems/dun/proto"
)

// Session config options (docs/acp.md, "Config options"): the model and the
// thinking level. The engine owns both: the bridge keeps the last event of
// each kind it lists them from (settings, the effort command, models) and
// sends the same controls the other clients send. A change from any client
// is a config_option_update.

const (
	optModel  = "model"
	optEffort = "effort"
)

// configWait bounds session/new's wait for the model list and the
// session's settings: the response carries the options when they come in
// time, a config_option_update when they come later. None by default
// (Carl 2026-12-11, "dun starting should be INSTANT"): the response carries
// the provisional model option (provisionalConfig) and what the engine
// said by then, and the rest follows as config_option_update, which ACP
// clients take at any time. It was 5s, which held session/new for the
// engine's whole start and its model list. A variable for tests.
var configWait = configWaitDefault

const configWaitDefault time.Duration = 0

// setWait bounds set_config_option's wait for the engine to report the new
// value; a model switch starts a new engine.
const (
	setWait    = 15 * time.Second
	switchWait = 2 * time.Minute
)

// config is what the options are made from: the latest of each event.
type config struct {
	settings  *proto.Settings
	effort    *proto.CommandSpec
	providers []proto.ModelProvider
	models    bool // a models event came
	// The stop conditions (until.go): the engine's, and a goal chosen
	// here that waits for its prompt's text.
	until       *proto.Until
	goalPending *pendingGoal
	// provisional is the model a new session starts on as dun's config
	// names it, and saved the saved providers: the model option until the
	// engine's settings and model list come (provisionalConfig).
	provisional *proto.Settings
	saved       []proto.ModelProvider
}

// provisionalConfig is what the bridge knows of a new session's model
// without its engine: the main role as dun's config and environment
// resolve it (the engine resolves it the same way, with no --model), and
// the saved providers. session/new offers the model option from it, so an
// editor that re-applies a saved model (JetBrains: only when the response
// has a model option) can, though the engine is slow to report (a dund
// upgrading, an engine slow to start). The engine's settings replace it.
// A variable for tests.
var provisionalConfig = func() (*proto.Settings, []proto.ModelProvider) {
	c := dunconfig.LoadConfig()
	var saved []proto.ModelProvider
	for _, p := range c.ProviderList() {
		mk := datapolicy.MarksOf(p, nil)
		saved = append(saved, proto.ModelProvider{Name: p.Name, URL: p.URL, Data: datapolicy.Can(p), NoZDR: mk.NoZDR, Blessed: mk.Blessed, BlessedIDs: mk.BlessedIDs})
	}
	r := c.Resolve(dunconfig.FacetMain, nil, os.Getenv)
	if !r.On() {
		return nil, saved
	}
	return &proto.Settings{Model: r.Model, Provider: r.Provider, URL: r.URL, Data: string(datapolicy.Default)}, saved
}

// modelRef is what a model value switches to (dund's switch_model).
type modelRef struct{ url, model string }

// modelValue is a model's option value: provider and id, as /model names a
// role's model. A value is looked up, never parsed (ids hold "/" too).
func modelValue(provider, model string) string { return provider + "/" + model }

// modelOption is the model selector: every saved provider's models (the
// models event), grouped by provider when there are several, and the
// session's model, listed even when its provider's list did not come.
func (c config) modelOption() (*sdk.SessionConfigOption, map[string]modelRef) {
	st := c.settings
	if st == nil {
		st = c.provisional // the engine has not said yet
	}
	if st == nil || st.Model == "" {
		return nil, nil
	}
	refs := map[string]modelRef{}
	type group struct {
		name string
		opts []sdk.SessionConfigSelectOption
	}
	var groups []*group
	current := ""
	for _, p := range c.providers {
		if p.Error != "" || len(p.IDs) == 0 {
			continue
		}
		g := &group{name: p.Name}
		for _, id := range p.IDs {
			v := modelValue(p.Name, id)
			if _, dup := refs[v]; dup {
				continue
			}
			refs[v] = modelRef{url: p.URL, model: id}
			g.opts = append(g.opts, c.markData(sdk.SessionConfigSelectOption{Value: sdk.SessionConfigValueId(v), Name: id}, p))
			if p.URL == st.URL && id == st.Model {
				current = v
			}
		}
		groups = append(groups, g)
	}
	if current == "" {
		name := st.Provider
		for _, p := range c.providers {
			if p.URL == st.URL {
				name = p.Name
			}
		}
		if name == "" {
			name = st.URL
		}
		current = modelValue(name, st.Model)
		refs[current] = modelRef{url: st.URL, model: st.Model}
		opt := sdk.SessionConfigSelectOption{Value: sdk.SessionConfigValueId(current), Name: st.Model}
		i := slices.IndexFunc(groups, func(g *group) bool { return g.name == name })
		if i < 0 {
			groups = append(groups, &group{name: name})
			i = len(groups) - 1
		}
		groups[i].opts = append([]sdk.SessionConfigSelectOption{opt}, groups[i].opts...)
	}
	var opts sdk.SessionConfigSelectOptions
	if len(groups) == 1 {
		flat := sdk.SessionConfigSelectOptionsUngrouped(groups[0].opts)
		opts.Ungrouped = &flat
	} else {
		var gs sdk.SessionConfigSelectOptionsGrouped
		for _, g := range groups {
			gs = append(gs, sdk.SessionConfigSelectGroup{Group: sdk.SessionConfigGroupId(g.name), Name: g.name, Options: g.opts})
		}
		opts.Grouped = &gs
	}
	return &sdk.SessionConfigOption{Select: &sdk.SessionConfigOptionSelect{
		Meta: c.dataMeta(),
		Id:   optModel, Name: "Model", Category: sdk.Ptr(sdk.SessionConfigOptionCategoryModel),
		Description:  sdk.Ptr("The session's model; a switch restarts its engine on the same conversation (dun's /model, this session only)."),
		CurrentValue: sdk.SessionConfigValueId(current), Options: opts,
	}}, refs
}

// savedRef is a model value on a saved provider whose model list did not
// come (not yet, or it failed) to check it against: "<provider>/<model>",
// the provider a saved one. An editor re-applies the model it saved
// before the engine lists any (the provisional option); the engine's
// switch says whether the model is served.
func (c config) savedRef(value string) (modelRef, bool) {
	listed := func(name string) bool {
		return slices.ContainsFunc(c.providers, func(p proto.ModelProvider) bool {
			return p.Name == name && p.Error == "" && len(p.IDs) > 0
		})
	}
	for _, p := range c.saved {
		if m, ok := strings.CutPrefix(value, p.Name+"/"); ok && m != "" && !listed(p.Name) {
			return modelRef{url: p.URL, model: m}, true
		}
	}
	return modelRef{}, false
}

// effortName is a thinking value's name in the editor: the scale's named
// point and its value, "medium (2.5)"; another value as it is.
func effortName(v string) string {
	if n := planfile.PointName(v); n != "" {
		return n + " (" + v + ")"
	}
	return v
}

// effortOption is the thinking level: the effort command's levels and the
// one in force (its state; the settings' level before a commands event).
func (c config) effortOption() (*sdk.SessionConfigOption, []string) {
	if c.effort == nil || len(c.effort.Choices) == 0 {
		return nil, nil
	}
	current := c.effort.State
	if current == "" && c.settings != nil {
		current = c.settings.Effort
	}
	var values []string
	var opts sdk.SessionConfigSelectOptionsUngrouped
	for _, ch := range c.effort.Choices {
		values = append(values, ch.Value)
		o := sdk.SessionConfigSelectOption{Value: sdk.SessionConfigValueId(ch.Value), Name: effortName(ch.Value)}
		if ch.Description != "" {
			o.Description = sdk.Ptr(ch.Description)
		}
		opts = append(opts, o)
	}
	if current == "" {
		return nil, nil
	}
	if !slices.Contains(values, current) {
		values = append(values, current)
		opts = append(opts, sdk.SessionConfigSelectOption{Value: sdk.SessionConfigValueId(current), Name: effortName(current)})
	}
	return &sdk.SessionConfigOption{Select: &sdk.SessionConfigOptionSelect{
		Id: optEffort, Name: "Thinking", Category: sdk.Ptr(sdk.SessionConfigOptionCategoryThoughtLevel),
		Description:  sdk.Ptr("How hard the session works, on dun's effort scale (1.0-3.9): the decimal is the thinking level on its model, the integer the tier whose model it runs on when it has none of its own (dun's /effort; saved for every session)."),
		CurrentValue: sdk.SessionConfigValueId(current), Options: sdk.SessionConfigSelectOptions{Ungrouped: &opts},
	}}, values
}

// options is the full list, in the order an editor shows them.
func (c config) options() []sdk.SessionConfigOption {
	out := []sdk.SessionConfigOption{}
	if o, _ := c.modelOption(); o != nil {
		out = append(out, *o)
	}
	if o, _ := c.effortOption(); o != nil {
		out = append(out, *o)
	}
	cp, _ := c.capOption()
	out = append(out, c.modeOption(), cp)
	if o, _ := c.sandboxOption(); o != nil {
		out = append(out, *o) // sandbox.go
	}
	return out
}

func optionsKey(opts []sdk.SessionConfigOption) string {
	b, _ := json.Marshal(opts)
	return string(b)
}

// onConfig applies an event to the config; once the editor has the
// options (live), a change is a config_option_update, unless a
// set_config_option is under way, whose response carries it.
func (s *session) onConfig(apply func(c *config)) {
	s.mu.Lock()
	apply(&s.cfg)
	close(s.cfgWake)
	s.cfgWake = make(chan struct{})
	opts := s.cfg.options()
	key := optionsKey(opts)
	send := s.cfgLive && s.setting == 0 && key != s.cfgSent
	if send {
		s.cfgSent = key
	}
	mode := s.modeChanged() // the model's dunctl mode (modes.go)
	s.mu.Unlock()
	if send {
		s.update(sdk.SessionUpdate{ConfigOptionUpdate: &sdk.SessionConfigOptionUpdate{ConfigOptions: opts}})
	}
	if mode != nil {
		s.update(*mode)
	}
}

// effortSpec is the effort command in a commands event, nil without one.
func effortSpec(c *proto.Commands) *proto.CommandSpec {
	for i := range c.Items {
		if c.Items[i].Name == "effort" {
			spec := c.Items[i]
			return &spec
		}
	}
	return nil
}

// awaitConfig waits, up to configWait, for the model list and the
// session's settings and thinking levels.
func (s *session) awaitConfig(ctx context.Context) {
	if configWait <= 0 {
		return
	}
	deadline := time.After(configWait)
	for {
		s.mu.Lock()
		have := s.cfg.models && s.cfg.settings != nil && s.cfg.effort != nil
		wake := s.cfgWake
		s.mu.Unlock()
		if have {
			return
		}
		select {
		case <-wake:
		case <-deadline:
			return
		case <-ctx.Done():
			return
		}
	}
}

// liveConfig is the options the editor gets in a session/new or load
// response; from now on a change is a config_option_update.
func (s *session) liveConfig() []sdk.SessionConfigOption {
	s.mu.Lock()
	defer s.mu.Unlock()
	opts := s.cfg.options()
	s.cfgSent, s.cfgLive = optionsKey(opts), true
	return opts
}

func invalidValue(id, value, why string) error {
	return sdk.NewInvalidParams(map[string]any{"error": why, "configId": id, "value": value})
}

// pickedModel is what a model value switches to. A value the option does
// not list yet waits, up to setWait, for the engine's model list: a pick
// can come before it, from the menu a desk had before a reopened session's
// list reached it (a cold engine answers "models" late). Then the value is checked against the list; a
// value on a saved provider whose list failed or did not come is taken as
// it is (savedRef). cfg is the config it was checked against.
func (s *session) pickedModel(ctx context.Context, value string) (modelRef, config, error) {
	deadline := time.After(setWait)
	for {
		s.mu.Lock()
		cfg := s.cfg
		wake := s.cfgWake
		s.mu.Unlock()
		_, refs := cfg.modelOption()
		if ref, ok := refs[value]; ok {
			return ref, cfg, nil
		}
		late := false
		if !cfg.models && waitsForEngine(s.id) { // a sub-agent's engine lists none (server.go)
			observed(s, "models-wait")
			select {
			case <-wake:
				continue
			case <-deadline:
				late = true
			case <-ctx.Done():
				return modelRef{}, cfg, ctx.Err()
			case <-s.ctx.Done():
				return modelRef{}, cfg, errors.New("the editor's connection ended")
			}
		}
		if ref, ok := cfg.savedRef(value); ok {
			return ref, cfg, nil
		}
		why := notOffered(value, refs)
		if late {
			why += "; dun did not list its models in " + setWait.String()
		}
		return modelRef{}, cfg, invalidValue(optModel, value, why)
	}
}

// notOffered says a model value is not in the session's model list as it
// is now, and names the values in it (the first ten, and how many more).
// A menu that follows the session (the gateway sends a reopened session's
// new list, docs/dun-acp.md) cannot pick one: it is a hand-sent value, or
// a pick sent before the new list reached the desk.
func notOffered(value string, refs map[string]modelRef) string {
	vals := slices.Sorted(maps.Keys(refs))
	more := ""
	if len(vals) > 10 {
		more = fmt.Sprintf(" and %d more", len(vals)-10)
		vals = vals[:10]
	}
	if len(vals) == 0 {
		return "model " + value + " is not in this session's model list, which is empty now"
	}
	return "model " + value + " is not in this session's model list, which now has " + strings.Join(vals, ", ") + more
}

// setConfig is set_config_option: the control another client would send,
// then a wait for the engine to report the value. It answers with the full
// list as it is then.
//
// withoutZDR is the person's confirmation, on a model pick, of a model that
// cannot honour zero data retention (the request's _meta.dun.withoutZdr).
func (s *session) setConfig(ctx context.Context, id, value string, withoutZDR bool) ([]sdk.SessionConfigOption, error) {
	s.mu.Lock()
	cfg := s.cfg
	waiting := len(s.prompts) > 0
	s.mu.Unlock()
	var cmd any
	var done func(c config) bool
	wait := setWait
	switch id {
	case optModel:
		var ref modelRef
		var err error
		if ref, cfg, err = s.pickedModel(ctx, value); err != nil {
			return nil, err
		}
		// Zero retention, always (data.go): a model whose provider cannot
		// honour it goes only with the person's confirmation of this pick
		// (_meta.dun.withoutZdr), and then without it; any other switch
		// asks for it again.
		data := ""
		if cfg.blessedAt(ref.url, ref.model) {
			data = datapolicy.Off // blessed: without ZDR, unasked
		} else if !cfg.honoursAt(ref.url, ref.model) {
			if !withoutZDR {
				return nil, invalidValue(id, value, datapolicy.Refusal(datapolicy.Default, ref.model)+
					": confirm this model without zero data retention to use it")
			}
			data = datapolicy.Off
		}
		done = func(c config) bool {
			return c.settings != nil && c.settings.URL == ref.url && c.settings.Model == ref.model
		}
		if done(cfg) {
			return s.liveConfig(), nil
		}
		// The switch restarts the engine: a turn that is generating would
		// end with no done, and its prompt would never be answered. A turn
		// that waits on an open question is safe: the restart suspends the
		// question, the new engine asks it again, and its answer goes on
		// with the turn (turns.go, onDone).
		if waiting && !s.questionOnly() {
			return nil, sdk.NewInvalidRequest(map[string]any{"error": "a prompt of this session is running: switch the model after it ends, answer its question, or cancel it"})
		}
		cmd = &proto.SwitchModel{URL: ref.url, Model: ref.model, Data: data}
		wait = switchWait
	case optEffort:
		_, values := cfg.effortOption()
		if !slices.Contains(values, value) {
			return nil, invalidValue(id, value, "not one of the thinking option's values")
		}
		done = func(c config) bool { return c.effort != nil && c.effort.State == value }
		if done(cfg) {
			return s.liveConfig(), nil
		}
		cmd = &proto.ControlCmd{ID: "effort", Action: value}
	case optSandbox, optSandboxOld:
		// sandbox.go: a sandbox the engine restarts at (dund
		// switch_sandbox). The gateway in front has asked the person
		// before a loosening; the bridge checks it is a sandbox.
		_, values := cfg.sandboxOption()
		want, err := sandbox.Lookup(value)
		if err != nil || (!slices.Contains(values, value) && !sandbox.IsRef(value)) {
			return nil, invalidValue(id, value, "not one of the sandbox option's values")
		}
		done = func(c config) bool { return c.settings != nil && sandboxStamp(c.settings.Box) == want }
		if done(cfg) {
			return s.liveConfig(), nil
		}
		if waiting && !s.questionOnly() {
			return nil, sdk.NewInvalidRequest(map[string]any{"error": "a prompt of this session is running: change the sandbox after it ends, answer its question, or cancel it"})
		}
		cmd = &proto.SwitchSandbox{Sandbox: value}
		wait = switchWait
	case optMode, optTurnCap:
		var err error
		if cmd, done, err = s.setUntil(id, value); err != nil {
			return nil, err
		}
		if cmd == nil { // in force already, or a goal that waits for its prompt
			return s.liveConfig(), nil
		}
	default:
		return nil, sdk.NewInvalidParams(map[string]any{"error": "no such config option", "configId": id})
	}

	cid := s.link0().nextCID("cfg")
	acked := make(chan string, 1)
	s.mu.Lock()
	s.setting++
	s.cfgAcks[cid] = acked
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.setting--
		delete(s.cfgAcks, cid)
		s.mu.Unlock()
	}()
	if err := s.send(cid, cmd); err != nil {
		return nil, err
	}
	deadline := time.After(wait)
	for {
		s.mu.Lock()
		ok := done(s.cfg)
		wake := s.cfgWake
		s.mu.Unlock()
		if ok {
			return s.liveConfig(), nil
		}
		select {
		case <-wake:
		case msg := <-acked:
			return nil, sdk.NewInternalError(map[string]any{"error": msg, "configId": id})
		case <-deadline:
			return nil, sdk.NewInternalError(map[string]any{"error": "dun did not report the new value in " + wait.String(), "configId": id})
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.ctx.Done():
			return nil, errors.New("the editor's connection ended")
		}
	}
}

// cfgAck hands a set_config_option's error ack to it; false when re is not
// one.
func (s *session) cfgAck(re, msg string) bool {
	s.mu.Lock()
	ch := s.cfgAcks[re]
	s.mu.Unlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- msg:
	default:
	}
	return true
}
