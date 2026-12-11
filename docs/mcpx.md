# mcpx: MCP servers from bash, Python and JS

mcpx lets a shell, a Python script or a Node script call the tools of your
MCP servers. Each server's tool list is read once; the bash flags, the
Python module and the TS module are all made from it (one schema pipeline),
so the three agree on names, types and required arguments. Wire protocol,
for client authors: `docs/mcpx-protocol.md`.

Same servers as `/mcp` and `mcp.json` (`docs/mcp-and-tools.md`). mcpx
adds a way to call them; it adds no servers. dun writes nothing into your
repos: project-scope edits go to `$DUN_HOME/projects/<id>/`.

## Quick start (you, in a shell)

```
dun mcp add fs npx -y @modelcontextprotocol/server-filesystem /work   # global (default)
dun mcp add --project docs https://example.com/mcp --bearer $TOKEN
dun mcp list                       # id, tool count or state, description
dun mcp tools fs                   # tools of one server (starts it)
dun mcp call fs list_directory --path /work
dun mcp call fs read_text_file --path /work/a.txt --head 20
dun mcp gen python fs              # prints the module's path in dun's cache
dun mcp gen ts fs --out ./gen      # writes a copy you can keep
dun mcp login jira                 # OAuth servers
```

Verbs: `list`, `status [server]` (why a server failed, login state),
`tools`, `call`, `gen`, `add|remove|enable|disable`, `login|logout`.
`dun mcp` with no verb is something else: dun's sessions as an MCP server
on stdio.

`dun mcp` asks dund's mcp socket (`$DUN_HOME/mcp.sock`). With no dund,
`call` starts the server itself for that one call and says so on stderr;
the other verbs exit 4.

### Scopes

| flag | where it is kept | applies to |
|---|---|---|
| `--global` (default) | `$DUN_HOME/mcp.json` | every project |
| `--project` | the project's `dun.local.json` under `$DUN_HOME/projects/<id>/` | this directory's project |
| `--session[=<id>]` | the session's sidecar | that session only |

Precedence: session over project over global. A server defined at a
higher scope replaces the lower definition of the same id; an on/off
switch at a higher scope overrides the lower one. `--session` edits are
yours, not the model's: run them from your own shell on the host, inside
that session (`DUN_SESSION` set) or with `--session=<id>`. The command
reads the session's person token from `$DUN_HOME/run/<id>.person`; the
model's token is refused. A shell with no session socket gets exit 4; no
person token file (a container, another `$DUN_HOME`), exit 1. Global and project edits are
files: running sessions follow them at their next turn.
An ACP editor's MCP servers are session-scope definitions held in the
engine's memory, not in the sidecar: `/mcp map` and `/mcp unmap`
(docs/acp.md "The editor's MCP servers").

`add` flags: `--env K=V`, `--header 'K: V'`, `--bearer T`, `--timeout S`,
`--mode M`, `--instance I`. The rest is a URL or a command with args.
Add `"description": "<a few words>"` to an `mcp.json` entry to say what the
server is for (see "Session servers").

### By hand, in the TUI: `/mcpx`

```
/mcpx --list                                    # dun's tools, then each server's
/mcpx fs                                        # one server's tools (starts it)
/mcpx dun read --path=./ --outline=true         # dun's own read
/mcpx fs read_text_file --path /work/a.txt --help
```

