package acpgw

// The gateway's mcpx socket (docs/mcpx-protocol.md; docs/dun-acp.md "MCP,
// mcpx and rules (as built)"): `dunctl mcp` in an agent's bash reaches a
// session's mcpx servers here. Each agent process gets the socket as
// DUN_CTL and a token of its own as DUN_SESSION_TOKEN (procenv.go); the
// token names its session, whose three scopes (mcpconfig.go) decide what it
// may list and call. The methods are internal/mcpx/serve's, answered from a
// Backend per caller:
//
//   - a server the gateway's scopes define runs here, one connection per
//     definition across every session (mcpRunner), stopped two minutes
//     after its last use;
//   - a server they only name (an id with no command, url or image) is
//     dun's server of that id: through dund's mcp socket when dund runs,
//     so it is the same connection dun's own sessions use, else resolved
//     from dun's config here and run as above.
//
// dund's owner token (DUN_MCP_TOKEN, $DUN_HOME/dund/mcp.token) is read here
// for that pass-through and never reaches an agent: procEnv removes it from
// the environment every agent and terminal gets.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpserver"
	mcpxcli "github.com/iodesystems/dun/internal/mcpx/cli"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	mcpxserve "github.com/iodesystems/dun/internal/mcpx/serve"
	"github.com/iodesystems/dun/internal/outbox"
)

// mcpxBinding is what one token names: an agent's session (sid "" until
// session/new answers) in its folder.
type mcpxBinding struct {
	agent string
	mu    sync.Mutex
	sid   string
	cwd   string
}

func (b *mcpxBinding) get() (sid, cwd string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sid, b.cwd
}

// mcpxHub is the socket and the servers run behind it.
type mcpxHub struct {
	msg   *msgHub // msg.who, msg.send (msg.go)
	store *mcpStore
	logf  func(string, ...any)
	home  func() string

	mu     sync.Mutex
	srv    *ctl.Server
	err    error // the socket could not be opened
	closed bool

	runner *mcpRunner
	// outbox is the publish gate every call passes (outbox.go); nil: none
	// (tests).
	outbox *outboxHub
	// outboxFor is whether a session's outbox is on (outboxtoggle.go);
	// nil: on, the gate deciding (tests).
	outboxFor func(agent, sid string) bool

	// dund finds dund's mcp socket and its token; nil: none (tests).
	dund func() (path, token string, ok bool)
	// dunServers resolves dun's own config for a folder (the fallback
	// when dund does not run); nil: none.
	dunServers func(cwd string) ([]mcpserver.Server, error)
}

func newMCPXHub(store *mcpStore, home func() string, logf func(string, ...any)) *mcpxHub {
	return &mcpxHub{store: store, home: home, logf: logf, runner: newMCPRunner(logf), dund: dundSocket, dunServers: dunConfigServers}
}

// socketPaths are where the socket may be: in the home's run/, else (too
// long a path) in the temp dir.
func (h *mcpxHub) socketPaths() []string {
	var out []string
	if home := h.home(); home != "" {
		out = append(out, filepath.Join(home, "run", "mcpx.sock"))
		sum := sha256.Sum256([]byte(home))
		out = append(out, filepath.Join(os.TempDir(), "dun-acp-"+strconv.Itoa(os.Getuid()), hex.EncodeToString(sum[:6])+".sock"))
	} else {
		b := make([]byte, 6)
		_, _ = randRead(b)
		out = append(out, filepath.Join(os.TempDir(), "dun-acp-"+strconv.Itoa(os.Getuid()), hex.EncodeToString(b)+".sock"))
	}
	return out
}

