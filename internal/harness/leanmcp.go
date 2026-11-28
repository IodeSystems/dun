package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/mcpmgr"
	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/mcpx/cli"
	"github.com/iodesystems/dun/internal/mcpx/gencache"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/mcpx/render"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// mcpx on the lean session socket (docs/mcpx-protocol.md, "Session
// socket"): mcp.servers, mcp.tools, mcp.bindings and mcp.call, answered
// from the caller's own harness: its servers (a child's are its parent's,
// but for its own instances, childOwn), its switches (a server switched
// off, a tool switched off: listed as off, refused as tool_off), the
// running manager's connections. A reply never carries a header, an env
// value, an argument, a URL's query or a token (mcpxRedact).

// mcpxMethodOpts are the methods' time limits (spec "Timeouts").
var mcpxMethodOpts = map[string]ctl.MethodOpts{
	protocol.MethodServers:  {Default: 10 * time.Second, Max: time.Minute},
	protocol.MethodTools:    {Default: 60 * time.Second, Max: 5 * time.Minute},
	protocol.MethodBindings: {Default: 60 * time.Second, Max: 5 * time.Minute},
	protocol.MethodCall:     {Default: 120 * time.Second, Max: 30 * time.Minute},
}

// mcpxErr is a reply's error with an mcpx code and its data.
func mcpxErr(code, msg string, data any) *ctl.Error {
	e := &ctl.Error{Message: msg, Code: code}
	if data != nil {
		e.Data, _ = json.Marshal(data)
	}
	return e
}

// leanMCPHandlers registers the mcp.* methods on the root's socket.
func (h *Harness) leanMCPHandlers(srv *ctl.Server) {
	type method func(ctx context.Context, ch *Harness, raw json.RawMessage) (any, error)
	reg := func(name string, f method) {
		srv.HandleWith(name, mcpxMethodOpts[name], func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
			ch, _ := c.Ref.(*Harness)
			if ch == nil {
				return nil, mcpxErr(protocol.CodeNotAllowed, "not allowed: no session for this token", nil)
			}
			out, err := f(ctx, ch, raw)
			if err != nil {
				var ce *ctl.Error
				switch {
				case errors.As(err, &ce):
				case ctx.Err() != nil:
					err = mcpxErr(protocol.CodeTimeout, name+": the call's deadline passed", nil)
				default:
					err = mcpxErr(protocol.CodeInternal, mcpxRedactAll(ch, err.Error()), nil)
				}
			}
			return out, err
		})
	}
	reg(protocol.MethodServers, func(_ context.Context, ch *Harness, raw json.RawMessage) (any, error) {
		var p protocol.ServersParams
		if err := mcpxParams(raw, &p); err != nil {
			return nil, err
		}
		return protocol.ServersResult{Servers: ch.mcpxServers()}, nil
	})
	reg(protocol.MethodTools, func(ctx context.Context, ch *Harness, raw json.RawMessage) (any, error) {
		var p protocol.ToolsParams
		if err := mcpxParams(raw, &p); err != nil {
			return nil, err
		}
		s, err := ch.mcpxReady(ctx, p.Server)
		if err != nil {
			return nil, err
		}
		tl := ch.mcpxToolList(s)
		return protocol.ToolsResult{Server: s.ID, ToolsHash: tl.hash, Tools: tl.wire, Off: tl.off}, nil
	})
	reg(protocol.MethodBindings, func(ctx context.Context, ch *Harness, raw json.RawMessage) (any, error) {
		var p protocol.BindingsParams
		if err := mcpxParams(raw, &p); err != nil {
			return nil, err
		}
		if p.Lang != protocol.LangPython && p.Lang != protocol.LangTS {
			return nil, mcpxErr(protocol.CodeBadRequest, fmt.Sprintf("lang %q: python or ts", p.Lang), nil)
		}
		s, err := ch.mcpxReady(ctx, p.Server)
		if err != nil {
			return nil, err
		}
		return ch.mcpxBinding(s, p.Lang)
	})
	reg(protocol.MethodCall, func(ctx context.Context, ch *Harness, raw json.RawMessage) (any, error) {
		var p protocol.CallParams
		if err := mcpxParams(raw, &p); err != nil {
			return nil, err
		}
		return ch.mcpxCall(ctx, p)
	})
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

