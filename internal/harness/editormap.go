package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/project"
	"github.com/iodesystems/dun/proto"
)

// What dun does with the editor's offer: its MCP servers connected as dun
// servers at session scope, by default (/mcp map, /mcp unmap). The choice
// is kept per scope in acp.json files, the nearest scope that names a
// server deciding: this session's (<session>.acp.json), the project's
// ($DUN_HOME/projects/<id>/acp.json) and every project's ($DUN_HOME/acp.json).
// A mapped server is a session-scope definition laid over the files'
// (sessionLayer), held in memory with the editor's env and header values:
// it is never written to a file.

// editorPrefs is one scope's acp.json.
type editorPrefs struct {
	// Auto: an editor server no scope names is connected (nil: unset; the
	// default is on).
	Auto *bool `json:"auto,omitempty"`
	// FS is what of dun's read and write goes through the editor's fs: off,
	// read, write or both ("": unset; the default is off; editorfs.go).
	FS string `json:"fs,omitempty"`
	// Servers are the editor's servers by their name in the offer.
	Servers map[string]editorPref `json:"servers,omitempty"`
}

type editorPref struct {
	// As is the dun id it is connected as ("": its own name, made an id).
	As string `json:"as,omitempty"`
	// Off: not connected.
	Off bool `json:"off,omitempty"`
}

func (p editorPrefs) empty() bool { return p.Auto == nil && p.FS == "" && len(p.Servers) == 0 }

var editorScopes = []string{mcpserver.ScopeSession, mcpserver.ScopeProject, mcpserver.ScopeGlobal}

// editorPrefsFile is scope's acp.json; "" when the scope has no file (an
// in-memory session, a directory with no project state yet).
func (h *Harness) editorPrefsFile(scope string, create bool) string {
	switch scope {
	case mcpserver.ScopeGlobal:
		return filepath.Join(DunHome(), "acp.json")
	case mcpserver.ScopeProject:
		if create {
			p, err := project.Ensure(h.configDir())
			if err != nil {
				return ""
			}
			return filepath.Join(p.WriteDir(), "acp.json")
		}
		if p := project.Resolve(h.configDir()); p != nil {
			return filepath.Join(p.WriteDir(), "acp.json")
		}
	case mcpserver.ScopeSession:
		if h.cfg.SessionFile != "" {
			return strings.TrimSuffix(h.cfg.SessionFile, ".jsonl") + ".acp.json"
		}
	}
	return ""
}

// loadEditorPrefs reads scope's prefs; the session's are kept in memory
// for a session with no file.
func (h *Harness) loadEditorPrefs(scope string) editorPrefs {
	var p editorPrefs
	path := h.editorPrefsFile(scope, false)
	if path == "" {
		if scope == mcpserver.ScopeSession {
			h.editor.mu.Lock()
			p = h.editor.sess
			h.editor.mu.Unlock()
		}
		return p
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return p
	}
	if err := json.Unmarshal(b, &p); err != nil {
		log.Printf("dun: %s: %v; read as empty", path, err)
	}
	return p
}

