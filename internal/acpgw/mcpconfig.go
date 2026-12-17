package acpgw

// MCP servers and rules for any agent, at three scopes (docs/dun-acp.md
// "MCP, mcpx and rules (as built)"; decisions.md "dun-acp: MCP servers for
// any agent"). The files are the gateway's, in its home, so a token in a
// server's env never lands in a repo:
//
//	global   <home>/mcp.json
//	project  <home>/mcp-projects/<hash>.json, {"path": <folder>, ...}: a
//	         session's project is the nearest folder at or above its own
//	         that has one
//	session  <home>/logs/<agent>/<session>.mcp.json, beside its log
//
// Each holds {"servers": [entry], "rules": "text"}. An entry is dun's
// mcp.json server entry (internal/mcpserver.Spec's names: id, command,
// args, env as "KEY=value", url, bearer, headers, timeout, description,
// disabled) plus "on", "via" ("inline" or "mcpx", the default; dun's
// "direct" and "shell" are read as them) and "image", a container run with
// rootless podman. The nearest scope that names a server decides its
// definition, its on/off and its via, each on its own: a session can
// switch a global server off with {"id": "x", "on": false}.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/dunhome"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/shareroute"
)

// The modes an entry's via names.
const (
	ViaInline = "inline" // in the agent's mcpServers: its tools in the model's list
	ViaMCPX   = "mcpx"   // reached from bash with `dunctl mcp`
)

// ServerEntry is one MCP server at one scope.
type ServerEntry struct {
	// ID is the server's name, the merge key across scopes. A
	// host-provided server is "<host>:<id>" (desktop:github; decisions.md
	// "Host-provided servers"): only named here (on, via), it is defined
	// and runs on that host, reached through dund's share listener
	// (internal/hostshare).
	ID      string   `json:"id"`
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`
	// Env entries are "KEY=value"; a value that is only "$NAME" or
	// "${NAME}" is read from the gateway's environment when it starts.
	Env []string `json:"env,omitempty"`
	// URL is a remote server (Streamable HTTP); Bearer goes as
	// Authorization: Bearer, Headers on every request.
	URL     string            `json:"url,omitempty"`
	Bearer  string            `json:"bearer,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	// Image runs the server in a container with rootless podman:
	// `podman run -i --rm [-e KEY=value]... <image> [args]...`. Never
	// docker through the docker group (Carl's rule).
	Image       string `json:"image,omitempty"`
	Timeout     int    `json:"timeout,omitempty"`
	Description string `json:"description,omitempty"`
	On          *bool  `json:"on,omitempty"`
	Disabled    bool   `json:"disabled,omitempty"` // dun's word for off
	Via         string `json:"via,omitempty"`
	// Outbox marks the server's tools that publish as the person, beside
	// the gate's rules (internal/outbox rules.json): a tool's name, "*"
	// every tool, "!name" one the rules gate that this server does not
	// (docs/dun-acp.md "Outbox"). The nearest scope that sets it decides.
	Outbox []string `json:"outbox,omitempty"`
}

// defines reports whether e is a definition, not only switches.
func (e ServerEntry) defines() bool { return e.Command != "" || e.URL != "" || e.Image != "" }

// ScopeConfig is one scope's file.
type ScopeConfig struct {
	// Path is a project's folder (project scope only).
	Path    string        `json:"path,omitempty"`
	Servers []ServerEntry `json:"servers,omitempty"`
	Rules   string        `json:"rules,omitempty"`
}

var serverIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// normalizeVia reads a via: "" (unset), ViaInline or ViaMCPX.
func normalizeVia(v string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "":
		return "", nil
	case ViaInline, mcpserver.ViaDirect, mcpserver.ModeStandalone:
		return ViaInline, nil
	case ViaMCPX, mcpserver.ViaScripted, mcpserver.ModeScripted:
		return ViaMCPX, nil
	}
	return "", fmt.Errorf("via %q: want inline or mcpx", v)
}

