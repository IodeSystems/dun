package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/oauth"
	"github.com/iodesystems/dun/internal/project"
)

// Shell-placed MCP servers.
//
// A server dun connects to directly puts every one of its tools' schemas into
// every request. mcpshell can HOST upstream servers instead: they become
// namespaced commands inside its one eval tool, found with help("<ns>"), and a
// namespace over 20 commands costs one line. A user-added server chooses its
// placement (ServerSpec.Via); direct is the default.
//
// A shell-placed server is never started by dun. The shell's launch carries
// it: startServer writes the hosted servers to a {"mcpServers": …} file and
// adds --mcp <file> to mcpshell's args. Any change to the hosted set restarts
// the shell.
//
// What a hosted server loses: dun's docs indexing of its resources (/mcp
// refresh), its prompts and skills (discoverCatalog runs only on a direct
// start), its per-tool deny-list (mcpshell has none) and dun's per-tool
// renderers — its calls show as eval.

// shellMCPFile is the generated mcpshell config, in the project's state dir.
const shellMCPFile = "shell-mcp.json"

// ShellNamespace is the name mcpshell gives a hosted server: an identifier,
// because the model calls it as <ns>.<tool>(…) — "corp-docs" would parse as
// a subtraction.
func ShellNamespace(id string) string {
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	ns := b.String()
	if ns == "" || (ns[0] >= '0' && ns[0] <= '9') {
		ns = "_" + ns
	}
	return ns
}

// mcpshellServer is one entry of mcpshell's --mcp JSON (mcpshell
// cmd/mcpshell/main.go parseMCPConfig).
type mcpshellServer struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	AuthCmd string            `json:"auth_cmd,omitempty"`
	// ServerSpec.Shell
	Categories map[string][]string `json:"categories,omitempty"`
	Unchecked  []string            `json:"unchecked,omitempty"`
}

// validGlobs drops the globs path.Match rejects: mcpshell exits on one, which
// would take the shell and every hosted server down with it.
func validGlobs(id string, globs []string) []string {
	var out []string
	for _, g := range globs {
		if _, err := path.Match(g, ""); err != nil {
			log.Printf("dun: server %q: shell glob %q is not valid — left out", id, g)
			continue
		}
		out = append(out, g)
	}
	return out
}

// mcpshellConfig renders the hosted servers as mcpshell's --mcp JSON.
//
// A bearer that is a "$NAME" reference becomes auth_cmd printing that
// variable: mcpshell inherits dun's environment, so the token is read when it
// connects and never written out. Any other bearer, and every header, goes in
// resolved — mcpshell does not expand variables in headers — which is why the
// file is 0600, like the mcp.json the value came from. An OAuth server's
// auth_cmd is oauthCmd's: `dun oauth token`, which asks dund for the token
// (internal/oauth/oauthbroker.go); mcpshell runs it at first use, before a JWT expires, and
// after a 401.
func mcpshellConfig(hosted []mcpserver.Server, oauthCmd func(mcpserver.Server) string) ([]byte, error) {
	out := map[string]mcpshellServer{}
	for _, s := range hosted {
		ns := ShellNamespace(s.ID)
		if _, dup := out[ns]; dup {
			return nil, fmt.Errorf("dun: servers %q and another both map to shell namespace %q — rename one", s.ID, ns)
		}
		var e mcpshellServer
		if s.URL != "" {
			e.URL = s.URL
			headers := map[string]string{}
			for k, v := range s.Headers {
				headers[k] = v
			}
			if s.OAuth != nil && oauthCmd != nil {
				delete(headers, "Authorization")
				e.AuthCmd = oauthCmd(s)
			} else if s.TokenCmd != "" {
				delete(headers, "Authorization")
				e.AuthCmd = s.TokenCmd
			} else if m := mcpserver.EnvRef.FindStringSubmatch(s.Bearer); m != nil {
				name := m[1] + m[2]
				delete(headers, "Authorization")
				if os.Getenv(name) != "" { // unset: no Authorization, as direct
					e.AuthCmd = `printf '%s' "$` + name + `"`
				}
			}
			if len(headers) > 0 {
				e.Headers = headers
			}
		} else {
			e.Command, e.Args = s.Command, s.Args
			if len(s.Env) > 0 {
				e.Env = map[string]string{}
				for _, kv := range s.Env {
					k, v, _ := strings.Cut(kv, "=")
					e.Env[k] = v
				}
			}
		}
		if s.Shell != nil {
			e.Categories = map[string][]string{}
			for cat, globs := range s.Shell.Categories {
				if g := validGlobs(s.ID, globs); len(g) > 0 {
					e.Categories[cat] = g
				}
			}
			if len(e.Categories) == 0 {
				e.Categories = nil
			}
			e.Unchecked = validGlobs(s.ID, s.Shell.Unchecked)
		}
		out[ns] = e
	}
	return json.MarshalIndent(map[string]any{"mcpServers": out}, "", "  ")
}

