package dund

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	mcpxcli "github.com/iodesystems/dun/internal/mcpx/cli"
	"github.com/iodesystems/dun/internal/mcpx/gencache"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	mcpxserve "github.com/iodesystems/dun/internal/mcpx/serve"
	"github.com/iodesystems/dun/internal/oauth"
)

// dund's mcp socket (docs/mcpx-protocol.md "Sockets"): the mcp.* methods
// for a shell with no session — `dun mcp …`, a Python or JS program the
// person runs. The servers are the global layer and the project layer of
// the caller's directory (params.workspace), none of dun's built-ins;
// each runs as one of the gateway's upstreams (gateway.go), so a server a
// session shares is the same connection, and a second call finds it
// running (GatewayGrace keeps it after the call).
//
// Who may call: the socket is 0600 in a 0700 directory; the peer's uid
// (SO_PEERCRED) must be dund's; the token is the named API token "mcp"
// (DUN_MCP_TOKEN, else the file MCPTokenFile), or any other live named
// token (each stands for the owner). The harness blanks
// DUN_MCP_TOKEN in a model's commands; a command run as the same uid on
// the host can still read the file — only Docker isolation is a boundary,
// and Docker never mounts this socket.

// MCPTokenName is the named API token the mcp socket takes.
const MCPTokenName = "mcp"

// MCPTokenFile is where dund keeps the mcp token for its clients: dir is
// the service's state directory ($DUN_HOME/dund).
func MCPTokenFile(dir string) string { return filepath.Join(dir, "mcp.token") }

