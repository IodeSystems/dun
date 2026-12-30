package acpgw

// What a session's agent process is given (docs/dun-acp.md "MCP, mcpx and
// rules (as built)"): its environment (PATH with dunctl, DUN_CTL and a
// token for the gateway's mcpx socket, never dund's owner token), its
// inline MCP servers, and the session's instructions (the mcpx note and
// the person's rules) by the agent's route.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/ctl"
)

// strippedEnv are variables an agent never inherits from the gateway:
// dund's owner token, and a dun session's socket and token (the gateway
// may itself run inside one), which the session's own replace.
var strippedEnv = map[string]bool{
	"DUN_MCP_TOKEN":     true,
	"DUN_CTL":           true,
	"DUN_SESSION_TOKEN": true,
	"DUN_SESSION":       true,
	"DUN_SESSION_ID":    true,
}

// cleanEnv is env without strippedEnv.
func cleanEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if !strippedEnv[k] {
			out = append(out, kv)
		}
	}
	return out
}

// toolsDir is a folder of the gateway's own with dunctl (and dun) in it,
// links to the host's dun, for the front of an agent's PATH: dun next to
// dun-acp, else on PATH. "" when there is none: no mcpx, the session still
// runs.
type toolsDir struct {
	home func() string
	once sync.Once
	dir  string
	// find is how dun is found (tests replace it).
	find func() string
}

func findDun() string {
	if exe, err := os.Executable(); err == nil {
		for _, n := range []string{"dunctl", "dun"} {
			p := filepath.Join(filepath.Dir(exe), n)
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
				if r, err := filepath.EvalSymlinks(p); err == nil {
					return r
				}
			}
		}
	}
	for _, n := range []string{"dun", "dunctl"} {
		if p, err := exec.LookPath(n); err == nil {
			if r, err := filepath.EvalSymlinks(p); err == nil {
				return r
			}
		}
	}
	return ""
}

func (t *toolsDir) get() string {
	t.once.Do(func() {
		find := t.find
		if find == nil {
			find = findDun
		}
		dun := find()
		if dun == "" {
			return
		}
		dir := ""
		if h := t.home(); h != "" {
			dir = filepath.Join(h, "bin")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return
			}
		} else {
			d, err := ctl.TmpDir("acp", "bin") // <temp>/dun-<uid>/acp/bin, private
			if err != nil {
				return
			}
			dir = d
		}
		for _, n := range []string{"dunctl", "dun"} { // dun run as dunctl is its ctl client
			p := filepath.Join(dir, n)
			if cur, err := os.Readlink(p); err == nil && cur == dun {
				continue
			}
			_ = os.Remove(p)
			if err := os.Symlink(dun, p); err != nil {
				return
			}
		}
		t.dir = dir
	})
	return t.dir
}

// isDun reports whether the agent is dun. a.mu is held.
func (a *Agent) isDun() bool {
	if a.cfg.Dun != nil {
		return *a.cfg.Dun
	}
	var r struct {
		Info struct {
			Name string `json:"name"`
		} `json:"agentInfo"`
	}
	_ = json.Unmarshal(a.initRes, &r)
	return r.Info.Name == "dun"
}

// shared reports whether the agent runs one process for every session.
func (a *Agent) shared() bool { return a.cfg.Process == ProcessShared }

// route is the instructions route in effect. a.mu is held.
func (a *Agent) route() InstructionsRoute {
	if a.cfg.Instructions != nil {
		return *a.cfg.Instructions
	}
	if takesSystemPrompt(a.initRes) {
		return InstructionsRoute{Route: "param"}
	}
	return InstructionsRoute{Route: "prompt"}
}