func (h *Harness) saveEditorPrefs(scope string, p editorPrefs) (string, error) {
	path := h.editorPrefsFile(scope, true)
	if path == "" {
		if scope != mcpserver.ScopeSession {
			return "", fmt.Errorf("no %s state to write to", scope)
		}
		h.editor.mu.Lock()
		h.editor.sess = p
		h.editor.mu.Unlock()
		return "this session", nil
	}
	if p.empty() {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return path, nil
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, fsutil.WriteAtomic(path, append(b, '\n'), 0o600)
}

// editorMap is what dun does with one editor server.
type editorMap struct {
	server proto.EditorServer
	// how: auto (connected by default), map (a scope maps it), off, or
	// unsupported; from: the scope that decided ("default" for none).
	how, from string
	id        string // the dun id; "" when not connected
	why       string // unsupported: why
}

func (m editorMap) connected() bool { return m.id != "" }

// editorSupported says why dun cannot connect s, "" when it can.
func editorSupported(s proto.EditorServer) string {
	switch {
	case s.Transport == "stdio" && s.Command == "":
		return "no command"
	case s.Transport == "http" && s.URL == "":
		return "no url"
	case s.Transport != "stdio" && s.Transport != "http":
		return "dun connects stdio and Streamable HTTP servers, not " + s.Transport
	}
	return ""
}

// editorID is name as a dun server id: lower case, [a-z0-9_-]; one that is
// a built-in's or an extension's gets "editor-" before it.
func (h *Harness) editorID(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	id := strings.Trim(b.String(), "-")
	if id == "" {
		return "editor"
	}
	for _, s := range h.baseServers() {
		if s.ID == id {
			return "editor-" + id
		}
	}
	return id
}

// editorMappings is what dun does with each server the editor offered.
func (h *Harness) editorMappings(o proto.EditorOffer) []editorMap {
	prefs := make([]editorPrefs, len(editorScopes))
	for i, sc := range editorScopes {
		prefs[i] = h.loadEditorPrefs(sc)
	}
	auto, autoFrom := true, "default"
	for i, p := range prefs {
		if p.Auto != nil {
			auto, autoFrom = *p.Auto, editorScopes[i]
			break
		}
	}
	out := make([]editorMap, 0, len(o.Servers))
	for _, s := range o.Servers {
		m := editorMap{server: s, how: "auto", from: autoFrom}
		if !auto {
			m.how = "off"
		}
		var as string
		for i, p := range prefs {
			if e, ok := p.Servers[s.Name]; ok {
				m.from = editorScopes[i]
				m.how, as = "map", e.As
				if e.Off {
					m.how = "off"
				}
				break
			}
		}
		if why := editorSupported(s); why != "" {
			m.how, m.why = "unsupported", why
		}
		if m.how == "auto" || m.how == "map" {
			m.id = as
			if m.id == "" {
				m.id = h.editorID(s.Name)
			}
		}
		out = append(out, m)
	}
	return out
}

// editorSpec is a mapped server as a dun server definition. Its own
// instance: an editor's server is this session's, not shared in dund.
func editorSpec(id, client string, s proto.EditorServer) mcpserver.Spec {
	sp := mcpserver.Spec{ID: id, Instance: mcpserver.InstanceSession,
		Description: "the editor's MCP server " + s.Name + " (" + cmpOr(client, "ACP editor") + ")"}
	switch s.Transport {
	case "stdio":
		sp.Command, sp.Args = s.Command, s.Args
		for _, e := range s.Env {
			sp.Env = append(sp.Env, e.Name+"="+e.Value)
		}
	case "http":
		sp.URL = s.URL
		if len(s.Headers) > 0 {
			sp.Headers = map[string]string{}
			for _, hd := range s.Headers {
				sp.Headers[hd.Name] = hd.Value
			}
		}
	}
	return sp
}

// editorSpecs are the mapped servers' definitions, by id.
func (h *Harness) editorSpecs() map[string]mcpserver.Spec {
	o, ok := h.EditorOffer()
	if !ok {
		return nil
	}
	out := map[string]mcpserver.Spec{}
	for _, m := range h.editorMappings(o) {
		if m.connected() {
			if _, dup := out[m.id]; !dup {
				out[m.id] = editorSpec(m.id, o.Client, m.server)
			}
		}
	}
	return out
}

// sessionLayer is this session's server layer: its switches (sessSw) with
// the editor's mapped servers as session definitions. The editor's id wins
// over a file's at this scope; a session switch for it still applies, and
// a session definition of the same id (/mcp add --session) is the
// person's, so it stays.
func (h *Harness) sessionLayer() map[string]mcpserver.SessionServer {
	ed := h.editorSpecs()
	h.srvMu.Lock()
	sess := make(map[string]mcpserver.SessionServer, len(h.sessSw)+len(ed))
	for id, s := range h.sessSw {
		sess[id] = s
	}
	h.srvMu.Unlock()
	for id, sp := range ed {
		s := sess[id]
		if s.Def != nil {
			continue
		}
		d := sp
		s.Def = &d
		if s.On == nil {
			on := true
			s.On = &on
		}
		sess[id] = s
	}
	return sess
}

// applyEditor re-resolves the servers after the offer or a mapping
// changed: a server mapped now starts, one unmapped stops, one whose
// definition changed restarts.
func (h *Harness) applyEditor(ctx context.Context, before map[string]mcpserver.Spec) error {
	after := h.editorSpecs()
	restart := map[string]bool{}
	for id, sp := range after {
		if old, ok := before[id]; ok && !reflect.DeepEqual(old, sp) {
			restart[id] = true
		}
	}
	return h.reloadServers(ctx, true, restart)
}

// ApplyEditorOffer records the offer (SetEditorOffer) and connects what
// it maps.
func (h *Harness) ApplyEditorOffer(ctx context.Context, o proto.EditorOffer) (string, error) {
	before := h.editorSpecs()
	line := h.SetEditorOffer(o)
	return line, h.applyEditor(ctx, before)
}

const mapUsage = "usage: /mcp map <editor server> [as <id>] [--session|--project|--global] · /mcp map <editor server> unset [--scope] · " +
	"/mcp unmap <editor server> [--scope] · /mcp map auto on|off|unset [--scope] · /mcp map fs read|write|both|unset [--scope] · /mcp unmap fs [--scope] (bare scope: this session; /acp lists the editor's servers)"

// EditorMapCmd is /mcp map and /mcp unmap: args after the verb.
func (h *Harness) EditorMapCmd(ctx context.Context, verb string, args []string) string {
	if verb == "map" && len(args) == 0 {
		return h.EditorView()
	}
	scope := mcpserver.ScopeSession
	if n := len(args); n > 0 && strings.HasPrefix(args[n-1], "--") {
		sc, ok := mcpserver.ParseScope(args[n-1])
		if !ok {
			return mapUsage
		}
		scope, args = sc, args[:n-1]
	}
	if len(args) == 0 {
		return mapUsage
	}
	if args[0] == "fs" {
		return h.editorFSCmd(verb, scope, args[1:])
	}
	o, offered := h.EditorOffer()
	before := h.editorSpecs()
	p := h.loadEditorPrefs(scope)
	var said string
	switch {
	case args[0] == "auto" && verb == "map":
		if len(args) != 2 {
			return mapUsage
		}
		switch args[1] {
		case "on", "off":
			v := args[1] == "on"
			p.Auto = &v
		case "unset":
			p.Auto = nil
		default:
			return mapUsage
		}
		said = "editor servers no scope names: " + args[1] + " at " + scope + " scope"
	default:
		name := args[0]
		if offered {
			name = h.editorName(o, name)
		}
		var e editorPref
		switch {
		case verb == "unmap" && len(args) == 1:
			e.Off = true
			said = name + ": not connected (" + scope + ")"
		case verb == "map" && len(args) == 2 && args[1] == "unset":
			delete(p.Servers, name)
			said = name + ": " + scope + " scope's choice cleared"
		case verb == "map" && len(args) == 1:
			said = name + ": connected (" + scope + ")"
		case verb == "map" && len(args) == 3 && args[1] == "as":
			e.As = args[2]
			if !mcpserver.IDPattern.MatchString(e.As) {
				return fmt.Sprintf("mcp map: an id is lowercase letters, digits, - and _ (got %q)", e.As)
			}
			if mcpserver.IsBuiltin(e.As) {
				return fmt.Sprintf("mcp map: %q is a built-in server; pick another id", e.As)
			}
			said = name + ": connected as " + e.As + " (" + scope + ")"
		default:
			return mapUsage
		}
		if !(verb == "map" && len(args) == 2) {
			if p.Servers == nil {
				p.Servers = map[string]editorPref{}
			}
			p.Servers[name] = e
		}
	}
	path, err := h.saveEditorPrefs(scope, p)
	if err != nil {
		return "mcp " + verb + ": " + err.Error()
	}
	said += " · saved in " + path
	if !offered {
		return said + "\nno editor offer in this session: it applies when an ACP editor offers the server"
	}
	if err := h.applyEditor(ctx, before); err != nil {
		said += "\n" + oneLineErr(err)
	}
	return said + "\n" + h.editorServerLines(o)
}

// editorName is arg as the name of one of the offer's servers: the name
// itself, or the id it is made into (a name with spaces cannot be typed
// as one argument).
func (h *Harness) editorName(o proto.EditorOffer, arg string) string {
	for _, s := range o.Servers {
		if s.Name == arg {
			return arg
		}
	}
	for _, s := range o.Servers {
		if h.editorID(s.Name) == arg || strings.EqualFold(s.Name, arg) {
			return s.Name
		}
	}
	return arg
}

// editorServerLines are /acp's server rows: each server, what dun does
// with it, its state, and the command that changes it.
func (h *Harness) editorServerLines(o proto.EditorOffer) string {
	if len(o.Servers) == 0 {
		return "MCP servers: none offered"
	}
	states := map[string]ServerState{}
	if h.mgr != nil {
		for _, st := range h.Servers() {
			states[st.ID] = st
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "MCP servers (%d)\n", len(o.Servers))
	for _, m := range h.editorMappings(o) {
		s := m.server
		arg := s.Name
		if strings.ContainsAny(arg, " \t") {
			arg = h.editorID(s.Name)
		}
		fmt.Fprintf(&b, "  %s · %s\n", s.Name, editorServerWhat(s))
		switch m.how {
		case "unsupported":
			fmt.Fprintf(&b, "      not connected: %s\n", m.why)
		case "off":
			fmt.Fprintf(&b, "      off (%s) · /mcp map %s connects it\n", m.from, arg)
		default:
			fmt.Fprintf(&b, "      %s (%s) → dun server %s · %s · /mcp unmap %s turns it off\n", m.how, m.from, m.id, editorServerState(states[m.id], s), arg)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// editorServerState is a mapped server's state: running, starting, or why not.
func editorServerState(st ServerState, s proto.EditorServer) string {
	switch {
	case st.ID == "":
		return "not started"
	case st.Starting:
		return "starting"
	case st.Running:
		return fmt.Sprintf("running, %d tools", st.Tools)
	case st.Err != "":
		msg := "failed: " + oneLine(st.Err, 160)
		if s.Transport == "stdio" {
			msg += " (dun runs the editor's command on the dun host: a path of the IDE's machine may not be there)"
		}
		return msg
	}
	return "stopped"
}
