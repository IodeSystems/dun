// Package dunconfig is dun's saved settings and where they live.
//
// Config — persisted LLM settings so you don't re-pass --url/--model/--key every
// run. `dun -config` runs the wizard (re-run it any time to reconfigure);
// settings save to $DUN_HOME/config.json (default ~/.dun/config.json, 0600).
//
// Precedence when dun starts: CLI flag > env (DUN_URL/DUN_MODEL/DUN_LLM_KEY) >
// config file (facets, then the old top-level fields). So a one-off `--model
// X` still wins for a single run without touching the saved config. Every
// model role resolves the same way (facets.go).
//
// There is no built-in provider (USER 2026-10-22): dun talks to nothing until
// a provider is logged in (/login, `dun --setup`) or named by flag or env.
package dunconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	shim "github.com/iodesystems/openai-claude-api-shim"
)

func DundLog() string { return DunHome() + "/dund.log" }

// ProviderOpenAI is the one kind of provider today: any OpenAI-compatible
// endpoint (/v1/models, /v1/chat/completions), with an optional bearer key.
// Specific providers (OpenRouter, Anthropic, Azure…) come later as kinds.
const ProviderOpenAI = "openai"

type DunConfig struct {
	URL   string `json:"url,omitempty"`
	Model string `json:"model,omitempty"`
	Key   string `json:"key,omitempty"`
	// Providers are the endpoints /model lists models from, each with its own
	// key. Provider names the one in use. URL and Key above stay the active
	// provider's, written on every switch, so a config with no providers (or
	// a binary that predates them) still means what it says.
	Provider  string           `json:"provider,omitempty"`
	Providers []ProviderConfig `json:"providers,omitempty"`
	// Provider-retry budgets, persisted so an endpoint that needs them does not
	// need the env vars on every launch. Precedence: CLI flag > env
	// (DUN_RETRY_BUDGET / DUN_TURN_RETRY_BUDGET) > these fields > the built-in
	// defaults. Empty = unset; a negative value means unbounded (request scope).
	RetryBudget     string `json:"retry_budget,omitempty"`
	TurnRetryBudget string `json:"turn_retry_budget,omitempty"` // "0" disables turn-scope retry
	// Retry5xxAttempts is how many times a 5xx is retried (/retry attempts);
	// 0 is agentkit's default (5). DUN_RETRY_5XX_ATTEMPTS wins over it.
	Retry5xxAttempts int `json:"retry_5xx_attempts,omitempty"`
	// SpendBudget is the monthly budget, in USD, that dun spend counts down.
	// Anthropic has no balance to read, so it is a figure the user sets; 0 is none.
	SpendBudget float64 `json:"spend_budget_usd,omitempty"`
	// The last real figure read off the Console (/usage spend reconcile)
	// is state, not a setting: State.SpendKnown, in state.json (state.go).
	// Loops is /context config loops: how far dun's loop detection goes (loopscmd.go).
	Loops LoopConfig `json:"loops,omitzero"`
	// VisionModel describes images for a model that cannot read them (a model
	// id, on the active provider unless VisionProvider names another
	// logged-in one). Empty: a message with images to such a model is
	// refused. See images.go.
	VisionModel    string `json:"vision_model,omitempty"`
	VisionProvider string `json:"vision_provider,omitempty"`
	// NoUpdates is /upgrade off: a release build does not check for new
	// releases (release.go). Other builds never do.
	NoUpdates bool `json:"no_updates,omitempty"`
	// NoConfigReload: dund does not restart engines when this file (or
	// global-model.json, or a workspace's dun.json) is edited; each engine
	// keeps the config it started with until it next starts
	// (docs/sessions-and-dund.md "Config edits"). Also DUN_NO_CONFIG_RELOAD=1
	// in dund's environment.
	NoConfigReload bool `json:"no_config_reload,omitempty"`
	// Reasoning is providerConfig.Reasoning for a config with no providers.
	Reasoning string `json:"reasoning,omitempty"`
	// Facets are the models dun uses, by role (FacetMain and the others):
	// which saved provider serves each, the model id, and an optional effort.
	// Every role resolves through Resolve (facets.go): flag > env > this map
	// > the old fields above (model, vision_model) > a default. Writers
	// (/model use) write this map; the old fields are read, not migrated.
	Facets map[string]Facet `json:"facets,omitempty"`
	// Tiers are the model tiers a sub-agent or a side call runs on (low,
	// medium, high; the old names fast, work, think are read; tiers.go). Only this file names their models: a repo's
	// dun.json may set use and default_tier, nothing else.
	Tiers       map[string]Tier `json:"tiers,omitempty"`
	DefaultTier string          `json:"default_tier,omitempty"`
	// SideCalls is the tier (or "session") of each automatic side call, by
	// kind; a kind not here has DefaultSideCalls'.
	SideCalls map[string]string `json:"side_calls,omitempty"`
	// Profile is the person's default work-style profile for a new session
	// (vanilla or task-driver; docs/sessions.md "Profiles"): below
	// --profile and DUN_PROFILE, above vanilla.
	Profile string `json:"profile,omitempty"`
	// Outbox is the person's outbox setting (docs/modes-plan.md "What the
	// harness enforces"; internal/outbox): true on, false off, unset the
	// default (off for a new install; dun-acp's gateway keeps it on for a
	// person whose record shows they used it). Below --outbox and
	// DUN_OUTBOX; a desk's pick per session overrides it.
	Outbox *bool `json:"outbox,omitempty"`
	// Nudges is each nudge's on and knob values, by the registry's name
	// (harness/nudges.go, docs/nudges.md). A flag or env var wins over it.
	Nudges map[string]NudgeSetting `json:"nudges,omitempty"`
	// TitleForUser false leaves the title_for_user field out of every tool's
	// schema (harness/titleforuser.go); unset is on. A provider's own
	// title_for_user wins over it; DUN_TITLE_FOR_USER=0 or 1 over both.
	TitleForUser *bool `json:"title_for_user,omitempty"`
	// BlessedAgents are the ACP agents other than dun (Claude Code, Codex,
	// any agent dun-acp starts), by dun-acp's id for them (its
	// /a/<id>/acp), that the person blessed: starting one is a model pick
	// that cannot honour zero data retention (docs/dun-acp.md "The data
	// policy"), and a blessed one starts without asking, marked "no ZDR ·
	// blessed". blessed_models' list, for agents.
	BlessedAgents []string `json:"blessed_agents,omitempty"`
	// SessionReview is dun-acp's session review (docs/dun-acp.md "The
	// session review"): where an approved harness item is filed. Nil: the
	// defaults (DefaultHarnessTracker).
	SessionReview *SessionReview `json:"session_review,omitempty"`

	// adopted is what LoadConfigFile filled in from global-model.json
	// (adoptGlobalModel): read, never the person's own, so never saved
	// (savedForm).
	adopted *adoptedModel
}

