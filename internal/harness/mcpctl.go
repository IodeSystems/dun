package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcpx/cli"
	"github.com/iodesystems/dun/internal/mcpx/gencache"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/mcpx/schema"
	"github.com/iodesystems/dun/internal/mcpx/serve"
)

// mcpx on the session socket (docs/mcpx-protocol.md, "Session
// socket"): mcp.servers, mcp.tools, mcp.bindings and mcp.call, answered
// from the caller's own harness: its servers (a child's are its parent's,
// but for its own instances, childOwn), its switches (a server switched
// off, a tool switched off: listed as off, refused as tool_off), the
// running manager's connections. A reply never carries a header, an env
// value, an argument, a URL's query or a token (mcpserver.Redact).

// mcpxErr is a reply's error with an mcpx code and its data.
func mcpxErr(code, msg string, data any) *protocol.Error {
	return serve.Errorf(code, data, "%s", msg)
}

// mCPHandlers registers the mcp.* methods on the root's socket: the
// four of internal/mcpx/serve, answered from the caller's harness
// (mcpxBackend), and mcp.scope (MCPScope). A reply's error message has
// every server's secrets taken out (mcpxRedactAll).
func (h *Harness) mCPHandlers(srv *ctl.Server) {
	reg := func(name string, opts ctl.MethodOpts, f func(ctx context.Context, c ctl.Caller, ch *Harness, raw json.RawMessage) (any, error)) {
		srv.HandleWith(name, opts, func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
			ch, _ := c.Ref.(*Harness)
			if ch == nil {
				return nil, &ctl.Error{Code: protocol.CodeNotAllowed, Message: "not allowed: no session for this token"}
			}
			out, err := f(ctx, c, ch, raw)
			if err == nil {
				return out, nil
			}
			var pe *protocol.Error
			switch {
			case errors.As(err, &pe):
				return nil, &ctl.Error{Code: pe.Code, Message: mcpxRedactAll(ch, pe.Message), Data: pe.Data}
			case ctx.Err() != nil:
				return nil, &ctl.Error{Code: protocol.CodeTimeout, Message: name + ": the call's deadline passed"}
			}
			return nil, &ctl.Error{Code: protocol.CodeInternal, Message: mcpxRedactAll(ch, err.Error())}
		})
	}
	for name, m := range (&serve.Server{}).Methods() {
		reg(name, ctl.MethodOpts{Default: m.Default, Max: m.Max}, func(ctx context.Context, _ ctl.Caller, ch *Harness, raw json.RawMessage) (any, error) {
			return ch.mcpxServe().Methods()[name].Fn(ctx, raw)
		})
	}
	reg(protocol.MethodScope, ctl.MethodOpts{Default: 60 * time.Second, Max: 5 * time.Minute},
		func(ctx context.Context, c ctl.Caller, ch *Harness, raw json.RawMessage) (any, error) {
			if err := scopeAllowed(ctx, c); err != nil {
				return nil, err
			}
			var p protocol.ScopeParams
			if err := mcpxParams(raw, &p); err != nil {
				return nil, err
			}
			return ch.MCPScope(ctx, false, p)
		})
}

// scopeAllowed is mcp.scope's check: the person's token only (the file
// ctl.PersonTokenPath names), never a model's (the parent's or a child's
// DUN_SESSION_TOKEN: bash has it, and under --docker a scope edit would
// start a command on the host), and never from a peer in another mount
// namespace (a container: the socket is mounted into it).
func scopeAllowed(ctx context.Context, c ctl.Caller) error {
	if c.Role != ctl.RolePerson {
		msg := "not allowed: the model's token does not change the session's servers; the person runs dun mcp add|remove|enable|disable --session from their shell"
		if c.Role == ctl.RoleChild {
			msg = "not allowed: a sub-agent does not change its session's servers"
		}
		return mcpxErr(protocol.CodeNotAllowed, msg, nil)
	}
	if conn := ctl.PeerConn(ctx); conn != nil && peerInOtherMountNS(conn) {
		return mcpxErr(protocol.CodeNotAllowed, "not allowed: mcp.scope from a container", nil)
	}
	return nil
}

