package acpgw

// The structure server, mounted for a session (docs/structure-mcp.md "Built
// in"): dun's own Markdown, JSON, YAML and TOML documents by address, the
// same three tools `dun mcp structure` serves — doc_outline, doc_read,
// doc_edit — over structdoc's own definitions and Docs.Call (sysmcp.go's
// neighbours, offered in session/new and session/load under the session's
// secret).
//
// It is mounted beside the built-in dun server, not inside it: the built-in
// keeps its two proposal tools and its instructions (Carl 2026-12-17: "plan
// read and write are also bad. It should be a watched file.",
// docs/decisions.md "The plan is a watched file"). The plan file itself is
// still the interface — the agent edits it with its own tools and the
// gateway watches — so these tools are the reading hand for a watched file,
// and an edit of the plan file goes through plansvc's ratchet like every
// other.
//
// Root is the session's folder; the session's plan file is allowed as
// $DUN_PLAN and its edits checked by plansvc.DocValidator, so an ACP agent
// gets the ratchet and the guard too, not just the read (the same wiring
// `dun mcp structure` uses, plansvc.MountDocs).
//
// Transport: the gateway's own, as every server it offers is — Streamable
// HTTP at structPath with the session's secret as the bearer when the
// agent's mcpCapabilities.http says so, else `dun-acp mcp-shim` on stdio.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/structdoc"
)

const (
	// structServerName is the mounted server's name in mcpServers, dun's
	// built-in structure server's id (internal/mcpserver ServerStructure):
	// a model that knows one knows the other. A scope entry
	// {"id": "structure", "on": false} switches it off, as it does for the
	// built-in.
	structServerName = "structure"
	// structPath is where its JSON-RPC is served.
	structPath = "/sys/structure/mcp"
)

// structOn reports whether a session's scopes leave the structure server
// on: the nearest scope that switches "structure" decides; on when none
// does, as for the built-in dun server (sysmcp.go).
func structOn(layers ...*ScopeConfig) bool {
	for _, r := range resolveServers(layers...) {
		if r.ID == structServerName && r.OnScope != "" {
			return r.IsOn
		}
	}
	return true
}

// structWanted reports whether session sid in cwd is offered the structure
// server: not to dun (its engine starts `dun mcp structure` itself), and
// not where a scope switched it off. a.mu is held.
func (a *Agent) structWanted(sid, cwd string) bool {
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
	return structOn(g, p, s)
}

// offerStruct adds the structure server to a session/new or session/load
// beside the built-in dun server's, with the same secret. a.mu is held.
func (a *Agent) offerStruct(m msg, secret, sid string) msg {
	if secret == "" || !a.structWanted(sid, paramCwd(m)) {
		return m
	}
	return a.offerServer(m, secret, structServerName, structPath)
}

// structHub is the mounted servers, by session: one Docs each, since a
// session's edits of one file are serialized by it (structdoc locks per
// Docs).
type structHub struct {
	mu sync.Mutex
	by map[string]*structdoc.Docs
}

func newStructHub() *structHub { return &structHub{by: map[string]*structdoc.Docs{}} }

func (h *structHub) get(key, root, plan string) (*structdoc.Docs, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d, ok := h.by[key]; ok {
		return d, nil
	}
	d, err := plansvc.MountDocs(root, plan)
	if err != nil {
		return nil, err
	}
	h.by[key] = d
	return d, nil
}

// serveStructMCP is POST /sys/structure/mcp, the structure server: as
// /sys/mcp, with the same per-session secret.
func (s *Server) serveStructMCP(w http.ResponseWriter, r *http.Request) {
	s.serveMCPWith(w, r, s.structAnswer)
}

// structDocs is the session's documents: root its folder, its plan file
// allowed and checked.
func (s *Server) structDocs(b mcpBinding) (*structdoc.Docs, error) {
	root := s.sessionCwd(b)
	if root == "" {
		root = b.cwd
	}
	if root == "" {
		return nil, errors.New("this session has no folder: the structure server needs one to root at")
	}
	return s.structs.get(b.agent+"\x00"+b.sid, root, s.structPlan(b))
}

// structPlan is the session's plan file, the one the built-in server's
// instructions name ("" when the gateway keeps no plans): watched, and so
// allowed to the structure server and checked by its validator.
func (s *Server) structPlan(b mcpBinding) string {
	h := s.tasks
	if !h.enabled() || b.sid == "" {
		return ""
	}
	return h.ensureFile(h.planOf(b.agent, b.sid))
}

// structAnswer answers one JSON-RPC request of the structure server for
// session b: structdoc's own tools over its own Docs.
func (s *Server) structAnswer(ctx context.Context, b mcpBinding, method string, raw json.RawMessage) (any, *mcpError) {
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
			"serverInfo":   map[string]any{"name": structServerName, "title": "dun: documents by address", "version": "1"},
			"instructions": structdoc.Instructions}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": structdoc.Tools()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(raw, &p)
		docs, err := s.structDocs(b)
		if err != nil {
			return toolErr(err.Error()), nil
		}
		text, err := docs.Call(strings.TrimSpace(p.Name), p.Arguments)
		if err != nil {
			return toolErr(err.Error()), nil
		}
		return toolText(text), nil
	}
	return nil, &mcpError{-32601, "method not found: " + method}
}
