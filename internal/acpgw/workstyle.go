package acpgw

import (
	"encoding/json"
	"strings"

	"github.com/iodesystems/dun/internal/workstyle"
)

// A session's work-style profile (internal/workstyle; docs/dun-acp.md
// "Profiles"), for any agent: a desk's session/new names it in
// _meta.dun.profile, and it is fixed for the session (its log's header
// keeps it, so a restore or a rebuild has it). dun applies its own (its
// bridge passes --profile); for every other agent the gateway puts the
// profile's section first in the session's instructions (setupFor, by the
// agent's system-prompt route) and in the built-in MCP server's
// (sysInstructions). Vanilla adds nothing.

// newProfile is the profile a session/new's _meta.dun.profile names: ""
// none (vanilla), an error for a name that is no profile. A sandbox there
// is the old key's (gateSandbox moves it), not a profile.
func newProfile(m msg) (string, error) {
	_, d := dunMeta(m.get("params"))
	var v string
	if raw, ok := d["profile"]; !ok || json.Unmarshal(raw, &v) != nil || strings.TrimSpace(v) == "" || isSandboxRef(v) {
		return "", nil
	}
	return workstyle.Named(v)
}

// profileFor is session sid's profile when the gateway holds it, else
// the one m (its session/new) names. a.mu is held.
func (a *Agent) profileFor(sid string, m msg) string {
	if s := a.sessions[sid]; sid != "" && s != nil {
		return s.profile
	}
	p, _ := newProfile(m)
	return p
}

// profileNote is profile p's part of an agent's instructions: "" for
// vanilla, and for dun (its engine puts it in its own system prompt).
func (a *Agent) profileNote(p string) string {
	if a.isDun() {
		return ""
	}
	return strings.TrimSpace(workstyle.GatewaySection(p))
}

// withProfile is st with profile p's note first in its instructions, as
// setupFor puts a held session's: for a session/new, which has no
// session yet. a.mu is held.
func (a *Agent) withProfile(st setup, p string) setup {
	n := a.profileNote(p)
	switch {
	case n == "":
	case st.instr == "":
		st.instr = n
	default:
		st.instr = n + "\n\n" + st.instr
	}
	return st
}

// sysProfile is the built-in server's instructions with session b's
// profile's section after them.
func sysProfile(out string, b mcpBinding) string {
	if n := strings.TrimSpace(workstyle.GatewaySection(b.profile)); n != "" {
		return out + "\n\n" + n
	}
	return out
}

// gateProfile refuses a session/new whose _meta.dun.profile names no
// profile (c is answered): false. a.mu is held.
func (a *Agent) gateProfile(c peer, m msg) bool {
	if _, err := newProfile(m); err != nil {
		c.send(errorResponse(m.get("id"), codeInvalidParams, err.Error()))
		return false
	}
	return true
}
