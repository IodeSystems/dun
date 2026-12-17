package acpgw

// The desk's model-search step, during a desk-driven model setup (DMC:
// "Model search during desk setup"): once the provider info (URL, key) is
// in, the desk searches that provider's models over POST /models and the
// person picks one to complete the setup — no terminal on the host. The
// listing reuses dunconfig.ListModels, the code the TUI picker uses; the
// route is host-scoped like /setup-model, so a relay-only host works. The
// key never enters a log line: the route logs the URL, the search and how
// many models came back. Design: docs/dun-acp.md "Agents on a host (as
// built)"; decision: docs/decisions.md "dun-acp: model setup is a gateway
// route, not ACP authenticate".

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// modelSearchRequest is POST /models' body: the provider info the setup
// form has entered, and the search. Query is optional: without it every
// model the provider lists comes back. Provider, instead of URL and Key,
// names a provider dun's config has already (its own, or one another host
// shares): the search runs against its saved URL and key, which the desk
// never has (the desk's model-config edit picks a model for it).
type modelSearchRequest struct {
	URL      string `json:"url"`
	Key      string `json:"key,omitempty"`
	Query    string `json:"query,omitempty"`
	Provider string `json:"provider,omitempty"`
}

// modelSearchAnswer is what the route replies: the models matching the
// search, and why a provider gave none (ListModels' own diagnosis — a
// status, the start of the body, or the network error). It carries no key.
type modelSearchAnswer struct {
	OK     bool     `json:"ok"`
	Models []string `json:"models"`
	Why    string   `json:"why,omitempty"`
}

// modelSearchMaxBody bounds the form; a URL, a key and a search are small.
const modelSearchMaxBody = 16 << 10

// serveModelSearch lists the provider's models matching the search, for
// the desk's setup form: the person picks one and POSTs /setup-model with
// it to complete the setup.
func (s *Server) serveModelSearch(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST the search form {url, key, query}", http.StatusMethodNotAllowed)
		return
	}
	var req modelSearchRequest
	r.Body = http.MaxBytesReader(w, r.Body, modelSearchMaxBody)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "the body must be JSON {url, key, query}", http.StatusBadRequest)
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	req.Key = strings.TrimSpace(req.Key)
	req.Query = strings.TrimSpace(req.Query)
	req.Provider = strings.TrimSpace(req.Provider)
	if req.Provider != "" {
		if req.URL != "" || req.Key != "" {
			http.Error(w, "provider names a saved provider: no url or key with it", http.StatusBadRequest)
			return
		}
		p, ok := dunconfig.LoadConfig().Named(req.Provider)
		if !ok {
			http.Error(w, "dun has no provider "+req.Provider+" on this host", http.StatusNotFound)
			return
		}
		req.URL, req.Key = p.URL, p.Key
	}
	if req.URL == "" || !validEndpointURL(req.URL) {
		http.Error(w, "url is required (the provider's, an http(s) endpoint)", http.StatusBadRequest)
		return
	}
	ids, why := dunconfig.ListModels(req.URL, req.Key)
	models := make([]string, 0, len(ids))
	for _, id := range ids {
		if req.Query == "" || strings.Contains(strings.ToLower(id), strings.ToLower(req.Query)) {
			models = append(models, id)
		}
	}
	// The log says the search, never the key.
	s.Logf("dun-acp: model search from a desk: url %s, query %q, %d models", req.URL, req.Query, len(models))
	writeJSON(w, http.StatusOK, modelSearchAnswer{OK: true, Models: models, Why: why})
}