// adoptedModel is the top-level fields adoptGlobalModel set.
type adoptedModel struct{ URL, Key, Model, Provider string }

// AgentBlessed says the person blessed the ACP agent id (BlessedAgents).
func (c DunConfig) AgentBlessed(id string) bool {
	return id != "" && slices.Contains(c.BlessedAgents, id)
}

// Facet is one model role: the saved provider (ProviderConfig.Name) that
// serves it, and the model id there. An empty Provider is the active one
// (for child: the main session's). Effort is the role's effort; empty is
// the saved /effort level. main's is on the scale (1.0-3.9, a legacy level
// word migrated on load: canonMainEffort); child's is a provider level.
type Facet struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
}

// The facet roles.
const (
	FacetMain     = "main"     // the session's model
	FacetChild    = "child"    // sub-agents; empty is main's
	FacetVision   = "vision"   // reads images: chat images for a model that cannot, and page OCR
	FacetEmbed    = "embed"    // vectors for search
	FacetSegment  = "segment"  // splits text into fragments
	FacetIdentity = "identity" // a caption and tags per document
)

// FacetNames are the roles in the order they are shown.
var FacetNames = []string{FacetMain, FacetChild, FacetVision, FacetEmbed, FacetSegment, FacetIdentity}

// IsFacet says whether name is a role.
func IsFacet(name string) bool {
	for _, f := range FacetNames {
		if f == name {
			return true
		}
	}
	return false
}

// DefaultEmbedModel is the embed facet when the config names none: the
// model corrallm serves for embeddings.
const DefaultEmbedModel = "local-nomic-embed-text"

// ProviderConfig is one OpenAI-compatible endpoint: /v1/models and
// /v1/chat/completions under URL, authorized by Key.
type ProviderConfig struct {
	Name string `json:"name"`
	Kind string `json:"kind,omitempty"` // "" is providerOpenAI
	URL  string `json:"url"`
	Key  string `json:"key,omitempty"`
	// Reasoning is how the endpoint is asked to think (/effort): "" detects
	// it from the address and model; openai (reasoning_effort, what a LiteLLM
	// proxy maps per provider), openrouter, llamacpp or anthropic name it.
	Reasoning string `json:"reasoning,omitempty"`
	// EffortOff is what /effort off (and a fold) sends to this endpoint
	// instead of off: a model that cannot stop thinking refuses off
	// (Fireworks GLM-5.3: 400 on reasoning_effort "none"), and sending
	// nothing leaves its default, the most thinking. "minimal" or "low".
	// Until agentkit keeps a capability record per model (aw4
	// i_1m6v7hgpwcwrk5pbswp0w6), this is set by hand.
	EffortOff string `json:"effort_off,omitempty"`
	// FoldUserIntoToolResult: a message the person typed while a tool ran
	// goes to the model inside that tool's result ("[the user wrote, while
	// this ran] …", agentkit's ShaperPolicy.FoldUserIntoToolResult), not as
	// a user message after it. Off by default; for a chat template that
	// rejects a user message right after tool results (some llama.cpp
	// templates).
	FoldUserIntoToolResult bool `json:"fold_user_into_tool_result,omitempty"`
	// TitleForUser false: no title_for_user field in the tools' schemas for this
	// endpoint (a model that misbehaves with it); unset is the config's.
	TitleForUser *bool `json:"title_for_user,omitempty"`
	// Blessed is the person's blessing of the whole provider for zero data
	// retention (docs/dun-acp.md "The data policy"): its models that cannot
	// honour ZDR run without the confirmation, still marked "no ZDR ·
	// blessed", and no ZDR field goes to them; a model that does honour it
	// keeps it. Only the person sets it (ProviderOp bless and unbless, the
	// gateway's POST /providers/bless, the TUI's /model bless), never a
	// model, a peer's offer or a fallback.
	Blessed bool `json:"blessed,omitempty"`
	// BlessedModels are the models of this provider the person blessed one
	// by one, as Blessed blesses them all.
	BlessedModels []string `json:"blessed_models,omitempty"`
	// Gateway names this endpoint as a gateway that reads OpenRouter's
	// request fields `provider: {"zdr": true, "data_collection": "deny"}`
	// and enforces them (serves only models that retain nothing, refuses
	// the rest): "corrallm", or "provider-fields" for any other gateway
	// enforcing the same fields (GatewayCorrallm, GatewayProviderFields:
	// agentkit's llm.Gateway*). dun sends the fields under a
	// policy and counts the provider as honouring it. "" is none said:
	// corrallm is still known by its /v1/models (owned_by "corrallm";
	// gateway.go). Set from the host's provider settings (ProviderOp
	// gateway, the gateway's /setup-model).
	Gateway string `json:"gateway,omitempty"`
}

