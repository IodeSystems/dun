package acpgw

// The dun agents on this host, their model status in /agents, and the
// route that sets one up from the desk. A dun agent with no model is
// unusable until someone runs `dun --setup` on the host in a terminal;
// a desk on a host reached only through the relay has no such terminal.
// This is the way around it: /agents says whether the host's dun agents
// have a model (dunModelStatus, read from dun's own config), and
// POST /setup-model carries `dun --setup`'s steps — provider URL, key
// (optional), model — over plain HTTP, host-routed like every other
// route, and saves through internal/dunconfig's save path into
// $DUN_HOME/config.json. After setup, POST /edit-model edits what is
// saved (the same form, applied to a provider the config already has),
// and POST /models searches a provider's models during setup
// (modelsearch.go). The key never enters the gateway's config, a
// session log, or any log line: the route logs the URL and the model and
// whether a key was saved, never the key (dunconfig.MaskKey keeps even
// its tail out of the log). Design: docs/dun-acp.md "Agents on a host
// (as built)"; decision: docs/decisions.md "dun-acp: model setup is a
// gateway route, not ACP authenticate".

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// dunNeedsModel is dun's own check (dun doctor's "provider" and "model"),
// on the config of the user the gateway runs as, the one its dun reads:
// what to tell the person when dun cannot talk to a model yet, else "".
// It says how on the host, for a client that cannot set it up; the desk
// offers Set up a model instead (POST /setup-model), and /agents drops
// the note once dun reads configured (agents.go fillDetection).
func dunNeedsModel() string {
	cfg := dunconfig.LoadConfig()
	if len(cfg.ProviderList()) == 0 {
		return "dun needs a model: run `dun --setup` on the host (or /login in dun's TUI)"
	}
	if cfg.Resolve(dunconfig.FacetMain, nil, os.Getenv).Model == "" {
		return "dun needs a model: run `dun --setup` on the host (or /model in dun's TUI)"
	}
	return ""
}

// isDunAgent reports whether a's command is dun itself (by its base name:
// the agents.json fixture names it "dun"; an absolute path ends in it).
func isDunAgent(a AgentConfig) bool {
	return a.Command != "" && filepath.Base(a.Command) == "dun"
}

// ModelStatus is one host's dun agents' model state, as /agents reports
// it. It never carries the key — only whether one is set.
type ModelStatus struct {
	// Configured says dun has a model saved.
	Configured bool `json:"configured"`
	// Setup says the desk should offer a runnable "Set up a model"
	// action: the agent is dun's and has no model.
	Setup bool `json:"setup"`
	// Provider is the saved provider's name, once one is saved.
	Provider string `json:"provider,omitempty"`
	// URL is the active provider's URL, once one is saved: the desk
	// pre-fills its model-config edit form with it. Never the key.
	URL string `json:"url,omitempty"`
	// Model is the saved model, once one is saved.
	Model string `json:"model,omitempty"`
	// KeySet says the active provider's key is saved. The key itself is
	// never reported.
	KeySet bool `json:"keySet,omitempty"`
	// Blessed says the person blessed the active provider for zero data
	// retention (dunconfig.ProviderConfig.Blessed).
	Blessed bool `json:"blessed,omitempty"`
}

// dunModelStatus reads dun's own config (the gateway process's $DUN_HOME,
// which the dun agents it spawns inherit) and reports the model state.
// A missing or corrupt config reads as no model — the setup action is
// offered, and the setup overwrites what a save would.
func dunModelStatus(a AgentConfig) *ModelStatus {
	if !isDunAgent(a) {
		return nil
	}
	c := dunconfig.LoadConfigFile(dunconfig.ConfigPath())
	st := &ModelStatus{Provider: c.Provider, KeySet: c.Key != ""}
	if p, ok := c.Active(); ok {
		st.Blessed = p.Blessed
		st.URL = p.URL
	}
	if m := strings.TrimSpace(c.Model); m != "" {
		st.Model, st.Configured = m, true
	}
	st.Setup = !st.Configured
	return st
}