// mcpxParams reads params; malformed ones are bad_request.
func mcpxParams(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return mcpxErr(protocol.CodeBadRequest, "bad params: "+err.Error(), nil)
	}
	return nil
}

// mcpxServe is the mcpx server for this harness as the caller: its
// servers (mcpxBackend), the shared bindings cache with each module linked
// into this harness's lib dir, and its isolation tmp's mcp-out for a call
// that names no out_dir. A named out_dir must be in that mcp-out or the
// session's workspace (host paths; symlinks resolved, writes through
// os.Root): the harness writes as the person, outside any container.
func (h *Harness) mcpxServe() *serve.Server {
	return &serve.Server{B: mcpxBackend{h}, Cache: mcpxCache(), OutDir: h.mcpxOutDir(), BindingPath: h.mcpxBindingPath,
		OutRoots: func(string) []string { return []string{h.cfg.Workspace} }}
}

// mcpxBackend is a caller's harness as serve's Backend: its servers (a
// child's are its parent's, but for its own instances, childOwn), its
// switches, the running managers' connections. The workspace param is
// ignored: a session's servers are its own.
type mcpxBackend struct{ h *Harness }

func (b mcpxBackend) Servers(context.Context, string) ([]protocol.Server, error) {
	return b.h.mcpxServers(), nil
}

// Tools starts the server when it is on and stopped; its tools are the
// manager's (mcpxWireTool), the ones switched off among them.
func (b mcpxBackend) Tools(ctx context.Context, _, server string) (serve.Listing, error) {
	s, err := b.h.mcpxReady(ctx, server)
	if err != nil {
		return serve.Listing{}, err
	}
	tl := b.h.mcpxToolList(s)
	l := serve.Listing{Tools: append(slices.Clone(tl.wire), tl.offWire...), Off: map[string]bool{}}
	for _, n := range tl.off {
		l.Off[n] = true
	}
	return l, nil
}

// Call runs the tool on the server's manager. A content block that is not
// a JSON object is dropped (nothing a client can read); a null structured
// result is none.
func (b mcpxBackend) Call(ctx context.Context, _, server, tool string, args map[string]any) (serve.Raw, error) {
	s, err := b.h.mcpxReady(ctx, server)
	if err != nil {
		return serve.Raw{}, err
	}
	// The publish gate (outbox.go): refused, the model reads why as the
	// tool's error; a tool that reads as publishing gets a nudge line.
	fwd, done, refusal, nudge := b.h.outboxCheck(ctx, s.ID, tool, args)
	if refusal != "" {
		msg, _ := json.Marshal(map[string]string{"type": "text", "text": refusal})
		return serve.Raw{IsError: true, Content: []json.RawMessage{msg}}, nil
	}
	res, err := b.h.mcpxOwner(s.ID).mgrFor(s.ID).CallToolRaw(ctx, s.ID, tool, fwd)
	done(err == nil && !res.IsError)
	if err != nil {
		return serve.Raw{}, mcpxCallErr(ctx, s, err)
	}
	out := serve.Raw{IsError: res.IsError}
	if len(res.StructuredContent) > 0 && string(res.StructuredContent) != "null" {
		out.Structured = res.StructuredContent
	}
	for _, c := range res.Content {
		if raw := bytes.TrimSpace(c.Raw); len(raw) > 0 && raw[0] == '{' {
			out.Content = append(out.Content, c.Raw)
		}
	}
	if nudge != "" {
		msg, _ := json.Marshal(map[string]string{"type": "text", "text": nudge})
		out.Content = append(out.Content, msg)
	}
	return out, nil
}

// mcpxSpecs are the servers the caller may use, in id order.
func (h *Harness) mcpxSpecs() []mcpserver.Server {
	h.srvMu.Lock()
	specs := slices.Clone(h.specs)
	h.srvMu.Unlock()
	sort.Slice(specs, func(i, j int) bool { return specs[i].ID < specs[j].ID })
	return specs
}