// listen opens the socket on first use; "" when it cannot be.
func (h *mcpxHub) listen() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return ""
	}
	if h.srv != nil {
		return h.srv.Path()
	}
	if h.err != nil {
		return ""
	}
	srv, err := ctl.Listen(h.socketPaths()...)
	if err != nil {
		h.err = err
		h.logf("dun-acp: the mcpx socket: %v; agents get no dunctl mcp", err)
		return ""
	}
	uid := uint32(os.Getuid())
	srv.SetPeerCheck(func(c net.Conn) error { return checkPeer(c, uid) })
	for name, meth := range (&mcpxserve.Server{}).Methods() {
		srv.HandleWith(name, ctl.MethodOpts{Default: meth.Default, Max: meth.Max},
			func(ctx context.Context, c ctl.Caller, params json.RawMessage) (any, error) {
				b, _ := c.Ref.(*mcpxBinding)
				if b == nil {
					return nil, &ctl.Error{Message: "not allowed", Code: ctl.CodeNotAllowed}
				}
				_, cwd := b.get()
				sv := &mcpxserve.Server{B: &sessionBackend{h: h, b: b},
					OutRoots: func(string) []string { return []string{cwd} }}
				res, err := sv.Methods()[name].Fn(ctx, params)
				var pe *protocol.Error
				if errors.As(err, &pe) {
					return nil, &ctl.Error{Message: pe.Message, Code: pe.Code, Data: pe.Data}
				}
				return res, err
			})
	}
	if h.msg != nil {
		for name, fn := range h.msg.ctlMethods() {
			srv.HandleWith(name, ctl.MethodOpts{Default: 30 * time.Second, Max: msgWaitMax + time.Minute},
				func(ctx context.Context, c ctl.Caller, params json.RawMessage) (any, error) {
					b, _ := c.Ref.(*mcpxBinding)
					if b == nil {
						return nil, &ctl.Error{Message: "not allowed", Code: ctl.CodeNotAllowed}
					}
					sid, _ := b.get()
					return fn(ctx, b.agent, sid, params)
				})
		}
	}
	h.srv = srv
	return srv.Path()
}

// grant makes a token for a process of agent's in cwd; "" with no socket.
func (h *mcpxHub) grant(agent, cwd string) (token, sock string, b *mcpxBinding) {
	sock = h.listen()
	if sock == "" {
		return "", "", nil
	}
	b = &mcpxBinding{agent: agent, cwd: cwd}
	token = ctl.NewToken()
	h.mu.Lock()
	srv := h.srv
	h.mu.Unlock()
	if srv == nil {
		return "", "", nil
	}
	srv.Allow(token, ctl.Caller{Role: ctl.RoleParent, Ref: b})
	return token, sock, b
}

// bind names the session a token's process runs, once it is known: a
// request that names another session is then refused.
func (h *mcpxHub) bind(token string, b *mcpxBinding, sid, cwd string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.sid = sid
	if cwd != "" {
		b.cwd = cwd
	}
	b.mu.Unlock()
	h.mu.Lock()
	srv := h.srv
	h.mu.Unlock()
	if srv != nil && token != "" {
		srv.Allow(token, ctl.Caller{Session: sid, Role: ctl.RoleParent, Ref: b})
	}
}

// revoke forgets a token (its process is gone).
func (h *mcpxHub) revoke(token string) {
	h.mu.Lock()
	srv := h.srv
	h.mu.Unlock()
	if srv != nil && token != "" {
		srv.Revoke(token)
	}
}

func (h *mcpxHub) close() {
	h.mu.Lock()
	h.closed = true
	srv := h.srv
	h.srv = nil
	h.mu.Unlock()
	if srv != nil {
		srv.Close()
	}
	h.runner.close()
}

// mcpxServers is a session's mcpx servers, on or off.
func (h *mcpxHub) mcpxServers(agent, sid, cwd string) ([]Resolved, error) {
	g, p, s, err := h.store.layers(agent, sid, cwd)
	if err != nil {
		return nil, err
	}
	var out []Resolved
	for _, r := range h.store.hosted(resolveServers(g, p, s)) {
		if !r.Inline && r.ID != sysServerName { // the built-in server's switch (sysmcp.go)
			out = append(out, r)
		}
	}
	return out, nil
}