// applyBlessAgent is bless and unbless of an ACP agent other than dun.
func applyBlessAgent(cfg *DunConfig, id string, on bool) string {
	cfg.BlessedAgents = slices.DeleteFunc(cfg.BlessedAgents, func(a string) bool { return a == id })
	if on {
		cfg.BlessedAgents = append(cfg.BlessedAgents, id)
		slices.Sort(cfg.BlessedAgents)
		return id + ": blessed · starts without asking, without zero data retention, marked \"no ZDR · blessed\""
	}
	if len(cfg.BlessedAgents) == 0 {
		cfg.BlessedAgents = nil
	}
	return id + ": not blessed · each start of it is asked about first (it can't honour zero data retention)"
}

// ProviderList returns the logged-in providers. A config from before
// providers that names a URL has one, the top-level URL and Key, named after
// its host. A config with neither has none: logged out.
func (c DunConfig) ProviderList() []ProviderConfig {
	if len(c.Providers) > 0 {
		return c.Providers
	}
	if c.URL == "" {
		return nil
	}
	return []ProviderConfig{{Name: HostName(c.URL), Kind: ProviderOpenAI, URL: c.URL, Key: c.Key}}
}

// Active returns the provider in use: the one Provider names, else the one
// at the top-level URL, else the first; false when logged out.
func (c DunConfig) Active() (ProviderConfig, bool) {
	ps := c.ProviderList()
	if len(ps) == 0 {
		return ProviderConfig{}, false
	}
	for _, p := range ps {
		if p.Name == c.Provider {
			return p, true
		}
	}
	if p, ok := c.ProviderAt(c.URL); ok {
		return p, true
	}
	return ps[0], true
}

// ActiveName is the provider in use, or "" when logged out.
func (c DunConfig) ActiveName() string {
	p, _ := c.Active()
	return p.Name
}

// ProviderAt finds the provider whose URL is u.
func (c DunConfig) ProviderAt(u string) (ProviderConfig, bool) {
	for _, p := range c.ProviderList() {
		if strings.TrimRight(p.URL, "/") == strings.TrimRight(u, "/") {
			return p, true
		}
	}
	return ProviderConfig{}, false
}

// PutProvider adds p, or replaces the provider of the same name.
func (c *DunConfig) PutProvider(p ProviderConfig) {
	c.Providers = c.ProviderList()
	for i := range c.Providers {
		if c.Providers[i].Name == p.Name {
			c.Providers[i] = p
			return
		}
	}
	c.Providers = append(c.Providers, p)
}

// RemoveProvider drops the provider named name; it reports whether one was.
func (c *DunConfig) RemoveProvider(name string) bool {
	ps := c.ProviderList()
	for i, p := range ps {
		if p.Name == name {
			c.Providers = append(ps[:i:i], ps[i+1:]...)
			return true
		}
	}
	return false
}

// Named finds the saved provider called name.
func (c DunConfig) Named(name string) (ProviderConfig, bool) {
	for _, p := range c.ProviderList() {
		if p.Name == name {
			return p, true
		}
	}
	return ProviderConfig{}, false
}

// FreeName is a name for a new login at u: base, unless a saved provider
// has it for another address, then base-2, base-3… — a second local server
// is not saved over the first. A login again to the same address keeps the
// name (and replaces that one).
func (c DunConfig) FreeName(base, u string) string {
	if base == "" {
		return ""
	}
	same := func(a, b string) bool { return strings.TrimRight(a, "/") == strings.TrimRight(b, "/") }
	for i := 1; ; i++ {
		n := base
		if i > 1 {
			n = fmt.Sprintf("%s-%d", base, i)
		}
		if p, ok := c.Named(n); !ok || same(p.URL, u) {
			return n
		}
	}
}

// ProviderOp is one change to the logged-in providers, from /login, /logout
// or /model on any client, or to a role's saved pick, from /config or the
// TUI's roles window (reset, effort).
type ProviderOp struct {
	Op    string `json:"op"` // login (replaces one of the same name), logout, use, rename, reset, effort, bless, unbless, gateway
	Name  string `json:"name"`
	Kind  string `json:"kind,omitempty"` // login: "" or "openai", the only kind so far
	URL   string `json:"url,omitempty"`
	Key   string `json:"key,omitempty"`   // login: optional; again under a saved name, empty keeps the saved key
	Model string `json:"model,omitempty"` // use: an id, typed when the list is not there
	// Facet is the role use sets (FacetNames) or a tier (TierNames, its
	// effort kept); "" is main, which also makes Name the active provider.
	// A role other than main may name no provider: main's. reset: the role
	// or tier put back to its default; effort: the tier.
	Facet string `json:"facet,omitempty"`
	// Effort is effort's value for the tier Facet: a decimal (.0 to .9), a
	// level word (saved as its decimal), or "" or default (none set).
	Effort string `json:"effort,omitempty"`
	// NewName is rename's new name for Name (the login form fills a name in
	// from the address; this is how it is changed).
	NewName string `json:"new_name,omitempty"`
	// bless and unbless take Model: "" the whole provider, else one of its
	// models.
	// Gateway is gateway's value for the provider Name: "corrallm",
	// "provider-fields", or "" none (ProviderConfig.Gateway).
	Gateway string `json:"gateway,omitempty"`
	// Agent is bless's and unbless's ACP agent, by dun-acp's id for it,
	// in place of a provider (Name is then empty): BlessedAgents.
	Agent string `json:"agent,omitempty"`
}