// mcpxSpec is the caller's server id, or unknown_server.
func (h *Harness) mcpxSpec(id string) (mcpserver.Server, error) {
	specs := h.mcpxSpecs()
	for _, s := range specs {
		if s.ID == id {
			return s, nil
		}
	}
	known := make([]string, len(specs))
	for i, s := range specs {
		known[i] = s.ID
	}
	return mcpserver.Server{}, mcpxErr(protocol.CodeUnknownServer, fmt.Sprintf("no server %q (have %s)", id, strings.Join(known, ", ")),
		protocol.NotFoundData{Server: id, Known: known})
}

// mcpxOwner is the harness whose manager and start bookkeeping server id
// is: a child's own instance is the child's, every other server its
// parent's (up to the root).
func (h *Harness) mcpxOwner(id string) *Harness {
	if h.ownMgr != nil && h.own[id] {
		return h
	}
	if h.parent != nil {
		return h.parent.mcpxOwner(id)
	}
	return h
}

// mcpxAuth is s's credential state: a call to a server whose state is
// needs_login or login_pending fails at once, never waiting on a login.
func (h *Harness) mcpxAuth(s mcpserver.Server) protocol.Auth {
	if _, keyed := raglitKeyed(s); keyed {
		if loadRaglitToken() == "" {
			return protocol.Auth{State: protocol.AuthNeedsLogin, Detail: "needs /rag login"}
		}
		return protocol.Auth{State: protocol.AuthOK, Detail: "dun token"}
	}
	// One connection in dund for every session (servers_share.go): dund
	// logs in, and the engine asks it for no token.
	if s.OAuth != nil && h.shareable(s) {
		return protocol.Auth{State: protocol.AuthOK, Detail: "dund's login"}
	}
	if src := h.oauthFor(s); src != nil {
		st := src.Status()
		a := protocol.Auth{Detail: st.String()}
		switch {
		case !st.LoggedIn && st.Pending:
			a.State = protocol.AuthLoginPending
		case !st.LoggedIn, !st.Fresh && !st.Refresh:
			a.State = protocol.AuthNeedsLogin
		default:
			a.State = protocol.AuthOK
		}
		return a
	}
	if d := h.authState(s); d != "" && d != "none" {
		return protocol.Auth{State: protocol.AuthOK, Detail: d}
	}
	return protocol.Auth{State: protocol.AuthNone}
}

// mcpxLoginCmd is what the person runs to log s in.
func mcpxLoginCmd(s mcpserver.Server) string {
	if _, keyed := raglitKeyed(s); keyed {
		return "/rag login"
	}
	return "dun mcp login " + s.ID
}

// mcpxNeedsLogin is the needs_login error for s.
func mcpxNeedsLogin(s mcpserver.Server, a protocol.Auth) error {
	login := mcpxLoginCmd(s)
	msg := fmt.Sprintf("%s needs a login: the person runs %s (%s)", s.ID, login, a.Detail)
	return mcpxErr(protocol.CodeNeedsLogin, msg, protocol.LoginData{Server: s.ID, Login: login})
}

// mcpxServers is mcp.servers's list.
func (h *Harness) mcpxServers() []protocol.Server {
	specs := h.mcpxSpecs()
	out := make([]protocol.Server, 0, len(specs))
	for _, s := range specs {
		out = append(out, h.mcpxServer(s))
	}
	return out
}

// mcpxServer is one server's state for the caller.
func (h *Harness) mcpxServer(s mcpserver.Server) protocol.Server {
	o := h.mcpxOwner(s.ID)
	mgr := o.mgrFor(s.ID)
	st := protocol.Server{ID: s.ID, Auth: h.mcpxAuth(s), Description: h.mcpxBlurb(s)}
	o.srvMu.Lock()
	lastErr, missing := o.lastErr[s.ID], o.missing[s.ID]
	o.srvMu.Unlock()
	switch {
	case !s.Autostart:
		st.State = protocol.StateOff
	case mgr.ServerReady(s.ID):
		st.State = protocol.StateRunning
		tl := h.mcpxToolList(s)
		st.Tools, st.ToolsHash = len(tl.wire), tl.hash
	case o.isStarting(s.ID):
		st.State = protocol.StateStarting
	case missing:
		st.State, st.Error = protocol.StateMissing, mcpserver.Redact(s, lastErr)
	case lastErr != "":
		st.State, st.Error = protocol.StateFailed, mcpserver.Redact(s, lastErr)
	default:
		st.State = protocol.StateStopped
	}
	return st
}

