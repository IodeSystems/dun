# mcpx wire protocol v1

The protocol a client uses to list and call a session's MCP tools from
bash, Python or JS: `dunctl mcp …`, `dun mcp …`, `from dun_mcp.servers
import github`, `import … from "@iodesystems/dun-mcp/servers/github"`.
Go types: `internal/mcpx/protocol`. JSON Schemas:
`internal/mcpx/protocol/schema/`. Cases every client replays:
`internal/mcpx/testdata/calls/` (its README gives the format).

v1 is tools only: no resources, prompts or sampling. It replaces the
`mcp.list` name `lean.md` reserved.

## Sockets

Two servers speak it, with the same methods:

- **Session socket.** A lean dun process's ctl socket (`internal/ctl`,
  `lean.md` "Control socket"): `$DUN_CTL`. It serves the servers of the
  caller's own harness, with that harness's switches. It works with no
  dund, with the engine on stdio, and in Docker and Harbor.
- **dund mcp socket.** `$DUN_HOME/mcp.sock` (`dundcli.SocketFile(home,
  "mcp")`: a long `$DUN_HOME` puts it in `$XDG_RUNTIME_DIR`), mode 0600,
  served from dund's gateway upstreams (`internal/harness/gateway.go`).
  For a shell with no session. It resolves the global and project server
  layers for `params.workspace` (the client sends its working directory;
  absent: the global layer only), with no session layer and none of dun's
  built-in servers (the shell, the code index and raglit need a session).
  Each server runs as one of the gateway's upstreams, keyed as an engine
  keys it: a server a session shares through dund is the same connection,
  and a call finds the one the last call started (it runs on for
  `GatewayGrace`, 2 min, after its last client). `internal/dund/mcpsock.go`.

Both sockets answer the four methods with `internal/mcpx/serve` (params,
hashes, the stale check, files, bindings); each supplies a `serve.Backend`
(the session: `internal/harness/leanmcp.go`, `mcpxBackend`; dund:
`MCPSocket`). Params are decoded strictly: an unknown field is
`bad_request`.

### Client lookup

A client takes the first that applies:

1. `DUN_CTL` is set: the session socket, token `DUN_SESSION_TOKEN`,
   session `DUN_SESSION` (`ctl.FromEnv`; with `DUN_SESSION` set and no
   `DUN_CTL`, `ctl.SockPaths` finds it). If that socket does not answer,
   the client stops with exit 4. It never goes on to dund: a model's
   environment must not reach the person's socket.
2. The dund mcp socket exists: token `DUN_MCP_TOKEN`, no session.
3. Nothing: exit 4, "no socket". Only `dun mcp call` goes on: it starts
   the server in its own process for the one call, says so on stderr
   (`dun mcp: no session or dund: started github for one call`), and
   stops it after.

`DUN_MCP_SOCK` overrides the dund mcp socket's path (tests, a second
dund).

Before a client sends a token to the dund socket (step 2), or to a session
socket that `ctl.SockPaths` found (step 1 with no `DUN_CTL`), it checks
the path (`ctl.CheckSocket`; Python `_not_mine`, JS `notMine`): the
socket must be this uid's, and its directory this uid's or root's and not
writable by every user unless sticky (`/tmp`). Else exit 4 and no token
is sent: the long-`DUN_HOME` fallback is in `$XDG_RUNTIME_DIR` or the temp
dir, where another local user could bind the path first.

## Envelope

The ctl envelope, one JSON line each way, one call per connection:

```
{"id": 1, "method": "mcp.call", "token": "<hex>", "session": "s1", "params": {…}, "timeout_ms": 30000}
{"v": 1, "id": 1, "result": {…}}
{"v": 1, "id": 1, "error": {"message": "…", "code": "needs_login", "data": {…}}}
```

Additions to `internal/ctl` (`envelope.json`):

- `timeout_ms` (request) and `v` (reply): N2's, in `internal/ctl`.
- `error.code` and `error.data`: mcpx's. `ctl.Error` gets both fields
  (additive; plan, agent and bash methods leave them empty). A client
  that does not know a code treats it as `internal`. `message` is for a
  reader and may change; clients decide on `code`.