// applyBless is bless and unbless on cfg: the provider name, or one of its
// models. Unblessing the provider takes every blessing of it back, its
// models' too: the normal rules again.
func applyBless(cfg *DunConfig, name, model string, on bool) (string, error) {
	if _, ok := cfg.Named(name); !ok {
		return "", errors.New("not logged in to " + name)
	}
	if strings.ContainsAny(model, " \t") {
		return "", errors.New("a model id is one word")
	}
	cfg.Providers = cfg.ProviderList()
	whole := false
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		if p.Name != name {
			continue
		}
		whole = p.Blessed
		switch {
		case model == "" && on:
			p.Blessed = true
		case model == "":
			p.Blessed, p.BlessedModels = false, nil
		case on:
			if !slices.Contains(p.BlessedModels, model) {
				p.BlessedModels = append(p.BlessedModels, model)
				slices.Sort(p.BlessedModels)
			}
		default:
			p.BlessedModels = slices.DeleteFunc(p.BlessedModels, func(m string) bool { return m == model })
			if len(p.BlessedModels) == 0 {
				p.BlessedModels = nil
			}
		}
	}
	what := name
	if model != "" {
		what = name + "/" + model
	}
	if !on && model != "" && whole {
		return what + ": not blessed by itself · " + name + " is blessed whole (unbless " + name + " for the normal rules)", nil
	}
	if on {
		return what + ": blessed · runs without zero data retention where it can't honour it, without asking, marked \"no ZDR · blessed\"", nil
	}
	return what + ": not blessed · zero data retention is asked for again, and a model without it is asked about", nil
}