// hostedSpecs lists the shell-placed servers that are on. Caller holds srvMu.
func (h *Harness) hostedSpecs() []mcpserver.Server {
	var out []mcpserver.Server
	for _, s := range h.specs {
		if s.Via == mcpserver.ViaShell && s.Autostart {
			out = append(out, s)
		}
	}
	return out
}

// shellArgs is the shell's argv: its configured args, plus --mcp <file> when
// any server is placed in it, and always a file toolkit. A shell that is not
// mcpshell is left alone.
func (h *Harness) shellArgs(s mcpserver.Server) []string {
	args := h.shellArgsHosted(s)
	if filepath.Base(s.Command) == "mcpshell" {
		args = withFilesDir(args, h.cfg.Workspace)
	}
	return args
}

// overflowEnv names the dir mcpshell saves over-limit eval output to; the
// truncated response points at the file and read()/grep() accept its path.
const overflowEnv = "MCPSHELL_TMP_OVERFLOW_DIR"

// shellEnv adds MCPSHELL_TMP_OVERFLOW_DIR to an mcpshell shell's env, unless
// the config already sets it. A shell that is not mcpshell is left alone.
func (h *Harness) shellEnv(s mcpserver.Server, env []string) []string {
	if filepath.Base(s.Command) != "mcpshell" {
		return env
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, overflowEnv+"=") {
			return env
		}
	}
	return append(env, overflowEnv+"="+h.overflowDir())
}

// overflowDir is this session's dir for the shell's saved output: beside the
// session file and keyed by its id, so a shell restart or a resume finds the
// same files; else a temp dir per process. mcpshell creates it.
func (h *Harness) overflowDir() string {
	if h.cfg.SessionFile == "" {
		return filepath.Join(os.TempDir(), "dun-overflow", strconv.Itoa(os.Getpid()))
	}
	id := strings.TrimSuffix(filepath.Base(h.cfg.SessionFile), ".jsonl")
	return filepath.Join(filepath.Dir(h.cfg.SessionFile), "overflow", id)
}

// withFilesDir adds `--files-dir <root>` to mcpshell's args unless they name
// one: a configured shell entry replaces the default args wholesale, and one
// that set only --web (say) lost the file toolkit with them (USER 2026-10-22).
func withFilesDir(args []string, root string) []string {
	if root == "" {
		return args
	}
	for _, a := range args {
		if a == "--files-dir" || a == "-files-dir" || strings.HasPrefix(a, "--files-dir=") || strings.HasPrefix(a, "-files-dir=") {
			return args
		}
	}
	return append(append([]string{}, args...), "--files-dir", root)
}

func (h *Harness) shellArgsHosted(s mcpserver.Server) []string {
	h.srvMu.Lock()
	hosted := h.hostedSpecs()
	h.srvMu.Unlock()
	if len(hosted) == 0 || filepath.Base(s.Command) != "mcpshell" {
		// No stale copy of a token outlives its server. Resolve, not
		// Ensure: a shell start must not register a project.
		if p := project.Resolve(h.configDir()); p != nil {
			_ = os.Remove(filepath.Join(p.WriteDir(), shellMCPFile))
		}
		if len(hosted) > 0 {
			log.Printf("dun: shell is %q, not mcpshell — it cannot host %d server(s)", s.Command, len(hosted))
		}
		return s.Args
	}
	path := h.shellMCPPath()
	if path == "" {
		log.Printf("dun: no project state dir — the shell starts without its hosted servers")
		return s.Args
	}
	h.srvMu.Lock()
	for i, s := range hosted {
		if g, ok := h.shellShares[s.ID]; ok { // dund's endpoint, with this shell's bearer
			hosted[i] = mcpserver.Server{ID: s.ID, URL: g.URL, Headers: map[string]string{"Authorization": "Bearer " + g.Bearer}, Shell: s.Shell}
		}
	}
	h.srvMu.Unlock()
	b, err := mcpshellConfig(hosted, h.oauthAuthCmd)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o700)
	}
	if err == nil {
		err = fsutil.WriteAtomic(path, append(b, '\n'), 0o600)
	}
	if err != nil {
		log.Printf("dun: the shell starts without its hosted servers: %v", err)
		return s.Args
	}
	return append(append([]string{}, s.Args...), "--mcp", path)
}