// takesSystemPrompt reports whether the agent's initialize offers ACP's
// systemPrompt on session requests: agentCapabilities.sessionCapabilities
// .systemPrompt (the schema's SessionCapabilities; claude-agent-acp and
// codex-acp say it), or agentCapabilities.systemPrompt as some drafts had.
func takesSystemPrompt(initRes json.RawMessage) bool {
	var r struct {
		Caps struct {
			SP   json.RawMessage `json:"systemPrompt"`
			Sess struct {
				SP json.RawMessage `json:"systemPrompt"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRes, &r)
	on := func(v json.RawMessage) bool { return len(v) > 0 && string(v) != "null" && string(v) != "false" }
	return on(r.Caps.SP) || on(r.Caps.Sess.SP)
}

// mcpxNote is the head of the instructions when the session has mcpx
// servers on.
const mcpxNote = "This session's tool servers (MCP) are reached from bash with `dunctl mcp`: " +
	"`dunctl mcp` lists them, `dunctl mcp <server> --help` a server's tools, " +
	"`dunctl mcp <server> <tool> --help` a tool's flags, and `dunctl mcp <server> <tool> --<flag> <value>` calls it."

// deskNote tells an agent where the person reads it and how to show them
// a file or a page (docs/dun-acp.md "Links resolve to previews"): Carl
// asked why a session would not show him images; later (2026-12-27) an
// agent asked for an HTML view proposed a proxy, an iframe or a browser.
const deskNote = "The person reads this session in dun-acp's desk, which renders the files and URLs your reply names. " +
	"To show a page, an image or a file: write it, then put its absolute path alone on a line or link it (`[name](/abs/path.html)`). " +
	"An image shows as a thumbnail; an HTML file as a card that opens a sandboxed preview of its folder, read only; " +
	"a text file opens in an editor (`path:line` at a line). " +
	"For a running dev server, write http://localhost:PORT/: the desk asks the person, then shows it. " +
	"Never start a proxy, a static server or a browser to show something."

// deskClient reports whether the agent was initialized by the desk (its
// clientInfo), the only client that renders deskNote. a.mu is held.
func (a *Agent) deskClient() bool {
	var p struct {
		Info struct {
			Name string `json:"name"`
		} `json:"clientInfo"`
	}
	_ = json.Unmarshal(a.initParams, &p)
	return p.Info.Name == "dun-acp-desk"
}

// setup is what a session's process and its session/new or session/load
// carry: its inline servers and its instructions.
type setup struct {
	inline     []any  // ACP McpServer objects
	inlineHash string // of the configured set (the browser's is not in it)
	instr      string // the instructions, "" none
}

func hashOf(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// setupFor is a session's setup from its three scopes (sid "" for a new
// session: no session scope yet). a.mu is held.
func (a *Agent) setupFor(sid, cwd string) setup {
	var out setup
	if a.store == nil {
		return out
	}
	g, p, s, err := a.store.layers(a.Name, sid, cwd)
	if err != nil {
		a.logf("dun-acp: %s: MCP config: %v", a.Name, err)
	}
	dun := a.isDun()
	if dun {
		g, p = nil, nil // dun runs its own global and project layers
	}
	rs := a.store.hosted(resolveServers(g, p, s))
	http := mcpHTTP(a.initRes)
	var mcpx []Resolved
	for _, r := range rs {
		if !r.IsOn || r.ID == sysServerName { // the built-in server's switch, not a server (sysmcp.go)
			continue
		}
		if r.Inline || dun { // dun decides for itself what to do with a session's server
			if v, ok := inlineServer(r, http, ""); ok {
				out.inline = append(out.inline, v)
			} else {
				a.logf("dun-acp: %s: %s is a remote server and the agent takes stdio servers only; not offered inline", a.Name, r.ID)
			}
			continue
		}
		mcpx = append(mcpx, r)
	}
	if a.sysWanted(sid, cwd) { // a switch of the built-in server reloads, as a changed inline set does
		out.inlineHash = hashOf(append(append([]any(nil), out.inline...), sysServerName))
	} else {
		out.inlineHash = hashOf(out.inline)
	}
	var parts []string
	if s := a.sessions[sid]; sid != "" && s != nil {
		if n := a.profileNote(s.profile); n != "" { // workstyle.go: first, as withProfile puts a new one's
			parts = append(parts, n)
		}
	}
	if a.deskClient() {
		parts = append(parts, deskNote)
	}
	if !dun && len(mcpx) > 0 && a.tools != nil && a.tools.get() != "" {
		var b strings.Builder
		b.WriteString(mcpxNote)
		b.WriteString("\nServers:")
		for _, r := range mcpx {
			b.WriteString("\n- " + r.ID)
			if r.Description != "" {
				b.WriteString(": " + r.Description)
			}
		}
		parts = append(parts, b.String())
	}
	if rules := joinRules(g, p, s); rules != "" {
		parts = append(parts, "Rules from the person you work for:\n"+rules)
	}
	out.instr = strings.Join(parts, "\n\n")
	return out
}

// offerSetup puts st into a session/new or session/load on its way to the
// agent: the inline servers beside the desk's own (a name the desk already
// gave is left to it), and the instructions when the route is param or
// meta.
func (a *Agent) offerSetup(m msg, st setup) msg {
	var params map[string]json.RawMessage
	if json.Unmarshal(m.f["params"], &params) != nil || params == nil {
		return m
	}
	if len(st.inline) > 0 {
		var servers []json.RawMessage
		_ = json.Unmarshal(params["mcpServers"], &servers)
		have := map[string]bool{}
		for _, s := range servers {
			var x struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(s, &x) == nil {
				have[x.Name] = true
			}
		}
		for _, v := range st.inline {
			b, _ := json.Marshal(v)
			var x struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(b, &x)
			if !have[x.Name] {
				servers = append(servers, b)
			}
		}
		params["mcpServers"], _ = json.Marshal(servers)
	}
	if st.instr != "" {
		r := a.route()
		switch r.Route {
		case "param":
			key, mode := r.Key, r.Mode
			if key == "" {
				key = "systemPrompt"
			}
			if mode == "" {
				mode = "append"
			}
			params[key], _ = json.Marshal(map[string]any{"mode": mode, "content": []any{map[string]string{"type": "text", "text": st.instr}}})
		case "meta":
			var meta map[string]any
			_ = json.Unmarshal(params["_meta"], &meta)
			if meta == nil {
				meta = map[string]any{}
			}
			setPath(meta, strings.Split(r.Key, "."), st.instr)
			params["_meta"], _ = json.Marshal(meta)
		}
	}
	out := msg{f: make(fields, len(m.f))}
	for k, v := range m.f {
		out.f[k] = v
	}
	out.f["params"], _ = json.Marshal(params)
	return out
}

// setPath sets m[path...] = v, making the maps on the way.
func setPath(m map[string]any, path []string, v any) {
	for i, k := range path {
		if i == len(path)-1 {
			m[k] = v
			return
		}
		next, ok := m[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[k] = next
		}
		m = next
	}
}

// fill replaces the route's placeholders in s.
func fill(s, text, file string) string {
	j, _ := json.Marshal(text)
	return strings.NewReplacer("{text}", text, "{json}", string(j), "{file}", file, "{dir}", filepath.Dir(file)).Replace(s)
}

// instrFile writes the instructions to a file of their own for {file} and
// {dir}, returning its path and the folder to remove when the process is
// gone.
func (a *Agent) instrFile(r InstructionsRoute, text string) (string, string) {
	root := ""
	if a.logs != nil && a.logs.home != nil && a.logs.home() != "" {
		root = filepath.Join(a.logs.home(), "run", "instructions")
	} else {
		d, err := ctl.TmpDir("acp", "instructions") // <temp>/dun-<uid>/acp/instructions, private
		if err != nil {
			return "", ""
		}
		root = d
	}
	b := make([]byte, 8)
	_, _ = randRead(b)
	dir := filepath.Join(root, hex.EncodeToString(b))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", ""
	}
	name := r.File
	if name == "" {
		name = "instructions.md"
	}
	p := filepath.Join(dir, filepath.Base(name))
	if err := os.WriteFile(p, []byte(text+"\n"), 0o600); err != nil {
		return "", dir
	}
	return p, dir
}

// procCmd is a session process's command line and environment: the
// agent's, the session's mcpx socket and token, and the instructions when
// the route is arg or env. It returns the folder of an instructions file
// to remove at exit ("" none). a.mu is held.
func (a *Agent) procCmd(token, sock, instr string) (args, env []string, rm string) {
	args = append([]string(nil), a.cfg.Args...)
	env = cleanEnv(os.Environ())
	keys := make([]string, 0, len(a.cfg.Env))
	for k := range a.cfg.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+a.cfg.Env[k])
	}
	env = append(env, a.sessionEnv(token, sock)...)
	r := a.route()
	if instr == "" || (r.Route != "arg" && r.Route != "env") {
		return args, env, ""
	}
	file := ""
	if strings.Contains(strings.Join(append(r.Args, r.Value), "\x00"), "{file}") || strings.Contains(strings.Join(append(r.Args, r.Value), "\x00"), "{dir}") {
		file, rm = a.instrFile(r, instr)
	}
	if r.Route == "arg" {
		for _, x := range r.Args {
			args = append(args, fill(x, instr, file))
		}
		return args, env, rm
	}
	v := r.Value
	if v == "" {
		v = "{text}"
	}
	if r.Name != "" {
		env = append(env, r.Name+"="+fill(v, instr, file))
	}
	return args, env, rm
}

// sessionEnv is what a session's process and its terminals get beside the
// gateway's environment: PATH with dunctl first, the mcpx socket and the
// session's token. None without a socket or a dunctl.
func (a *Agent) sessionEnv(token, sock string) []string {
	if token == "" || sock == "" || a.tools == nil {
		return nil
	}
	dir := a.tools.get()
	if dir == "" {
		return nil
	}
	path := dir
	if p := os.Getenv("PATH"); p != "" {
		path += string(os.PathListSeparator) + p
	}
	return []string{"PATH=" + path, "DUN_CTL=" + sock, "DUN_SESSION_TOKEN=" + token}
}

// instrBlock is the prompt route's prefix: a text block before the
// person's own, which the log (and so the desk) never shows.
func instrBlock(text string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"type": "text", "text": instrHeader + ", from dun-acp; they are not the person's message]\n" + text})
	return b
}

// slashPrompt: the prompt opens with a slash command (its first non-empty
// text block starts with "/"). A command is control, not conversation:
// the agent's isCommand needs the prompt's text to start with the slash,
// so a prefix block placed before it (instructions, a rebuild's
// transcript) defeats it and the command leaks to the model as prompt
// text (i_1m9vrjzbpc4wsnp8v1rymb). Such a prompt gets no prefix; the
// prefix waits for the first real one.
func slashPrompt(blocks []json.RawMessage) bool {
	for _, b := range blocks {
		var blk struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(b, &blk) != nil {
			continue
		}
		t := strings.TrimSpace(blk.Text)
		if t == "" {
			continue
		}
		return strings.HasPrefix(t, "/")
	}
	return false
}
