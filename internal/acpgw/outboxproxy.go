package acpgw

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"

	mcpxserve "github.com/iodesystems/dun/internal/mcpx/serve"
	"github.com/iodesystems/dun/internal/outbox"
)

// The gated proxy (docs/dun-acp.md "Outbox"; aw4 i_1ma1egeqn3xy0v8dwv8mm9
// gap 2). An inline server is one the agent reaches itself: the gateway
// hands it the server's command or URL in session/new's mcpServers, and
// its calls never pass the gateway. While a session's outbox is on, each
// inline server is handed instead as this gateway's endpoint for it,
//
//	POST /gx/mcp/<server>   one JSON-RPC message, bound by the session's MCP secret
//
// (HTTP when the agent takes it, else the stdio shim, as the built-in
// server is), and the gateway runs the server (mcpRunner, as an mcpx
// one) and passes each tools/call through the publish gate first
// (mcpxHub.gatedCall). The agent sees the same server, by the same name.
// dun is never proxied: its engine gates its own calls.

// gatedPath is the proxy's route.
const gatedPath = "/gx/mcp/"

// offerGated is a session/new or session/load with each of the inline
// servers ids names (the session's configured ones) replaced by the gated
// proxy's endpoint for it, bound by secret, while the session's outbox is
// on; m as it is otherwise. offerBrowser calls it with the secret it
// made, so every route that offers a session its servers (new, load, a
// reload, a restore) proxies the same. a.mu is held.
func (a *Agent) offerGated(m msg, secret, sid string, ids []string) msg {
	if secret == "" || len(ids) == 0 || a.isDun() || a.browser == nil || !a.outboxFor(sid, m) {
		return m
	}
	a.browser.mu.Lock()
	self, exe := a.browser.selfURL, a.browser.shimExe
	a.browser.mu.Unlock()
	if self == "" {
		return m
	}
	http := mcpHTTP(a.initRes)
	if !http && exe == "" {
		exe, _ = os.Executable()
	}
	if !http && exe == "" {
		return m
	}
	var params map[string]json.RawMessage
	if json.Unmarshal(m["params"], &params) != nil || params == nil {
		return m
	}
	var servers []json.RawMessage
	_ = json.Unmarshal(params["mcpServers"], &servers)
	for i, raw := range servers {
		var x struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &x) != nil || !slices.Contains(ids, x.Name) {
			continue
		}
		endpoint := self + gatedPath + x.Name
		var v any
		if http {
			v = map[string]any{"type": "http", "name": x.Name, "url": endpoint,
				"headers": []any{map[string]string{"name": "Authorization", "value": "Bearer " + secret}}}
		} else {
			v = map[string]any{"name": x.Name, "command": exe, "args": []string{"mcp-shim"},
				"env": []any{map[string]string{"name": envMCPURL, "value": endpoint}, map[string]string{"name": envMCPSecret, "value": secret}}}
		}
		servers[i], _ = json.Marshal(v)
	}
	params["mcpServers"], _ = json.Marshal(servers)
	out := m.withID(m["id"])
	out["params"], _ = json.Marshal(params)
	return out
}

// serveGatedMCP is POST /gx/mcp/<server>: the session's inline server,
// through the gate.
func (s *Server) serveGatedMCP(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, gatedPath)
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	s.serveMCPWith(w, r, func(ctx context.Context, b mcpBinding, method string, raw json.RawMessage) (any, *mcpError) {
		return s.gatedAnswer(ctx, b, id, method, raw)
	})
}

// gatedServer is session b's inline server id, as its scopes define it.
func (s *Server) gatedServer(b mcpBinding, id string) (Resolved, bool) {
	if s.mcpStore == nil {
		return Resolved{}, false
	}
	g, p, ss, err := s.mcpStore.layers(b.agent, b.sid, b.cwd)
	if err != nil {
		return Resolved{}, false
	}
	for _, r := range s.mcpStore.hosted(resolveServers(g, p, ss)) {
		if r.ID == id && r.IsOn && r.Inline {
			return r, true
		}
	}
	return Resolved{}, false
}

// gatedAnswer answers one JSON-RPC request of the proxy for session b's
// server id: its tools as the server lists them, a call through the gate.
func (s *Server) gatedAnswer(ctx context.Context, b mcpBinding, id, method string, raw json.RawMessage) (any, *mcpError) {
	srv, ok := s.gatedServer(b, id)
	if !ok {
		return nil, &mcpError{-32602, "no inline server " + id + " in this session"}
	}
	h := s.mcpx
	switch method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(raw, &p)
		v := mcpProtocols[0]
		if slices.Contains(mcpProtocols, p.ProtocolVersion) {
			v = p.ProtocolVersion
		}
		return map[string]any{"protocolVersion": v, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": id, "title": id + " (through dun's outbox gate)", "version": "1"}}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		key, release, err := h.runner.ensure(ctx, h.spec(srv))
		if err != nil {
			return nil, &mcpError{-32603, redactSpec(h.spec(srv), err.Error())}
		}
		defer release()
		tools := []map[string]any{}
		for _, t := range h.runner.tools(key) {
			e := map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.InputSchema}
			if t.InputSchema == nil {
				e["inputSchema"] = map[string]any{"type": "object"}
			}
			if len(t.OutputSchema) > 0 {
				e["outputSchema"] = t.OutputSchema
			}
			if len(t.Annotations) > 0 {
				e["annotations"] = t.Annotations
			}
			tools = append(tools, e)
		}
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if json.Unmarshal(raw, &p) != nil || p.Name == "" {
			return nil, &mcpError{-32602, "tools/call: {name, arguments}"}
		}
		call := func(ctx context.Context, _ string, tool string, args map[string]any) (mcpxserve.Raw, error) {
			sp := h.spec(srv)
			key, release, err := h.runner.ensure(ctx, sp)
			if err != nil {
				return mcpxserve.Raw{}, err
			}
			defer release()
			res, err := h.runner.mgr.CallToolRaw(ctx, key, tool, args)
			if err != nil {
				return mcpxserve.Raw{}, err
			}
			out := mcpxserve.Raw{Structured: res.StructuredContent, IsError: res.IsError}
			for _, c := range res.Content {
				out.Content = append(out.Content, c.Raw)
			}
			return out, nil
		}
		out, err := h.gatedCall(ctx, b.outbox, id, p.Name, p.Arguments, outbox.Marked(srv.Outbox), call)
		if err != nil {
			return nil, &mcpError{-32603, redactSpec(h.spec(srv), err.Error())}
		}
		res := map[string]any{"content": out.Content, "isError": out.IsError}
		if out.Content == nil {
			res["content"] = []json.RawMessage{}
		}
		if len(out.Structured) > 0 && string(out.Structured) != "null" {
			res["structuredContent"] = out.Structured
		}
		return res, nil
	}
	return nil, &mcpError{-32601, "method not found: " + method}
}
