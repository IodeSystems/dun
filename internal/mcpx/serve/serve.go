// Package serve is the server side of the mcpx protocol
// (docs/mcpx-protocol.md): the four mcp.* methods answered from a Backend
// that knows the caller's servers. It decodes params, checks tool
// switches, the stale hash and out_dir, hashes the tools, spills files,
// makes bindings through gencache and maps a backend's errors to protocol
// codes. dund's mcp socket uses it (internal/dund/mcpsock.go); a session
// socket can too.
//
// It imports nothing of dun's but internal/mcpx: the transport (a ctl
// socket) is the caller's, which turns a Method into its own handler and
// a *protocol.Error into its own error type.
package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/mcpx/gencache"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/mcpx/render"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// Backend is the caller's servers. workspace is params.workspace: the
// caller's directory, for the project layer ("" none; a session socket
// ignores it).
type Backend interface {
	// Servers is every server the caller may use, on or off, in id order.
	// It starts nothing.
	Servers(ctx context.Context, workspace string) ([]protocol.Server, error)
	// Tools is server's tools, every one the server listed, and which of
	// them are switched off for the caller. It starts a stopped server. A
	// server switched off is a tool_off error, an unknown one
	// unknown_server, one that needs a login needs_login (at once).
	Tools(ctx context.Context, workspace, server string) (Listing, error)
	// Call runs tool on server with args. A JSON-RPC error from the MCP
	// server is returned as an error whose text carries "(code N)", as
	// agentkit's mcpmgr writes it, or as a *protocol.Error.
	Call(ctx context.Context, workspace, server, tool string, args map[string]any) (Raw, error)
}

// Listing is a server's tools as listed: InputSchema and OutputSchema as
// the server sent them; Hash is filled in here.
type Listing struct {
	Tools []protocol.Tool
	Off   map[string]bool
}

// Raw is a tools/call result as the MCP server sent it.
type Raw struct {
	Content    []json.RawMessage
	Structured json.RawMessage
	IsError    bool
}

// Method is one mcp.* method: its deadlines (docs "Timeouts") and handler.
type Method struct {
	Default, Max time.Duration
	Fn           func(ctx context.Context, params json.RawMessage) (any, error)
}

// Server answers the methods from B; Cache makes bindings (nil: mcp.bindings
// is refused). BindingPath, when set, turns a cache path into the one the
// caller reads (a session's lib dir); nil keeps it. OutDir is where a call
// that names no out_dir writes its files (a session's <isoTmp>/mcp-out);
// "" keeps them inline. OutRoots are the directories a call's out_dir must
// be inside, for the call's workspace (OutDir is always one); an out_dir
// elsewhere, after symlinks, is bad_request.
type Server struct {
	B           Backend
	Cache       *gencache.Cache
	BindingPath func(b *gencache.Binding) (string, error)
	OutDir      string
	OutRoots    func(workspace string) []string
	// SpillLimits bound one call's files in out_dir (zero: the protocol's
	// DefaultSpillFiles, DefaultSpillBytes).
	SpillLimits render.Limits
}

// Methods is every method by name.
func (s *Server) Methods() map[string]Method {
	return map[string]Method{
		protocol.MethodServers:  {10 * time.Second, time.Minute, s.servers},
		protocol.MethodTools:    {60 * time.Second, 5 * time.Minute, s.tools},
		protocol.MethodBindings: {60 * time.Second, 5 * time.Minute, s.bindings},
		protocol.MethodCall:     {120 * time.Second, 30 * time.Minute, s.call},
	}
}

// Errorf is a protocol error with code; data (nil: none) is marshaled.
func Errorf(code string, data any, format string, a ...any) *protocol.Error {
	e := &protocol.Error{Code: code, Message: fmt.Sprintf(format, a...)}
	if data != nil {
		e.Data, _ = json.Marshal(data)
	}
	return e
}

// NeedsLogin is server's needs_login error.
func NeedsLogin(server, why string) *protocol.Error {
	msg := server + " needs a login"
	if why != "" {
		msg += " (" + why + ")"
	}
	login := "dun mcp login " + server
	return Errorf(protocol.CodeNeedsLogin, protocol.LoginData{Server: server, Login: login}, "%s: run `%s`", msg, login)
}

func decode(params json.RawMessage, v any) error {
	if len(bytes.TrimSpace(params)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return Errorf(protocol.CodeBadRequest, nil, "params: %v", err)
	}
	return nil
}

func checkWorkspace(ws string) error {
	if ws != "" && !filepath.IsAbs(ws) {
		return Errorf(protocol.CodeBadRequest, nil, "workspace %q is not an absolute directory", ws)
	}
	return nil
}

func (s *Server) servers(ctx context.Context, params json.RawMessage) (any, error) {
	var p protocol.ServersParams
	if err := decode(params, &p); err != nil {
		return nil, err
	}
	if err := checkWorkspace(p.Workspace); err != nil {
		return nil, err
	}
	srv, err := s.B.Servers(ctx, p.Workspace)
	if err != nil {
		return nil, classify(ctx, err)
	}
	if srv == nil {
		srv = []protocol.Server{}
	}
	slices.SortFunc(srv, func(a, b protocol.Server) int { return strings.Compare(a.ID, b.ID) })
	return protocol.ServersResult{Servers: srv}, nil
}