// mcpxSpecs are the servers the caller may use, in id order: its servers
// less the shell (lean has no eval; withoutDirServers leaves it out too).
func (h *Harness) mcpxSpecs() []mcpserver.Server {
	h.srvMu.Lock()
	specs := slices.Clone(h.specs)
	h.srvMu.Unlock()
	specs = slices.DeleteFunc(specs, func(s mcpserver.Server) bool {
		return s.ID == mcpserver.ServerShell || s.Via == mcpserver.ViaShell
	})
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
		st.State, st.Error = protocol.StateMissing, mcpxRedact(s, lastErr)
	case lastErr != "":
		st.State, st.Error = protocol.StateFailed, mcpxRedact(s, lastErr)
	default:
		st.State = protocol.StateStopped
	}
	return st
}

// mcpxTools is a server's tools for the caller: the ones on (wire form and
// IR, in name order), the names switched off, and the tools hash of the
// ones on.
type mcpxTools struct {
	wire []protocol.Tool
	docs []*schema.Doc
	off  []string
	hash string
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
		case <-time.After(100 * time.Millisecond):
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
				return s, mcpxErr(protocol.CodeUnavailable, fmt.Sprintf("%s did not start: %s", id, mcpxRedact(s, oneLine(err.Error(), 400))), nil)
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
	if d, ok := h.cfg.Exec.(DockerExec); ok && d.TmpDir != "" {
		return d.TmpDir
	}
	if t := h.isoTmp(); t != "" {
		return t
	}
	r := h.leanRoot()
	if t := r.isoTmp(); t != "" {
		return t
	}
	if r.lean.sock != "" {
		return filepath.Dir(r.lean.sock)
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
	h.lean.linkMu.Lock()
	defer h.lean.linkMu.Unlock()
	bs, err := mcpxCache().Link(lib, lang, entries)
	if err != nil {
		return bs, err
	}
	return bs, mcpxRelinked(lib, lang)
}

// mcpxBinding is mcp.bindings's result: the module, linked into the lib dir.
func (h *Harness) mcpxBinding(s mcpserver.Server, lang string) (protocol.BindingsResult, error) {
	bs, err := h.mcpxLink(lang)
	if err != nil {
		return protocol.BindingsResult{}, err
	}
	for _, b := range bs {
		if b.Server != s.ID {
			continue
		}
		dir := filepath.Join(h.mcpxLibDir(), "python", "dun_mcp", "servers")
		if lang == protocol.LangTS {
			dir = filepath.Join(h.mcpxLibDir(), "node", "@iodesystems", "dun-mcp", "servers")
		}
		return protocol.BindingsResult{Server: s.ID, Lang: lang, ToolsHash: b.ToolsHash,
			Path: filepath.Join(dir, filepath.Base(b.Path)), Import: b.Import, Generator: b.Generator}, nil
	}
	return protocol.BindingsResult{}, mcpxErr(protocol.CodeUnavailable, s.ID+" is not running", nil)
}

// mcpxCall is mcp.call.
func (h *Harness) mcpxCall(ctx context.Context, p protocol.CallParams) (any, error) {
	if p.OutDir != "" && !filepath.IsAbs(p.OutDir) {
		return nil, mcpxErr(protocol.CodeBadRequest, "out_dir must be absolute: "+p.OutDir, nil)
	}
	s, err := h.mcpxReady(ctx, p.Server)
	if err != nil {
		return nil, err
	}
	tl := h.mcpxToolList(s)
	var doc *schema.Doc
	for _, d := range tl.docs {
		if d.Name == p.Tool {
			doc = d
		}
	}
	if doc == nil {
		if slices.Contains(tl.off, p.Tool) {
			return nil, mcpxErr(protocol.CodeToolOff, fmt.Sprintf("%s.%s is switched off for this session (/mcp tools %s)", s.ID, p.Tool, s.ID),
				protocol.NotFoundData{Server: s.ID, Tool: p.Tool})
		}
		known := make([]string, len(tl.docs))
		for i, d := range tl.docs {
			known[i] = d.Name
		}
		return nil, mcpxErr(protocol.CodeUnknownTool, fmt.Sprintf("%s has no tool %q", s.ID, p.Tool),
			protocol.NotFoundData{Server: s.ID, Tool: p.Tool, Known: known})
	}
	args := map[string]any{}
	if len(p.Args) > 0 && string(p.Args) != "null" {
		if err := json.Unmarshal(p.Args, &args); err != nil {
			return nil, mcpxErr(protocol.CodeInvalidArgs, "args is not a JSON object",
				protocol.ArgsData{Errors: []protocol.ArgError{{Path: "", Message: "not a JSON object"}}})
		}
	}
	// Stale: the binding was made from another version of the tool. The
	// call runs when the args fit the current schema.
	stale := p.Hash != "" && p.Hash != doc.Hash
	if stale {
		if errs := doc.Input.Validate(args); len(errs) > 0 {
			return nil, mcpxErr(protocol.CodeStale, fmt.Sprintf("%s.%s changed since this binding was made, and the args do not fit it: %s; regenerate",
				s.ID, p.Tool, errs[0].Error()), protocol.ArgsData{Hash: doc.Hash, Errors: mcpxArgErrors(errs)})
		}
	}
	mgr := h.mcpxOwner(s.ID).mgrFor(s.ID)
	res, err := mgr.CallToolRaw(ctx, s.ID, p.Tool, args)
	if err != nil {
		return nil, mcpxCallErr(ctx, s, err)
	}
	out := protocol.CallResult{IsError: res.IsError, Stale: stale, Hash: doc.Hash}
	if len(res.StructuredContent) > 0 && string(res.StructuredContent) != "null" {
		out.Structured = res.StructuredContent
	}
	for _, b := range res.Content {
		var pb protocol.Block
		if err := json.Unmarshal(b.Raw, &pb); err != nil {
			continue // not an object: nothing a client can read
		}
		out.Content = append(out.Content, pb)
	}
	if out.Content == nil {
		out.Content = []protocol.Block{}
	}
	dir := p.OutDir
	if dir == "" {
		dir = h.mcpxOutDir()
	}
	if dir == "" {
		return out, nil
	}
	return mcpxSpill(out, p.Tool, dir, p.InlineMax)
}

// mcpxSpill writes the result's binary blocks, and text over inlineMax,
// into dir (render's rules: <tool>-<n>.<ext>, never overwriting), each
// block keeping its type and mime and gaining its path.
func mcpxSpill(res protocol.CallResult, tool, dir string, inlineMax int) (protocol.CallResult, error) {
	if inlineMax <= 0 {
		inlineMax = protocol.DefaultInlineMax
	}
	o, err := render.Render(res, render.Options{Tool: tool, OutDir: dir, Threshold: inlineMax, JSON: true})
	if err != nil {
		return res, mcpxErr(protocol.CodeInternal, "writing the result's files: "+err.Error(), nil)
	}
	var spilled protocol.CallResult
	if err := json.Unmarshal([]byte(o.Stdout), &spilled); err != nil {
		return res, err
	}
	return spilled, nil
}

func mcpxArgErrors(errs []schema.Error) []protocol.ArgError {
	out := make([]protocol.ArgError, len(errs))
	for i, e := range errs {
		out[i] = protocol.ArgError{Path: jsonPointer(e.Path), Message: e.Msg}
	}
	return out
}

// jsonPointer is a validation path ($, $.a, $.a[0], $["a b"]) as a JSON
// Pointer into args ("", /a, /a/0, /a b), as the spec's errors[].path is.
func jsonPointer(p string) string {
	p = strings.TrimPrefix(p, "$")
	var b strings.Builder
	for p != "" {
		var seg string
		switch {
		case p[0] == '.':
			p = p[1:]
			i := strings.IndexAny(p, ".[")
			if i < 0 {
				i = len(p)
			}
			seg, p = p[:i], p[i:]
		case strings.HasPrefix(p, "[\""):
			q, err := strconv.QuotedPrefix(p[1:])
			if err != nil {
				return b.String() + "/" + p
			}
			seg, _ = strconv.Unquote(q)
			p = strings.TrimPrefix(p[1+len(q):], "]")
		case p[0] == '[':
			i := strings.IndexByte(p, ']')
			if i < 0 {
				return b.String() + "/" + p
			}
			seg, p = p[1:i], p[i+1:]
		default:
			return b.String() + "/" + p
		}
		b.WriteString("/" + strings.ReplaceAll(strings.ReplaceAll(seg, "~", "~0"), "/", "~1"))
	}
	return b.String()
}

// rpcCode finds a JSON-RPC error's code in agentkit's error text
// ("<message> (code -32602)"): agentkit does not export the type.
var rpcCode = regexp.MustCompile(`\(code (-?\d+)\)`)

// mcpxCallErr is the reply for a call agentkit failed.
func mcpxCallErr(ctx context.Context, s mcpserver.Server, err error) error {
	msg := mcpxRedact(s, oneLine(err.Error(), 2000))
	switch {
	case ctx.Err() != nil:
		return mcpxErr(protocol.CodeTimeout, s.ID+": the call's deadline passed", nil)
	case strings.Contains(err.Error(), "not connected"):
		return mcpxErr(protocol.CodeUnavailable, msg, nil)
	}
	if m := rpcCode.FindStringSubmatch(err.Error()); m != nil {
		if m[1] == "-32602" {
			return mcpxErr(protocol.CodeInvalidArgs, msg, protocol.ArgsData{Errors: []protocol.ArgError{{Path: "", Message: msg}}})
		}
		return mcpxErr(protocol.CodeUpstream, msg, nil)
	}
	return mcpxErr(protocol.CodeUnavailable, msg, nil)
}

var urlQuery = regexp.MustCompile(`(https?://[^\s?#"']+)[?#][^\s"']*`)

// mcpxRedact is msg with s's secrets taken out: header values, env
// values, the bearer, the token command, and any URL's query.
func mcpxRedact(s mcpserver.Server, msg string) string {
	var secrets []string
	for _, v := range s.Headers {
		secrets = append(secrets, v, strings.TrimPrefix(v, "Bearer "))
	}
	for _, kv := range s.Env {
		if _, v, ok := strings.Cut(kv, "="); ok {
			secrets = append(secrets, v)
		}
	}
	secrets = append(secrets, s.Bearer, os.ExpandEnv(s.Bearer), s.TokenCmd)
	if s.OAuth != nil {
		secrets = append(secrets, s.OAuth.ClientSecret)
	}
	// Longest first, so a value inside another is not left half shown.
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	for _, v := range secrets {
		if len(v) >= 4 {
			msg = strings.ReplaceAll(msg, v, "[redacted]")
		}
	}
	return urlQuery.ReplaceAllString(msg, "$1?[redacted]")
}

// mcpxRedactAll is msg with every server's secrets taken out.
func mcpxRedactAll(h *Harness, msg string) string {
	for _, s := range h.mcpxSpecs() {
		msg = mcpxRedact(s, msg)
	}
	return msg
}

// leanServers is a lean session's servers: every one but the shell (lean
// has no eval), a scripted one connected directly (no shell hosts it).
// Their tools are not the model's tools: bash reaches them through mcpx
// (`dunctl mcp`, dun_mcp, @iodesystems/dun-mcp).
func leanServers(servers []mcpserver.Server) []mcpserver.Server {
	out := make([]mcpserver.Server, 0, len(servers))
	for _, s := range servers {
		if s.ID == mcpserver.ServerShell {
			continue
		}
		if s.Via == mcpserver.ViaShell {
			s.Via = ""
		}
		out = append(out, s)
	}
	return out
}

// The servers' lines (D5 of the mcpx plan): one per server on for this
// harness, "- <id> (<n> tools): <blurb>", or "(needs login)", "(starting)",
// "(not available)" in place of the count. The prompt lists them as they
// are at the session's start (leanMCPSection); a change later arrives as a
// notice in the same form (leanMCPAnnounce). Never a tool's name or schema.

// mcpxBlurbMax is a blurb's length at most, in characters.
const mcpxBlurbMax = 60

// mcpxLine is s's line (cli.ServerLine: the form `dunctl mcp` prints).
func (h *Harness) mcpxLine(s mcpserver.Server) string {
	return cli.ServerLine(h.mcpxServer(s))
}

// mcpxBlurb is a server's few words: the person's description in mcp.json,
// else dun's own line (an extension's manifest), else the first sentence
// of the server's initialize instructions, else its serverInfo title or
// name; one line, at most mcpxBlurbMax characters.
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
	b = strings.TrimSuffix(strings.Join(strings.Fields(b), " "), ".")
	if r := []rune(b); len(r) > mcpxBlurbMax {
		cut := string(r[:mcpxBlurbMax-1])
		if i := strings.LastIndexByte(cut, ' '); i > mcpxBlurbMax/2 {
			cut = cut[:i]
		}
		b = strings.TrimRight(cut, " ,;:") + "…"
	}
	return b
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

// leanMCPHead is the section's first line.
const leanMCPHead = "MCP servers: `dunctl mcp <server> --help` lists a server's tools; Python `from dun_mcp.servers import <server>`; " +
	"JS `@iodesystems/dun-mcp/servers/<server>`."

// leanMCPSection is the prompt's section, made once, at the session's
// start (the prompt cache): "" with no server on. What it listed is what
// later notices are measured against.
func (h *Harness) leanMCPSection() string {
	h.lean.mu.Lock()
	done := h.lean.mcpDone
	h.lean.mu.Unlock()
	if !done && h.lean.token != "" { // the modules, before the first bash
		for _, lang := range []string{protocol.LangPython, protocol.LangTS} {
			if _, err := h.mcpxLink(lang); err != nil {
				h.noteServer("mcpx", "lib %s not linked: %s", lang, oneLine(err.Error(), 300))
			}
		}
	}
	h.lean.mu.Lock()
	defer h.lean.mu.Unlock()
	if h.lean.mcpDone {
		return h.lean.mcpSection
	}
	h.lean.mcpDone = true
	ids, lines := h.mcpxLines()
	h.lean.mcpLines = lines
	if len(ids) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n" + leanMCPHead)
	for _, id := range ids {
		b.WriteString("\n" + lines[id])
	}
	h.lean.mcpSection = b.String()
	return h.lean.mcpSection
}

// leanMCPAnnounce tells the model which servers changed since it was last
// told: a notice with each changed line ("(removed)" for one gone), and
// links the modules again. Asynchronous: called where a start or a stop
// rebuilds the tools.
func (h *Harness) leanMCPAnnounce() {
	if !h.cfg.Lean || h.lean.token == "" {
		return
	}
	go func() {
		for _, lang := range []string{protocol.LangPython, protocol.LangTS} {
			if _, err := h.mcpxLink(lang); err != nil {
				h.noteServer("mcpx", "lib %s not linked: %s", lang, oneLine(err.Error(), 300))
			}
		}
		ids, lines := h.mcpxLines()
		h.lean.mu.Lock()
		if !h.lean.mcpDone {
			h.lean.mu.Unlock()
			return // the prompt's section is not made yet: it says all of it
		}
		var changed []string
		for _, id := range ids {
			if h.lean.mcpLines[id] != lines[id] {
				changed = append(changed, lines[id])
			}
		}
		var gone []string
		for id := range h.lean.mcpLines {
			if _, ok := lines[id]; !ok {
				gone = append(gone, "- "+id+" (removed)")
			}
		}
		sort.Strings(gone)
		h.lean.mcpLines = lines
		h.lean.mu.Unlock()
		if all := append(changed, gone...); len(all) > 0 {
			h.Notify("MCP servers changed:\n" + strings.Join(all, "\n"))
		}
	}()
}

// mcpxRelistGap is how soon after a restart for list_changed another
// list_changed restarts the server again (a server that says it on every
// start would otherwise never stop).
var mcpxRelistGap = 10 * time.Second

// leanMCPListChanged answers a server's tools/list_changed: agentkit does
// not list again by itself, so the server is restarted (its tools listed
// anew), its cached modules dropped, and the change announced.
func (h *Harness) leanMCPListChanged(id string) {
	h.lean.mu.Lock()
	if h.lean.relisted == nil {
		h.lean.relisted = map[string]time.Time{}
	}
	if t, ok := h.lean.relisted[id]; ok && time.Since(t) < mcpxRelistGap {
		h.lean.mu.Unlock()
		return
	}
	h.lean.relisted[id] = time.Now()
	h.lean.mu.Unlock()
	o := h.mcpxOwner(id)
	o.srvMu.Lock()
	s, ok := o.spec(id)
	o.srvMu.Unlock()
	if !ok || !s.Autostart {
		return
	}
	h.noteServer(id, "tools/list_changed: restarting it to list its tools again")
	o.mgrFor(id).StopServer(id)
	_ = mcpxCache().Invalidate(id)
	if err := o.startServer(context.Background(), s); err != nil {
		h.noteServer(id, "restart after list_changed: %s", oneLine(err.Error(), 300))
	}
	h.leanMCPAnnounce()
}

// leanServerGrace is how long a lean session waits for its servers before
// its prompt lists them: one still starting then is listed "(starting)",
// and its tools are announced when it is up. A var for tests.
var leanServerGrace = 5 * time.Second