// check validates c in place (via normalized); scope names it in errors.
func (c *ScopeConfig) check(scope string) error {
	seen := map[string]bool{}
	for i := range c.Servers {
		e := &c.Servers[i]
		if _, _, hosted := shareroute.Split(e.ID); hosted {
			if e.defines() || len(e.Env) > 0 || e.Bearer != "" || len(e.Headers) > 0 {
				return fmt.Errorf("%s: server %q is host-provided: it runs on its host, with that host's definition and tokens, and is only named here (on, via)", scope, e.ID)
			}
		} else if strings.Contains(e.ID, ":") {
			return fmt.Errorf("%s: server id %q: a host-provided server is <host>:<id>, a paired host's name and its server's id", scope, e.ID)
		} else if !serverIDRe.MatchString(e.ID) {
			return fmt.Errorf("%s: server id %q: letters, digits, '.', '_' and '-', up to 64", scope, e.ID)
		}
		if e.ID == sysServerName && (e.defines() || len(e.Env) > 0 || e.Bearer != "" || len(e.Headers) > 0 || e.Via != "") {
			return fmt.Errorf("%s: server %q is dun-acp's built-in server (plans and tasks): only switched here, {\"id\": %q, \"on\": false}", scope, e.ID, e.ID)
		}
		if seen[e.ID] {
			return fmt.Errorf("%s: server %q twice", scope, e.ID)
		}
		seen[e.ID] = true
		n := 0
		for _, s := range []string{e.Command, e.URL, e.Image} {
			if s != "" {
				n++
			}
		}
		if n > 1 {
			return fmt.Errorf("%s: server %q: one of command, url or image", scope, e.ID)
		}
		v, err := normalizeVia(e.Via)
		if err != nil {
			return fmt.Errorf("%s: server %q: %w", scope, e.ID, err)
		}
		e.Via = v
		for _, kv := range e.Env {
			if k, _, ok := strings.Cut(kv, "="); !ok || k == "" {
				return fmt.Errorf("%s: server %q: env %q is not KEY=value", scope, e.ID, kv)
			}
		}
	}
	if len(c.Rules) > maxRules {
		return fmt.Errorf("%s: rules: at most %d bytes (they ride every request)", scope, maxRules)
	}
	return nil
}

// maxRules bounds one scope's rules.
const maxRules = 16 << 10

// Resolved is one server as a session sees it, its three scopes laid
// over each other.
type Resolved struct {
	ServerEntry        // the nearest definition, with On and Via resolved
	IsOn        bool   `json:"isOn"`     // on (the nearest on/off; a defined server is on unless said off)
	Inline      bool   `json:"inline"`   // via inline (the nearest via; mcpx unless said)
	DefScope    string `json:"defScope"` // the scope its definition came from; "" none (a reference: dun's server of that id)
	OnScope     string `json:"onScope"`
	ViaScope    string `json:"viaScope"`
}

// The scopes, as shown.
const (
	scopeGlobal  = "global"
	scopeProject = "project"
	scopeSession = "session"
)

// resolveServers lays global, project and session over each other (each
// may be nil), in id order.
func resolveServers(layers ...*ScopeConfig) []Resolved {
	names := []string{scopeGlobal, scopeProject, scopeSession}
	by := map[string]*Resolved{}
	var ids []string
	for i, l := range layers {
		if l == nil {
			continue
		}
		scope := names[min(i, 2)]
		for _, e := range l.Servers {
			r := by[e.ID]
			if r == nil {
				r = &Resolved{ServerEntry: ServerEntry{ID: e.ID}}
				by[e.ID] = r
				ids = append(ids, e.ID)
			}
			if e.defines() {
				r.ServerEntry = e
				r.On, r.Via, r.Disabled = nil, "", false
				r.DefScope = scope
			} else if e.Description != "" {
				r.Description = e.Description
			}
			if len(e.Outbox) > 0 {
				r.Outbox = e.Outbox
			}
			if e.On != nil || e.Disabled {
				r.IsOn = e.On != nil && *e.On && !e.Disabled
				r.OnScope = scope
			} else if e.defines() && r.OnScope == "" {
				r.IsOn = true
			}
			if e.Via != "" {
				r.Inline = e.Via == ViaInline
				r.ViaScope = scope
			}
		}
	}
	sort.Strings(ids)
	out := make([]Resolved, 0, len(ids))
	for _, id := range ids {
		r := by[id]
		if r.OnScope == "" && r.DefScope != "" {
			r.IsOn = true
		}
		r.ServerEntry.On = &r.IsOn
		if r.Inline {
			r.ServerEntry.Via = ViaInline
		} else {
			r.ServerEntry.Via = ViaMCPX
		}
		out = append(out, *r)
	}
	return out
}

// scopeHosted is a host-provided server's DefScope: "host:<host>", the
// host it is defined and runs on.
const scopeHosted = "host:"

// hosted points each host-provided server ("<host>:<id>", named with no
// definition) at dund's share listener, which carries its calls to that
// host over the peer link; the bearer is this host's local share token,
// never the owner's. With no listener (dund is not running) the URL says
// so, and its calls fail rather than reaching anything else.
func (st *mcpStore) hosted(rs []Resolved) []Resolved {
	var f shareroute.File
	var ferr error
	loaded := false
	for i := range rs {
		r := &rs[i]
		host, id, ok := shareroute.Split(r.ID)
		if !ok || r.DefScope != "" {
			continue
		}
		if !loaded {
			f, ferr = shareroute.Load(st.dunHome())
			loaded = true
		}
		r.DefScope = scopeHosted + host
		if ferr != nil {
			r.URL = "http://dund-is-not-running.invalid/m/" + host + "/" + id
			continue
		}
		r.URL, r.Bearer = f.MCPURL(host, id), f.Token
		if r.Description == "" {
			r.Description = "runs on " + host
		}
	}
	return rs
}

