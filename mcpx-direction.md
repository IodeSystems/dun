Direction, Carl 2026-11-27: "dun can have a separate package for mcpx (so it's exportable as a separate cli), and integrate it in itself as a lib".
Proposed shape:
- mcpx lives in the dun repo as its own package, a nested Go module (github.com/iodesystems/dun/mcpx, own go.mod) depending on agentkit mcpmgr, not on internal/harness. Tags mcpx/vX.Y.Z.
- cmd/mcpx: the standalone CLI + daemon (persistent sessions, auth, stdio/http) for use outside dun.
- Inside dun: `dun mcp <server> <tool> --flags` is the same CLI front; in a session it goes over the lean control socket (methods mcp.call / mcp.list) and uses the session's existing MCP connections and auth — no second daemon.
- Python: a stdlib client module speaking the same socket protocol (shipped in mcpx/python).
- The lean control socket (branch lean) is being built with namespaced methods and an importable client package so mcpx reuses it.
Open: name (lydakis/mcpx and codestz/mcpx exist); build after lean lands.
