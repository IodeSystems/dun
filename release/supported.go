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
// no longer works (poly-lsp-mcp's 9f31d7e needs a C compiler). A release
// build's deps.json must name these same versions (supported_test.go).
var Supported = []Tool{
	// v0.2.0: the oldest tag with --files-dir and --mcp, which dun passes.
	// v0.5.1 (2026-10-24): MCPSHELL_TMP_OVERFLOW_DIR, which dun sets so
	// over-limit output is saved to a file; per-server unchecked globs, which
	// a server spec's "shell" block passes; and each hosted server's schema
	// and help sizes, which /mcp info's savings read. Its tarballs are in
	// deps.json. v0.6.0 (de7d047, 2026-10-25), tarballs in deps.json:
	// help("ns") lists every tool (up to 16 KB, so /mcp info's help cost
	// grows); a truncated value is kept as $rN; results may end with
	// "warning: line N: …" lines, which dun's eval renderer shows under the
	// value; round(2.5) = 3. No flag or env var changed. Recommended v0.6.1
	// (5ca5898, 2026-10-27), tarballs in deps.json: built -tags release, so
	// dun doctor calls it a release (v0.6.0's said "built from a checkout");
	// typeof of an undeclared name is "undefined"; golang.org/x/net v0.62.0.
	// Recommended v0.7.0 (d14b745, 2026-10-29), tarballs in deps.json: on
	// the 401 re-run only, auth_cmd gets MCPSHELL_AUTH_RETRY=1 and
	// MCPSHELL_AUTH_REJECTED=<the refused token>, which `dun oauth token`
	// reads so dund refreshes a refused token (internal/oauth/oauthbroker.go); regexp2
	// v2.12.0. Recommended v0.7.1 (185037c, 2026-10-29): reading a let from
	// an earlier eval says a let lasts one eval (it was "Unknown command",
	// or the builtin of that name); 1/0 shows Infinity. Recommended v0.8.0
	// (2026-11-04), tarballs in deps.json: JS semantics where it differed —
	// replace with a string or a regex without g changes the first match
	// (replaceAll all), split() with no separator is [input], reduce with no
	// initial value starts from the first element, Math.max()/min() with no
	// arguments are -Infinity/Infinity; rest params bind every argument;
	// slice(0, -1) and a stray break/continue no longer end the process. New
	// syntax: ??= ||= &&=, labeled loops, numeric separators, more methods.
	// Recommended v0.8.1 (2026-11-04), tarballs in deps.json: a Go panic in
	// a command is an "internal error" eval result, not the end of the MCP
	// server; the script, its vars and the stack go to stderr between
	// "--- script ---" and "--- end ---".
	// Recommended v0.9.0 (2026-11-06), tarballs in deps.json: async functions
	// and Promise methods on settled values; an async call returns a
	// rejection that raises in operators, conditions, typeof and ??, with its
	// call site; catch gets the bare message.
	// Recommended v0.10.0 (2026-11-07), tarballs in deps.json: JS bitwise
	// semantics (ToInt32/ToUint32 within ±2^53, exact above, where they
	// saturated to wrong results with no error: Terminal-Bench feal XORed
	// 64-bit values to all zeros), BigInt (BigInt(), 123n, asUintN/asIntN),
	// ^ is XOR and | is OR (|. and |: stay aliases), and x |> Number.
	// Recommended v0.11.0 (2026-11-08, 75b6c0a), tarballs in deps.json: the JS
	// object model (class, this, new, instanceof, Map/Set, Error subclasses),
	// solver sensitivity/explain, cp, route, num, geo, graph algorithms.
	// Breaking for scripts, not for dun's launch: extra arguments to a command
	// are an error; class/extends/super/this/instanceof are reserved; throw
	// keeps a non-string value. darwin_arm64 run on a Mac (2026-11-08).
	// Recommended v0.11.1 (2026-11-09, 1bdd7f1), tarballs in deps.json:
	// parseJson joins escaped surrogate pairs (emoji from Python json.dump).
	// Recommended v0.12.0 (2026-11-09, 527a9b6), tarballs in deps.json:
	// session-scoped let/const; eval clear; builtin names are reserved at top
	// level; File values from ls/glob. Breaking for scripts (`let all` is an
	// error), not for dun's launch, so Min stays.
	// Recommended v0.12.1 (2026-11-10, b22c0c2), tarballs in deps.json: const is
	// enforced (assignment errors); xs.sort/reverse/fill mutate in place and
	// return xs; Ns.help() on a command namespace.
	// Recommended v0.13.0 (2026-11-17), tarballs in deps.json: a shorter eval
	// description; no schema or flag changes.
	// Recommended v0.14.0 (2026-11-18, 67203e2), tarballs in deps.json.
	// Breaking for scripts, not for dun: graph and file commands are Graph.*
	// and Files.* only (no bare root(), readLines()); a namespace reference
	// loads its toolkit, load("graph") is an error and unload("db") is
	// Db.unload(); a disabled toolkit fails at the reference. The eval
	// description's Toolkits line is "Toolkits (Ns.help() describes one): …".
	// Min stays: dun's text names no toolkit command, and the model learns
	// the syntax from the running binary's own description.
	// Recommended v0.14.1 (2026-11-19), tarballs in deps.json: a leading ~ or
	// ~/ in Files.*, Db.loadCsv and load(path) resolves to the home dir
	// (~user is an error); Shell/sh/bash/exec/spawn/system as an undefined
	// name says eval runs no shell commands and to use the host's exec tool.
	// No breaking change; Min stays.
	// Recommended v0.15.0 (2026-11-19), tarballs in deps.json: multi-root
	// Files.* (--files-root) and client roots (--files-client-roots: roots/list
	// after initialized and on each roots/list_changed; a root is read-only
	// unless its _meta says {"mcpshell/access":"write"}). dun passes
	// --files-client-roots to v0.15.0 or newer and serves its file-access
	// grants as roots (internal/harness/shellroots.go); not --files-root.
	// Changed: an absolute path outside every root (the workspace, the
	// overflow dir) is Access denied; before, /etc/x resolved to
	// <workspace>/etc/x. No flag dun passes changed; Min stays.
	// Recommended v0.16.0 (2026-11-25), tarballs in deps.json: eval's schema
	// is Gemini-safe: vars is {type:string} holding a JSON-encoded object,
	// limits.memory is {type:string} like "64MB"; no additionalProperties, no
	// type arrays. Old inputs (vars as an object, memory as an integer) are
	// still accepted. New: mcpshell repl. No breaking change; Min stays.
	// Recommended v0.17.0 (2026-11-27), tarballs in deps.json: host
	// functions (--host-functions, Host.<name> calling the client, with
	// evalRequestId), mcp --limits, declared commands (--commands), the Go
	// API, and the vars advice said once in eval's description. dun passes
	// the new flags only with DUN_HOST_TOOLS, to v0.17.0 or later
	// (shellHostFunctionsMin); no breaking change; Min stays.
	{Name: "mcpshell", Module: "github.com/iodesystems/mcpshell/cmd/mcpshell",
		Min: "v0.2.0", Recommended: "v0.17.0"},
	// Min 46caee4 (main, 2026-10-24): the first pushed commit with the index
	// protocol (--exclude, --index-budget), doctor --json, and the pure-Go
	// tree-sitter, so go install needs Go alone. v0.1.0 (6dab491), its first
	// release: git decides the file set, leftOutBy, "not a project", the
	// doctor update block, and the shared daemon dun runs it through (the
	// proxy keeps the hook, changed options rebuild a root, roots are
	// released after their last client, a root outside $HOME is admitted).
	// Recommended v0.2.0 (16f2a76, 2026-10-24), tarballs in deps.json: daemon
	// mode is the default (dun still passes --daemon; in-process-only flags
	// are ignored with a log line, and a daemon that cannot start falls back
	// to in-process), and --daemon-home / $POLY_LSP_HOME, which dun's tests
	// set. Recommended v0.3.1 (4f1fd74, 2026-10-27), tarballs in
	// deps.json: Swift (sourcekit-lsp); child LSPs found outside PATH (pnpm,
	// npm -g, volta, bun, go, cargo, homebrew); node_read/node_edit on own
	// files under --allow-path (default $TMPDIR, /tmp), parse-only;
	// --validate-wait; a clean edit by a server not trusted for clean
	// diagnostics (sourcekit-lsp, typescript) reports validated:false,
	// validationSkipped:"lsp-unconfirmed". MCP tool names unchanged.
	// Recommended v0.4.0 (80f6d1d, 2026-10-29), tarballs in deps.json: `lsp
	// list|add|remove` (the /lsp table), per-client --lsp-off / --lsp-on and
	// --format-on-edit / --no-format-on-edit; the shared daemon reads a
	// config only from an absolute --config, so custom servers reach it
	// through `lsp add` (servers.yaml). Recommended v0.4.1 (cdeeb2a,
	// 2026-11-03), tarballs in deps.json: child LSPs run at nice +10;
	// clangd -j is capped at half the cores (at most 8). Recommended v0.5.0
	// (fff65bf, 2026-11-09), tarballs in deps.json: the segment package
	// (symbols and Markdown sections for raglit's code segmenter); the C
	// tree-sitter runtime is opt-in (-tags treesitter_cgo), but the release
	// binaries set it; no MCP schema change. Recommended v0.5.1 (f82a647,
	// 2026-11-10), tarballs in deps.json: daemon-wide bounds by default — at
	// most 4 LSP children (LRU), children RSS 25% of RAM, per child
	// min(3 GiB, 15% of RAM), idle stop 10m, proactive didOpen off, daemon
	// GOMEMLIMIT auto, one niced index build, --max-files 50000 per root (not
	// lifted by --index-anyway), a macOS memory-pressure stop, orphaned
	// children reaped. `status --json` gains fleet and memoryLimit. dun's
	// interim --lsp-max-rss-mb and --lsp-idle-stop are dropped (lspsafe.go).
	// Recommended v0.5.2 (2026-11-15), tarballs in deps.json: inotify watch
	// limits (10% of max_user_watches) and file-watch forwarding to child
	// LSPs. For a root that resolves typescript >= 7 it launches TS 7's native
	// `tsc --lsp --stdio` instead of typescript-language-server (needs the
	// @typescript/typescript-<os>-<arch> platform package); the forwarding
	// needs typescript-language-server >= 6.1.0 for TS <= 6. No new flag or
	// config for dun. Recommended v0.5.3 (23b7ee3, 2026-11-17), tarballs in
	// deps.json: watcher fixes for the macOS CPU loop (Chmod-only events
	// dropped, .gitignore re-resolve debounced, kqueue-aware watch budget), an
	// additive per-root `activity` object in `status --json` (dun ps reads
	// it), a runaway-root back-off, --version; help goes to stdout with
	// rare flags under --help-all. `mcp --root`, `daemon --restart` and the
	// `mcp --help` marker phrases dun probes are unchanged. Recommended v0.5.4,
	// tarballs in deps.json: node_query `budget` is a JSON-schema string (a bare
	// integer still works; a malformed value now errors instead of being
	// ignored); `path:Symbol` reads as #'path#Symbol', Type.Method works, a
	// hyphenated bare word is read as an id, a double-quoted path is accepted.
	// v0.5.5: a node_edit whose new errors are all "incomplete" kinds lands
	// (action "LANDED, NOT clean: ...", incomplete:true, validated:false).
	{Name: "poly-lsp-mcp", Module: "github.com/iodesystems/poly-lsp-mcp",
		Min: "v0.0.0-20261024175639-46caee4f6393", Recommended: "v0.5.5"},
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
	{Name: "raglit", Module: "github.com/iodesystems/raglit/cmd/raglit",
		Min: "v0.0.0-20261024184452-5d24299365a3", Recommended: "v0.11.0"},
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