// joinRules is the rules of every scope that has some, global first.
func joinRules(layers ...*ScopeConfig) string {
	var parts []string
	for _, l := range layers {
		if l != nil && strings.TrimSpace(l.Rules) != "" {
			parts = append(parts, strings.TrimSpace(l.Rules))
		}
	}
	return strings.Join(parts, "\n\n")
}

// mcpStore reads and writes the three scopes' files.
type mcpStore struct {
	home func() string
	// dunHome is dun's home, where dund's share.json is (dunhome.Dir).
	dunHome func() string

	mu  sync.Mutex
	mem map[string]*ScopeConfig // a gateway with no home: every scope in memory, by file key
}

func newMCPStore(home func() string) *mcpStore {
	return &mcpStore{home: home, dunHome: dunhome.Dir, mem: map[string]*ScopeConfig{}}
}

func (st *mcpStore) globalPath() string {
	if h := st.home(); h != "" {
		return filepath.Join(h, "mcp.json")
	}
	return ""
}

// projectKey is a project folder's file name.
func projectKey(dir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dir)))
	return hex.EncodeToString(sum[:8])
}

func (st *mcpStore) projectPath(dir string) string {
	if h := st.home(); h != "" {
		return filepath.Join(h, "mcp-projects", projectKey(dir)+".json")
	}
	return ""
}

func (st *mcpStore) sessionPath(agent, sid string) string {
	if h := st.home(); h != "" {
		return filepath.Join(h, "logs", agent, strings.TrimSuffix(logFileName(sid), ".jsonl")+".mcp.json")
	}
	return ""
}