// mcpxTools is a server's tools for the caller: the ones on (wire form and
// IR, in name order), the names switched off, and the tools hash of the
// ones on; offWire is the wire form of the ones off (serve refuses a call
// to one as tool_off, not unknown_tool).
type mcpxTools struct {
	wire    []protocol.Tool
	docs    []*schema.Doc
	off     []string
	offWire []protocol.Tool
	hash    string
}

func (h *Harness) mcpxToolList(s mcpserver.Server) mcpxTools {
	var tl mcpxTools
	var all []mcpmgr.MCPTool
	for _, t := range h.mcpxOwner(s.ID).mgrFor(s.ID).GetTools() {
		if t.ServerID == s.ID {
			all = append(all, t)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	for _, t := range all {
		if on, _, _ := s.ToolState(t.Name); !on {
			tl.off = append(tl.off, t.Name)
			if pt, _, err := mcpxWireTool(t); err == nil {
				tl.offWire = append(tl.offWire, pt)
			}
			continue
		}
		pt, d, err := mcpxWireTool(t)
		if err != nil {
			continue // a tool whose schema is not JSON: no client could call it
		}
		tl.wire, tl.docs = append(tl.wire, pt), append(tl.docs, d)
	}
	tl.hash = schema.ToolsHash(tl.docs)
	if tl.wire == nil {
		tl.wire = []protocol.Tool{}
	}
	return tl
}

// mcpxWireTool is t as mcp.tools lists it, and its IR. The input schema is
// the manager's (agentkit keeps the server's outputSchema and annotations
// as sent, its inputSchema normalized): the hash and every client use
// these same bytes.
func mcpxWireTool(t mcpmgr.MCPTool) (protocol.Tool, *schema.Doc, error) {
	in, err := json.Marshal(t.InputSchema)
	if err != nil {
		return protocol.Tool{}, nil, err
	}
	pt := protocol.Tool{Name: t.Name, Description: t.Description, InputSchema: in, OutputSchema: t.OutputSchema, Annotations: t.Annotations}
	d, err := schema.FromTool(pt)
	if err != nil {
		return protocol.Tool{}, nil, err
	}
	pt.Hash = d.Hash
	return pt, d, nil
}

// mcpxReady is the caller's server id, running: started first when it is
// on and stopped (bounded by ctx), refused when it is off or needs a login.
func (h *Harness) mcpxReady(ctx context.Context, id string) (mcpserver.Server, error) {
	s, err := h.mcpxSpec(id)
	if err != nil {
		return s, err
	}
	if !s.Autostart {
		return s, mcpxErr(protocol.CodeToolOff, fmt.Sprintf("%s is switched off for this session (/mcp on %s)", id, id),
			protocol.NotFoundData{Server: id})
	}
	if a := h.mcpxAuth(s); a.State == protocol.AuthNeedsLogin || a.State == protocol.AuthLoginPending {
		return s, mcpxNeedsLogin(s, a)
	}
	o := h.mcpxOwner(id)
	mgr := o.mgrFor(id)
	wait := pollBackoff()
	for {
		if mgr.ServerReady(id) {
			return s, nil
		}
		if !o.isStarting(id) {
			break
		}
		select { // another start is in flight: wait for it
		case <-ctx.Done():
			return s, mcpxErr(protocol.CodeTimeout, id+" is still starting", nil)
		case <-time.After(wait()):
		}
	}
	if !mgr.ServerReady(id) {
		// The start outlives this call (a client that gives up does not
		// leave a half-started server); this call waits for it at most ctx.
		done := make(chan error, 1)
		go func() { done <- o.StartServer(context.WithoutCancel(ctx), id) }()
		select {
		case err := <-done:
			if err != nil {
				return s, mcpxErr(protocol.CodeUnavailable, fmt.Sprintf("%s did not start: %s", id, mcpserver.Redact(s, oneLine(err.Error(), 400))), nil)
			}
		case <-ctx.Done():
			return s, mcpxErr(protocol.CodeTimeout, id+" is still starting", nil)
		}
	}
	if !mgr.ServerReady(id) {
		return s, mcpxErr(protocol.CodeUnavailable, id+" is not running", nil)
	}
	return s, nil
}

// mcpxBase is the dir this harness's mcpx files go under: the isolation
// tmp its bash sees (a container's mount, else its own, else the root's).
func (h *Harness) mcpxBase() string {
	// Under srvMu: Rehoist and SetExec swap the backend while a server's
	// announce goroutine links modules here, a data race under -race
	// (i_1m7x2eyh3ds49p8tnnts27, 2026-12-07). So no caller may hold srvMu.
	h.srvMu.Lock()
	d, ok := h.cfg.Exec.(DockerExec)
	h.srvMu.Unlock()
	if ok && d.TmpDir != "" {
		return d.TmpDir
	}
	if t := h.isoTmp(); t != "" {
		return t
	}
	r := h.root()
	if t := r.isoTmp(); t != "" {
		return t
	}
	if r.control.sock != "" {
		return filepath.Dir(r.control.sock)
	}
	return ""
}

// mcpxLibDir is where this harness's runtimes and generated modules are
// (mounted read-only under --docker with the isolation tmp): lib, a
// child's lib.<path> (its switches are its own).
func (h *Harness) mcpxLibDir() string {
	base := h.mcpxBase()
	if base == "" {
		return ""
	}
	if p := h.agentPath(); p != "" {
		return filepath.Join(base, "lib."+p)
	}
	return filepath.Join(base, "lib")
}

// mcpxOutDir is where mcp.call writes binary and long content when the
// call names no out_dir: in the isolation tmp, which a container mounts at
// the same path.
func (h *Harness) mcpxOutDir() string {
	base := h.mcpxBase()
	if base == "" {
		return ""
	}
	return filepath.Join(base, "mcp-out")
}

// mcpxCache is the generated-bindings cache ($DUN_HOME/mcp/gen).
func mcpxCache() *gencache.Cache {
	return &gencache.Cache{Root: filepath.Join(DunHome(), "mcp", "gen")}
}

// mcpxLink makes the modules of every running server on for this harness
// importable from its lib dir (for lang), and removes the others'.
func (h *Harness) mcpxLink(lang string) ([]*gencache.Binding, error) {
	lib := h.mcpxLibDir()
	if lib == "" {
		return nil, errors.New("no lib dir: the session has no isolation tmp")
	}
	var entries []gencache.Entry
	for _, s := range h.mcpxSpecs() {
		if !s.Autostart || !h.mcpxOwner(s.ID).mgrFor(s.ID).ServerReady(s.ID) {
			continue
		}
		entries = append(entries, gencache.Entry{Server: s.ID, Docs: h.mcpxToolList(s).docs})
	}
	h.control.linkMu.Lock()
	defer h.control.linkMu.Unlock()
	bs, err := mcpxCache().Link(lib, lang, entries)
	if err != nil {
		return bs, err
	}
	return bs, mcpxRelinked(lib, lang)
}

// mcpxBindingPath is where this harness's bash reads b: its module,
// linked into the lib dir with every other running server's (mcpxLink).
func (h *Harness) mcpxBindingPath(b *gencache.Binding) (string, error) {
	bs, err := h.mcpxLink(b.Lang)
	if err != nil {
		return "", err
	}
	for _, l := range bs {
		if l.Server != b.Server {
			continue
		}
		dir := filepath.Join(h.mcpxLibDir(), "python", "dun_mcp", "servers")
		if b.Lang == protocol.LangTS {
			dir = filepath.Join(h.mcpxLibDir(), "node", "@iodesystems", "dun-mcp", "servers")
		}
		return filepath.Join(dir, filepath.Base(l.Path)), nil
	}
	return "", mcpxErr(protocol.CodeUnavailable, b.Server+" is not running", nil)
}

// mcpxCallErr is the error for a call agentkit failed: past the deadline,
// timeout; else the error with s's secrets taken out, which serve maps to
// a code (a JSON-RPC -32602 invalid_args, another upstream, the rest
// unavailable).
func mcpxCallErr(ctx context.Context, s mcpserver.Server, err error) error {
	if ctx.Err() != nil {
		return mcpxErr(protocol.CodeTimeout, s.ID+": the call's deadline passed", nil)
	}
	return mcpserver.RedactError(s, err)
}

// mcpxRedactAll is msg with every server's secrets taken out.
func mcpxRedactAll(h *Harness, msg string) string {
	for _, s := range h.mcpxSpecs() {
		msg = mcpserver.Redact(s, msg)
	}
	return msg
}

// The servers' lines (D5 of the mcpx plan): one per server on for this
// harness, "- <id> (<n> tools): <blurb>", or "(needs login)", "(starting)",
// "(not available)" in place of the count. The prompt lists them as they
// are at the session's start (mCPSection); a change later arrives as a
// notice in the same form (mCPAnnounce). Never a tool's name or schema.

// mcpxLine is s's line (cli.ServerLine: the form `dunctl mcp` prints).
func (h *Harness) mcpxLine(s mcpserver.Server) string {
	return cli.ServerLine(h.mcpxServer(s))
}

// mcpxBlurb is a server's few words: the person's description in mcp.json,
// else dun's own line (an extension's manifest), else the first sentence
// of the server's initialize instructions, else its serverInfo title or
// name; one line, at most cli.BlurbMax characters.
func (h *Harness) mcpxBlurb(s mcpserver.Server) string {
	b := s.Description
	if b == "" {
		b = h.describe(s.ID)
	}
	if b == "" {
		if info, ok := h.mcpxOwner(s.ID).mgrFor(s.ID).ServerInfo(s.ID); ok {
			switch {
			case strings.TrimSpace(info.Instructions) != "":
				b = firstSentence(info.Instructions)
			case info.Title != "":
				b = info.Title
			default:
				b = info.Name
			}
		}
	}
	return cli.Blurb(b)
}

// firstSentence is s up to its first ". " (or line end), trimmed.
func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, ". "); i >= 0 {
		s = s[:i+1]
	}
	return strings.TrimSpace(s)
}