// shellMCPPath is where the generated file goes: the project's state dir,
// never the repo. "" when there is none.
func (h *Harness) shellMCPPath() string {
	p, err := project.Ensure(h.configDir())
	if err != nil {
		return ""
	}
	return filepath.Join(p.WriteDir(), shellMCPFile)
}

// configDir is where this session's config files are looked for.
func (h *Harness) configDir() string {
	if h.cfg.ConfigDir != "" {
		return h.cfg.ConfigDir
	}
	return h.cfg.Workspace
}

// hostedState is what the running shell said about one hosted server.
type hostedState struct {
	Connected bool
	Tools     int
	Err       string
	// SchemaBytes is what the server's tools/list entries would put in every
	// request standalone ({name, description, inputSchema} per tool, as JSON),
	// and HelpBytes what help("<ns>") returns, paid once when the model asks
	// (mcpshell v0.5.1). 0: an older mcpshell, which does not say.
	SchemaBytes, HelpBytes int
}

// The lines mcpshell writes to stderr per upstream (mcp/toolkit.go
// InstallClients). Pinned by a test; a reworded line reads as "unknown".
var (
	reUpConnected = regexp.MustCompile(`upstream "([^"]+)" connected \(.*\) — (\d+) tool`)
	reUpSizes     = regexp.MustCompile(`, schema (\d+) bytes, help (\d+) bytes`)
	reUpFailed    = regexp.MustCompile(`(?:failed to connect upstream "([^"]+)": |upstream "([^"]+)" tools/list failed: |skipping upstream "([^"]+)" — )(.*)`)
)

// parseHosted reads the shell's stderr for each hosted server's fate. A
// server with no line (the tail is bounded) is absent from the result.
func parseHosted(stderr string, hosted []mcpserver.Server) map[string]hostedState {
	byNS := map[string]string{}
	for _, s := range hosted {
		byNS[ShellNamespace(s.ID)] = s.ID
	}
	out := map[string]hostedState{}
	for _, line := range strings.Split(stderr, "\n") {
		if m := reUpConnected.FindStringSubmatch(line); m != nil {
			if id, ok := byNS[m[1]]; ok {
				n, _ := strconv.Atoi(m[2])
				hs := hostedState{Connected: true, Tools: n}
				if sz := reUpSizes.FindStringSubmatch(line); sz != nil {
					hs.SchemaBytes, _ = strconv.Atoi(sz[1])
					hs.HelpBytes, _ = strconv.Atoi(sz[2])
				}
				out[id] = hs
			}
			continue
		}
		if m := reUpFailed.FindStringSubmatch(line); m != nil {
			if id, ok := byNS[m[1]+m[2]+m[3]]; ok {
				out[id] = hostedState{Err: strings.TrimSpace(m[4])}
			}
		}
	}
	return out
}

