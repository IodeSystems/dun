package acpgw

// The built-in "dun" MCP server (docs/dun-acp.md "System tools: the
// built-in dun MCP server, tasks without dund"; decisions.md "dun-acp
// gives every agent dun's system tools"). Carl 2026-12-17: "dun-acp needs
// to expose the base system tools to the acp agent and that includes mcpx
// and these planning tools". Every session of an agent that is not dun is
// offered it in session/new and session/load, beside dun-acp-browser and
// dun-acp-msg, bound by the same per-session secret: Streamable HTTP at
// /sys/mcp with the secret as the bearer, or `dun-acp mcp-shim` on stdio
// for an agent that takes stdio only. It carries:
//
//   - plansvc's plan tools (plan_show, plan_add, …) on the session's own
//     plan, kept by the gateway (tasks.go), keyed by agent and session;
//   - tasksvc's task tools (task_create, task_show, task_answer), hosted by
//     the gateway, with no dund (tasks.go);
//   - tasksvc.Instructions as the server's instructions, which Claude Code
//     puts in its system prompt.
//
// The definitions and the dispatch are the packages'; this file is only
// the transport. mcpx is not in it: the gateway's mcpx surface is already
// every session's, from its bash (`dunctl mcp` on the mcpx socket, the
// note in its instructions), and MCP tools in front of it would put back
// into the model's tool list what mcpx keeps out of it.
//
// dun's own sessions are offered nothing here: dun has the plan tools
// natively, and its task tools through dund (`dunctl task create`), which
// `dun acp` always runs beside it. A scope entry {"id": "dun", "on": false}
// switches the server off there, like any other server's.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/tasksvc"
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

// sysTools are the server's tools: the plan tools, then the task tools.
func sysTools() []plansvc.Tool { return append(plansvc.Tools(), tasksvc.Tools()...) }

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
			"serverInfo":   map[string]any{"name": sysServerName, "title": "dun: plans and tasks", "version": "1"},
			"instructions": tasksvc.Instructions}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": sysTools()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, &mcpError{-32602, "params: " + err.Error()}
		}
		out, err := h.callTool(ctx, b, p.Name, p.Arguments)
		if err != nil {
			return map[string]any{"content": []any{map[string]string{"type": "text", "text": err.Error()}}, "isError": true}, nil
		}
		return map[string]any{"content": []any{map[string]string{"type": "text", "text": out}}}, nil
	}
	return nil, &mcpError{-32601, "method not found: " + method}
}

// callTool runs one of the server's tools for session b: a plan tool on
// the session's own plan, a task tool on the gateway's task host.
func (h *taskHub) callTool(ctx context.Context, b mcpBinding, name string, args json.RawMessage) (string, error) {
	if b.sid == "" {
		return "", errors.New("this session has not started yet")
	}
	if !h.enabled() {
		return "", errors.New("this gateway keeps no plans or tasks: it has no home")
	}
	if slices.Contains(plansvc.ToolNames(), name) {
		id := h.planOf(b.agent, b.sid)
		defer h.render(id)
		return h.service(id).Call(ctx, id, id, name, args)
	}
	return tasksvc.Call(ctx, h, b.agent+":"+b.sid, name, args)
}
