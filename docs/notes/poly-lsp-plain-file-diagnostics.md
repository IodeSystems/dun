---
question: How do you get fresh post-write diagnostics for a plain file, and does dun's bundled poly-lsp build expose the poly-lsp-mcp://diagnostics resource?
source: github.com/iodesystems/poly-lsp-mcp@v0.5.5 (mcp/resources.go, mcp/diagnostics.go, mcp/outside.go, mcp/modern.go, cmd_mcp.go); release/supported.go, go.mod, examples/extensions/poly-lsp/extension.json
---
The post-write diagnostics surface for a plain-file write is the **node_edit response itself**, not the resource and not a separate didOpen call. Every finding below is read from the pinned poly-lsp-mcp v0.5.5 source in the module cache (dun's go.mod declares `github.com/iodesystems/poly-lsp-mcp v0.5.5` as a direct dependency; release/supported.go pins the same version for the release build).

**What dun spawns.** examples/extensions/poly-lsp/extension.json runs `poly-lsp-mcp mcp --root {{workspace}}` with no other flags, so the server runs at its defaults: `--validate true` (revert-on-new-diagnostics), `--read-only false`, `--proactive-open false`, daemon mode on (cmd_mcp.go:56,71,80,372-375).

**node_edit carries the diagnostics in its response.** The response shape (rendered by internal/tui/nodeeditrender.go) is `{node, bytesAdded, bytesRemoved, note, validated, validationSkipped, diagnostics:[]}`. With `--validate` on, an edit that introduces a new error is rolled back; with no child LSP for the language it degrades to apply-and-flag (`validationSkipped: no-lsp / lsp-timeout / lsp-unconfirmed`), bounded by `--validate-wait` (default 2s). This is the post-write check for an in-root file.

**node_edit has no validate-without-rewriting mode.** It always applies the edit to disk first, then validates. An empty `oldText` on an EXISTING file is refused as ambiguous — "on an existing node an empty oldText matches at every offset, and the ambiguity error below is the right answer" (mcp/modern.go:1424-1448); empty `oldText` on a non-existent file is treated as a create. So you cannot ask it to check text you have not written.

**The poly-lsp-mcp://diagnostics resource EXISTS but is a passive snapshot, not a fresh-read.** Its own description says: "The snapshot reflects whatever the LSPs have published so far — for fresh state, edit a file or open it via your editor; gopls in particular only publishes on didOpen / didChange / didSave" (mcp/resources.go). `diagnosticsAvailable` is false when no LSP is running for any indexed language. Reading the resource by itself therefore does NOT give you fresh per-file diagnostics.

**didOpen is triggered automatically on the first node_edit of a URI, not by a separate call.** notifyChildOfEdit (mcp/diagnostics.go:1041) sends didOpen on the first edit of a URI, didChange + didSave on subsequent edits, version increasing per the LSP spec. So the first node_edit of a plain in-root file opens it in the child LSP and that same edit's response carries the diagnostics. There is NO MCP push notification to the client — diagnostics reach the client two ways: in the edit response, and by later reading the resource.

**The post-init didOpen walk (--proactive-open) is default OFF.** "Off by default: the post-initialize didOpen walk (mcp.Server.SetProactiveOpen) is opt-in" (cmd_mcp.go:372-375). So the resource is empty until something edits or opens a file.

**A plain file OUTSIDE the root gets no LSP diagnostics at all.** For a file under --allow-path (default os.TempDir() + /tmp, mcp/outside.go:27) editOutside does tree-sitter PARSE-ONLY validation and its result always carries `diagnostics:[]` / `diagnosticsAvailable:false` / `validation:"parse-only"` — no child LSP (mcp/outside.go:417-518).

**Consequence for the F4 work.** For a plain in-root file, the lean-write diagnostics come from the node_edit response's `diagnostics`/`validated` fields (st_1m8nabwfd4mxf40y2d0y35: wire that into withLeanWrite, time-bounded, never blocking). The code-server path (st_1m8nabt1jayr16v2p2fgg1) may use the resource for a workspace-wide view but must not rely on it for fresh-per-file state — the only way to force fresh state is an edit (or --proactive-open, which dun does not pass).