// readHosted records what the just-started shell made of its hosted servers.
// mcpshell connects them before it serves, and says so on stderr; the wait is
// for the reader to catch up with "serving on stdio".
func (h *Harness) readHosted() {
	h.srvMu.Lock()
	hosted := h.hostedSpecs()
	h.srvMu.Unlock()
	if len(hosted) == 0 {
		h.srvMu.Lock()
		h.hosted = nil
		h.srvMu.Unlock()
		return
	}
	tail := ""
	for deadline := time.Now().Add(time.Second); ; {
		tail = h.mgr.ServerStderr(mcpserver.ServerShell)
		if strings.Contains(tail, "serving on stdio") || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	got := parseHosted(tail, hosted)
	h.srvMu.Lock()
	h.hosted = got
	h.srvMu.Unlock()
	for id, hs := range got {
		switch {
		case hs.Connected:
			h.noteServer(id, "hosted in the shell · %d tools", hs.Tools)
		case hs.Err != "":
			h.noteServer(id, "the shell could not host it: %s", oneLine(hs.Err, 300))
		}
	}
}

// hostedNamespaces are the namespaces the model can call in the running
// shell: every hosted server that did not visibly fail. Empty when the shell
// is down.
func (h *Harness) hostedNamespaces() []string {
	if !h.mgr.ServerStarted(mcpserver.ServerShell) {
		return nil
	}
	h.srvMu.Lock()
	defer h.srvMu.Unlock()
	var out []string
	for _, s := range h.hostedSpecs() {
		if st, ok := h.hosted[s.ID]; ok && !st.Connected {
			continue
		}
		out = append(out, ShellNamespace(s.ID))
	}
	return out
}

// restartShell bounces a running shell so it picks up the hosted set. A
// stopped shell is left stopped: it reads the set when it next starts.
func (h *Harness) restartShell(ctx context.Context) (bool, error) {
	h.srvMu.Lock()
	sh, ok := h.spec(mcpserver.ServerShell)
	h.srvMu.Unlock()
	if !ok || !h.mgr.ServerStarted(mcpserver.ServerShell) {
		return false, nil
	}
	h.mgr.StopServer(mcpserver.ServerShell)
	h.churn.shellRestarts.Add(1)
	return true, h.startServer(ctx, sh)
}

// MoveServer is SetServerVia that also reports whether the shell restarted:
// it does when the hosted set changed while it runs.
func (h *Harness) MoveServer(ctx context.Context, id, scope, via string) (bool, error) {
	hosted := func() string {
		h.srvMu.Lock()
		defer h.srvMu.Unlock()
		return strings.Join(mcpserver.IDs(h.hostedSpecs()), ",")
	}
	before := hosted()
	if _, err := h.SetServerVia(ctx, id, scope, via); err != nil {
		return false, err
	}
	return h.mgr.ServerStarted(mcpserver.ServerShell) && hosted() != before, nil
}

// bytesToTokens is n bytes of JSON or text in tokens, at the session's
// measured chars-per-token ratio (the meter's prior until a round has
// measured it).
func (h *Harness) bytesToTokens(n int) int {
	if n <= 0 {
		return 0
	}
	return int(math.Ceil(float64(n) / h.meter.CharsPerToken()))
}

// oauthAuthCmd is a hosted OAuth server's auth_cmd: this binary's `oauth
// token`, with the server's spec and the session a login is shown in.
func (h *Harness) oauthAuthCmd(s mcpserver.Server) string {
	exe, err := os.Executable()
	if err != nil {
		exe = "dun"
	}
	cmd := shellQuote(exe) + " oauth token --spec " + oauth.EncodeAuthSpec(oauth.AuthSpec{ID: s.ID, URL: s.URL, OAuth: *s.OAuth})
	if id := h.SessionID(); id != "" {
		cmd += " --session " + shellQuote(id)
	}
	return cmd
}

// loginHosted gets a token for each hosted OAuth server before the shell
// starts, as a direct server's start does: a login waits on a person, and
// mcpshell gives auth_cmd 30 s. One that does not log in is noted; the
// shell starts anyway, and that server's calls fail until /mcp login.
func (h *Harness) loginHosted(ctx context.Context, shell string, phase *startPhase) {
	h.srvMu.Lock()
	hosted := h.hostedSpecs()
	h.srvMu.Unlock()
	h.srvMu.Lock()
	shares := h.shellShares
	h.srvMu.Unlock()
	for _, hs := range hosted {
		src := h.oauthFor(hs)
		if _, shared := shares[hs.ID]; src == nil || shared {
			continue
		}
		phase.set("logging in (OAuth) to " + hs.ID)
		if err := src.Ensure(ctx); err != nil {
			h.noteServer(shell, "%s: no OAuth login: %s", hs.ID, oneLine(err.Error(), 300))
		}
	}
}
