package acpgw

import (
	"encoding/json"
	"path/filepath"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/outbox"
)

// The outbox's toggle for the gateway's sessions (internal/outbox
// toggle.go; docs/dun-acp.md "Outbox"). A desk's session/new names it in
// _meta.dun.outbox (true or false, beside the profile); a start naming
// none gets the gateway's default (outboxHub.defaultOn): dun's config.json
// outbox when set, else on when this gateway's record (<home>/outbox.json)
// shows the person used the outbox before the toggle, else off. It is
// fixed for the session (its log's header keeps it).
//
// On: the outbox section is in the session's instructions (the built-in
// server's, sysInstructions), its mcpx calls pass the publish gate, and
// its inline servers are offered through the gateway's gated proxy
// (outboxproxy.go). Off: none of it, and calls pass with the item's id
// taken out. dun is given the setting as _meta.dun.outbox, so its engine
// applies it to its own calls (harness/outbox.go).

// defaultOn is the gateway's default for a session that names none.
func (h *outboxHub) defaultOn() bool {
	p := ""
	if home := h.home(); home != "" {
		p = filepath.Join(home, "outbox.json")
	}
	return outbox.Default(dunconfig.LoadConfigFile(dunconfig.ConfigPath()).Outbox, p)
}

// newOutbox is what a session/new's _meta.dun.outbox names: ok false for
// none (a bool, or "on"/"off").
func newOutbox(m msg) (on, ok bool) {
	_, d := dunMeta(m["params"])
	raw, has := d["outbox"]
	if !has || len(raw) == 0 || string(raw) == "null" {
		return false, false
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b, true
	}
	return outbox.Parse(rawStr(raw))
}

// outboxDefault is the gateway's default (off with no gate: tests).
func (a *Agent) outboxDefault() bool {
	if a.mcpx == nil || a.mcpx.outbox == nil {
		return false
	}
	return a.mcpx.outbox.defaultOn()
}

// outboxFor is session sid's outbox when the gateway holds the session,
// else the one m (its session/new) names, else the default. a.mu is held.
func (a *Agent) outboxFor(sid string, m msg) bool {
	if s := a.sessions[sid]; sid != "" && s != nil {
		return s.outbox
	}
	if on, ok := newOutbox(m); ok {
		return on
	}
	return a.outboxDefault()
}

// withOutboxMeta is a session/new for dun with its outbox named in
// _meta.dun.outbox (the default, when the desk named none), so dun's
// engine runs with the setting this gateway shows; any other agent's is
// left as it is.
func (a *Agent) withOutboxMeta(m msg, on bool) msg {
	if !a.isDun() {
		return m
	}
	p, d := dunMeta(m["params"])
	if _, has := d["outbox"]; has {
		return m
	}
	d["outbox"], _ = json.Marshal(on)
	return withDunMeta(m, p, d)
}

// sessionOutbox is whether agent's session sid has the outbox on: the
// session's when the gateway holds it, else the default.
func (s *Server) sessionOutbox(agent, sid string) bool {
	a := s.agent(agent)
	if a == nil {
		return s.outbox.defaultOn()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ses := a.sessions[sid]; sid != "" && ses != nil {
		return ses.outbox
	}
	return a.outboxDefault()
}

// sessionCwd is session sid's folder when the gateway holds it, else
// m's. a.mu is held.
func (a *Agent) sessionCwd(sid string, m msg) string {
	if s := a.sessions[sid]; sid != "" && s != nil && s.cwd != "" {
		return s.cwd
	}
	return paramCwd(m)
}