// EnsureMCPToken is the mcp token: the one in MCPTokenFile while it is
// live, else a new named token "mcp" (an old one revoked), written there
// 0600.
func EnsureMCPToken(dir string) (string, error) {
	path := MCPTokenFile(dir)
	if b, err := os.ReadFile(path); err == nil {
		if tok := strings.TrimSpace(string(b)); checkAPIToken(dir, tok) {
			return tok, nil
		}
	}
	if err := RevokeAPIToken(dir, MCPTokenName); err != nil && !errors.Is(err, ErrNoSuchToken) {
		return "", err
	}
	tok, err := CreateAPIToken(dir, MCPTokenName)
	if err != nil {
		return "", err
	}
	if err := fsutil.WriteAtomic(path, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

// MCPSocket is dund's mcp socket.
type MCPSocket struct {
	svc *Service
	srv *ctl.Server

	mu     sync.Mutex
	failed map[string]string // gateway key: why its last start failed
}

// mcpEngine is the gateway client's engine for every mcp socket call.
type mcpEngine struct{}

// ServeMCP opens the mcp socket at path (0600, its dir 0700); the
// generated bindings go under home/mcp/gen.
func (s *Service) ServeMCP(path, home string) (*MCPSocket, error) {
	if _, err := EnsureMCPToken(s.dir); err != nil {
		return nil, fmt.Errorf("mcp socket: token: %w", err)
	}
	srv, err := ctl.Listen(path)
	if err != nil {
		return nil, err
	}
	m := &MCPSocket{svc: s, srv: srv, failed: map[string]string{}}
	uid := uint32(os.Getuid())
	srv.SetPeerCheck(func(c net.Conn) error { return checkPeerUID(c, uid) })
	srv.SetAuth(func(tok string) (ctl.Caller, bool) {
		return ctl.Caller{Role: ctl.RoleOwner}, s.CheckAPIToken(tok)
	})
	// out_dir: the caller's workspace, or dund's own $DUN_HOME/mcp-out.
	sv := &mcpxserve.Server{B: m, Cache: &gencache.Cache{Root: filepath.Join(home, "mcp", "gen")},
		OutRoots: func(ws string) []string { return []string{ws, filepath.Join(home, "mcp-out")} }}
	for name, meth := range sv.Methods() {
		srv.HandleWith(name, ctl.MethodOpts{Default: meth.Default, Max: meth.Max},
			func(ctx context.Context, _ ctl.Caller, params json.RawMessage) (any, error) {
				res, err := meth.Fn(ctx, params)
				return res, toCtlError(err)
			})
	}
	return m, nil
}

// Path is the socket's path.
func (m *MCPSocket) Path() string { return m.srv.Path() }

// Close stops the socket. The gateway's upstreams stop with the service.
func (m *MCPSocket) Close() { m.srv.Close() }

// toCtlError carries a protocol error's code and data in ctl's error.
func toCtlError(err error) error {
	var pe *protocol.Error
	if errors.As(err, &pe) {
		return &ctl.Error{Message: pe.Message, Code: pe.Code, Data: pe.Data}
	}
	return err
}

// checkPeerUID refuses a peer whose uid is not uid.
func checkPeerUID(c net.Conn, uid uint32) error {
	p, err := UnixPeer(c)
	if err != nil {
		return err
	}
	if p != "unix:"+strconv.FormatUint(uint64(uid), 10) {
		return fmt.Errorf("peer %s is not dund's user", p)
	}
	return nil
}

// checkAPIToken is CheckAPIToken for a state dir.
func checkAPIToken(dir, tok string) bool { return (&Service{dir: dir}).CheckAPIToken(tok) }

// resolve is the servers of workspace's global and project layers, dun's
// built-ins left out (they need a session: the shell's host functions,
// raglit's key, the code index's arguments).
func (m *MCPSocket) resolve(workspace string) ([]mcpserver.Server, error) {
	all, err := mcpserver.ResolveProfile(workspace, workspace, "", nil, nil, nil)
	if err != nil {
		return nil, mcpxserve.Errorf(protocol.CodeInternal, nil, "server config: %v", err)
	}
	out := all[:0]
	for _, s := range all {
		if !mcpserver.IsBuiltin(s.ID) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b mcpserver.Server) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (m *MCPSocket) find(workspace, id string) (mcpserver.Server, error) {
	all, err := m.resolve(workspace)
	if err != nil {
		return mcpserver.Server{}, err
	}
	var known []string
	for _, s := range all {
		if s.ID == id {
			return s, nil
		}
		known = append(known, s.ID)
	}
	return mcpserver.Server{}, mcpxserve.Errorf(protocol.CodeUnknownServer, protocol.NotFoundData{Server: id, Known: known},
		"no server %q here (global, or the project of %s)", id, orNone(workspace))
}

func orNone(ws string) string {
	if ws == "" {
		return "no directory"
	}
	return ws
}

// command is s's command as it would run, without fetching a managed tool
// ("" for a remote server).
func command(s mcpserver.Server) (string, error) {
	if s.URL != "" {
		return "", nil
	}
	if mcpserver.IsManaged(s.Command) {
		r := mcpserver.ResolveTool(s.Command)
		if r.Path == "" {
			return "", &mcpserver.MissingError{Command: s.Command, Why: r.Why}
		}
		return r.Path, nil
	}
	return mcpserver.EnsureCommand(context.Background(), s.Command, nil) // a path, or PATH: no fetch
}

// oauthStatus is an OAuth server's stored login, from dund's broker; no
// network.
func oauthStatus(ctx context.Context, s mcpserver.Server) oauth.Status {
	o := *s.OAuth
	o.ClientSecret = oauth.ClientSecret(o)
	res, _ := oauthBroker().Do(ctx, oauth.Request{Op: "status", ID: s.ID, URL: s.URL, Spec: o}, nil)
	return res.Status
}

// auth is s's credential state.
func auth(ctx context.Context, s mcpserver.Server) protocol.Auth {
	switch {
	case s.URL == "":
		return protocol.Auth{State: protocol.AuthNone}
	case s.OAuth != nil:
		st := oauthStatus(ctx, s)
		a := protocol.Auth{Detail: st.String()}
		switch {
		case st.LoggedIn && (st.Fresh || st.Refresh):
			a.State = protocol.AuthOK
		case st.Pending:
			a.State = protocol.AuthLoginPending
		default:
			a.State = protocol.AuthNeedsLogin
		}
		return a
	case s.TokenCmd != "":
		return protocol.Auth{State: protocol.AuthOK, Detail: "token cmd"}
	}
	for k := range s.Headers {
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "cf-access-token") {
			return protocol.Auth{State: protocol.AuthOK, Detail: "static header"}
		}
	}
	return protocol.Auth{State: protocol.AuthNone}
}

// Servers lists the servers; it starts nothing.
func (m *MCPSocket) Servers(ctx context.Context, workspace string) ([]protocol.Server, error) {
	all, err := m.resolve(workspace)
	if err != nil {
		return nil, err
	}
	gw := m.svc.gwh.get(false)
	out := make([]protocol.Server, 0, len(all))
	for _, s := range all {
		ps := protocol.Server{ID: s.ID, Auth: auth(ctx, s), Description: mcpxcli.Blurb(s.Description)}
		cmd, cerr := command(s)
		key := harness.ShareRequestFor(s, cmd).Key("")
		m.mu.Lock()
		why := m.failed[key]
		m.mu.Unlock()
		switch {
		case !s.Autostart:
			ps.State = protocol.StateOff
		case cerr != nil:
			ps.State, ps.Error = protocol.StateMissing, mcpserver.Redact(s, cerr.Error())
		case gw != nil && gw.Running(key):
			ps.State = protocol.StateRunning
			on, hash := onTools(s, gw.Tools(key))
			ps.Tools, ps.ToolsHash = len(on), hash
		case gw != nil && gw.Starting(key):
			ps.State = protocol.StateStarting
		case why != "":
			ps.State, ps.Error = protocol.StateFailed, why
		default:
			ps.State = protocol.StateStopped
		}
		out = append(out, ps)
	}
	return out, nil
}

// onTools is the tools of ts on for s's switches, and their tools hash.
func onTools(s mcpserver.Server, ts []mcpmgr.MCPTool) ([]protocol.Tool, string) {
	var on []protocol.Tool
	var ins []protocol.HashInput
	for _, t := range wireTools(ts) {
		if ok, _, _ := s.ToolState(t.Name); ok {
			on = append(on, t)
			ins = append(ins, t.Input())
		}
	}
	h, _ := protocol.ToolsHash(ins)
	return on, h
}

// grant starts (or finds running) s's upstream and holds a client of it
// until release. A server that needs a login fails at once: only the
// person logs in (dun mcp login), and this never waits on the broker.
func (m *MCPSocket) grant(ctx context.Context, s mcpserver.Server) (key string, release func(), err error) {
	if !s.Autostart {
		return "", nil, mcpxserve.Errorf(protocol.CodeToolOff, protocol.NotFoundData{Server: s.ID},
			"%s is switched off (dun mcp enable %s)", s.ID, s.ID)
	}
	if s.URL != "" && s.OAuth != nil {
		if a := auth(ctx, s); a.State != protocol.AuthOK {
			return "", nil, mcpxserve.NeedsLogin(s.ID, a.Detail)
		}
	}
	cmd := ""
	if s.URL == "" {
		if cmd, err = mcpserver.EnsureCommand(ctx, s.Command, nil); err != nil {
			return "", nil, mcpxserve.Errorf(protocol.CodeUnavailable, nil, "%s: %s", s.ID, mcpserver.Redact(s, err.Error()))
		}
	}
	req := harness.ShareRequestFor(s, cmd)
	key = req.Key("")
	gw := m.svc.gateway()
	g, err := gw.Share(ctx, harness.GatewayClient{Engine: mcpEngine{}}, req)
	err = mcpserver.RedactError(s, err) // a start error may echo the args
	if err != nil {
		if ctx.Err() == nil {
			m.mu.Lock()
			m.failed[key] = err.Error()
			m.mu.Unlock()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return "", nil, mcpxserve.Errorf(protocol.CodeTimeout, nil, "%s did not start in time: %v", s.ID, err)
		}
		return "", nil, mcpxserve.Errorf(protocol.CodeUnavailable, nil, "%s did not start: %v", s.ID, err)
	}
	m.mu.Lock()
	delete(m.failed, key)
	m.mu.Unlock()
	return key, func() { gw.Release(g.Bearer) }, nil
}

// Tools starts the server when it is not running and lists its tools.
func (m *MCPSocket) Tools(ctx context.Context, workspace, server string) (mcpxserve.Listing, error) {
	s, err := m.find(workspace, server)
	if err != nil {
		return mcpxserve.Listing{}, err
	}
	key, release, err := m.grant(ctx, s)
	if err != nil {
		return mcpxserve.Listing{}, err
	}
	defer release()
	l := mcpxserve.Listing{Tools: wireTools(m.svc.gateway().Tools(key)), Off: map[string]bool{}}
	for _, t := range l.Tools {
		if ok, _, _ := s.ToolState(t.Name); !ok {
			l.Off[t.Name] = true
		}
	}
	return l, nil
}

// Call runs one tool.
func (m *MCPSocket) Call(ctx context.Context, workspace, server, tool string, args map[string]any) (mcpxserve.Raw, error) {
	s, err := m.find(workspace, server)
	if err != nil {
		return mcpxserve.Raw{}, err
	}
	key, release, err := m.grant(ctx, s)
	if err != nil {
		return mcpxserve.Raw{}, err
	}
	defer release()
	res, err := m.svc.gateway().CallRaw(ctx, key, tool, args)
	if err != nil {
		return mcpxserve.Raw{}, mcpserver.RedactError(s, err)
	}
	out := mcpxserve.Raw{Structured: res.StructuredContent, IsError: res.IsError}
	for _, b := range res.Content {
		out.Content = append(out.Content, b.Raw)
	}
	return out, nil
}

// wireTools is the manager's tools as mcp.tools lists them. The input
// schema is the manager's (agentkit normalizes it); the output schema and
// annotations are the server's.
func wireTools(ts []mcpmgr.MCPTool) []protocol.Tool {
	out := make([]protocol.Tool, 0, len(ts))
	for _, t := range ts {
		in, _ := json.Marshal(t.InputSchema)
		if t.InputSchema == nil {
			in = nil
		}
		out = append(out, protocol.Tool{Name: t.Name, Description: t.Description, InputSchema: in,
			OutputSchema: t.OutputSchema, Annotations: t.Annotations})
	}
	return out
}
