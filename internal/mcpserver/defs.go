package mcpserver

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iodesystems/dun/internal/oauth"
	"github.com/iodesystems/dun/internal/project"
)

// Server is one MCP tool server dun spawns.
type Server struct {
	ID      string
	Command string
	Args    []string
	// URL and Headers make it a remote server (Streamable HTTP); Command and
	// Args are then unused. Headers carry the resolved bearer token.
	URL     string
	Headers map[string]string
	// Env entries ("KEY=value") for the spawned server — a per-machine DSN or
	// endpoint that cannot be baked into a committed config.
	Env []string
	// Timeout in seconds for tool discovery; 0 uses dun's default.
	Timeout int
	// Autostart spawns this server when the session starts. Off means the
	// server is available but idle until asked for (/rag on).
	Autostart bool
	// Disable is the GLOBAL deny-list of tool names to hide from the model.
	// When empty, all tools discovered from this server are passed through.
	Disable []string
	// ProjectDisable is a project file's deny-list (nil: none), which used
	// to replace Disable whole and still does; ProjectTools and SessionTools
	// turn single tools on or off at those scopes. See Server.toolState.
	ProjectDisable []string
	ProjectTools   map[string]bool
	SessionTools   map[string]bool
	// Via is a base server's mode (Spec.Via), read by the global layer;
	// "" once resolved, where the mode is Mode.
	Via string
	// Instance is how many connections it gets, resolved: InstanceShared,
	// InstanceSession or InstanceAgent; a built-in's fixed one
	// (Builtin.Instance). See Spec.Instance.
	Instance string
	// Mode is the resolved mode, Scripted or Direct (Resolve).
	Mode string
	// PerWorkspace: its args or env name {{workspace}}, so a child isolated
	// in a tree of its own gets an instance of its own for that tree
	// (a spawned session resolves its own servers).
	PerWorkspace bool
	// Scopes is where Autostart, Via and Instance came from (scope.go).
	Scopes Scopes
	// Bearer is the token as configured, "$NAME" unexpanded. Headers
	// carries the resolved value.
	Bearer string
	// TokenCmd is a shell command that prints a bearer token on stdout
	// (Spec.TokenCmd). The harness runs it on connect and after a 401.
	TokenCmd string
	// Description is the person's line for it (Spec.Description).
	Description string
	// OAuth, when set, logs in to the server and sends the token it gets
	// (internal/oauth/mcpoauth.go) instead of a fixed Bearer.
	OAuth *oauth.Spec
	// Attach and Detach are the indexes switched on and off, the nearest
	// scope deciding each (harness/attach.go).
	Attach, Detach []string
	// Wake: its messages may start a turn on an idle session (Spec.Wake).
	Wake bool
}

// RaglitProject is the CORPUS: the repository, shared by every worktree of it.
//
// It must resolve to the main repo even when the session runs in a worktree, or
// each worktree gets its own corpus and re-embeds everything the others already
// paid for — the exact rework the corpus exists to kill. `--show-toplevel`
// answers the WORKTREE inside a worktree, so the repository is found through
// `--git-common-dir`, whose parent is the main checkout.
//
// A checkout that has been `raglit init`ed carries its own project name; that is
// the human's declared name and it wins, because splitting one repo across two
// corpora is the failure this exists to avoid.
func RaglitProject(workspace string) string {
	root := repoIdentity(workspace)
	if name := raglitConfigProject(root); name != "" {
		return name
	}
	return NormalizeProject(filepath.Base(strings.TrimRight(root, string(os.PathSeparator))))
}

// RaglitIndex is the MEMBERSHIP set: this directory on this branch.
//
// Two worktrees of one repo on two branches get two indexes, so a search returns
// the files of the branch being worked on rather than a sibling's — dun's plan
// records the day a workspace-root ingest indexed 16 worktree copies and every
// search came back entirely stale duplicates. The corpus is what stops that
// isolation costing 16x the embeddings.
func RaglitIndex(workspace string) string {
	dir := filepath.Base(strings.TrimRight(workspace, string(os.PathSeparator)))
	if b := project.GitLine(workspace, "rev-parse", "--abbrev-ref", "HEAD"); b != "" && b != "HEAD" {
		return NormalizeProject(dir + "-" + b)
	}
	return NormalizeProject(dir)
}

// repoIdentity is the main checkout of whatever repo workspace belongs to, or
// workspace itself when it is not a repo at all.
func repoIdentity(workspace string) string {
	common := project.GitLine(workspace, "rev-parse", "--git-common-dir")
	if common == "" {
		return workspace
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(workspace, common)
	}
	if abs, err := filepath.Abs(filepath.Dir(common)); err == nil {
		return abs
	}
	return workspace
}