// ApplyProviderOp changes the logged-in providers and says what it did. It
// is the one implementation: the TUI calls it directly (it must work when no
// engine can start), the engine calls it for the web and the phone. Keys
// never appear in the answer.
//
// use is /model's save on every client (the TUI's picker and typed forms,
// the engine's /model for an editor or the web): one writer, so the two
// cannot save a pick differently. reset and effort are the TUI roles
// window's x and e and the engine's /config reset and /config effort, the
// same way (Carl 2026-12-09).
func ApplyProviderOp(op ProviderOp) (string, error) {
	cfg := LoadConfig()
	name := strings.TrimSpace(op.Name)
	switch {
	case op.Op == "use" && name == "" && op.Facet != "" && op.Facet != FacetMain:
		return applyUse(cfg, op, ProviderConfig{})
	case op.Op == "reset":
		return applyReset(cfg, op.Facet)
	case op.Op == "effort":
		return applyTierEffort(cfg, op.Facet, op.Effort)
	case (op.Op == "bless" || op.Op == "unbless") && strings.TrimSpace(op.Agent) != "":
		id := strings.TrimSpace(op.Agent)
		if name != "" {
			return "", errors.New("bless a provider (name) or an agent (agent), not both")
		}
		if strings.ContainsAny(id, " \t/") {
			return "", errors.New("an agent id is one word")
		}
		msg := applyBlessAgent(&cfg, id, op.Op == "bless")
		if err := SaveConfig(cfg); err != nil {
			return "", fmt.Errorf("failed to save config: %w", err)
		}
		return msg, nil
	}
	if name == "" || strings.ContainsAny(name, " \t") {
		return "", errors.New("a provider name is one word")
	}
	var msg string
	switch op.Op {
	case "login":
		if op.Kind != "" && op.Kind != ProviderOpenAI {
			return "", errors.New("no provider kind " + op.Kind + " yet: " + ProviderOpenAI + " (any OpenAI-compatible endpoint) is the one there is")
		}
		u := strings.TrimRight(strings.TrimSpace(op.URL), "/")
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return "", errors.New("the URL starts with http:// or https://")
		}
		p := ProviderConfig{Name: name, Kind: ProviderOpenAI, URL: u, Key: strings.TrimSpace(op.Key)}
		old, exists := cfg.Named(name)
		if exists && p.Key == "" {
			p.Key = old.Key
		}
		if exists {
			p.Blessed, p.BlessedModels = old.Blessed, old.BlessedModels // a login again is the same account
			p.Gateway = old.Gateway
		}
		_, loggedIn := cfg.Active()
		wasDefault := exists && cfg.ActiveName() == name
		cfg.PutProvider(p)
		switch {
		case wasDefault:
			cfg.Provider, cfg.URL, cfg.Key = p.Name, p.URL, p.Key
		case !loggedIn: // the first login is the default; the model comes next
			cfg.Provider, cfg.URL, cfg.Key, cfg.Model = p.Name, p.URL, p.Key, ""
			cfg.SetFacet(FacetMain, Facet{})
		}
		msg = fmt.Sprintf("logged in to %s · %s · %s", name, u, KeyNote(p.Key))
	case "logout":
		if _, ok := cfg.Named(name); !ok {
			return "", errors.New("not logged in to " + name)
		}
		wasDefault := cfg.ActiveName() == name
		cfg.RemoveProvider(name)
		msg = "logged out of " + name
		if wasDefault || cfg.Facets[FacetMain].Provider == name {
			cfg.SetFacet(FacetMain, Facet{}) // the model comes next, as with the old field
		}
		switch {
		case len(cfg.Providers) == 0:
			cfg.Provider, cfg.URL, cfg.Key, cfg.Model = "", "", "", ""
			msg += "; no provider is left — /login to add one"
		case wasDefault:
			next := cfg.Providers[0]
			cfg.Provider, cfg.URL, cfg.Key, cfg.Model = next.Name, next.URL, next.Key, ""
			msg += "; the default provider is now " + next.Name + " — pick a model with /model"
		}
	case "use":
		p, ok := cfg.Named(name)
		if !ok {
			// The running provider from a flag or the environment, not saved:
			// its address (and key) come with it, and the pick saves it.
			u := strings.TrimRight(strings.TrimSpace(op.URL), "/")
			if u == "" {
				return "", errors.New("not logged in to " + name)
			}
			p = ProviderConfig{Name: name, Kind: ProviderOpenAI, URL: u, Key: strings.TrimSpace(op.Key)}
		}
		return applyUse(cfg, op, p)
	case "bless", "unbless":
		m, err := applyBless(&cfg, name, strings.TrimSpace(op.Model), op.Op == "bless")
		if err != nil {
			return "", err
		}
		msg = m
	case "gateway":
		if _, ok := cfg.Named(name); !ok {
			return "", errors.New("not logged in to " + name)
		}
		g, err := ParseGateway(op.Gateway)
		if err != nil {
			return "", err
		}
		cfg.Providers = cfg.ProviderList()
		for i := range cfg.Providers {
			if cfg.Providers[i].Name == name {
				cfg.Providers[i].Gateway = g
			}
		}
		if g != "" {
			msg = name + ": a " + g + " gateway that enforces zero data retention (dun sends it the ZDR fields)"
		} else {
			msg = name + ": no gateway named (corrallm is still known by its model list)"
		}
	case "rename":
		p, ok := cfg.Named(name)
		if !ok {
			return "", errors.New("not logged in to " + name)
		}
		to := strings.TrimSpace(op.NewName)
		if to == "" || strings.ContainsAny(to, " \t") {
			return "", errors.New("a provider name is one word")
		}
		if _, taken := cfg.Named(to); taken {
			return "", errors.New(to + " is taken — /logout " + to + " first")
		}
		wasDefault := cfg.ActiveName() == name
		cfg.Providers = cfg.ProviderList()
		for i := range cfg.Providers {
			if cfg.Providers[i].Name == p.Name {
				cfg.Providers[i].Name = to // in place: the list keeps its order
			}
		}
		if wasDefault {
			cfg.Provider = to
		}
		for k, f := range cfg.Facets {
			if f.Provider == name {
				f.Provider = to
				cfg.Facets[k] = f
			}
		}
		msg = "renamed " + name + " to " + to
	default:
		return "", errors.New("no provider operation " + op.Op + " (login, logout, use, rename, reset, effort, bless, unbless, gateway)")
	}
	if err := SaveConfig(cfg); err != nil {
		return "", fmt.Errorf("failed to save config: %w", err)
	}
	return msg, nil
}

// ErrAlreadyDefault is reset's answer for a role or tier with nothing
// saved: there is nothing to reset.
var ErrAlreadyDefault = errors.New("already uses its default")

// ErrTierNoModel is effort's answer for a tier with no model: an effort on
// it would be ignored (the child default's applies).
var ErrTierNoModel = errors.New("has no model")

// applyReset is reset: facets.<role> removed, or a tier's provider, model
// and effort (its use text kept); the role is what it falls back to.
func applyReset(cfg DunConfig, role string) (string, error) {
	role = strings.ToLower(strings.TrimSpace(role))
	switch t := CanonTier(role); {
	case slices.Contains(TierNames, t):
		f := cfg.Tiers[t]
		if f.Provider == "" && f.Model == "" && f.Effort == "" {
			return "", fmt.Errorf("%s %w", t, ErrAlreadyDefault)
		}
		cfg.SetTier(t, "", "", "")
		role = t
	case IsFacet(role):
		if _, ok := cfg.Facets[role]; !ok {
			return "", fmt.Errorf("%s %w", role, ErrAlreadyDefault)
		}
		cfg.SetFacet(role, Facet{})
	default:
		return "", errors.New("no role " + role + " (" + strings.Join(FacetNames, ", ") + "; or a tier: " + strings.Join(TierNames, ", ") + ")")
	}
	if err := SaveConfig(cfg); err != nil {
		return "", fmt.Errorf("failed to save config: %w", err)
	}
	return role + " reset to its default", nil
}

