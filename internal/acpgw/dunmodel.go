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
// $DUN_HOME/config.json. The key never enters the gateway's config, a
// session log, or any log line: the route logs the URL and the model and
// whether a key was saved, never the key (dunconfig.MaskKey keeps even
// its tail out of the log). Design: docs/dun-acp.md "Agents on a host
// (as built)"; decision: docs/decisions.md "dun-acp: model setup is a
// gateway route, not ACP authenticate".

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dund"
)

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
	// Model is the saved model, once one is saved.
	Model string `json:"model,omitempty"`
	// KeySet says the active provider's key is saved. The key itself is
	// never reported.
	KeySet bool `json:"keySet,omitempty"`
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
	if m := strings.TrimSpace(c.Model); m != "" {
		st.Model, st.Configured = m, true
	}
	st.Setup = !st.Configured
	return st
}

// setupModelRequest is POST /setup-model's body: `dun --setup`'s steps as
// a form. Key is optional (an endpoint may not need one, and a re-setup
// of a URL that already has a saved key keeps that key).
type setupModelRequest struct {
	URL   string `json:"url"`
	Key   string `json:"key"`
	Model string `json:"model"`
}

// setupModelAnswer is what the route replies; it echoes no key.
type setupModelAnswer struct {
	OK         bool   `json:"ok"`
	Provider   string `json:"provider"`
	URL        string `json:"url"`
	Model      string `json:"model"`
	KeySet     bool   `json:"keySet"`
	Configured bool   `json:"configured"`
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
	req.URL = strings.TrimSpace(req.URL)
	req.Key = strings.TrimSpace(req.Key)
	req.Model = strings.TrimSpace(req.Model)
	switch {
	case req.URL == "" || req.Model == "":
		http.Error(w, "url and model are required (key is optional)", http.StatusBadRequest)
		return
	case !validEndpointURL(req.URL):
		http.Error(w, "url must be an http(s) endpoint", http.StatusBadRequest)
		return
	}
	c := dunconfig.LoadConfig()
	p := dunconfig.ProviderConfig{Name: dunconfig.HostName(req.URL), Kind: dunconfig.ProviderOpenAI, URL: req.URL, Key: req.Key}
	if old, ok := c.ProviderAt(req.URL); ok {
		p.Name = old.Name
		if p.Key == "" {
			p.Key = old.Key // a re-setup without a key keeps the saved one
		}
	}
	c.Use(p, req.Model)
	if err := dunconfig.SaveConfig(c); err != nil {
		http.Error(w, "failed to save dun's config: "+err.Error(), http.StatusInternalServerError)
		return
	}
	// The log says what was set up, never the key.
	keys := "no key"
	if p.Key != "" {
		keys = "key saved"
	}
	s.Logf("dun-acp: model setup from a desk: %s (url %s, model %s, %s)", dunconfig.ConfigPath(), req.URL, req.Model, keys)
	writeJSON(w, http.StatusOK, setupModelAnswer{OK: true, Provider: p.Name, URL: req.URL, Model: req.Model, KeySet: p.Key != "", Configured: true})
}

// validEndpointURL reports whether u is an http(s) URL naming a host.
func validEndpointURL(u string) bool {
	pu, err := url.Parse(u)
	if err != nil {
		return false
	}
	return (pu.Scheme == "http" || pu.Scheme == "https") && pu.Host != ""
}

// deviceInfo is one row of /devices.
type deviceInfo struct {
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"lastUsed,omitempty"`
}

// serveDevices is GET /devices, host-scoped: the account's dun-acp
// devices on this host, with created and last use. A device is dund's
// named API token — "That token is the device's handle"
// (docs/decisions.md, the QR pairing decision) — so the list is dund's
// token store read through internal/dund. The desk's own gateway token
// and sign-in sessions are not devices and never appear.
func (s *Server) serveDevices(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET the device list", http.StatusMethodNotAllowed)
		return
	}
	toks, err := dund.ListAPITokens(s.devicesDir())
	if err != nil {
		http.Error(w, "the device store: "+err.Error(), http.StatusInternalServerError)
		return
	}
	out := make([]deviceInfo, 0, len(toks))
	for _, t := range toks {
		out = append(out, deviceInfo{Name: t.Name, Created: t.Created, LastUsed: t.LastUsed})
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": out})
}

// serveDeviceRemove is DELETE /devices/<name>, host-scoped: remove one
// device. Its token leaves dund's store, which is re-read on every
// check — so the device is cut off at its next request, and the list
// then shows the remaining devices with their last use.
func (s *Server) serveDeviceRemove(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", "DELETE")
		http.Error(w, "DELETE /devices/<name> removes one device", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/devices/")
	if !ValidName(name) {
		http.Error(w, "not a device name", http.StatusBadRequest)
		return
	}
	if err := dund.RevokeAPIToken(s.devicesDir(), name); err != nil {
		switch {
		case errors.Is(err, dund.ErrNoSuchToken):
			http.Error(w, "no device of that name", http.StatusNotFound)
		default:
			http.Error(w, "the device store: "+err.Error(), http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": name})
}

// devicesDir is dund's state dir, where the device tokens live
// (api-tokens.json); "" is $DUN_HOME (else ~/.dun)/dund — the same place
// `dun dund token list` reads.
func (s *Server) devicesDir() string {
	if s.DundDir != "" {
		return s.DundDir
	}
	return filepath.Join(dunconfig.DunHome(), "dund")
}
