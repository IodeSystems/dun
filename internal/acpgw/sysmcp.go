package acpgw

// The built-in "dun" MCP server (docs/dun-acp.md "System tools: the
// built-in dun MCP server, tasks without dund"; decisions.md "The plan is
// a watched file"). Every session of an agent that is not dun is offered
// it in session/new and session/load, beside dun-acp-browser and
// dun-acp-msg, bound by the same per-session secret: Streamable HTTP at
// /sys/mcp with the secret as the bearer, or `dun-acp mcp-shim` on stdio
// for an agent that takes stdio only.
//
// It serves no tools (Carl 2026-12-17: "Hmm, look at all those tools.
// What about just getting the markdown file, editing it and having it
// apply or error?" and "plan read and write are also bad. It should be a
// watched file."). It carries the instructions, per session: the path of
// the session's plan file in its session directory, how to read it (the
// contents block first, then the sections by line range), and that the
// agent edits it with its own tools and reads the block again after a
// save; an owner's also have the owner's part. overview.md beside the
// plan lists the open plans, their tracked steps and the asks, read-only.
// Claude Code
// puts a server's instructions in its system prompt.
//
// mcpx is not in it: the gateway's mcpx surface is already every
// session's, from its bash (`dunctl mcp` on the mcpx socket).
//
// dun's own sessions are offered nothing here: dun's plan file is
// $DUN_PLAN, in the same kind of session directory. A scope entry
// {"id": "dun", "on": false} switches the server off, like any other
// server's.

import (
	"context"
	"encoding/json"
	"net/http"
	"os"

	"github.com/iodesystems/dun/internal/plansvc"
)

// sysServerName is the built-in server's name in mcpServers, and its id in
// the MCP scopes (where only on is set: it has no definition).
const sysServerName = "dun"

// sysOn reports whether a session's scopes leave the built-in server on:
// the nearest scope that switches "dun" decides; on when none does.
func sysOn(layers ...*ScopeConfig) bool {
	for _, r := range resolveServers(layers...) {
		if r.ID == sysServerName && r.OnScope != "" {
			return r.IsOn
		}
	}
	return true
}

// sysWanted reports whether session sid in cwd is offered the built-in
// server: not to dun, not by a gateway that keeps no tasks (no home), and
// not where a scope switched it off. a.mu is held.
func (a *Agent) sysWanted(sid, cwd string) bool {
	if a.sys == nil || !a.sys.enabled() || a.isDun() {
		return false
	}
	if a.store == nil {
		return true
	}
	g, p, s, err := a.store.layers(a.Name, sid, cwd)
	if err != nil {
		return true
	}
	return sysOn(g, p, s)
}

// offerSys adds the built-in server to a session/new or session/load
// beside the browser's, with the same secret (bound by bindMCP). a.mu is
// held.
func (a *Agent) offerSys(m msg, secret, sid string) msg {
	if secret == "" || !a.sysWanted(sid, paramCwd(m)) {
		return m
	}
	return a.offerServer(m, secret, sysServerName, "/sys/mcp")
}

// offerServer adds one of the gateway's own MCP servers (name, at path on
// this gateway) to a session/new or session/load, bound by secret: HTTP
// when the agent takes it, else the stdio shim. A name already there is
// left as it is. a.mu is held.
func (a *Agent) offerServer(m msg, secret, name, path string) msg {
	if secret == "" || a.browser == nil {
		return m
	}
	a.browser.mu.Lock()
	self, exe := a.browser.selfURL, a.browser.shimExe
	a.browser.mu.Unlock()
	var params map[string]json.RawMessage
	if json.Unmarshal(m["params"], &params) != nil || params == nil {
		return m
	}
	var servers []json.RawMessage
	_ = json.Unmarshal(params["mcpServers"], &servers)
	for _, s := range servers {
		var x struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(s, &x) == nil && x.Name == name {
			return m
		}
	}
	endpoint := self + path
	var server any
	if mcpHTTP(a.initRes) {
		server = map[string]any{"type": "http", "name": name, "url": endpoint,
			"headers": []any{map[string]string{"name": "Authorization", "value": "Bearer " + secret}}}
	} else {
		if exe == "" {
			exe, _ = os.Executable()
		}
		if exe == "" {
			return m
		}
		server = map[string]any{"name": name, "command": exe, "args": []string{"mcp-shim"},
			"env": []any{map[string]string{"name": envMCPURL, "value": endpoint}, map[string]string{"name": envMCPSecret, "value": secret}}}
	}
	b, _ := json.Marshal(server)
	params["mcpServers"], _ = json.Marshal(append(servers, b))
	out := m.withID(m["id"])
	out["params"], _ = json.Marshal(params)
	return out
}

// serveSysMCP is POST /sys/mcp, the built-in server: as /browser/mcp, with
// the same per-session secret.
func (s *Server) serveSysMCP(w http.ResponseWriter, r *http.Request) {
	s.serveMCPWith(w, r, s.tasks.mcpAnswer)
}

// sysInstructions are the built-in server's instructions for session b:
// the plan file's path (watched from now), overview.md, an owner's part,
// the outbox's section while the session's outbox is on
// (outboxtoggle.go), and the session's work-style profile's section
// (workstyle.go).
func (h *taskHub) sysInstructions(b mcpBinding) string {
	withOutbox := func(out string, owner bool) string {
		if b.outbox {
			out += "\n\n" + plansvc.OutboxSection(owner)
		}
		return sysProfile(out, b)
	}
	if b.sid == "" || !h.enabled() {
		return withOutbox(plansvc.Instructions, false)
	}
	id := h.planOf(b.agent, b.sid)
	p := h.ensureFile(id)
	if p == "" {
		return withOutbox(plansvc.Instructions, false)
	}
	out := plansvc.SessionInstructions(p, h.tasksPath(id))
	owner := h.owner(id) != nil
	if owner {
		out += "\n\n" + plansvc.OwnerStrategies
	}
	return withOutbox(out, owner)
}

// mcpAnswer answers one JSON-RPC request of the built-in server for
// session b.
func (h *taskHub) mcpAnswer(ctx context.Context, b mcpBinding, method string, raw json.RawMessage) (any, *mcpError) {
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(raw, &p)
		v := mcpProtocols[0]
		for _, x := range mcpProtocols {
			if x == p.ProtocolVersion {
				v = x
			}
		}
		return map[string]any{"protocolVersion": v, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo":   map[string]any{"name": sysServerName, "title": "dun: the plan file", "version": "2"},
			"instructions": h.sysInstructions(b)}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": []any{}}, nil
	case "tools/call":
		return map[string]any{"content": []any{map[string]string{"type": "text",
			"text": "the dun server has no tools: the plan is a file, edited with your own tools (this server's instructions name it)"}}, "isError": true}, nil
	}
	return nil, &mcpError{-32601, "method not found: " + method}
}
