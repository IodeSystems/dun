package harness

import "strings"

// The spawn right (internal/grant; docs/security.md "Who enforces a
// grant"). dund starts a session whose grant withholds it with --no-spawn
// (Config.NoSpawn) and refuses its plan_spawn whatever the engine does; the
// engine refuses first, in words. An in-process sub-agent has no spawn
// right either (one level, until 6g deletes that path).

// noSpawn reports whether this harness may not start sessions or
// sub-agents: an in-process sub-agent, or a session dund started with
// --no-spawn.
func (h *Harness) noSpawn() bool { return h.parent != nil || h.root().cfg.NoSpawn }

// spawnRefusal is noSpawn's refusal: one level for a sub-agent, else the
// grant's.
func (h *Harness) spawnRefusal() string {
	if h.parent != nil {
		return depthRefusal()
	}
	return "this session may not start sessions or sub-agents: the session that spawned it withheld the spawn right in its grant. " +
		"Break your work into steps of your own plan ($DUN_PLAN) and work them yourself; " +
		"work that needs another agent goes in your report as proposed plan steps, for your spawner to run"
}

// noSpawnWords is a spawn verb's refusal: what was refused and who runs
// verb instead.
func (h *Harness) noSpawnWords(what, verb string) string {
	if h.parent != nil {
		return "a sub-agent does not spawn " + what + ": propose it in your result; your parent runs " + verb
	}
	return "this session does not spawn " + what + " (its spawner withheld the spawn right in its grant): propose it in your report; your spawner runs " + verb
}

// serverGranted reports whether this session's grant names MCP server id.
func (h *Harness) serverGranted(id string) bool { return serverIn(h.root().cfg.MCPServers, id) }

// serverIn reports whether ids (Config.MCPServers: nil, every server)
// names server id.
func serverIn(ids []string, id string) bool {
	if ids == nil {
		return true
	}
	for _, g := range ids {
		if g == "*" || strings.EqualFold(g, id) {
			return true
		}
	}
	return false
}
