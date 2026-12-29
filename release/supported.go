package release

// Supported is the tools dun runs and installs, in every build (not only
// release builds: these are versions, not download locations): the module
// `go install` builds each from, the oldest version this dun works with
// (Min), and the version it was tested with (Recommended), which `dun
// doctor --fix` installs when a tool is missing and updates to when one is
// behind. Owner, item 49: a release build installs from its release's
// manifest; any other build go-installs the recommended version.
//
// Hand-edited, with the dun change that needs the newer tool. A version is
// a module version the Go proxy resolves — a tag, or the pseudo-version of a
// pushed commit (`GOFLAGS=-mod=mod go list -m <module>@<commit>`), never
// "latest": the proxy caches @latest, and a cached one can be a build that
// no longer works (a poly-lsp-mcp commit once needed a C compiler). A release
// build's deps.json must name these same versions (supported_test.go).
var Supported = []Tool{
	// mcpshell (the eval tool, and the host of scripted servers) was removed
	// with the legacy profile (docs/decisions.md, "mcpshell and eval
	// removed"); its history is in git (release/supported.go before that).
	// poly-lsp-mcp was removed (docs/decisions.md, "poly-lsp-mcp removed",
	// 2026-12-28): its pin history is in git (release/supported.go before
	// that). A copy already installed under $DUN_HOME/tools stays there;
	// dun neither runs nor fetches it.
	// Min 5d24299 (main, 2026-10-24): the raglit/setup notification, doctor
	// --json and provider keys by api_key_file, which /rag setup and
	// doctor read. v0.1.0 (a32c5db): raglit's first release. v0.2.0 (574d91e,
	// 2026-10-25): no flag, MCP tool, notification or doctor --json change;
	// /api/settings/models, which /rag setup uses, is unchanged; a
	// Markdown file's first heading is its title on (re)ingest. Recommended
	// v0.2.1 (c4df764, 2026-10-26): its version string comes from the build
	// info (v0.2.0's said 0.1.0). Recommended v0.3.0 (e434555, 2026-10-27),
	// tarballs in deps.json: `index --list --json`, every project's indexes,
	// which bare /rag attach lists (dun/indexkind.go); ":<index>" reads a
	// global index. MCP tools, notifications and doctor --json unchanged;
	// search ranks per document and new files get smaller fragments.
	// Recommended v0.4.0 (9c539ee, 2026-10-31), tarballs in deps.json: never
	// open (a token or 401), keys (/rag login, a key per session, a child key
	// per session branch: dun/raglitauth.go), ingest --identity, and key mint
	// --json. A plain name it lacks is a 404, so all-off is the glob <own>:-*
	// (dun/attach.go). --embedded, --db and --embed are gone; ingest --now is
	// an alias of --wait. Older raglits still work: dun probes `help key`.
	// Recommended v0.5.1 (2026-11-08, f317da1), tarballs in deps.json: the Go
	// dependency upgrade (agentkit v0.25.0 and others). v0.5.0 normalizes every
	// tag on write (lowercase, whitespace collapsed); dun matches no tags, so
	// nothing changes for it. MCP surface unchanged since v0.4.1.
	// Recommended v0.8.0 (2026-11-09, e50ed7f), tarballs in deps.json: the
	// binary of the same raglit dund imports as a module (ragcore v0.6-v0.8:
	// caller-owned tags, the embedder roles, the code segmenter adapter,
	// EnqueueMany, worktree branches). The daemon gains --code-segmenter
	// (off by default) and re-embeds an index whose vectors are of another
	// length; no flag or command dun uses changed. linux_amd64 prints
	// version 0.8.0.
	// Recommended v0.8.1 (2026-11-09, 5b66995), tarballs in deps.json: fixes
	// SQLITE_BUSY from a deferred BEGIN (_txlock=immediate), adds ReadBranch
	// and OpenBranchOn (library only; the CLI is unchanged).
	// Recommended v0.9.0 (2026-11-10, af18801), tarballs in deps.json: IndexTree
	// and WatchTree/WatchHub (library only), failed-source backoff, vector reuse
	// by text hash; the CLI is unchanged. linux_amd64 prints version 0.9.0.
	// Recommended v0.10.0 (2026-11-18), tarballs in deps.json: `status --json
	// --all` (GET /api/status): per-root activity for every index the token may
	// read, which dun ps reads (internal/procps/raglit.go). v0.9.0 has no
	// --all flag; dun ps then shows "needs raglit >= v0.10.0" under the daemon
	// row and nothing else breaks, so Min stays.
	// Recommended v0.11.0 (2026-11-24), tarballs in deps.json: Models.Configure
	// hook (library; dun does not use it yet), field query API, coverage,
	// activity feed, search facets, ingest --explain/--analyze, identity-job
	// cancel, OCR figure gate. No dun-facing break; Min stays.
	// Recommended v0.11.1 (26605d1, 2026-12-04), tarballs in deps.json: the
	// key-rotation bridge. Its manifest is signed with the old key and carries
	// key_next, so raglit's self-update moves to the shared key (0B8E69E6…);
	// a signature must now name raglit in its trusted comment. No CLI change.
	{Name: "raglit", Module: "github.com/iodesystems/raglit/cmd/raglit",
		Min: "v0.0.0-20261024184452-5d24299365a3", Recommended: "v0.11.1"},
}

// Tool is one Supported entry.
type Tool struct {
	Name        string // the command
	Module      string // the package go install builds (no @version)
	Min         string // the oldest version dun works with
	Recommended string // the version this dun was tested with
}

// SupportedTool is name's entry.
func SupportedTool(name string) (Tool, bool) {
	for _, t := range Supported {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}
