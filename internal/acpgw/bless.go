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
//
// An agent other than dun is blessed the same way, by its id here (Carl
// 2026-12-16: a start of one is a model pick without ZDR;
// externalagent.go): {"agent": "<id>", "blessed": true|false}, saved as
// dun's blessed_agents. Answers {"agent": AgentInfo's marks, "message"};
// 404 for an agent this gateway does not serve, 400 for dun itself.

type blessRequest struct {
	Agent    string `json:"agent,omitempty"`
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Blessed  bool   `json:"blessed"`
}

type blessAnswer struct {
	Provider *HostProvider `json:"provider,omitempty"`
	Agent    *blessedAgent `json:"agent,omitempty"`
	Message  string        `json:"message"`
}

// blessedAgent is an agent's marks after a blessing (AgentInfo's).
type blessedAgent struct {
	Name    string `json:"name"`
	NoZDR   string `json:"noZdr"`
	Blessed bool   `json:"blessed"`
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
		http.Error(w, `the body must be JSON {"provider", "model", "blessed"} or {"agent", "blessed"}`, http.StatusBadRequest)
		return
	}
	req.Agent, req.Provider, req.Model = strings.TrimSpace(req.Agent), strings.TrimSpace(req.Provider), strings.TrimSpace(req.Model)
	if req.Agent != "" {
		s.blessAgent(w, req)
		return
	}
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
	hp := hostProvider(p, c.Provider)
	writeJSON(w, http.StatusOK, blessAnswer{Provider: &hp, Message: msg})
}

func (s *Server) blessAgent(w http.ResponseWriter, req blessRequest) {
	a := s.agent(req.Agent)
	if a == nil {
		http.Error(w, "no agent "+req.Agent+" on this host", http.StatusNotFound)
		return
	}
	a.mu.Lock()
	ext := a.external()
	a.mu.Unlock()
	if !ext {
		http.Error(w, req.Agent+" is dun: its models are blessed, by provider or model", http.StatusBadRequest)
		return
	}
	op := dunconfig.ProviderOp{Op: "unbless", Agent: req.Agent}
	if req.Blessed {
		op.Op = "bless"
	}
	msg, err := dunconfig.ApplyProviderOp(op)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	mark, blessed := a.noZDROf()
	a.mu.Unlock()
	s.Logf("dun-acp: %s from a desk", msg)
	writeJSON(w, http.StatusOK, blessAnswer{Agent: &blessedAgent{Name: req.Agent, NoZDR: mark, Blessed: blessed}, Message: msg})
}