`v` is the protocol version, 1. Fields and codes are added within v1; a
change that breaks a v1 client is v2. A client that gets a `v` above the
one it knows prints the reply's message and exits 1.

## Roles

| Socket | Token | Role | May call |
|---|---|---|---|
| session | `DUN_SESSION_TOKEN` of the root harness | `parent` | the four methods, on its harness's servers; not `mcp.scope` |
| session | `DUN_SESSION_TOKEN` of a sub-agent | `child` | the four methods, on its own harness's servers (`childOwn`: an agent-instance server is its own); not `mcp.scope` |
| session | the person token, in `$DUN_HOME/run/<session>.person` (0600) | `person` | every method, `mcp.scope` included |
| dund mcp | `DUN_MCP_TOKEN`: a dund named API token (`dund token create mcp`) | `owner` | every method, on the person's servers |

The dund socket also checks the peer's uid (`SO_PEERCRED`, as dund's main
socket does): a peer of another uid is `not_allowed` before its request is
read. dund makes the token at start: the named token `mcp`, kept for its
clients in `$DUN_HOME/dund/mcp.token` (0600); one that was revoked is
replaced at the next start. A client takes `DUN_MCP_TOKEN`, else that
file. Any live named token is taken (each stands for the owner), and a
revocation (`dund token revoke`) takes effect at the next call.

`DUN_MCP_TOKEN` is never in a model's environment: a host command's is
blanked (`internal/harness/exec.go`, `noMCPToken`), and a lean session
sets `DUN_CTL`, which step 1 of the lookup takes first. A command inside a
dun session (`DUN_SESSION_ID` set) with no `DUN_CTL` does not go on to the
dund socket either: exit 4. A refused token or session is `not_allowed`.

The person token is made by the root harness at start, written to
`$DUN_HOME/run/<session>.person` (0600, dir 0700) and removed at close. It
is never in an exec environment (host or container) and never under a
container mount. `DUN_SESSION_TOKEN`, which bash has, cannot call
`mcp.scope`: under `--docker` an `add` with a command would start that
command on the host, outside the container.

This is not a security boundary on the host: a model's command runs as
the person's uid and can read the token files. Only Docker isolation is a
boundary, and Docker never mounts dund's socket or `$DUN_HOME` (an extra
mount or a workspace that contains `$DUN_HOME/run` would undo that).

Every method honors the caller's switches: a server or tool switched off
for the caller is listed as off and refused on call (`tool_off`).

## Methods

Schemas: `schema/<method>.json`, `$defs/params` and `$defs/result`.
Results use snake_case; MCP's own objects (content blocks, schemas,
annotations, structured content) pass through as the MCP server sent
them, in MCP's camelCase.

### mcp.servers

Params: `{workspace?}`. Result: `{servers: [server]}`, every server the
caller may use, in id order, on or off. Read only: it starts nothing.

`server`: `{id, state, auth: {state, detail?}, tools, tools_hash?, error?, description?}`.

- `state`: `running`, `starting`, `stopped` (on; the next mcp.tools or
  mcp.call starts it), `off`, `failed`, `missing` (command not
  installed). `error` says why for `failed` and `missing`.
- `auth.state`: `none`, `ok`, `needs_login`, `login_pending`. `detail` is
  the `/mcp` listing's auth column, for a reader.
- `tools`: how many tools are on (0 when not running). `tools_hash`: set
  when running.
- `description`: a few words on what it is for, one line, at most 60
  characters: the person's `description` in mcp.json, else the server's
  initialize `instructions` (first sentence), else its serverInfo title or
  name (`cli.Blurb` shortens it). The dund socket has the mcp.json
  `description` only (it holds no server's initialize result for a
  listing). For a listing (`dunctl mcp`, `dun mcp list`: `cli.ServerLine`);
  a client decides nothing on it.

