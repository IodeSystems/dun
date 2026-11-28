# @iodesystems/dun-mcp

Call a dun session's MCP tools from JS/TS. Node 18+ or Bun, ESM, no dependencies,
no build step. Protocol: `docs/mcpx-protocol.md`. Not published: dun embeds this
package and puts it on the session's module path.

```js
import { call, servers, tools } from "@iodesystems/dun-mcp";
await servers();                         // [{id, state, auth, ...}]
await call("github", "search_repos", { query: "dun" });

const gh = await servers("github");      // generated, typed module
await gh.search_repos({ query: "dun" });
```

Environment (first match): `DUN_CTL` + `DUN_SESSION_TOKEN` [+ `DUN_SESSION`]
(session socket; never falls through), else dund's mcp socket (`DUN_MCP_SOCK`,
or `$DUN_HOME/mcp.sock`) + `DUN_MCP_TOKEN`. Neither: `NoSocketError` (exit 4).

Results: a tool with structured content returns it; otherwise a `Result`
`{text, content, files, structured?, hash}`. `{raw: true}` always returns the
Result. A tool answering `isError` throws `ToolError` (`.result`). Protocol
errors throw `McpError` subclasses with `.code` (`needs_login`, `stale`, ...),
`.data` and `.exit`. A stale binding prints one warning per tool per process.

Options (last argument of `call`, 5th of `callTool`): `timeoutMs`, `outDir`,
`inlineMax`, `raw`.

## Wiring (what dun sets)

Layout: the package lives at `<lib>/node/@iodesystems/dun-mcp/` (these files),
the session links generated modules into its `servers/`.
Node's ESM ignores `NODE_PATH`, so a script outside that tree needs a hook:

    NODE_OPTIONS="--import <lib>/node/@iodesystems/dun-mcp/register.mjs"

(Node >= 18.19; `register.mjs` installs `hooks.mjs`, which maps
`@iodesystems/dun-mcp[/...]` to the package. Tested on Node 24.) Also set
`DUN_MCP_JS=<lib>/node/@iodesystems/dun-mcp` as the fallback: a script may
`await import(process.env.DUN_MCP_JS + "/index.js")` (Node < 18.19, or when
NODE_OPTIONS is overridden). Bun: the hook is untested there (Bun was not
installed to test); tell Bun scripts to use the `DUN_MCP_JS` path. Also set
`NODE_PATH=<lib>/node` (honored by CJS `require`). Under `--docker`, mount
`<lib>` read-only at the same path and pass the same env.

Test: `node --test test/*.test.js` (or `go test ./clients/js/`).