// sessionBackend is one caller's servers.
type sessionBackend struct {
	h *mcpxHub
	b *mcpxBinding
}

func (sb *sessionBackend) list() ([]Resolved, string, error) {
	sid, cwd := sb.b.get()
	rs, err := sb.h.mcpxServers(sb.b.agent, sid, cwd)
	if err != nil {
		return nil, cwd, mcpxserve.Errorf(protocol.CodeInternal, nil, "server config: %v", err)
	}
	return rs, cwd, nil
}

func (sb *sessionBackend) find(server string) (Resolved, string, error) {
	rs, cwd, err := sb.list()
	if err != nil {
		return Resolved{}, cwd, err
	}
	var known []string
	for _, r := range rs {
		if r.ID == server {
			if !r.IsOn {
				return r, cwd, mcpxserve.Errorf(protocol.CodeToolOff, protocol.NotFoundData{Server: server}, "%s is switched off for this session", server)
			}
			return r, cwd, nil
		}
		known = append(known, r.ID)
	}
	return Resolved{}, cwd, mcpxserve.Errorf(protocol.CodeUnknownServer, protocol.NotFoundData{Server: server, Known: known}, "no server %q in this session", server)
}

// dundCall is one call to dund's mcp socket; ok false when dund does not run.
func (h *mcpxHub) dundCall(ctx context.Context, method string, params, res any) (bool, error) {
	if h.dund == nil {
		return false, nil
	}
	path, tok, ok := h.dund()
	if !ok {
		return false, nil
	}
	raw, _ := json.Marshal(params)
	rep, err := ctl.Call(ctx, path, ctl.Request{ID: 1, Method: method, Token: tok, Params: raw})
	if err != nil {
		return false, nil // not answering: as if it did not run
	}
	if rep.Error != nil {
		return true, &protocol.Error{Message: rep.Error.Message, Code: rep.Error.Code, Data: rep.Error.Data}
	}
	return true, json.Unmarshal(rep.Result, res)
}

// dunServer is dun's own server id for cwd, from its config (no dund).
func (h *mcpxHub) dunServer(cwd, id string) (runSpec, error) {
	if h.dunServers == nil {
		return runSpec{}, fmt.Errorf("dun's config is not read here")
	}
	all, err := h.dunServers(cwd)
	if err != nil {
		return runSpec{}, err
	}
	for _, s := range all {
		if s.ID != id {
			continue
		}
		if !s.Autostart {
			return runSpec{}, mcpxserve.Errorf(protocol.CodeToolOff, protocol.NotFoundData{Server: id}, "%s is off in dun's config", id)
		}
		if s.OAuth != nil || s.TokenCmd != "" {
			return runSpec{}, mcpxserve.Errorf(protocol.CodeNeedsLogin, protocol.LoginData{Server: id, Login: "dund"}, "%s logs in through dund: start dund (dun mcp login %s)", id, id)
		}
		cmd := s.Command
		if s.URL == "" {
			if c, err := mcpserver.EnsureCommand(context.Background(), s.Command, nil); err == nil {
				cmd = c
			}
		}
		return runSpec{ID: id, Command: cmd, Args: s.Args, Env: s.Env, URL: s.URL, Headers: s.Headers, Timeout: s.Timeout}, nil
	}
	return runSpec{}, mcpxserve.Errorf(protocol.CodeUnknownServer, protocol.NotFoundData{Server: id}, "no server %q in dun's config for %s", id, cwd)
}

// spec is r as the gateway runs it.
func (h *mcpxHub) spec(r Resolved) runSpec {
	cmd, args, env := stdioArgv(r.ServerEntry, "")
	if r.URL != "" {
		cmd, args, env = "", nil, nil
	}
	hs := map[string]string{}
	for k, v := range r.Headers {
		hs[k] = os.ExpandEnv(v)
	}
	if b := os.ExpandEnv(r.Bearer); b != "" {
		hs["Authorization"] = "Bearer " + b
	}
	return runSpec{ID: r.ID, Command: cmd, Args: args, Env: env, URL: r.URL, Headers: hs, Timeout: r.Timeout}
}

