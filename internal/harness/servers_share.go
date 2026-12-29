package harness

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/oauth"
)

// The engine's half of dund's gateway (gateway.go): a shared server is
// started as a remote one at the gateway's endpoint, with this client's
// bearer and no OAuth of the engine's own: the gateway's upstream logs in
// through dund's broker.

// shareable reports whether a standalone server s is reached through dund's
// gateway (sharedInstance).
func (h *Harness) shareable(s mcpserver.Server) bool {
	return h.sharedInstance(s)
}

// sharedInstance reports whether s is reached through dund's gateway:
// under dund, and instance shared or tree (not built in), or workspace
// (poly-lsp's: one proxy per folder and tree, its daemon one per user).
// dund keys tree and workspace by the tree's root (SpawnedBy), so the
// sessions of one coordinator's tree share one connection. session is the
// engine's own (structure, an editor's servers). An in-process child's
// servers are its parent's.
//
// A child starts only its own instances (childOwn): an agent one is its own
// key in dund, a shared one re-resolved for its own tree another key. A
// session's own agent instance is the engine's.
func (h *Harness) sharedInstance(s mcpserver.Server) bool {
	if h.cfg.Gateway == nil {
		return false
	}
	switch s.Instance {
	case mcpserver.InstanceWorkspace:
		return true
	case mcpserver.InstanceShared, mcpserver.InstanceTree:
		return !mcpserver.IsBuiltin(s.ID)
	case mcpserver.InstanceAgent:
		return !mcpserver.IsBuiltin(s.ID) && h.parent != nil
	}
	return false
}

// shareSpec is s as this engine resolved it: the key of its upstream.
func shareSpec(s mcpserver.Server, command string, args, env []string, timeout time.Duration) ShareSpec {
	sp := ShareSpec{ID: s.ID, Timeout: int(timeout / time.Second)}
	if s.URL != "" {
		sp.URL, sp.Headers = s.URL, maps.Clone(s.Headers)
		if s.OAuth != nil {
			o := *s.OAuth
			o.ClientSecret = oauth.ClientSecret(o) // read here, where the env is
			sp.OAuth = &o
		}
		sp.TokenCmd = s.TokenCmd
		return sp
	}
	sp.Command, sp.Args, sp.Env = command, slices.Clone(args), slices.Clone(env)
	return sp
}