The result opens in the pager: the call as JSON, a flags line (`[ok]`,
`[error]`, media, files written), then the text. Flags are `dun mcp call`'s
(typed by the tool's schema; `--k v` and `--json '{…}'` too); a bad one
shows the tool's flags. Server `dun` is dun's own tools (bash, read,
write): they run through the model's dispatch, so the text is what the
model would read (caps, notes, a file-access question), but the call is
the person's: it is not in the conversation or the transcript, and a
notice waiting for the model stays for the model. Other servers go
through the session's mcpx server, as `dun mcp call` in its bash does.
From a shell, `dun mcp call` is the same for MCP servers; dun's own tools
have no shell form (cmd/dun mcpxslash.go, harness/byhand.go).

## From inside a dun session

The model's bash has the same servers, no setup. Which servers: the
session's, with its switches. The session socket is `$DUN_CTL`.

### bash: `dunctl mcp`

```
dunctl mcp                          # servers, one line each
dunctl mcp filesystem --help        # tools: name + first sentence
dunctl mcp filesystem search_files --help
dunctl mcp filesystem search_files --path . --pattern '*.go' --excludePatterns node_modules
dunctl mcp playwright browser_navigate --url http://192.168.1.76:3000
dunctl mcp playwright browser_fill_form --fields-json '[{"name":"q","type":"textbox","target":"e12","value":"dun"}]'
```

Flags are the schema's property names. Scalars: `--x v`. Booleans: `--x`,
`--no-x`. Arrays of scalars: repeat the flag. Objects: dotted (`--a.b`).
Unions, maps and arrays of objects: `--name-json '<json>'`. Whole object:
`--json '<obj>'` or `--args-file f`. A value of `-` reads stdin. Global
flags before the tool's: `--output json`, `--timeout 10m`, `--out-dir DIR`.

### Python

```python
from dun_mcp.servers import filesystem
tree = filesystem.directory_tree(path="/work", depth=2)
filesystem.write_file(path="/work/out.txt", content="hi")

import dun_mcp
r = dun_mcp.call("playwright", "browser_navigate", url="http://localhost:3000")
print(r.text, r.files)
```

A tool with an `outputSchema` returns its structured content; any other
returns a `Result` (`.text`, `.content`, `.structured`, `.files`,
`.stale`, `.hash`). `dun_mcp.call` always returns the `Result`. Stdlib
only, Python 3.9+. Details: `clients/python/README.md`.

A server id that is not a Python name is imported by its module name:
`my-server` is `from dun_mcp.servers import my_server`, `class` is
`class_`.

### TS / JS

```js
import * as pw from "@iodesystems/dun-mcp/servers/playwright";
await pw.browser_navigate({ url: "http://localhost:3000" });
const snap = await pw.browser_snapshot({ filename: "snap.md" });
```

Same rules (`{raw: true}` forces the `Result`; options `timeoutMs`,
`outDir`, `inlineMax` go last). Details: `clients/js/README.md`.

## Generated bindings

- A module is made from one server's current tools. Its key is the
  tools hash (SHA-256 of each tool's name, description, input and output
  schema), the generator version and the server id.
- Cache: `$DUN_HOME/mcp/gen/<lang>/<tools-hash>@<generator>@<id-hash>/`. The newest 5
  hashes per server and language are kept. A session links the current
  module under its isolation tmp (`<isoTmp>/lib/{python,node}`, on
  `PYTHONPATH` and `NODE_PATH`; read-only under `--docker`).
- Every generated call sends the hash it was made from. If the server's
  tools changed since: the call still runs when its arguments fit the
  current schema (result `stale: true`; the runtime warns once per tool on
  stderr: regenerate); it fails with `stale`, exit 2, when they do not fit.
  A running script keeps its old module; the next import gets the new one.
- A server's `list_changed` notice re-lists its tools (coalesced: at most
  one listing per server per 2 s). In a session the model gets a notice
  and the modules are linked again; old hashes are pruned.
- `dun mcp gen <python|ts> <server> --out DIR` writes a copy outside the
  cache for your own project. It imports the `dun_mcp` / `@iodesystems/dun-mcp`
  runtime, which must be on the path where it runs. dun does not install it.

## Output, files, exit codes

stdout is the result; stderr is diagnostics.

| content | on the command line |
|---|---|
| text | printed |
| text over the limit, images, audio, embedded blobs | written to the out dir; the output shows `[image image/png 12KB -> /path]` |
| `--output json` | the whole result as JSON (content, `structured`, `is_error`, `files`, `hash`) |

