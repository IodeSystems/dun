package acpgw

import (
	"encoding/json"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/outbox"
)

// The outbox's toggle for the gateway's sessions (internal/outbox;
// docs/dun-acp.md "Outbox"). A desk's session/new names it in
// _meta.dun.outbox (true or false, beside the profile); a start naming
// none gets the gateway's default (outboxDefaultOn): dun's config.json
// outbox when set, else off. It is fixed for the session (its log's
// header keeps it).
//
// On: the outbox section is in the session's instructions (the built-in
// server's, sysInstructions): what publishes as the person is proposed
// first. dun is given the setting as _meta.dun.outbox, so its engine puts
// the same rule in its own prompt (harness/outbox.go).

// outboxDefaultOn is the gateway's default for a session that names none.
func outboxDefaultOn() bool {
	return outbox.Default(dunconfig.LoadConfigFile(dunconfig.ConfigPath()).Outbox)
}

// newOutbox is what a session/new's _meta.dun.outbox names: ok false for
// none (a bool, or "on"/"off").
func newOutbox(m msg) (on, ok bool) {
	_, d := dunMeta(m.get("params"))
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

// outboxDefault is the gateway's default (off for an agent of no
// gateway: tests).
func (a *Agent) outboxDefault() bool {
	if a.mcpx == nil {
		return false
	}
	return outboxDefaultOn()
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
	p, d := dunMeta(m.get("params"))
	if _, has := d["outbox"]; has {
		return m
	}
	d["outbox"], _ = json.Marshal(on)
	return withDunMeta(m, p, d)
}

// sessionCwd is session sid's folder when the gateway holds it, else
// m's. a.mu is held.
func (a *Agent) sessionCwd(sid string, m msg) string {
	if s := a.sessions[sid]; sid != "" && s != nil && s.cwd != "" {
		return s.cwd
	}
	return paramCwd(m)
}