// listing is server's tools on for the caller (hashed, in name order),
// the names off, and the tools hash.
func (s *Server) listing(ctx context.Context, workspace, server string) (protocol.ToolsResult, map[string]protocol.Tool, error) {
	if server == "" {
		return protocol.ToolsResult{}, nil, Errorf(protocol.CodeBadRequest, nil, "params: server is required")
	}
	l, err := s.B.Tools(ctx, workspace, server)
	if err != nil {
		return protocol.ToolsResult{}, nil, classify(ctx, err)
	}
	r := protocol.ToolsResult{Server: server, Tools: []protocol.Tool{}}
	all := map[string]protocol.Tool{}
	var ins []protocol.HashInput
	for _, t := range l.Tools {
		h, err := protocol.ToolHash(t.Input())
		if err != nil {
			return r, nil, Errorf(protocol.CodeInternal, nil, "%s: %v", server, err)
		}
		t.Hash = h
		all[t.Name] = t
		if l.Off[t.Name] {
			r.Off = append(r.Off, t.Name)
			continue
		}
		r.Tools = append(r.Tools, t)
		ins = append(ins, t.Input())
	}
	slices.SortFunc(r.Tools, func(a, b protocol.Tool) int { return strings.Compare(a.Name, b.Name) })
	slices.Sort(r.Off)
	if r.ToolsHash, err = protocol.ToolsHash(ins); err != nil {
		return r, nil, Errorf(protocol.CodeInternal, nil, "%s: %v", server, err)
	}
	return r, all, nil
}

func (s *Server) tools(ctx context.Context, params json.RawMessage) (any, error) {
	var p protocol.ToolsParams
	if err := decode(params, &p); err != nil {
		return nil, err
	}
	if err := checkWorkspace(p.Workspace); err != nil {
		return nil, err
	}
	r, _, err := s.listing(ctx, p.Workspace, p.Server)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Server) bindings(ctx context.Context, params json.RawMessage) (any, error) {
	var p protocol.BindingsParams
	if err := decode(params, &p); err != nil {
		return nil, err
	}
	if err := checkWorkspace(p.Workspace); err != nil {
		return nil, err
	}
	if p.Lang != protocol.LangPython && p.Lang != protocol.LangTS {
		return nil, Errorf(protocol.CodeBadRequest, nil, "lang %q: want python or ts", p.Lang)
	}
	if s.Cache == nil {
		return nil, Errorf(protocol.CodeInternal, nil, "no bindings cache here")
	}
	r, _, err := s.listing(ctx, p.Workspace, p.Server)
	if err != nil {
		return nil, err
	}
	docs, err := schema.FromTools(r)
	if err != nil {
		return nil, Errorf(protocol.CodeInternal, nil, "%v", err)
	}
	b, err := s.Cache.Get(p.Server, p.Lang, docs)
	if err != nil {
		return nil, Errorf(protocol.CodeInternal, nil, "bindings: %v", err)
	}
	path := b.Path
	if s.BindingPath != nil {
		if path, err = s.BindingPath(b); err != nil {
			var pe *protocol.Error
			if errors.As(err, &pe) {
				return nil, pe
			}
			return nil, Errorf(protocol.CodeInternal, nil, "bindings: %v", err)
		}
	}
	// A server whose tools keep changing makes a new key each time: the
	// cache keeps the newest few per module (at most one prune a minute).
	_ = s.Cache.PruneAtMost(time.Minute, []gencache.Ref{{Server: p.Server, Lang: p.Lang, ToolsHash: b.ToolsHash}})
	return protocol.BindingsResult{Server: p.Server, Lang: p.Lang, ToolsHash: b.ToolsHash, Path: path, Import: b.Import, Generator: b.Generator}, nil
}