func redactSpec(sp runSpec, msg string) string {
	return mcpserver.Redact(mcpserver.Server{ID: sp.ID, Command: sp.Command, Args: sp.Args, Env: sp.Env, URL: sp.URL, Headers: sp.Headers}, msg)
}

func (sb *sessionBackend) Servers(ctx context.Context, _ string) ([]protocol.Server, error) {
	rs, cwd, err := sb.list()
	if err != nil {
		return nil, err
	}
	var fromDund map[string]protocol.Server
	out := make([]protocol.Server, 0, len(rs))
	for _, r := range rs {
		ps := protocol.Server{ID: r.ID, Auth: protocol.Auth{State: protocol.AuthNone}, Description: mcpxcli.Blurb(r.Description)}
		switch {
		case !r.IsOn:
			ps.State = protocol.StateOff
		case r.DefScope == "": // dun's server of that id
			if fromDund == nil {
				fromDund = map[string]protocol.Server{}
				var res protocol.ServersResult
				if ok, err := sb.h.dundCall(ctx, protocol.MethodServers, protocol.ServersParams{Workspace: cwd}, &res); ok && err == nil {
					for _, s := range res.Servers {
						fromDund[s.ID] = s
					}
				} else if !ok {
					fromDund = nil
				}
			}
			if fromDund != nil {
				if s, ok := fromDund[r.ID]; ok {
					if ps.Description != "" {
						s.Description = ps.Description
					}
					ps = s
				} else {
					ps.State, ps.Error = protocol.StateMissing, "dun has no server "+r.ID+" for this folder"
				}
				break
			}
			sp, err := sb.h.dunServer(cwd, r.ID)
			if err != nil {
				var pe *protocol.Error
				if errors.As(err, &pe) && pe.Code == protocol.CodeToolOff {
					ps.State = protocol.StateOff
				} else {
					ps.State, ps.Error = protocol.StateMissing, err.Error()
				}
				break
			}
			sb.h.runner.state(&ps, sp)
		default:
			sp := sb.h.spec(r)
			if sp.URL == "" {
				if _, err := exec.LookPath(sp.Command); err != nil {
					ps.State, ps.Error = protocol.StateMissing, redactSpec(sp, err.Error())
					break
				}
			}
			sb.h.runner.state(&ps, sp)
		}
		out = append(out, ps)
	}
	return out, nil
}

// target is how server is reached: dund (true), or a spec the runner runs.
func (sb *sessionBackend) target(ctx context.Context, server string) (bool, runSpec, string, error) {
	r, cwd, err := sb.find(server)
	if err != nil {
		return false, runSpec{}, cwd, err
	}
	if r.DefScope != "" {
		return false, sb.h.spec(r), cwd, nil
	}
	if sb.h.dund != nil {
		if _, _, ok := sb.h.dund(); ok {
			return true, runSpec{}, cwd, nil
		}
	}
	sp, err := sb.h.dunServer(cwd, server)
	return false, sp, cwd, err
}

func (sb *sessionBackend) Tools(ctx context.Context, _ string, server string) (mcpxserve.Listing, error) {
	viaDund, sp, cwd, err := sb.target(ctx, server)
	if err != nil {
		return mcpxserve.Listing{}, err
	}
	if viaDund {
		var res protocol.ToolsResult
		ok, err := sb.h.dundCall(ctx, protocol.MethodTools, protocol.ToolsParams{Server: server, Workspace: cwd}, &res)
		if ok {
			if err != nil {
				return mcpxserve.Listing{}, err
			}
			l := mcpxserve.Listing{Tools: res.Tools, Off: map[string]bool{}}
			return l, nil
		}
		if sp, err = sb.h.dunServer(cwd, server); err != nil {
			return mcpxserve.Listing{}, err
		}
	}
	key, release, err := sb.h.runner.ensure(ctx, sp)
	if err != nil {
		return mcpxserve.Listing{}, err
	}
	defer release()
	return mcpxserve.Listing{Tools: wireTools(sb.h.runner.tools(key)), Off: map[string]bool{}}, nil
}