// setupModelRequest is POST /setup-model's body: `dun --setup`'s steps as
// a form. Key is optional (an endpoint may not need one, and a re-setup
// of a URL that already has a saved key keeps that key). Blessed, when
// given, is the person's blessing of the whole provider for zero data
// retention (docs/dun-acp.md "The data policy"); absent, a re-setup keeps
// what was saved.
type setupModelRequest struct {
	URL     string `json:"url" required:"false"` // none with provider
	Key     string `json:"key" required:"false"`
	Model   string `json:"model"`
	Blessed *bool  `json:"blessed,omitempty"`
	// Gateway, when given, names the endpoint a gateway that takes and
	// enforces OpenRouter's ZDR fields: "corrallm", "provider-fields", or
	// "" none (corrallm is known without it); absent, a re-setup keeps
	// what was saved.
	Gateway *string `json:"gateway,omitempty"`
	// Provider, instead of URL and Key, names a provider dun's config has
	// already: one another host shares ("desktop:corrallm", saved by
	// PUT /shares/use), whose URL and key are resolved on every read and
	// never saved (docs/dun-acp.md "Sharing between hosts").
	Provider string `json:"provider,omitempty"`
}

// setupModelAnswer is what the route replies; it echoes no key.
type setupModelAnswer struct {
	OK         bool   `json:"ok"`
	Provider   string `json:"provider"`
	URL        string `json:"url"`
	Model      string `json:"model"`
	KeySet     bool   `json:"keySet"`
	Configured bool   `json:"configured"`
	Blessed    bool   `json:"blessed"`
	Gateway    string `json:"gateway,omitempty"`
}

// setupModelMaxBody bounds the form; a URL, a key and a model are small.
const setupModelMaxBody = 64 << 10

// serveSetupModel saves the host's dun config from the desk, mirroring
// what `dun --setup`'s wizard saves (RunSetupTUI): the provider and model
// become the saved defaults, through dunconfig.SaveConfig — $DUN_HOME/
// config.json, mode 0600. Nothing else is written: not the gateway's
// config, not a session log, not a log line carrying the key.
func (s *Server) serveSetupModel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST the setup form {url, key, model}", http.StatusMethodNotAllowed)
		return
	}
	var req setupModelRequest
	r.Body = http.MaxBytesReader(w, r.Body, setupModelMaxBody)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "the body must be JSON {url, key, model}", http.StatusBadRequest)
		return
	}
	ans, e := s.setupModel(req)
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