func (s *Server) call(ctx context.Context, params json.RawMessage) (any, error) {
	var p protocol.CallParams
	if err := decode(params, &p); err != nil {
		return nil, err
	}
	if err := checkWorkspace(p.Workspace); err != nil {
		return nil, err
	}
	if p.Tool == "" {
		return nil, Errorf(protocol.CodeBadRequest, nil, "params: tool is required")
	}
	if p.OutDir != "" && !filepath.IsAbs(p.OutDir) {
		return nil, Errorf(protocol.CodeBadRequest, nil, "out_dir %q is not an absolute directory", p.OutDir)
	}
	args := map[string]any{}
	if raw := bytes.TrimSpace(p.Args); len(raw) > 0 && string(raw) != "null" {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber() // an integer over 2^53 goes on as sent
		if err := dec.Decode(&args); err != nil || args == nil {
			return nil, Errorf(protocol.CodeBadRequest, nil, "args: want a JSON object")
		}
	}
	r, all, err := s.listing(ctx, p.Workspace, p.Server)
	if err != nil {
		return nil, err
	}
	t, ok := all[p.Tool]
	if !ok {
		known := make([]string, 0, len(r.Tools))
		for _, t := range r.Tools {
			known = append(known, t.Name)
		}
		return nil, Errorf(protocol.CodeUnknownTool, protocol.NotFoundData{Server: p.Server, Tool: p.Tool, Known: known},
			"%s has no tool %q", p.Server, p.Tool)
	}
	if slices.Contains(r.Off, p.Tool) {
		return nil, Errorf(protocol.CodeToolOff, protocol.NotFoundData{Server: p.Server, Tool: p.Tool},
			"%s.%s is switched off", p.Server, p.Tool)
	}
	stale := false
	if p.Hash != "" && p.Hash != t.Hash {
		doc, err := schema.FromTool(t)
		if err != nil {
			return nil, Errorf(protocol.CodeInternal, nil, "%v", err)
		}
		if errs := doc.Input.Validate(args); len(errs) > 0 {
			return nil, Errorf(protocol.CodeStale, protocol.ArgsData{Hash: t.Hash, Errors: argErrors(errs)},
				"%s.%s changed since its binding was made, and the args do not match it now; regenerate", p.Server, p.Tool)
		}
		stale = true
	}
	raw, err := s.B.Call(ctx, p.Workspace, p.Server, p.Tool, args)
	if err != nil {
		return nil, classify(ctx, err)
	}
	res := protocol.CallResult{Content: []protocol.Block{}, Structured: raw.Structured, IsError: raw.IsError, Stale: stale, Hash: t.Hash}
	for _, c := range raw.Content {
		var b protocol.Block
		if err := json.Unmarshal(c, &b); err != nil {
			return nil, Errorf(protocol.CodeUpstream, nil, "%s.%s: a content block is not an object: %v", p.Server, p.Tool, err)
		}
		res.Content = append(res.Content, b)
	}
	if p.OutDir == "" {
		p.OutDir = s.OutDir
	}
	if p.OutDir != "" {
		roots := []string{s.OutDir}
		if s.OutRoots != nil {
			roots = append(roots, s.OutRoots(p.Workspace)...)
		}
		if res, err = render.Spill(res, p.OutDir, roots, p.Tool, p.InlineMax, s.SpillLimits); err != nil {
			if errors.Is(err, render.ErrOutside) {
				return nil, Errorf(protocol.CodeBadRequest, nil, "out_dir: %v", err)
			}
			if errors.Is(err, render.ErrTooLarge) {
				return nil, Errorf(protocol.CodeTooLarge, nil, "out_dir: %v", err)
			}
			return nil, Errorf(protocol.CodeInternal, nil, "out_dir: %v", err)
		}
	}
	return res, nil
}

// argErrors are schema errors with JSON Pointer paths.
func argErrors(errs []schema.Error) []protocol.ArgError {
	out := make([]protocol.ArgError, 0, len(errs))
	for _, e := range errs {
		out = append(out, protocol.ArgError{Path: Pointer(e.Path), Message: e.Msg})
	}
	return out
}

// Pointer turns schema's paths ($, $.a, $[0], $["a b"]) into JSON Pointers
// ("", /a, /0, /a b).
func Pointer(p string) string {
	p = strings.TrimPrefix(p, "$")
	var b strings.Builder
	for p != "" {
		var tok string
		switch {
		case p[0] == '.':
			p = p[1:]
			i := strings.IndexAny(p, ".[")
			if i < 0 {
				i = len(p)
			}
			tok, p = p[:i], p[i:]
		case strings.HasPrefix(p, `["`):
			end := strings.Index(p, `"]`)
			for end > 0 && p[end-1] == '\\' { // an escaped quote
				next := strings.Index(p[end+1:], `"]`)
				if next < 0 {
					end = -1
					break
				}
				end += 1 + next
			}
			if end < 0 {
				return b.String() + "/" + p
			}
			if s, err := strconv.Unquote(p[1 : end+1]); err == nil {
				tok = s
			} else {
				tok = p[2:end]
			}
			p = p[end+2:]
		case p[0] == '[':
			end := strings.IndexByte(p, ']')
			if end < 0 {
				return b.String() + "/" + p
			}
			tok, p = p[1:end], p[end+1:]
		default:
			return b.String() + "/" + p
		}
		b.WriteByte('/')
		b.WriteString(strings.NewReplacer("~", "~0", "/", "~1").Replace(tok))
	}
	return b.String()
}

// classify maps a backend's error to a protocol error: one already is; a
// deadline is timeout; a JSON-RPC -32602 is invalid_args, another JSON-RPC
// error upstream; the rest unavailable.
func classify(ctx context.Context, err error) error {
	var pe *protocol.Error
	if errors.As(err, &pe) {
		return pe
	}
	msg := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)):
		return Errorf(protocol.CodeTimeout, nil, "%s", msg)
	case strings.Contains(msg, "(code -32602)"):
		return Errorf(protocol.CodeInvalidArgs, protocol.ArgsData{Errors: []protocol.ArgError{{Path: "", Message: msg}}}, "%s", msg)
	case strings.Contains(msg, "(code -"):
		return Errorf(protocol.CodeUpstream, nil, "%s", msg)
	}
	return Errorf(protocol.CodeUnavailable, nil, "%s", msg)
}