// Call is one tool call, through the publish gate (outbox.go): while the
// session's outbox is on, a call that publishes as the person goes on
// only with an approved outbox item it matches, the item's id taken out
// of its arguments; refused, the agent is told, as the tool's error, to
// make an outbox item.
func (sb *sessionBackend) Call(ctx context.Context, _ string, server, tool string, args map[string]any) (mcpxserve.Raw, error) {
	var marks outbox.Marked
	if r, _, err := sb.find(server); err == nil {
		marks = r.Outbox
	}
	sid, _ := sb.b.get()
	return sb.h.gatedCall(ctx, sb.h.outboxOn(sb.b.agent, sid), server, tool, args, marks, sb.call)
}

// gatedCall is a call of tool on server through the publish gate when on
// (marks: the server entry's), call making it (and, for a draft's
// version, the reading call on the same server). Off, the call goes on
// with the item's id taken out. A tool no rule gates whose name reads
// as publishing gets a nudge line in its result.
func (h *mcpxHub) gatedCall(ctx context.Context, on bool, server, tool string, args map[string]any, marks outbox.Marked,
	call func(ctx context.Context, server, tool string, args map[string]any) (mcpxserve.Raw, error)) (mcpxserve.Raw, error) {
	if h.outbox == nil || !on {
		return call(ctx, server, tool, outbox.Strip(args))
	}
	read := func(ctx context.Context, tool string, args map[string]any) (json.RawMessage, []string, error) {
		raw, err := call(ctx, server, tool, args)
		if err != nil {
			return nil, nil, err
		}
		texts := rawTexts(raw)
		if raw.IsError {
			return nil, nil, fmt.Errorf("%s", strings.Join(texts, " "))
		}
		return raw.Structured, texts, nil
	}
	g := h.outbox.get()
	fwd, done, err := g.Check(ctx, server, tool, args, marks, read)
	if err != nil {
		if outbox.IsRefusal(err) {
			h.logf("dun-acp: outbox: refused %s %s: %v", server, tool, err)
		}
		return textRaw(err.Error(), true), nil
	}
	out, err := call(ctx, server, tool, fwd)
	done(err == nil && !out.IsError)
	if err == nil {
		if n := g.Nudge(server, tool, fwd, marks); n != "" {
			out.Content = append(out.Content, textRaw(n, false).Content...)
		}
	}
	return out, err
}

// outboxOn: agent's session sid has the outbox on (outboxtoggle.go); off
// with nothing to ask (tests).
func (h *mcpxHub) outboxOn(agent, sid string) bool {
	if h.outboxFor == nil {
		return true
	}
	return h.outboxFor(agent, sid)
}

// textRaw is a result of one text block.
func textRaw(text string, isErr bool) mcpxserve.Raw {
	msg, _ := json.Marshal(map[string]string{"type": "text", "text": text})
	return mcpxserve.Raw{IsError: isErr, Content: []json.RawMessage{msg}}
}

// rawTexts are a result's text blocks.
func rawTexts(raw mcpxserve.Raw) []string {
	var texts []string
	for _, c := range raw.Content {
		var b struct {
			Type, Text string
		}
		if json.Unmarshal(c, &b) == nil && b.Type == "text" {
			texts = append(texts, b.Text)
		}
	}
	return texts
}

