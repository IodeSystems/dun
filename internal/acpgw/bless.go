package acpgw

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// POST /providers/bless: the person's blessing of one of dun's providers,
// or one model of it, for zero data retention (docs/dun-acp.md "The data
// policy"), from the host window's Providers row. Host-scoped like every
// route, behind the gateway's token: the desk is the person. Body
// {"provider": "corrallm", "model": "" (the whole provider) | "<id>",
// "blessed": true|false}; false on the provider takes back every blessing
// of it, its models' too. Answers {"provider": HostProvider, "message"};
// 404 for a provider dun does not have here, 400 for a bad body. Saved
// through dunconfig's one writer (ProviderOp bless / unbless), so the TUI,
// the engine and this route bless the same way.

type blessRequest struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Blessed  bool   `json:"blessed"`
}

type blessAnswer struct {
	Provider HostProvider `json:"provider"`
	Message  string       `json:"message"`
}

func (s *Server) serveBless(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, `POST {"provider", "model", "blessed"}`, http.StatusMethodNotAllowed)
		return
	}
	var req blessRequest
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `the body must be JSON {"provider", "model", "blessed"}`, http.StatusBadRequest)
		return
	}
	req.Provider, req.Model = strings.TrimSpace(req.Provider), strings.TrimSpace(req.Model)
	if req.Provider == "" {
		http.Error(w, "provider is required", http.StatusBadRequest)
		return
	}
	if _, ok := dunconfig.LoadConfig().Named(req.Provider); !ok {
		http.Error(w, "dun has no provider "+req.Provider+" on this host", http.StatusNotFound)
		return
	}
	op := dunconfig.ProviderOp{Op: "unbless", Name: req.Provider, Model: req.Model}
	if req.Blessed {
		op.Op = "bless"
	}
	msg, err := dunconfig.ApplyProviderOp(op)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c := dunconfig.LoadConfig()
	p, _ := c.Named(req.Provider)
	s.Logf("dun-acp: %s from a desk", msg)
	writeJSON(w, http.StatusOK, blessAnswer{Provider: hostProvider(p, c.Provider), Message: msg})
}