It never carries a header, an env value, an argument's secret, a URL's
query or a token. Every error message, a start error included, goes
through `mcpserver.Redact`: header and env values (as written and with
`$NAME` expanded, as sent), the bearer, the token command and every token
it printed, every token an OAuth or token-command `Authorization` hook
returned (`mcpserver.RecordAuth`), the OAuth client secret, a URL's
query, and the secret values in
the server's args (an env-form `NAME=value`, a header-form value after
`-H`/`--header`, a bearer token, the value of a flag whose name names a
secret such as `--token x` or `--api-key=x`, a known token form such as
`ghp_…` or `sk-…`). A start error that echoes the command line (a
server's stderr) is redacted the same way.

### mcp.tools

Params: `{server, workspace?}`. Result: `{server, tools_hash, tools:
[tool], off?: [name]}`. `tools` are the tools on for the caller, in name
order; `off` names the ones switched off.

`tool`: `{name, title?, description, input_schema, output_schema?,
annotations?, hash}`. `input_schema` is agentkit's normalized form of the
server's `inputSchema` (`MCPTool.InputSchema`: `normalizeSchema` fills in
`type`, `properties`, `required`), on both sockets; `output_schema` and
`annotations` are the server's JSON, unchanged. The hash is of what is
sent, so a binding and its calls agree.

A server's `notifications/tools/list_changed` lists its tools again on the
live connection (agentkit `Manager.RefreshTools`: the process and its
state are kept): in a session, its cached modules are dropped, the
session's modules linked again and the model told (a notice); on dund,
the gateway lists again before it passes the notice on. Both coalesce per
server (`internal/harness/coalesce.go`): a notice waits 2 s, more notices
in that time or during the listing make one more listing, and one listing
at most runs at a time, so a server that sends it in a loop costs one
listing per 2 s.

