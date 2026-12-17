package acpgw

// The agents the desk can run that are not dun (Claude Code, Codex, any
// other ACP agent dun-acp starts): Carl 2026-12-16, docs/decisions.md
// "Agents other than dun: no profile, a pick without ZDR"; docs/dun-acp.md
// "The data policy" and "Isolation profiles".
//
//   - Their isolation profile is none, the loosest: under a minimum,
//     starting one is a loosening, confirmed as a dun session's is
//     (profiles.go, gateProfile), and the Security window lists them.
//   - Whether one keeps data is its account's (a Claude Code Enterprise
//     plan can be ZDR; others are not), which nothing here can tell: a
//     start is a model pick that cannot honour zero data retention. The
//     person confirms it (the desk's Allow once, Allow for this session,
//     Deny: the session/new carries _meta.dun.withoutZdr), or blessed the
//     agent once (dun's config.json blessed_agents, by the agent's id here:
//     POST /providers/bless {"agent"}), and then it starts unasked, marked
//     "no ZDR · blessed". A start without either is refused: one nobody is
//     there to confirm (a subproject's from a prompt) too.
//
// Both checks answer before the agent is started; the ZDR one goes first,
// so a refusal of it never spends a profile confirmation.

import (
	"encoding/json"

	"github.com/iodesystems/dun/internal/datapolicy"
)

// codeAgentZDR: a start of an agent that cannot honour zero data
// retention, without the person's confirmation; data is an agentZDRAsk.
const codeAgentZDR = -32052

// EnableAgentData turns the ZDR check of agents other than dun on:
// blessed says whether the person blessed one (by its id).
func (s *Server) EnableAgentData(blessed func(id string) bool) {
	s.agentBlessed = blessed
	s.amu.Lock()
	for _, a := range s.agents {
		a.mu.Lock()
		a.blessed = blessed
		a.mu.Unlock()
	}
	s.amu.Unlock()
}

// external reports whether a is an agent other than dun: it carries no
// isolation profile and cannot be shown to honour zero data retention.
// a.mu is held, or initRes is not written meanwhile.
func (a *Agent) external() bool { return !(a.isDun() || isDunAgent(a.cfg)) }

// agentZDRAsk is a refusal's data: what the person confirms.
type agentZDRAsk struct {
	Need  string `json:"need"` // "zdr_confirmation"
	Agent string `json:"agent"`
	NoZDR string `json:"noZdr"` // the mark: "no ZDR"
	Warn  string `json:"warn"`
}

// agentZDRWarn is what the person reads before starting an agent that
// cannot honour zero data retention.
func agentZDRWarn(title string) string {
	return title + " can't honour zero data retention here: whether its provider keeps this session's data is up to your account with it, which dun cannot see"
}

// titleOf is what a's initialize calls it, else its id. a.mu is held.
func (a *Agent) titleOf() string {
	var r struct {
		Info struct {
			Name  string `json:"name"`
			Title string `json:"title"`
		} `json:"agentInfo"`
	}
	_ = json.Unmarshal(a.initRes, &r)
	switch {
	case r.Info.Title != "":
		return r.Info.Title
	case r.Info.Name != "":
		return r.Info.Name
	}
	return a.Name
}

// gateAgentData checks a session/new of an agent other than dun: it goes
// when the check is off, the agent is blessed, or the request carries
// _meta.dun.withoutZdr (the person's yes); else it is refused (c is
// answered) and false. a.mu is held.
func (a *Agent) gateAgentData(c peer, m msg) bool {
	if a.blessed == nil || m.method() != "session/new" || !a.external() || a.blessed(a.Name) {
		return true
	}
	_, d := dunMeta(m["params"])
	var yes bool
	if json.Unmarshal(d["withoutZdr"], &yes) == nil && yes {
		return true
	}
	ask := agentZDRAsk{Need: "zdr_confirmation", Agent: a.Name, NoZDR: datapolicy.NoZDRMark, Warn: agentZDRWarn(a.titleOf())}
	e, _ := json.Marshal(map[string]any{"code": codeAgentZDR, "data": ask,
		"message": datapolicy.Refusal(datapolicy.Default, a.Name) + ": confirm this agent without zero data retention to start it, or bless it"})
	c.send(msg{"jsonrpc": rawString("2.0"), "id": m["id"], "error": e})
	return false
}

// noZDROf is an agent's mark for /agents: "" for dun, or with the check
// off; else "no ZDR", or "no ZDR · blessed" (blessed true). a.mu is held.
func (a *Agent) noZDROf() (string, bool) {
	if a.blessed == nil || !a.external() {
		return "", false
	}
	if a.blessed(a.Name) {
		return datapolicy.NoZDRBlessedMark, true
	}
	return datapolicy.NoZDRMark, false
}