// mcpxLines is every line, by server id, for the servers on.
func (h *Harness) mcpxLines() (ids []string, lines map[string]string) {
	lines = map[string]string{}
	for _, s := range h.mcpxSpecs() {
		if !s.Autostart {
			continue
		}
		ids = append(ids, s.ID)
		lines[s.ID] = h.mcpxLine(s)
	}
	return ids, lines
}

// mCPHead is the section's first line.
const mCPHead = "MCP servers: `dunctl mcp <server> --help` lists a server's tools; Python `from dun_mcp.servers import <server>`; " +
	"JS `@iodesystems/dun-mcp/servers/<server>`."

// directMark ends a direct server's line in the section: its tools are
// also in the model's list (direct.go). Not in the lines a notice is
// measured against: a mode change is told as a tool list change.
const directMark = " (direct: tools in your list)"

// mCPJSByPath is the section's note when bash's node does not take
// --import (mCPEnv): the package name does not resolve there.
const mCPJSByPath = "JS: import from $DUN_MCP_JS (`$DUN_MCP_JS/servers/<server>.js`); this node does not resolve `@iodesystems/dun-mcp`."

// mCPSection is the prompt's section, made once, at the session's
// start (the prompt cache): "" with no server on. What it listed is what
// later notices are measured against.
func (h *Harness) mCPSection() string {
	h.control.mu.Lock()
	done := h.control.mcpDone
	h.control.mu.Unlock()
	if !done && h.control.token != "" { // the modules, before the first bash
		for _, lang := range []string{protocol.LangPython, protocol.LangTS} {
			if _, err := h.mcpxLink(lang); err != nil {
				h.noteServer("mcpx", "lib %s not linked: %s", lang, oneLine(err.Error(), 300))
			}
		}
	}
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	if h.control.mcpDone {
		return h.control.mcpSection
	}
	h.control.mcpDone = true
	ids, lines := h.mcpxLines()
	h.control.mcpLines = lines
	if len(ids) == 0 {
		return ""
	}
	direct := map[string]bool{}
	for _, s := range h.mcpxSpecs() {
		direct[s.ID] = s.Mode == mcpserver.Direct
	}
	var b strings.Builder
	b.WriteString("\n\n" + mCPHead)
	if h.control.jsByPath {
		b.WriteString("\n" + mCPJSByPath)
	}
	for _, id := range ids {
		b.WriteString("\n" + lines[id])
		if direct[id] {
			b.WriteString(directMark)
		}
	}
	h.control.mcpSection = b.String()
	return h.control.mcpSection
}