Out dir: `--out-dir`, else the session's `<isoTmp>/mcp-out`. Files are
named `<tool>-<n>.<ext>` and never overwrite. The server writes only into
the session's `mcp-out` or its workspace (dund: the workspace or
`$DUN_HOME/mcp-out`), symlinks resolved; another `out_dir` is
`bad_request`. Under `--docker`, `/work/...` is not a host path: leave
`out_dir` unset. Text over 256 KiB is spilled
(the CLI's own limit without a session is 16 KiB).

| exit | when |
|---|---|
| 0 | result, tool did not set `isError` |
| 1 | tool set `isError` (Python/JS: `ToolError`); `not_allowed`, `tool_off`, `unavailable`, `upstream`, `timeout`, `too_large`, `internal` |
| 2 | usage; unknown server or tool; invalid args; `stale` |
| 3 | `needs_login` |
| 4 | no socket |

Timeouts: `mcp.call` 120 s by default, 30 min at most. `--timeout`, the
runtimes' `timeout=` / `timeoutMs`, or `DUN_CTL_TIMEOUT` change it. A
call has no progress output until it ends.

## Auth

Only you log in: `dun mcp login <server>` (or `/mcp login`). It opens the
OAuth flow in dund (one token for every session, refreshed there). A call
never waits on a login: a server with no usable token fails at once with
`needs_login`, exit 3, naming that command. A token that can refresh is not
a login; the call goes on. The model cannot log in, and a server's
headers, bearer, env values and URL queries never appear in a listing or an
error (they are redacted).

## Security model

- Two sockets. A session's `$DUN_CTL` (token `DUN_SESSION_TOKEN`) serves
  that session's servers and switches, and works with no dund. dund's
  `$DUN_HOME/mcp.sock` (mode 0600, peer uid checked, token
  `DUN_MCP_TOKEN` or `$DUN_HOME/dund/mcp.token`) serves your global and
  project servers to your shells.
- A session's commands never fall through to dund's socket. If `$DUN_CTL`
  does not answer, exit 4. Host commands run by the model have
  `DUN_MCP_TOKEN` blanked.
- Only you edit session scope. `mcp.scope` takes only the person token
  (`$DUN_HOME/run/<session>.person`, 0600), which no exec env carries and
  no container mounts; bash's `DUN_SESSION_TOKEN` (the model's, a
  sub-agent's) gets `not_allowed`. On Linux a request from a container is
  refused with any token.
- Switches bind: an off server or tool is listed as off and refused
  (`tool_off`).
- On the host this is not a boundary. A model's command runs as your uid and
  can read the token files. Docker is the boundary: `--docker` mounts
  neither dund's socket nor `$DUN_HOME`, only the session socket and the
  read-only lib dir. Do not add a mount that covers `$DUN_HOME`.

## Session servers

- A scripted server's tools (the default) are not in the model's tool
  list; the model reaches them through bash (`dunctl mcp`, Python, JS). A
  direct server's tools are also in the list (`docs/sessions.md`), and bash
  still reaches them. With none direct the list stays bash, read and write.
- The system prompt gets one section, made at session start:

  ```
  MCP servers: `dunctl mcp <server> --help` lists a server's tools; Python
  `from dun_mcp.servers import <server>`; JS `@iodesystems/dun-mcp/servers/<server>`.
  - filesystem (14 tools): Secure file operations
  - playwright (21 tools): Browser automation
  - jira (needs login)
  ```

  A direct server's line ends ` (direct: tools in your list)`.

  Form `- <id> (<n> tools | 1 tool | off | needs login | starting | starts on
  first use | not available: <why>): <description>`. No tool names or
  schemas. Later changes arrive as a notice in the same form, an aside
  (it never wakes an idle session).
- The description (60 characters at most) is, in order: `description` in the
  server's `mcp.json` entry; dun's own text for built-in extensions; the
  first sentence of the server's `instructions`; its title or name. Write a
  `description` for any server whose own text is vague.
- There is no shell server: mcpshell and `eval` were removed
  (`decisions.md`, "mcpshell and eval removed"). A server stored with
  `"via": "shell"` is scripted, reached here like any other.

## Limits and known gaps

- Tools only: no resources, prompts, sampling or elicitation. No streaming
  or progress.
- `inputSchema` arrives normalized (type, properties, required filled in).
  Parts the generator does not model become `Any` and are checked by the
  server only.
- Tool titles are not carried; the name and description are.
- Python: `python -I` ignores `PYTHONPATH`, so isolated mode cannot import
  `dun_mcp`. Use plain `python3` or `sys.path.insert`.
- Node: the bare import `@iodesystems/dun-mcp` needs a hook loaded through
  `NODE_OPTIONS=--import .../register.mjs`: Node >= 18.19 (or >= 20.6 on 20).
  dun sets it only where the node accepts it. Else import from
  `$DUN_MCP_JS`: `await import(process.env.DUN_MCP_JS + "/servers/x.js")`.
  CJS `require` uses `NODE_PATH`.
- Bun: the hook is untested. Import by `$DUN_MCP_JS`.
- Args over 1 MiB do not fit a request: put them in a file the tool reads.
- One call writes at most 256 files and 256 MiB into the out dir; more is
  `too_large` (exit 1).
- `--session` edits need a session socket and its person token file; a
  bare shell has no socket, a container has no token file.