The cache keeps the newest 5 tools hashes per server and language
(`gencache.Prune`), plus the ones the session links: a session prunes
after each link (its start, a server's start or stop, a listing again),
and `mcp.bindings` prunes at most once a minute (the dund socket's cache
too). A session's lib dir holds copies, so a prune never breaks another
session's imports.

A stopped server is started first, as a turn would start it (bounded by
the call's timeout). A server that needs a login is `needs_login` at once.

### mcp.bindings

Params: `{server, lang, workspace?}`, `lang` `python` or `ts`. Result:
`{server, lang, tools_hash, path, import, generator}`: the generated
module for the server's current tools, made now if the cache
(`$DUN_HOME/mcp/gen/<lang>/<tools-hash>@<generator>@<server>/`, path-unsafe bytes of the first two parts as `_`, `<server>` the first 16 hex digits of the server id's SHA-256, so servers `a-b` and `a_b`, one module name, never share a module) has none. `path` is readable
from the caller's filesystem: on a session socket it is under
`<isoTmp>/lib/{python,node}` (on `PYTHONPATH` / `NODE_PATH`, mounted
read-only under `--docker`); on the dund socket it is in the cache.
`import` is what a program writes. A program finds the module like this:

- Python: `PYTHONPATH=<lib>/python`; `from dun_mcp.servers import <server>`.
- JS: `NODE_OPTIONS="--import <lib>/node/@iodesystems/dun-mcp/register.mjs"`
  lets any script import `@iodesystems/dun-mcp/servers/<server>.js` (Node
  >= 18.19 on 18, >= 20.6 on 20; ESM ignores `NODE_PATH`).
  `DUN_MCP_JS=<lib>/node/@iodesystems/dun-mcp` is the fallback (import by
  path, for an older Node or a replaced `NODE_OPTIONS`). `NODE_PATH=<lib>/node`
  serves CJS `require`. `NODE_OPTIONS` is set only where the node takes
  `--import` (an older node refuses to start with it): the host's node is
  checked once a process; under `--docker` the container's `node
  --version` is probed once a session for each image, and no node, or a
  failed probe, sets none. Where node is there but too old, the prompt's
  MCP section says to import from `$DUN_MCP_JS`.

 `generator` is the version in the
module's header. The bash front end (`dunctl mcp`) needs no bindings: it
parses from the schemas mcp.tools returns.

### mcp.call

Params: `{server, tool, args?, hash?, out_dir?, inline_max?, workspace?}`.
`args` is a JSON object (absent: `{}`). `hash` is the tool hash the
caller's binding was made from (absent: no stale check).

Result: `{content: [block], structured?, is_error, files?, stale?, hash}`:
MCP's CallToolResult (`content`, `structuredContent` as `structured`,
`isError` as `is_error`), the files written into `out_dir`, the stale
mark, and the tool's current hash.

A tool that ran and set `isError` is a result with `is_error: true`, not
an error reply; the command line exits 1. A content block of a type mcpx
does not know, and any field it does not name, passes through as sent.

dun does not validate `args` against the schema on an ordinary call: the
client validated them (from the schema IR) before sending, and the MCP
server validates them again. A JSON-RPC `-32602` from the MCP server is
`invalid_args`; another JSON-RPC error is `upstream`.

### mcp.scope

A session socket's, for the command lines only (not the runtimes; not in
`protocol.Methods`): one edit of the session's own servers, from `dun mcp
add|remove|enable|disable --session` (and `/mcp … --session` in the
session itself). The session's switches live in the session (in memory
and its sidecar), so only the session can make the edit. The global and
project scopes are files: `dun mcp` writes them itself
(`mcpserver.PutServerAt`, `SetOnAt`, `RemoveAt`), and a running session
follows them at its next turn.

Registered on the session socket beside the other four (not in
`protocol.Methods`; its errors are `*ctl.Error` with the mcpx code).
Params: `{op, server, spec?}`, `op` one of `add`, `remove`, `enable`,
`disable`; `spec` (add) is the server's `mcp.json` entry (`command`,
`args`, `url`, `env`, `headers`, `bearer`, …; its `id` is `server`).
Result: `{message, path?}`: what was done, and the sidecar written.

A server added at session scope is kept in the sidecar's entry
(`SessionServer.Def`), over any file's definition of that id; remove at
session scope drops the entry. Only the person token may call it
(Roles): the parent's and a sub-agent's `DUN_SESSION_TOKEN` are
`not_allowed`. On Linux a request from a peer in another mount namespace
than dun (a container, which reaches the socket by its bind mount) is
`not_allowed` with any token. The client (`dun mcp … --session`) reads the
person token file and never sends `DUN_SESSION_TOKEN`; with no file it
exits 1. The dund socket has no session: it answers
`bad_request` (unknown method). The handler is `harness.MCPScope`.

## Errors

| code | meaning | exit | data (`schema/errors.json`) |
|---|---|---|---|
| `bad_request` | params not the method's, an unknown method, an unknown `lang` | 2 | — |
| `not_allowed` | the token, the session or the role refuses the call | 1 | — |
| `unknown_server` | no server with that id for the caller | 2 | `{server, known?}` |
| `unknown_tool` | the server has no tool with that name | 2 | `{server, tool, known?}` |
| `tool_off` | the tool, or its whole server, is switched off for the caller | 1 | `{server, tool?}` |
| `invalid_args` | args do not match the tool's input schema | 2 | `{errors: [{path, message}]}` |
| `stale` | `hash` is old and args do not match the current schema | 2 | `{hash, errors}` |
| `needs_login` | the server needs the person to log in | 3 | `{server, login}` |
| `unavailable` | the server is not running and did not start | 1 | — |
| `upstream` | the MCP server answered with a JSON-RPC error | 1 | — |
| `timeout` | the call's deadline passed | 1 | — |
| `too_large` | the reply would be over the reply limit | 1 | — |
| `internal` | anything else | 1 | — |

`errors[].path` is a JSON Pointer into `args` (`""` the whole object).
`needs_login`'s `login` is the command the person runs (`dun mcp login
jira`). A call never waits on the OAuth broker: a server with no token,
or an expired one with no refresh token, fails at once. A token that
refreshes is not a login: the call goes on. Only the person logs in
(`dun mcp login`, `/mcp login`).

## Exit codes

Every mcpx command line (`dunctl mcp`, `dun mcp`), and the error types
the Python and JS runtimes raise, map the same way
(`protocol.ExitFor`):

| exit | when |
|---|---|
| 0 | a result, `is_error` false |
| 1 | `is_error` true (a runtime raises `ToolError`, whose `.result` is the Result); or `not_allowed`, `tool_off`, `unavailable`, `upstream`, `timeout`, `too_large`, `internal`, an unknown code |
| 2 | a usage error found by the client; `bad_request`, `unknown_server`, `unknown_tool`, `invalid_args`, `stale` |
| 3 | `needs_login` |
| 4 | no socket (client side only; never on the wire): `NoSocket` / `NoSocketError` |

stdout carries the result; stderr carries diagnostics (CLI-5).

## Tools hash

A **tool hash** is the SHA-256, as 64 lowercase hex digits, of the
canonical JSON of

```
{"description": <string>, "inputSchema": <value>, "name": <string>, "outputSchema": <value>}
```

with all four keys present: `description` is `""` when the server sent
none, a schema is `null` when the server sent none. The values are the
tool as mcp.tools sends it: `inputSchema` in agentkit's normalized form,
`outputSchema` as the server sent it.

A **tools hash** (a server's) is the SHA-256 of the canonical JSON of the
array of those objects, sorted by `name` (UTF-16 code units, as keys;
equal names by their canonical bytes). It covers the tools on for the
caller: a switch changes it. Title and annotations are not in either
hash: they change no binding.

**Canonical JSON** is RFC 8785 (JCS):

- no whitespace;
- object keys sorted by their UTF-16 code units (this differs from UTF-8
  byte order only where a character above U+FFFF meets one in
  U+E000–U+FFFF);
- strings: `"` and `\` escaped as `\"` and `\\`; U+0008, U+000C, U+000A,
  U+000D, U+0009 as `\b \f \n \r \t`; other characters below U+0020 as
  `\u00xx` (lowercase hex); every other character as itself, in UTF-8
  (no `\u` escapes for non-ASCII, `<`, `>`, `&`, U+2028, U+2029 or `/`);
- numbers as an IEEE-754 double written by ECMAScript's
  `Number.prototype.toString`: `1.0` is `1`, `-0` is `0`, `1e21` is
  `1e+21`, `1e20` is `100000000000000000000`, `1.5e-7` is `1.5e-7`. An
  integer beyond 2^53 loses precision, as in JCS.

`protocol.Canonical`, `ToolHash`, `ToolsHash`. The hash names a generated
module's cache directory and goes back on every call (`params.hash`).

The hash changes when the server's tools change (`notifications/
tools/list_changed`, a restart with other tools) or the caller's switches
change. The generation cache keys on it, so a changed tool set is a new
module and the old one stays valid for programs still running it.

## Generated calls and return types

A generated function passes whether its tool has an `outputSchema`
(Python `call_tool(..., typed=bool)`, JS `callTool(..., {typed})`). Untyped:
the runtime always returns the Result. Typed: it returns `structured` when
the server sent one, else the Result. Both runtimes behave the same.

## Stale

A binding is made from one tool hash. On mcp.call with `hash`:

- `hash` is the tool's current hash: the call runs.
- `hash` differs, and `args` validate against the current input schema:
  the call runs; the result has `stale: true` and the current `hash`.
  The runtime warns once per server and tool per process on stderr (`dun_mcp:
  github.search_repos changed since this binding was made; regenerate`).
- `hash` differs, and `args` do not validate: `stale`, exit 2, with the
  current hash and the validation errors. Nothing is sent to the MCP
  server.

The check uses the schema IR (`internal/mcpx/schema`); a schema part the
IR does not model (it falls back to Any) accepts any value.

## Files

With `out_dir` (an absolute directory that server and client both see:
in a session, under its isolation tmp, which Docker mounts at the same
path), the server writes into it, and the block keeps its `type`
and `mimeType`, loses its payload and gains `path`:

- an `image` or `audio` block's `data`;
- an embedded `resource`'s `blob` (`resource.path`);
- a `text` block over `inline_max` bytes (default 256 KiB), and an
  embedded resource's `text` over it, written as UTF-8.

`files` lists each file written, in content order: `{path, mime,
bytes}` (`bytes` is the decoded size). Names are `<tool>-<n>.<ext>`,
`<ext>` from the MIME type (`bin` when unknown); an existing file is
never overwritten (the next `n` is taken). The server makes `out_dir`
(0700) when it is missing; a relative one is `bad_request`.

`out_dir` must be inside a directory the server allows, else
`bad_request` and nothing is written. The server writes as the person,
outside any container, so this is checked after symlinks: the path is
matched against each allowed root (as given and with its symlinks
resolved), and every write goes through an `os.Root` opened at that root,
so a symlink under it that leads out is refused too. The allowed roots:

| socket | `out_dir` may be in |
|---|---|
| session | the session's `<isoTmp>/mcp-out`, the session's workspace (host paths) |
| dund mcp | the call's `workspace`, `$DUN_HOME/mcp-out` |
| one call in `dun mcp` (no socket) | anywhere: the person's own process |

Under `--docker` the container's `/work` is not a host path: name no
`out_dir` there (the default `mcp-out` is mounted at its own path), or a
host path in the workspace. `dun mcp call --out-dir` outside the
workspace over a socket sends no `out_dir`: the reply comes inline and the
command writes the files itself.

With no `out_dir`, everything is inline (base64 as MCP sent it), but on a
session socket, which writes into `<isoTmp>/mcp-out` (the isolation tmp, mounted
read-only at its own path under `--docker`). A
client may still spill what it receives (`internal/mcpx/render`).

## Limits

| | bytes |
|---|---|
| request line, args included | 1 MiB (`ctl.MaxLine`) |
| reply line | 128 MiB (`ctl.MaxReplyLine`); over it: `too_large` |
| inline text with `out_dir` set | `inline_max`, default 256 KiB |
| one call's files in `out_dir` | 256 files and 256 MiB decoded (`DefaultSpillFiles`, `DefaultSpillBytes`; `serve.Server.SpillLimits`); over either: `too_large`, and the call's files are removed |

Args over the request limit go in a file the tool reads, not on the wire.

## Timeouts and cancellation

The client's wait goes in `timeout_ms`; the server ends the handler then,
capped by the method's maximum, and answers `timeout`.

| method | default | maximum |
|---|---|---|
| mcp.servers | 10 s | 1 min |
| mcp.tools | 60 s (it may start the server) | 5 min |
| mcp.bindings | 60 s (it may generate) | 5 min |
| mcp.call | 120 s | 30 min |

`DUN_CTL_TIMEOUT` (a Go duration, or seconds) sets a command line's
`timeout_ms`; `dunctl mcp … --timeout 10m` and the runtimes' `timeout=`
argument set it per call.

A client that goes away (Ctrl-C, a killed job, its own deadline) closes
the connection; the server cancels the handler's context, and agentkit
sends the MCP server `notifications/cancelled` for the request in
flight. No reply is written. A reply already written is not taken back:
a tool that finished has had its effect.

A half-close is not going away: a client may `shutdown(SHUT_WR)` after
its request line and still read the reply. On Linux the server tells the
two apart after the read's EOF (`POLLHUP` is a full close; it polls every
100 ms, `internal/ctl/hangup_linux.go`). Elsewhere (macOS) any EOF is
taken as a close and cancels the call: do not half-close there. dun's
clients never half-close.

## What agentkit provides

`mcpmgr`'s `MCPTool.OutputSchema` and `Annotations` (raw), `CallToolRaw`
(content blocks, `structuredContent` and `isError` as sent) and
`RefreshTools` (list_changed). Until an agentkit tag carries them, the
branch builds against a local `replace` (drop before merge).

## Not in v1

Resources, prompts, sampling, elicitation, progress notifications (a
long call reports nothing until it ends), streaming results, more than
one call per connection.