// applyTierEffort is effort: a tier's default effort, a decimal or a
// level word (saved as its decimal), "" or default for none set.
func applyTierEffort(cfg DunConfig, tier, effort string) (string, error) {
	t := CanonTier(tier)
	if !slices.Contains(TierNames, t) {
		return "", errors.New("no tier " + strings.TrimSpace(tier) + " (" + strings.Join(TierNames, ", ") + ")")
	}
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "default" {
		e = ""
	}
	if e != "" {
		f, ok := TierEffortFrac(e)
		if !ok {
			f, ok = LegacyTierEffortFrac(e)
		}
		if !ok {
			return "", errors.New("a tier's effort is .0 to .9 (.0 off, .1 the lowest thinking), a level (" + EffortWords + ") or default")
		}
		e = TierEffortString(f)
	}
	f := cfg.Tiers[t]
	if f.Model == "" {
		return "", fmt.Errorf("%s %w", t, ErrTierNoModel)
	}
	cfg.SetTier(t, f.Provider, f.Model, e)
	if err := SaveConfig(cfg); err != nil {
		return "", fmt.Errorf("failed to save config: %w", err)
	}
	if e == "" {
		return t + ": effort default (none set)", nil
	}
	return t + ": effort " + e, nil
}

// applyUse is use: the model of main (the default provider and model), a
// role (facets.<role>) or a tier (tiers.<tier>, its effort kept), on p
// (none: main's provider, not for main). An unsaved p is saved.
func applyUse(cfg DunConfig, op ProviderOp, p ProviderConfig) (string, error) {
	model := strings.TrimSpace(op.Model)
	if model == "" || strings.ContainsAny(model, " \t") {
		return "", errors.New("a model id is one word")
	}
	on := ""
	if p.Name != "" {
		on = " on " + p.Name
		if _, saved := cfg.Named(p.Name); !saved {
			cfg.PutProvider(p)
		}
	}
	var msg string
	switch t := CanonTier(op.Facet); {
	case op.Facet == "" || op.Facet == FacetMain:
		cfg.Use(p, model)
		msg = "default: " + model + on
	case slices.Contains(TierNames, t):
		cfg.SetTier(t, p.Name, model, cfg.Tiers[t].Effort)
		msg = t + ": " + model + on
	case IsFacet(op.Facet):
		f := cfg.Facets[op.Facet]
		f.Provider, f.Model = p.Name, model
		cfg.SetFacet(op.Facet, f)
		msg = op.Facet + ": " + model + on
	default:
		return "", errors.New("no facet " + op.Facet + " (" + strings.Join(FacetNames, ", ") + "; or a tier: " + strings.Join(TierNames, ", ") + ")")
	}
	if err := SaveConfig(cfg); err != nil {
		return "", fmt.Errorf("failed to save config: %w", err)
	}
	return msg, nil
}

// What a first run is missing, said as the next step. A turn that failed on
// one of these is reported with the bare text (emitTurnError): the "agent:
// chat:" chain it arrives in is the code's path, not the user's.
var (
	ErrNoLogin = errors.New("not logged in — /login to connect to an AI service")
	ErrNoModel = errors.New("no model chosen — /model to pick one")
)

// SetupMissing returns the setup error (errNoLogin, errNoModel) err wraps,
// or nil.
func SetupMissing(err error) error {
	for _, e := range []error{ErrNoLogin, ErrNoModel} {
		if errors.Is(err, e) {
			return e
		}
	}
	return nil
}

// ProviderMissing says why the engine cannot talk to a model, or nil.
func ProviderMissing(url, model string) error {
	switch {
	case strings.TrimSpace(url) == "":
		return ErrNoLogin
	case strings.TrimSpace(model) == "":
		return ErrNoModel
	}
	return nil
}

// KeyNote says whether there is a key, never what it is.
func KeyNote(k string) string {
	if k == "" {
		return "no key"
	}
	return "key set"
}

// Use makes p and model the saved defaults: facets.main, and p the active
// provider. The old top-level model is written too, so an older binary on
// the same config runs the same model.
func (c *DunConfig) Use(p ProviderConfig, model string) {
	c.PutProvider(p)
	c.Provider, c.URL, c.Key, c.Model = p.Name, p.URL, p.Key, model
	f := c.Facets[FacetMain]
	f.Provider, f.Model = p.Name, model
	c.SetFacet(FacetMain, f)
}

func HostName(u string) string {
	if pu, err := neturl.Parse(u); err == nil && pu.Hostname() != "" {
		return pu.Hostname()
	}
	return u
}

func DunHome() string {
	if h := os.Getenv("DUN_HOME"); h != "" {
		return h
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".dun"
	}
	return filepath.Join(home, ".dun")
}

func ConfigPath() string { return filepath.Join(DunHome(), "config.json") }

// LoadConfig reads the saved config; a missing/corrupt file yields a zero config.
func LoadConfig() DunConfig { return LoadConfigFile(ConfigPath()) }

// GlobalModel is the host's model config set from the desk: the provider
// every dun on this host runs under when its own config names no model of
// its own. It holds no provider list or facets — only the one endpoint and
// the model to run on it.
type GlobalModel struct {
	URL   string `json:"url,omitempty"`
	Key   string `json:"key,omitempty"`
	Model string `json:"model,omitempty"`
}

// GlobalPath is $DUN_HOME/global-model.json, beside config.json and held to
// the same discipline: 0600, the key is secret.
func GlobalPath() string { return filepath.Join(DunHome(), "global-model.json") }

func globalModelPathOf(home string) string { return filepath.Join(home, "global-model.json") }