// setupModel is POST /setup-model and the mutation setupModel: req saved
// as dun's provider and model.
func (s *Server) setupModel(req setupModelRequest) (setupModelAnswer, *opErr) {
	req.URL = strings.TrimSpace(req.URL)
	req.Key = strings.TrimSpace(req.Key)
	req.Model = strings.TrimSpace(req.Model)
	req.Provider = strings.TrimSpace(req.Provider)
	if req.Provider != "" {
		return s.setupSavedProvider(req)
	}
	switch {
	case req.URL == "" || req.Model == "":
		return setupModelAnswer{}, &opErr{http.StatusBadRequest, "url and model are required (key is optional)"}
	case !validEndpointURL(req.URL):
		return setupModelAnswer{}, &opErr{http.StatusBadRequest, "url must be an http(s) endpoint"}
	}
	c := dunconfig.LoadConfig()
	p := dunconfig.ProviderConfig{Name: dunconfig.HostName(req.URL), Kind: dunconfig.ProviderOpenAI, URL: req.URL, Key: req.Key}
	if old, ok := c.ProviderAt(req.URL); ok {
		// A shared provider's URL is this host's share listener, and the
		// key read with it the listener's local token: saved as a plain
		// provider they would stop being a peer's (decisions.md "A shared
		// provider's URL and key are never written from the desk").
		if old.Kind == dunconfig.ProviderPeer {
			return setupModelAnswer{}, &opErr{http.StatusBadRequest, "that url is provider " + old.Name + ", shared by another host: set it up by name ({provider, model}), with no url or key"}
		}
		p.Name = old.Name
		if p.Key == "" {
			p.Key = old.Key // a re-setup without a key keeps the saved one
		}
		p.Blessed, p.BlessedModels = old.Blessed, old.BlessedModels
		p.Gateway = old.Gateway
	}
	if req.Blessed != nil {
		p.Blessed = *req.Blessed
		if !p.Blessed {
			p.BlessedModels = nil // unblessed: the normal rules again
		}
	}
	if req.Gateway != nil {
		g, err := dunconfig.ParseGateway(*req.Gateway)
		if err != nil {
			return setupModelAnswer{}, &opErr{http.StatusBadRequest, err.Error()}
		}
		p.Gateway = g
	}
	c.Use(p, req.Model)
	if err := dunconfig.SaveConfig(c); err != nil {
		return setupModelAnswer{}, &opErr{http.StatusInternalServerError, "failed to save dun's config: " + err.Error()}
	}
	// The log says what was set up, never the key.
	keys := "no key"
	if p.Key != "" {
		keys = "key saved"
	}
	s.Logf("dun-acp: model setup from a desk: %s (url %s, model %s, %s)", dunconfig.ConfigPath(), req.URL, req.Model, keys)
	return setupModelAnswer{OK: true, Provider: p.Name, URL: req.URL, Model: req.Model, KeySet: p.Key != "", Configured: true, Blessed: p.Blessed, Gateway: p.Gateway}, nil
}