// mCPAnnounce tells the model which servers changed since it was last
// told: a notice with each changed line ("(removed)" for one gone), and
// tools, the direct servers' tool list change (directDelta), in the
// same notice; and links the modules again. Asynchronous: called where a
// start, a stop or a mode change rebuilds the tools. The notice is an aside:
// it never causes a turn.
func (h *Harness) mCPAnnounce(tools string) {
	if h.control.token == "" {
		return
	}
	h.control.announcing.Add(1)
	go func() {
		defer h.control.announcing.Done()
		var keep []gencache.Ref
		for _, lang := range []string{protocol.LangPython, protocol.LangTS} {
			bs, err := h.mcpxLink(lang)
			if err != nil {
				h.noteServer("mcpx", "lib %s not linked: %s", lang, oneLine(err.Error(), 300))
			}
			for _, b := range bs {
				keep = append(keep, gencache.Ref{Server: b.Server, Lang: b.Lang, ToolsHash: b.ToolsHash})
			}
		}
		// The cache keeps this session's modules and the newest few of
		// each other (other sessions link copies, which a prune leaves).
		_ = mcpxCache().Prune(keep)
		ids, lines := h.mcpxLines()
		h.control.mu.Lock()
		if !h.control.mcpDone {
			h.control.mu.Unlock()
			return // the prompt's section is not made yet: it says all of it
		}
		var changed []string
		for _, id := range ids {
			if h.control.mcpLines[id] != lines[id] {
				changed = append(changed, lines[id])
			}
		}
		var gone []string
		for id := range h.control.mcpLines {
			if _, ok := lines[id]; !ok {
				gone = append(gone, "- "+id+" (removed)")
			}
		}
		sort.Strings(gone)
		h.control.mcpLines = lines
		h.control.mu.Unlock()
		var parts []string
		if all := append(changed, gone...); len(all) > 0 {
			parts = append(parts, "MCP servers changed:\n"+strings.Join(all, "\n"))
		}
		if tools != "" {
			parts = append(parts, tools)
		}
		// An aside, not a notification (i_1m99g3s3m9qw91121yv5f0, 2026-12-07):
		// a server failing or coming up in the background is passive news, and
		// a notification woke an idle session for a turn of its own — after the
		// answer was given, to be told gdrive timed out. It rides the next
		// tool result or the next turn that runs anyway, as toolSetDelta's does.
		if len(parts) > 0 {
			h.Aside(strings.Join(parts, "\n"))
		}
	}()
}

// mCPListChanged answers a server's tools/list_changed: agentkit does
// not list again by itself, so its tools are listed again on the live
// connection (RefreshTools: the process and its state are kept), its
// cached modules dropped, the session's modules linked again and the
// change announced (mCPAnnounce). Off the notification's goroutine.
func (h *Harness) mCPListChanged(id string) {
	o := h.mcpxOwner(id)
	o.srvMu.Lock()
	s, ok := o.spec(id)
	o.srvMu.Unlock()
	if !ok || !s.Autostart {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := o.mgrFor(id).RefreshTools(ctx, id); err != nil {
		h.noteServer(id, "tools/list_changed: listing its tools again: %s", oneLine(mcpserver.Redact(s, err.Error()), 300))
		return
	}
	_ = mcpxCache().Invalidate(id)
	h.mCPAnnounce("")
}

// serverGrace is how long a session waits for its servers before
// its prompt lists them: one still starting then is listed "(starting)",
// and its tools are announced when it is up. A var for tests.
var serverGrace = 5 * time.Second