// ShareRequestFor is the gateway request for a shared instance of s run
// as command (EnsureCommand's path; "" for a remote one), as an engine
// would ask for it: the same request is the same upstream, so dund's mcp
// socket and the sessions share one connection.
func ShareRequestFor(s mcpserver.Server, command string) ShareRequest {
	timeout := time.Duration(s.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	return ShareRequest{Spec: shareSpec(s, command, s.Args, s.Env, timeout), Instance: mcpserver.InstanceShared}
}

// shareStart asks the gateway for s's endpoint and points mcfg at it.
func (h *Harness) shareStart(ctx context.Context, s mcpserver.Server, mcfg *mcpmgr.MCPConfig, timeout time.Duration) error {
	req := ShareRequest{Spec: shareSpec(s, mcfg.Command, mcfg.Args, mcfg.Env, timeout), Instance: s.Instance}
	if s.Instance == mcpserver.InstanceAgent {
		req.Agent = h.agentPath()
	}
	g, err := h.cfg.Gateway.Share(ctx, req)
	if err != nil {
		return err
	}
	mcfg.Command, mcfg.Args, mcfg.Env = "", nil, nil
	mcfg.URL, mcfg.Headers = g.URL, map[string]string{"Authorization": "Bearer " + g.Bearer}
	mcfg.Authorization, mcfg.OnUnauthorized = nil, nil
	h.srvMu.Lock()
	if h.shared == nil {
		h.shared = map[string]ShareGrant{}
	}
	h.shared[s.ID] = g
	h.srvMu.Unlock()
	if s.Instance == mcpserver.InstanceShared {
		h.noteServer(s.ID, "shared: one connection in dund for every session (/mcp instance %s tree for this session's tree's own)", s.ID)
	} else {
		h.noteServer(s.ID, "%s: one connection in dund for this session's tree (a coordinator and the sessions under it)", s.Instance)
	}
	return nil
}

// unshare forgets id's grant, giving its bearer back when the client
// never closed it (a failed start).
func (h *Harness) unshare(id string, release bool) {
	h.srvMu.Lock()
	g, ok := h.shared[id]
	delete(h.shared, id)
	h.srvMu.Unlock()
	if ok && release && h.cfg.Gateway != nil {
		if err := h.cfg.Gateway.Release(context.Background(), g.Bearer); err != nil {
			log.Printf("dun: %s: the gateway's client not released: %v", id, err)
		}
	}
}

// GatewayNotify hands an upstream's notification (mcp_notify) to the
// servers this engine reaches through it, as if each had sent it.
func (h *Harness) GatewayNotify(key, method string, params map[string]any) {
	h.srvMu.Lock()
	var ids []string
	for id, g := range h.shared {
		if g.Key == key {
			ids = append(ids, id)
		}
	}
	h.srvMu.Unlock()
	for _, id := range ids {
		h.noteServerNotification(mcpmgr.Notification{ServerID: id, Method: method, Params: params})
	}
	h.agMu.Lock()
	var kids []*Harness
	for _, sa := range h.agents {
		sa.mu.Lock()
		if sa.h != nil {
			kids = append(kids, sa.h)
		}
		sa.mu.Unlock()
	}
	h.agMu.Unlock()
	for _, k := range kids { // a child's own instance through the gateway
		k.GatewayNotify(key, method, params)
	}
}

// agentPath is this harness's place among its session's sub-agents: "" for
// the session, "2" for its second child, "2.1" for that one's first.
func (h *Harness) agentPath() string {
	if h.parent == nil {
		return ""
	}
	if p := h.parent.agentPath(); p != "" {
		return p + "." + strconv.Itoa(h.cfg.AgentID)
	}
	return strconv.Itoa(h.cfg.AgentID)
}

// mcpTools is every tool this harness's servers discovered: a child's own
// instances' in place of its parent's for the same ids.
func (h *Harness) mcpTools() []mcpmgr.MCPTool {
	all := h.mgr.GetTools()
	if h.ownMgr == nil {
		return all
	}
	out := slices.DeleteFunc(all, func(t mcpmgr.MCPTool) bool { return h.own[t.ServerID] })
	return append(out, h.ownMgr.GetTools()...)
}

// mgrFor is the manager server id runs in: a child's own instance in its
// own, everything else in mgr (a child's is its parent's).
func (h *Harness) mgrFor(id string) *mcpmgr.Manager {
	if h.ownMgr != nil && h.own[id] {
		return h.ownMgr
	}
	return h.mgr
}

// childOwn is which of a child's servers are its own instances, as the
// child runs them: each standalone, non-built-in server with instance agent,
// and, for a child isolated in a tree of its own, each server keyed on
// {{workspace}} (poly-lsp included), re-resolved against that tree. Every
// other server stays its parent's. specs is the parent's list; the result
// is the child's, with its own ones replaced.
func childOwn(parent *Harness, cfg Config, specs []mcpserver.Server) ([]mcpserver.Server, map[string]bool) {
	isolated := cfg.Workspace != parent.cfg.Workspace
	var mine map[string]mcpserver.Server
	if isolated {
		root := parent
		for root.parent != nil {
			root = root.parent
		}
		base := root.cfg.Servers
		if base == nil {
			base = mcpserver.DefaultServers(cfg.Workspace, cfg.RaglitHome)
		}
		sess := root.sessionLayer() // with the editor's servers (editormap.go)
		re, err := mcpserver.Resolve(cfg.ConfigDir, cfg.Workspace, cfg.RaglitHome, mcpserver.ExtServers(base, root.exts), sess, cfg.AutostartOverride)
		if err != nil {
			log.Printf("dun: a child's servers for its own tree: %v; it uses its parent's", err)
		}
		mine = map[string]mcpserver.Server{}
		for _, s := range re {
			mine[s.ID] = s
		}
	}
	out := slices.Clone(specs)
	own := map[string]bool{}
	for i, s := range out {
		if !s.Autostart {
			continue
		}
		if r, ok := mine[s.ID]; ok && s.PerWorkspace {
			out[i], own[s.ID] = r, true
			continue
		}
		if s.Instance == mcpserver.InstanceAgent && !mcpserver.IsBuiltin(s.ID) {
			own[s.ID] = true
		}
	}
	return out, own
}

// regainShared answers a call that failed because the gateway has no such
// server (its upstream exited, or dund dropped this client): the endpoint
// is asked for again and the server restarted, once. It reports whether
// the call is worth repeating.
func (h *Harness) regainShared(ctx context.Context, id string, err error) bool {
	h.srvMu.Lock()
	g, ok := h.shared[id]
	s, known := h.spec(id)
	h.srvMu.Unlock()
	var hse *mcpmgr.HTTPStatusError
	if !ok || !known || !errors.As(err, &hse) || hse.Status != 404 || hse.URL != g.URL {
		return false
	}
	h.noteServer(id, "the gateway no longer had it: asking again")
	h.mgrFor(id).StopServer(id)
	h.unshare(id, false)
	return h.startServer(ctx, s) == nil
}