// sameEndpoint reports whether a and b name the same endpoint, a trailing
// slash aside.
func sameEndpoint(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

// validEndpointURL reports whether u is an http(s) URL naming a host.
func validEndpointURL(u string) bool {
	pu, err := url.Parse(u)
	if err != nil {
		return false
	}
	return (pu.Scheme == "http" || pu.Scheme == "https") && pu.Host != ""
}

// setupSavedProvider makes a provider dun's config has (by name: a shared
// one, "<host>:<provider>") and model the saved defaults. No URL or key
// comes or goes: a peer provider's are resolved on every read.
func (s *Server) setupSavedProvider(req setupModelRequest) (setupModelAnswer, *opErr) {
	if req.URL != "" || req.Key != "" {
		return setupModelAnswer{}, &opErr{http.StatusBadRequest, "provider names a saved provider: no url or key with it"}
	}
	if req.Model == "" || strings.ContainsAny(req.Model, " \t") {
		return setupModelAnswer{}, &opErr{http.StatusBadRequest, "model is required (one word)"}
	}
	c := dunconfig.LoadConfig()
	p, ok := c.Named(req.Provider)
	if !ok {
		return setupModelAnswer{}, &opErr{http.StatusNotFound, "dun has no provider " + req.Provider + " on this host (a shared one is added by PUT /shares/use first)"}
	}
	c.Use(p, req.Model)
	if err := dunconfig.SaveConfig(c); err != nil {
		return setupModelAnswer{}, &opErr{http.StatusInternalServerError, "failed to save dun's config: " + err.Error()}
	}
	s.Logf("dun-acp: model setup from a desk: %s (provider %s, model %s)", dunconfig.ConfigPath(), p.Name, req.Model)
	return setupModelAnswer{OK: true, Provider: p.Name, Model: req.Model, KeySet: p.Key != "", Configured: true}, nil
}

// serveEditModel edits the host's saved dun config from the desk (DMC: "A
// dun's model-config edited from the desk"): the edit lands in that dun's
// own config on its host, through the same save path as /setup-model
// (dunconfig.SaveConfig — $DUN_HOME/config.json, mode 0600), with the same
// discipline: the key never enters the gateway's config, a session log, or
// any log line, and the gateway's config is untouched. The provider edited
// must be one the config already has — named by provider, else found by
// url — because a provider that does not exist yet is a setup, not an
// edit.
func (s *Server) serveEditModel(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST the edit form {provider|url, key, model}", http.StatusMethodNotAllowed)
		return
	}
	var req setupModelRequest
	r.Body = http.MaxBytesReader(w, r.Body, setupModelMaxBody)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "the body must be JSON {provider|url, key, model}", http.StatusBadRequest)
		return
	}
	ans, e := s.editModel(req)
	if e != nil {
		e.write(w)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

// editModel is POST /edit-model and the mutation editModel: a saved
// provider's model, URL or key.
func (s *Server) editModel(req setupModelRequest) (setupModelAnswer, *opErr) {
	req.URL = strings.TrimSpace(req.URL)
	req.Key = strings.TrimSpace(req.Key)
	req.Model = strings.TrimSpace(req.Model)
	req.Provider = strings.TrimSpace(req.Provider)
	switch {
	case req.Provider == "" && req.URL == "":
		return setupModelAnswer{}, &opErr{http.StatusBadRequest, "provider or url must name the provider to edit"}
	case req.Model == "" || strings.ContainsAny(req.Model, " \t"):
		return setupModelAnswer{}, &opErr{http.StatusBadRequest, "model is required (one word)"}
	case req.URL != "" && !validEndpointURL(req.URL):
		return setupModelAnswer{}, &opErr{http.StatusBadRequest, "url must be an http(s) endpoint"}
	}
	c := dunconfig.LoadConfig()
	p, ok := c.Named(req.Provider)
	if !ok && req.Provider == "" {
		p, ok = c.ProviderAt(req.URL)
	}
	if !ok {
		what := req.Provider
		if what == "" {
			what = req.URL
		}
		return setupModelAnswer{}, &opErr{http.StatusNotFound, "dun has no provider " + what + " on this host (set one up with POST /setup-model first)"}
	}
	// A shared provider's URL and key are the share listener's, resolved
	// on every read (setupSavedProvider): an edit sets neither, so an edit
	// never writes a key onto another host's provider (found by name or
	// by its listener URL alike). Its model is the edit's: that is this
	// host's choice. decisions.md "A shared provider's URL and key are
	// never written from the desk".
	if p.Kind == dunconfig.ProviderPeer && (req.URL != "" || req.Key != "") {
		return setupModelAnswer{}, &opErr{http.StatusBadRequest, "provider " + p.Name + " is shared by another host: its url and key are not edited here"}
	}
	// A new URL with no key in the same request would send the saved key
	// to an endpoint it was never given to.
	if req.URL != "" && req.Key == "" && p.Key != "" && !sameEndpoint(req.URL, p.URL) {
		return setupModelAnswer{}, &opErr{http.StatusBadRequest, "a url change needs the key for the new url in the same edit (the saved key is not sent to a new url)"}
	}
	if req.Key != "" {
		p.Key = req.Key
	}
	if req.URL != "" {
		p.URL = req.URL
	}
	if req.Blessed != nil {
		p.Blessed = *req.Blessed
		if !p.Blessed {
			p.BlessedModels = nil // unblessed: the normal rules again
		}
	}
	if req.Gateway != nil {
		g, err := dunconfig.ParseGateway(*req.Gateway)
		if err != nil {
			return setupModelAnswer{}, &opErr{http.StatusBadRequest, err.Error()}
		}
		p.Gateway = g
	}
	c.Use(p, req.Model)
	if err := dunconfig.SaveConfig(c); err != nil {
		return setupModelAnswer{}, &opErr{http.StatusInternalServerError, "failed to save dun's config: " + err.Error()}
	}
	// The log says what was edited, never the key.
	keys := "no key"
	if req.Key != "" {
		keys = "key saved"
	}
	s.Logf("dun-acp: model-config edit from a desk: %s (provider %s, model %s, %s)", dunconfig.ConfigPath(), p.Name, req.Model, keys)
	return setupModelAnswer{OK: true, Provider: p.Name, URL: p.URL, Model: req.Model, KeySet: p.Key != "", Configured: true, Blessed: p.Blessed, Gateway: p.Gateway}, nil
}