// call is one tool call, past the gate.
func (sb *sessionBackend) call(ctx context.Context, server, tool string, args map[string]any) (mcpxserve.Raw, error) {
	viaDund, sp, cwd, err := sb.target(ctx, server)
	if err != nil {
		return mcpxserve.Raw{}, err
	}
	if viaDund {
		a, _ := json.Marshal(args)
		var res protocol.CallResult
		ok, err := sb.h.dundCall(ctx, protocol.MethodCall, protocol.CallParams{Server: server, Tool: tool, Args: a, Workspace: cwd}, &res)
		if ok {
			if err != nil {
				return mcpxserve.Raw{}, err
			}
			out := mcpxserve.Raw{Structured: res.Structured, IsError: res.IsError}
			for _, b := range res.Content {
				raw, _ := json.Marshal(b)
				out.Content = append(out.Content, raw)
			}
			return out, nil
		}
		if sp, err = sb.h.dunServer(cwd, server); err != nil {
			return mcpxserve.Raw{}, err
		}
	}
	key, release, err := sb.h.runner.ensure(ctx, sp)
	if err != nil {
		return mcpxserve.Raw{}, err
	}
	defer release()
	res, err := sb.h.runner.mgr.CallToolRaw(ctx, key, tool, args)
	if err != nil {
		return mcpxserve.Raw{}, errors.New(redactSpec(sp, err.Error()))
	}
	out := mcpxserve.Raw{Structured: res.StructuredContent, IsError: res.IsError}
	for _, b := range res.Content {
		out.Content = append(out.Content, b.Raw)
	}
	return out, nil
}

// wireTools is the manager's tools as mcp.tools lists them (as dund's
// socket does, internal/dund/mcpsock.go).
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

// runSpec is a server as the runner starts it: two the same are one
// connection.
type runSpec struct {
	ID      string            `json:"id"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     []string          `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Timeout int               `json:"timeout,omitempty"`
}

func (sp runSpec) key() string {
	b, _ := json.Marshal(sp)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

// runnerGrace is how long a server with no call in flight keeps running.
var runnerGrace = 2 * time.Minute

// mcpRunner runs the servers the gateway itself runs, with agentkit's
// manager (the one dun's sessions and dund's gateway use): one connection
// per spec, whoever calls.
type mcpRunner struct {
	logf func(string, ...any)
	mgr  *mcpmgr.Manager

	mu     sync.Mutex
	ups    map[string]*runUp
	failed map[string]string
	closed bool
}

type runUp struct {
	spec  runSpec
	ready chan struct{}
	err   error
	users int
	timer *time.Timer
}

func newMCPRunner(logf func(string, ...any)) *mcpRunner {
	return &mcpRunner{logf: logf, mgr: mcpmgr.NewManager(), ups: map[string]*runUp{}, failed: map[string]string{}}
}

// state fills ps's state for sp.
func (r *mcpRunner) state(ps *protocol.Server, sp runSpec) {
	key := sp.key()
	r.mu.Lock()
	up, why := r.ups[key], r.failed[key]
	r.mu.Unlock()
	switch {
	case up != nil:
		select {
		case <-up.ready:
			if up.err == nil {
				ps.State = protocol.StateRunning
				ins := []protocol.HashInput{}
				for _, t := range wireTools(r.tools(key)) {
					ins = append(ins, t.Input())
				}
				ps.Tools = len(ins)
				ps.ToolsHash, _ = protocol.ToolsHash(ins)
				return
			}
			ps.State, ps.Error = protocol.StateFailed, redactSpec(sp, up.err.Error())
		default:
			ps.State = protocol.StateStarting
		}
	case why != "":
		ps.State, ps.Error = protocol.StateFailed, why
	default:
		ps.State = protocol.StateStopped
	}
}

// ensure starts sp (or finds it running) and holds it until release.
func (r *mcpRunner) ensure(ctx context.Context, sp runSpec) (string, func(), error) {
	key := sp.key()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return "", nil, errors.New("the gateway is stopping")
	}
	up := r.ups[key]
	if up == nil {
		up = &runUp{spec: sp, ready: make(chan struct{})}
		r.ups[key] = up
		go r.start(key, up)
	}
	up.users++
	if up.timer != nil {
		up.timer.Stop()
		up.timer = nil
	}
	r.mu.Unlock()
	release := func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		up.users--
		if up.users == 0 && r.ups[key] == up && !r.closed {
			up.timer = time.AfterFunc(runnerGrace, func() { r.stop(key, up) })
		}
	}
	select {
	case <-up.ready:
	case <-ctx.Done():
		release()
		return "", nil, ctx.Err()
	}
	if up.err != nil {
		release()
		return "", nil, mcpxserve.Errorf(protocol.CodeUnavailable, nil, "%s did not start: %s", sp.ID, redactSpec(sp, up.err.Error()))
	}
	return key, release, nil
}