// raglitConfigProject reads the project name a `raglit init` wrote next to this
// checkout, if there is one. Best-effort: any failure falls back to the
// directory name rather than refusing to start the docs server.
func raglitConfigProject(workspace string) string {
	data, err := os.ReadFile(filepath.Join(workspace, ".raglit", "config.json"))
	if err != nil {
		return ""
	}
	var cfg struct {
		Project string `json:"project"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return ""
	}
	return NormalizeProject(cfg.Project)
}

// NormalizeProject mirrors raglit's own index-name rule ([a-z0-9_-], empty →
// "default"), so dun cannot hand it a name it will reject or sanitize
// differently.
func NormalizeProject(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else if r == ' ' || r == '.' || r == '/' {
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "default"
	}
	return out
}

// DefaultServers points the built-in tool servers at a workspace directory
// (later a git worktree, and later still `docker exec` into a container).
//
// None autostarts: each is opt-in. raglit costs real startup time and is
// an add-on for indexes beyond the project's own (dund indexes this
// project's code and docs in every session, harness/codesearch.go). A
// session that is going to run a couple of shell commands should not pay
// for it, and a machine missing the binary should still get a working dun.
// Persist a preference with /rag auto (see SetServerOn).
//
// raglit is a bundled extension: its server is its manifest's
// (examples/extensions/, extension.go).
func DefaultServers(workspace, raglitHome string) []Server {
	// Each built-in's own server (builtin.go): raglit, then structure.
	//
	// raglit is the shared daemon, namespaced by PROJECT — not an
	// --embedded index in a per-session temp dir ({{project}} and
	// {{index}} in its manifest).
	//
	// The temp-dir form was wrong twice over. It re-embedded the entire
	// workspace on every session and threw the result away on exit, and it
	// opted out of the daemon that exists for exactly dun's shape: raglit's
	// own comment says "N Claude sessions are N thin clients to ONE daemon
	// (single writer + worker pool + LLM caller), not N processes fighting
	// over the same index" — and this repo routinely runs seven at once.
	//
	// It also made durable memory impossible: anything written to a home
	// that is deleted on exit cannot outlive the session that wrote it.
	var out []Server
	for _, b := range Builtins() {
		out = append(out, b.Server(workspace, raglitHome))
	}
	return out
}

// bundledServer is a bundled extension's server for workspace, its
// placeholders expanded.
func bundledServer(e Extension, workspace, raglitHome string) Server {
	s := e.server()
	s.Args = expandPlaceholders(s.Args, workspace, raglitHome)
	s.Env = expandPlaceholders(s.Env, workspace, raglitHome)
	return s
}

// Server ids dun knows by name. raglit's id is the name of the thing and of
// its command: /rag. Its tools are still unprefixed (see modelToolName).
// Config written before the rename says "docs"; CanonicalID reads it as
// the new id.
const ServerDocs = "raglit" // raglit — /rag

// legacyServerIDs are the ids a built-in had before it was named for what
// it is. Files and sidecars may still hold them.
var legacyServerIDs = map[string]string{"docs": ServerDocs}

// CanonicalID is id with a pre-rename id read as its current one.
func CanonicalID(id string) string {
	if n, ok := legacyServerIDs[id]; ok {
		return n
	}
	return id
}

// removedServerIDs are built-ins dun no longer has, by every id a file may
// name them with, and the decision that removed them. A config entry or a
// session switch that names one is skipped: the catalog logs one line per
// file (loadCatalog), the sidecar none. The file is left as it is.
var removedServerIDs = map[string]string{
	// poly-lsp-mcp, /lsp (docs/decisions.md, "poly-lsp-mcp removed"); "code"
	// was its id before the rename.
	"poly-lsp": "poly-lsp-mcp was removed from dun (2026-12-28); agents find code with grep and file reads",
	"code":     "poly-lsp-mcp was removed from dun (2026-12-28); agents find code with grep and file reads",
}

// RemovedServer is why id names a built-in dun no longer has, "" for any
// other id.
func RemovedServer(id string) string { return removedServerIDs[id] }

// HiddenBy is the first Disable entry that hides name, or "". A malformed
// glob still matches its own exact text.
func HiddenBy(name string, disable []string) string {
	for _, p := range disable {
		if ok, err := path.Match(p, name); ok || (err != nil && p == name) {
			return p
		}
	}
	return ""
}

// IDPattern is what /mcp add accepts as an id: it becomes the tool
// namespace ("<id>__<tool>") and a raglit index name, so it is kept to
// characters both allow.
var IDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