// read reads a scope's file (key is its memory key when there is no
// home); a missing file is an empty scope.
func (st *mcpStore) read(path, key string) (*ScopeConfig, error) {
	if path == "" {
		st.mu.Lock()
		defer st.mu.Unlock()
		if c := st.mem[key]; c != nil {
			cp := cloneScope(*c)
			return &cp, nil
		}
		return &ScopeConfig{}, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &ScopeConfig{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c ScopeConfig
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.check(path); err != nil {
		return nil, err
	}
	return &c, nil
}

// write writes a scope's file, 0600 (env and headers may hold tokens); an
// empty scope removes it.
func (st *mcpStore) write(path, key string, c *ScopeConfig) error {
	empty := len(c.Servers) == 0 && strings.TrimSpace(c.Rules) == ""
	if path == "" {
		st.mu.Lock()
		defer st.mu.Unlock()
		if empty {
			delete(st.mem, key)
		} else {
			cp := cloneScope(*c)
			st.mem[key] = &cp
		}
		return nil
	}
	if empty {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, append(b, '\n'), 0o600)
}

func cloneScope(c ScopeConfig) ScopeConfig {
	b, _ := json.Marshal(c)
	var out ScopeConfig
	_ = json.Unmarshal(b, &out)
	return out
}

func (st *mcpStore) global() (*ScopeConfig, error) { return st.read(st.globalPath(), "global") }

// project is the project scope of a session in cwd: the nearest folder at
// or above cwd with a project file, and its config (nil when none).
func (st *mcpStore) project(cwd string) (*ScopeConfig, error) {
	if cwd == "" {
		return nil, nil
	}
	for dir := filepath.Clean(cwd); ; {
		c, err := st.read(st.projectPath(dir), "project:"+dir)
		if err != nil {
			return nil, err
		}
		if len(c.Servers) > 0 || c.Rules != "" {
			c.Path = dir
			return c, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return nil, nil
		}
		dir = up
	}
}

// projectAt is the project file of exactly dir (empty when none).
func (st *mcpStore) projectAt(dir string) (*ScopeConfig, error) {
	c, err := st.read(st.projectPath(dir), "project:"+filepath.Clean(dir))
	if err == nil {
		c.Path = filepath.Clean(dir)
	}
	return c, err
}

// projects is every project file's config, by path.
func (st *mcpStore) projects() []*ScopeConfig {
	var out []*ScopeConfig
	if h := st.home(); h != "" {
		ents, _ := os.ReadDir(filepath.Join(h, "mcp-projects"))
		for _, e := range ents {
			if !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			c, err := st.read(filepath.Join(h, "mcp-projects", e.Name()), "")
			if err == nil && c.Path != "" {
				out = append(out, c)
			}
		}
	} else {
		st.mu.Lock()
		for k, c := range st.mem {
			if p, ok := strings.CutPrefix(k, "project:"); ok {
				cp := cloneScope(*c)
				cp.Path = p
				out = append(out, &cp)
			}
		}
		st.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func (st *mcpStore) session(agent, sid string) (*ScopeConfig, error) {
	if sid == "" {
		return nil, nil
	}
	return st.read(st.sessionPath(agent, sid), "session:"+agent+"/"+sid)
}

func (st *mcpStore) removeSession(agent, sid string) {
	_ = st.write(st.sessionPath(agent, sid), "session:"+agent+"/"+sid, &ScopeConfig{})
}

// layers is a session's three scopes.
func (st *mcpStore) layers(agent, sid, cwd string) (g, p, s *ScopeConfig, err error) {
	if g, err = st.global(); err != nil {
		return
	}
	if p, err = st.project(cwd); err != nil {
		return
	}
	s, err = st.session(agent, sid)
	return
}

// The mask a secret's value is shown as; a value sent back as the mask
// keeps the stored one.
const secretMask = "••••••••"

// isRef reports whether v names an environment variable rather than
// holding a value ("$NAME", "${NAME}"): shown as it is.
func isRef(v string) bool {
	v = strings.TrimSpace(v)
	return strings.HasPrefix(v, "$") && !strings.ContainsAny(v, " \t")
}

func maskValue(v string) string {
	if v == "" || isRef(v) {
		return v
	}
	return secretMask
}

// masked is c with every env value, header value and bearer masked.
func masked(c *ScopeConfig) *ScopeConfig {
	if c == nil {
		return nil
	}
	out := cloneScope(*c)
	for i := range out.Servers {
		e := &out.Servers[i]
		for j, kv := range e.Env {
			if k, v, ok := strings.Cut(kv, "="); ok {
				e.Env[j] = k + "=" + maskValue(v)
			}
		}
		for k, v := range e.Headers {
			e.Headers[k] = maskValue(v)
		}
		e.Bearer = maskValue(e.Bearer)
	}
	return &out
}

// unmask puts old's values back into next where next holds the mask: a
// desk sends the masked values it was shown for what it did not change.
func unmask(next, old *ScopeConfig) {
	if old == nil {
		return
	}
	byID := map[string]ServerEntry{}
	for _, e := range old.Servers {
		byID[e.ID] = e
	}
	for i := range next.Servers {
		e := &next.Servers[i]
		o := byID[e.ID]
		oldEnv := map[string]string{}
		for _, kv := range o.Env {
			k, v, _ := strings.Cut(kv, "=")
			oldEnv[k] = v
		}
		for j, kv := range e.Env {
			if k, v, ok := strings.Cut(kv, "="); ok && v == secretMask {
				e.Env[j] = k + "=" + oldEnv[k]
			}
		}
		for k, v := range e.Headers {
			if v == secretMask {
				e.Headers[k] = o.Headers[k]
			}
		}
		if e.Bearer == secretMask {
			e.Bearer = o.Bearer
		}
	}
}

// inlineServer is a resolved inline server as an ACP McpServer for an
// agent that takes HTTP when http, else stdio only; ok false when it
// cannot be offered (a remote server to a stdio-only agent).
func inlineServer(r Resolved, http bool, podman string) (any, bool) {
	nv := func(k, v string) map[string]string { return map[string]string{"name": k, "value": v} }
	switch {
	case r.URL != "":
		if !http {
			return nil, false
		}
		hs := []any{}
		keys := make([]string, 0, len(r.Headers))
		for k := range r.Headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			hs = append(hs, nv(k, os.ExpandEnv(r.Headers[k])))
		}
		if b := os.ExpandEnv(r.Bearer); b != "" {
			hs = append(hs, nv("Authorization", "Bearer "+b))
		}
		return map[string]any{"type": "http", "name": r.ID, "url": r.URL, "headers": hs}, true
	case r.Command != "" || r.Image != "":
		cmd, args, env := stdioArgv(r.ServerEntry, podman)
		envs := []any{}
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			envs = append(envs, nv(k, v))
		}
		if args == nil {
			args = []string{}
		}
		return map[string]any{"name": r.ID, "command": cmd, "args": args, "env": envs}, true
	}
	return nil, false
}

// expandEnv is env with "$NAME" values read from the gateway's
// environment.
func expandEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if isRef(v) {
			v = os.ExpandEnv(v)
		}
		out = append(out, k+"="+v)
	}
	return out
}

// stdioArgv is how a command or image server runs: its command, args and
// env. An image runs as `podman run -i --rm -e K=V... image args...`, its
// env given to the container rather than to podman.
func stdioArgv(e ServerEntry, podman string) (string, []string, []string) {
	env := expandEnv(e.Env)
	if e.Image == "" {
		return e.Command, e.Args, env
	}
	if podman == "" {
		podman = "podman"
	}
	args := []string{"run", "-i", "--rm"}
	for _, kv := range env {
		args = append(args, "-e", kv)
	}
	args = append(args, e.Image)
	args = append(args, e.Args...)
	return podman, args, nil
}