func (r *mcpRunner) start(key string, up *runUp) {
	sp := up.spec
	timeout := time.Duration(sp.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	cfg := mcpmgr.MCPConfig{ID: key, Name: sp.ID, Command: sp.Command, Args: sp.Args, Env: sp.Env,
		Timeout: int(timeout / time.Second), URL: sp.URL, Headers: sp.Headers}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := r.mgr.StartServer(ctx, cfg)
	for err == nil && !r.mgr.ServerReady(key) {
		if e := r.mgr.ServerReadyErr(key); e != nil {
			err = e
			break
		}
		if ctx.Err() != nil {
			err = fmt.Errorf("no tools in %s", timeout)
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		r.mgr.StopServer(key)
	}
	r.mu.Lock()
	up.err = err
	if err != nil {
		r.failed[key] = redactSpec(sp, err.Error())
		if r.ups[key] == up {
			delete(r.ups, key)
		}
		r.logf("dun-acp: mcp server %s did not start: %s", sp.ID, r.failed[key])
	} else {
		delete(r.failed, key)
	}
	close(up.ready)
	r.mu.Unlock()
}

func (r *mcpRunner) stop(key string, up *runUp) {
	r.mu.Lock()
	if r.ups[key] != up || up.users > 0 {
		r.mu.Unlock()
		return
	}
	delete(r.ups, key)
	r.mu.Unlock()
	r.mgr.StopServer(key)
}

func (r *mcpRunner) tools(key string) []mcpmgr.MCPTool {
	var out []mcpmgr.MCPTool
	for _, t := range r.mgr.GetTools() {
		if t.ServerID == key {
			out = append(out, t)
		}
	}
	return out
}

// running is how many servers run now.
func (r *mcpRunner) running() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.ups)
}

func (r *mcpRunner) close() {
	r.mu.Lock()
	r.closed = true
	for _, up := range r.ups {
		if up.timer != nil {
			up.timer.Stop()
		}
	}
	r.ups = map[string]*runUp{}
	r.mu.Unlock()
	r.mgr.Close()
}

// dundSocket is dund's mcp socket and its owner token, when dund runs:
// the socket this user's (ctl.CheckSocket) and a token at hand.
func dundSocket() (string, string, bool) {
	p := os.Getenv("DUN_MCP_SOCK")
	if p == "" {
		p = mcpxcli.DundSocket(os.Getenv)
	}
	if ctl.CheckSocket(p) != nil {
		return "", "", false
	}
	tok := os.Getenv("DUN_MCP_TOKEN")
	if tok == "" {
		home := os.Getenv("DUN_HOME")
		if home == "" {
			if h, err := os.UserHomeDir(); err == nil {
				home = filepath.Join(h, ".dun")
			}
		}
		if b, err := os.ReadFile(filepath.Join(home, "dund", "mcp.token")); err == nil {
			tok = strings.TrimSpace(string(b))
		}
	}
	return p, tok, tok != ""
}

// dunConfigServers is dun's global and project servers for cwd, its
// built-ins left out (as dund's mcp socket resolves them).
func dunConfigServers(cwd string) ([]mcpserver.Server, error) {
	all, err := mcpserver.Resolve(cwd, cwd, "", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, s := range all {
		if !mcpserver.IsBuiltin(s.ID) {
			out = append(out, s)
		}
	}
	return out, nil
}
