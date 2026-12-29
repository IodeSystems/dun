package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// MCPScope is mcp.scope (docs/mcpx-protocol.md): one edit of this session's
// own servers, from `dun mcp add|remove|enable|disable --session` over the
// session socket. The session's switches live here, in memory and in its
// sidecar (mcpscope.go), so only the session can make the edit. child is
// the caller's role: a sub-agent's harness shares its parent's servers and
// may not change them.
//
// The session socket's mcp.scope handler (mCPHandlers) calls this;
// a *protocol.Error carries the code.
func (h *Harness) MCPScope(ctx context.Context, child bool, p protocol.ScopeParams) (protocol.ScopeResult, error) {
	bad := func(format string, a ...any) error {
		return &protocol.Error{Code: protocol.CodeBadRequest, Message: fmt.Sprintf(format, a...)}
	}
	if child || h.parent != nil {
		return protocol.ScopeResult{}, &protocol.Error{Code: protocol.CodeNotAllowed, Message: "a sub-agent does not change its session's servers"}
	}
	if p.Server == "" {
		return protocol.ScopeResult{}, bad("params: server is required")
	}
	if (p.Op == protocol.ScopeAdd || p.Op == protocol.ScopeEnable) && !h.serverGranted(p.Server) {
		// The grant's server ids (grant.go): dund refuses its share too.
		return protocol.ScopeResult{}, &protocol.Error{Code: protocol.CodeNotAllowed,
			Message: p.Server + " is not in this session's grant: the session that spawned it chose its servers"}
	}
	switch p.Op {
	case protocol.ScopeAdd:
		var spec mcpserver.Spec
		if err := json.Unmarshal(p.Spec, &spec); err != nil {
			return protocol.ScopeResult{}, bad("spec: %v", err)
		}
		if spec.ID == "" {
			spec.ID = p.Server
		}
		if spec.ID != p.Server {
			return protocol.ScopeResult{}, bad("spec id %q is not server %q", spec.ID, p.Server)
		}
		path, err := h.AddServerAt(ctx, spec, mcpserver.ScopeSession)
		if path == "" && err != nil {
			return protocol.ScopeResult{}, bad("%v", err)
		}
		msg := p.Server + " added for this session"
		if err != nil {
			msg += ", but did not start: " + mcpxRedactAll(h, oneLine(err.Error(), 400))
		}
		return protocol.ScopeResult{Message: msg, Path: path}, nil
	case protocol.ScopeRemove:
		changed, err := h.RemoveServerAt(ctx, p.Server, mcpserver.ScopeSession)
		if err != nil {
			return protocol.ScopeResult{}, bad("%v", err)
		}
		return protocol.ScopeResult{Message: p.Server + ": this session's entry removed", Path: strings.Join(changed, ", ")}, nil
	case protocol.ScopeEnable, protocol.ScopeDisable:
		on := p.Op == protocol.ScopeEnable
		path, err := h.SetServerOn(ctx, p.Server, mcpserver.ScopeSession, &on)
		if path == "" && err != nil {
			if _, kerr := h.knownServer(p.Server); kerr != nil {
				return protocol.ScopeResult{}, &protocol.Error{Code: protocol.CodeUnknownServer, Message: err.Error()}
			}
			return protocol.ScopeResult{}, bad("%v", err)
		}
		msg := p.Server + ": session " + map[bool]string{true: "on", false: "off"}[on]
		if err != nil {
			msg += ", but did not start: " + mcpxRedactAll(h, oneLine(err.Error(), 400))
		}
		return protocol.ScopeResult{Message: msg, Path: path}, nil
	}
	return protocol.ScopeResult{}, bad("op %q: want add, remove, enable or disable", p.Op)
}