// SaveGlobalModel writes the host's global model config, 0600 (a WriteFile
// mode is for a new file only, so an older one is chmodded too — the same
// note as SaveConfig).
func SaveGlobalModel(g GlobalModel) error {
	if err := os.MkdirAll(DunHome(), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(GlobalPath(), append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chmod(GlobalPath(), 0o600)
}

// LoadGlobalModel reads the host's global model config. No file (or one
// that names no model) is no global config, and never an error: the
// fallback changes nothing when there is nothing to fall back to.
func LoadGlobalModel() GlobalModel {
	g, _ := loadGlobalModel(GlobalPath())
	return g
}

func loadGlobalModel(path string) (GlobalModel, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return GlobalModel{}, false
	}
	var g GlobalModel
	if json.Unmarshal(b, &g) != nil {
		return GlobalModel{}, false
	}
	if strings.TrimSpace(g.Model) == "" {
		return GlobalModel{}, false
	}
	return g, true
}

// adoptGlobalModel is the no-own-config fallback: a config with no model of
// its own (the predicate dunModelStatus already uses — a trimmed c.Model)
// runs under the host's global model config instead. A config with its own
// model never consults it; no global file changes nothing. The read is in
// the one place every dun consumer goes through, so this is true for duns
// the gateway did not spawn too.
func (c *DunConfig) adoptGlobalModel(home string) {
	if strings.TrimSpace(c.Model) != "" {
		return
	}
	g, ok := loadGlobalModel(globalModelPathOf(home))
	if !ok {
		return
	}
	c.URL = strings.TrimRight(g.URL, "/")
	c.Key = g.Key
	c.Model = g.Model
	c.Provider = HostName(g.URL)
	c.adopted = &adoptedModel{URL: c.URL, Key: c.Key, Model: c.Model, Provider: c.Provider}
}

// unadopt is c without what adoptGlobalModel filled in, when it is still
// that (the person chose nothing over it): a save of a config that runs
// under the global model does not copy it into config.json, where it would
// read as the person's own and stop following global-model.json. A pick
// made since (Use: facets.main) keeps them, as the person's.
func (c DunConfig) unadopt() DunConfig {
	a := c.adopted
	if a == nil || c.URL != a.URL || c.Key != a.Key || c.Model != a.Model || c.Provider != a.Provider {
		return c
	}
	if strings.TrimSpace(c.Facets[FacetMain].Model) != "" {
		return c
	}
	c.URL, c.Key, c.Model, c.Provider = "", "", "", ""
	// ProviderList's stand-in for the adopted endpoint, put in the list by
	// a PutProvider (a /login of another): not the person's either.
	if len(c.Providers) > 0 {
		c.Providers = slices.DeleteFunc(slices.Clone(c.Providers), func(p ProviderConfig) bool {
			return p.Name == a.Provider && p.Kind == ProviderOpenAI && p.URL == a.URL && p.Key == a.Key &&
				!p.Blessed && len(p.BlessedModels) == 0 && p.Gateway == "" && p.Reasoning == "" && p.EffortOff == "" &&
				!p.FoldUserIntoToolResult && p.TitleForUser == nil
		})
		if len(c.Providers) == 0 {
			c.Providers = nil
		}
	}
	return c
}

// LoadConfigFile is LoadConfig for the config at path (dund serve --home).
func LoadConfigFile(path string) DunConfig {
	var c DunConfig
	migrateState(path) // state an older dun wrote here goes to state.json
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	c.adoptGlobalModel(homeOf(path))
	c.canonTiers()      // old tier names (fast, work, think) as the new
	c.canonMainEffort() // a legacy facets.main.effort word as a scale point (tiers.go)
	c.resolvePeers(homeOf(path))
	return c
}

// BlessedModel says the person blessed model on p, or all of p.
func (p ProviderConfig) BlessedModel(model string) bool {
	return p.Blessed || (model != "" && slices.Contains(p.BlessedModels, model))
}

func SaveConfig(c DunConfig) error {
	if err := os.MkdirAll(DunHome(), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c.unadopt().unresolvePeers(), "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(ConfigPath(), append(b, '\n'), 0o600); err != nil { // key is secret
		return err
	}
	// WriteFile's mode is for a new file only: one made before (by hand, or
	// by an older dun) keeps its mode. The login form says "saved
	// privately", so make it so.
	return os.Chmod(ConfigPath(), 0o600)
}

func FirstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func MaskKey(k string) string {
	if k == "" {
		return "(none)"
	}
	if len(k) <= 4 {
		return "****"
	}
	return "****" + k[len(k)-4:]
}

// FetchModels queries an OpenAI-compatible /models endpoint (best-effort).
func FetchModels(base, key string) []string {
	ids, _ := ListModels(base, key)
	return ids
}

// ListModels asks base for its models, at /v1/models and then /models (a
// base that already ends in /v1, as LiteLLM's often does, needs the second).
// With no ids it says why, from the last try: a status and the start of the
// body, or the network error — on a corporate network the reason (a 401, a
// proxy, a certificate) is the whole diagnosis.
func ListModels(base, key string) ([]string, string) {
	ids, f := AskModels(&http.Client{Timeout: 6 * time.Second}, base, key)
	return ids, f.Why
}

// ModelsFail is why a service gave no model list. refused: it answered
// 401 or 403 (the key). unreachable: no try got an answer at all (nothing
// listening, no such host, a timeout).
type ModelsFail struct {
	Why         string
	Refused     bool
	Unreachable bool
}

// AskModels is listModels with the reason in parts, on client (the login's
// check waits longer than a probe of a local server does).
func AskModels(client *http.Client, base, key string) ([]string, ModelsFail) {
	base = strings.TrimRight(base, "/")
	f := ModelsFail{Why: "no model list", Unreachable: true}
	for _, u := range []string{base + "/v1/models", base + "/models"} {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			f.Why = err.Error()
			continue
		}
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
			// Anthropic's chat takes the bearer key (its OpenAI-compatible
			// endpoint); its model list is its own API's, which asks for the
			// key and a version in headers of its own.
			if req.URL.Hostname() == "api.anthropic.com" {
				req.Header.Set("x-api-key", key)
				req.Header.Set("anthropic-version", "2023-06-01")
			}
		}
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			f.Why = err.Error()
			continue
		}
		f.Unreachable = false
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 160))
			resp.Body.Close()
			f.Why = fmt.Sprintf("%s: HTTP %d %s", u, resp.StatusCode, strings.Join(strings.Fields(string(b)), " "))
			f.Refused = f.Refused || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden
			continue
		}
		ids, facts := decodeModels(resp)
		if len(ids) > 0 {
			recordFacts(base, facts)
			return ids, ModelsFail{}
		}
		f.Why = u + ": an empty model list (the key may have no models)"
	}
	return nil, f
}

// decodeModels is a /models answer's ids, and what it says beyond them
// (ModelFacts: a ZDR gateway, its models without ZDR).
func decodeModels(resp *http.Response) ([]string, ModelFacts) {
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ModelFacts{}
	}
	var body struct {
		Data []struct {
			ID      string `json:"id"`
			OwnedBy string `json:"owned_by"`
			ZDR     *bool  `json:"zdr"`
			// A sharing owner's answer (hostshare): whether the model
			// honours ZDR there, and whether its person blessed it.
			DunZDR     *bool `json:"dun_zdr"`
			DunBlessed bool  `json:"dun_blessed"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return nil, ModelFacts{}
	}
	ids := make([]string, 0, len(body.Data))
	var f ModelFacts
	for _, m := range body.Data {
		if m.ID == "" {
			continue
		}
		ids = append(ids, m.ID)
		if m.OwnedBy == corrallmOwner {
			f.Gateway = true
		}
		zdr := m.ZDR
		if m.DunZDR != nil {
			f.Shared, zdr = true, m.DunZDR
		}
		if zdr != nil && !*zdr {
			if f.NoZDR == nil {
				f.NoZDR = map[string]bool{}
			}
			f.NoZDR[m.ID] = true
		}
		if m.DunBlessed {
			if f.Blessed == nil {
				f.Blessed = map[string]bool{}
			}
			f.Blessed[m.ID] = true
		}
	}
	if !f.Gateway && !f.Shared {
		f.NoZDR = nil // a per-model zdr is read from a ZDR gateway or a sharing owner only
	}
	if !f.Shared {
		f.Blessed = nil // only an owner's word of its own person's blessing
	}
	return ids, f
}

// PricesPath is $DUN_HOME/prices.json: dun's own override of the price list its
// Claude cost estimates come from, in USD per million tokens, by model or model
// prefix:
//
//	{"claude-opus-5-5": {"input": 4, "write_5m": 5, "write_1h": 8, "read": 0.2, "output": 20}}
//
// It wins over the list shipped in openai-claude-api-shim and is read at start.
// It is dun's, not shared: corrallm has its own, because either may be installed
// without the other.
func PricesPath() string { return filepath.Join(DunHome(), "prices.json") }

// LoadPrices reads it. No file is no override; a bad one is logged and ignored,
// because a cost estimate is no reason not to start.
func LoadPrices() shim.Prices {
	b, err := os.ReadFile(PricesPath())
	if err != nil {
		return nil
	}
	var p shim.Prices
	if err := json.Unmarshal(b, &p); err != nil {
		log.Printf("dun: ignoring %s: %v", PricesPath(), err)
		return nil
	}
	return p
}

// SessionReview is the session review's settings (docs/dun-acp.md "The
// session review").
type SessionReview struct {
	// HarnessTracker is how an approved harness item is filed in dun's
	// tracker; nil is DefaultHarnessTracker.
	HarnessTracker *TrackerCommand `json:"harness_tracker,omitempty"`
	// Window: the review is a session of the desk's, as before 2026-12-18
	// (a window the person talks to), not the background reviews.
	// Deprecated: kept until the background reviews are proven.
	Window bool `json:"window,omitempty"`
}

// TrackerCommand files one item: Command is the program and its
// arguments, run without a shell, in Dir ("" the gateway's folder; ~ is
// the home folder). In each argument {title} is the item's title, {body}
// its text and {body_file} a file holding the text. The last line it
// prints is the item's outcome (an issue's id or link).
type TrackerCommand struct {
	Command []string `json:"command"`
	Dir     string   `json:"dir,omitempty"`
}

// DefaultHarnessTracker files a harness item as an issue in dun's GitHub
// repository.
var DefaultHarnessTracker = TrackerCommand{Command: []string{"gh", "issue", "create", "--repo", "iodesystems/dun",
	"--title", "{title}", "--body-file", "{body_file}"}}

// HarnessTracker is the harness tracker in effect: the setting, else the
// default.
func (c DunConfig) HarnessTracker() TrackerCommand {
	if c.SessionReview != nil && c.SessionReview.HarnessTracker != nil && len(c.SessionReview.HarnessTracker.Command) > 0 {
		return *c.SessionReview.HarnessTracker
	}
	return DefaultHarnessTracker
}
