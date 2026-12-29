# MCP servers, tools and project state

Why the tool-server layer is built the way it is. Short rules on startup,
rebuilds and config files: "Tool servers and extensions" in `decisions.md`.
Switch scopes (session, project, global): `internal/mcpserver/scope.go` (resolution), `internal/harness/mcpscope.go` (setters, follow).

**Where dun's tools come from** (USER 2026-11-18, `decisions.md` "dun
manages its tools under DUN_HOME"; `internal/mcpserver/tools.go`).
poly-lsp-mcp and raglit are resolved, in order:

| source | where |
|---|---|
| override | `$DUN_POLY_LSP_MCP`, `$DUN_RAGLIT`; else `"tools": {"<name>": {"path": "…"}}` in `$DUN_HOME/mcp.json` (env wins); a server entry whose `command` is a path is used as it is |
| pinned | `$DUN_HOME/tools/<tool>/<version>/<goos>-<goarch>/<tool>`, the version this dun pins; else the newest kept copy at or past Min |
| missing | the server is off, with the `dun doctor` hint |

PATH and dun's own directory are not searched for these. A release build
fetches a missing pinned copy when a session first starts the tool (one
quiet "fetching …" line, then the outcome); any other build does not, and
`dun doctor --fix` go-installs it into the same directory. `dun doctor`,
`dun tools` and `dun ps` show each tool's source and path.

`/rag` (USER 2026-10-28; it was `/raglit`) is the search indexes as a switch
table: every index raglit lists (`raglit index --list --json`), each on, off
or unset at the global, project and session scopes, the nearest scope that
says deciding (`internal/harness/attach.go`, `internal/harness/indexkind.go`). Unset everywhere, this project's
own indexes are on and every other one off. What is on is what the model's
`docs_search`/`get_document` read when they name no index, and what proactive
surfacing reads. Above raglit's rows is dund's project index, which has no
switch (`rag.md`, "/rag").

Search tools (USER 2026-11-17, `decisions.md` "Retrieval: dund default,
raglit add-on"): `search` is dund's, over this project's code and docs, in
every session with a dund link; `docs_search` is raglit's search (its tool
is `search` on the server; `modelToolName` renames it), with `/rag on`;
`session_search` is this session's folded history in dund's `sessions`
index. Exactly one tool is named `search`. One of the project's own switched off turns `<project>:*`
into its indexes named one by one (raglit's list, cached). The raglit
server's own switch stays in `/mcp`; its verbs (`setup`, `watch`, `include`,
`workspace`, …) are `/rag <verb>`, and `/rag status` is the capability report.

`/file` (USER 2026-10-28) is the paths outside the workspace the file tools
may use, switched the same way (`internal/harness/fileadd.go`): each scope (`paths.json`
global, project, and the session's sidecar) may name a path, with on/off, a
mode (read, the default, or write) and, for a directory, index (on by
default). The nearest scope that sets a field decides it. A file call for a
path no scope opens, or a write to one open for reading only, pauses the
turn and asks the person (`fileaccess.go`, decisions.md "File access asks in
the turn"): yes for this session, this project or everywhere opens the path
the call named at that scope (for writing when the call writes, unindexed)
and runs the call once; a no, or the person's own words, is the call's
error. With nobody to ask (a sub-agent, `--non-interactive`) the call is
refused with the `/file add` or `/file mode` command, and in a round dun
added the refusal says to block the ask with it. A read-only workspace keeps
`file_edit` and `file_write` listed; they refuse with `/file mode . write`. An indexed directory is watched by raglit into an
index of its own (`file-<name>-<hash>` in this project's namespace) and
switched on in `/rag` at the same scope; index off switches it off there and
keeps it. A session's old `<session>.files.json` list (read and write) is
read into its `paths.json` once.

A global switch (on/off, mode, a tool, a server added or removed) is a write
of `~/.dun/mcp.json`, and every session follows it. A turn re-reads the
layers at its start (`followServers`), and under dund the write is also
announced: the engine sends a `servers` peer request, dund forwards
`ServersChanged` to the owner's other loaded sessions, and an idle one
re-reads at once and sends its clients the new states
(`FollowServersIfIdle`). A busy one waits for its next turn, because
reconciling can restart a server a call is using. A session or
project switch still wins where it is set (USER 2026-10-28).

## Servers: scripted or direct

Every server dun runs is connected by dun (or by dund's gateway). Its mode
(`mcpserver.Spec.Via`) only decides what the model is offered: scripted (the
default) — bash reaches its tools through mcpx (`docs/mcpx.md`), no schema in
the request — or direct — its tools are also in the model's tool list.
The stored values are `"shell"` (scripted) and `"direct"`; `"shell"` is the
value from when mcpshell hosted scripted servers inside its `eval`, kept so
existing files load (`TestResolve_ViaShellLoadsAsScripted`). mcpshell, the
`eval` tool and the shell built-in were removed on 2026-11-30
(`decisions.md`, "mcpshell and eval removed").

- Servers other than the built-ins get tool names `<id>__<tool>` (two
  servers may share a tool name). Built-in names stay unprefixed.
- A direct server's tools get `title_for_user` in their schema like dun's
  own (`decisions.md`, "title_for_user"), and dun takes it out of the
  arguments before the call goes to the server: a server never sees it. A
  tool whose schema already has a `title_for_user` keeps its own, and its
  argument. A scripted server's tools are reached through bash, whose own
  call carries the line.

## Switches own connections, mode only exposes (2026-11-30)

Per-server mode: `docs/sessions.md`, `docs/decisions.md`. The legacy
profile was retired; this is the model dun follows.

- **on/off owns the connection.** The switch at each scope (global, project,
  session, run flag) starts and stops it. Unset global is off (D6);
  the mode no longer feeds on/off.
- **Mode never reconnects.** `via`: shell or unset = scripted (mcpx only),
  direct = also in the model's tool list. Changing it is 0 stops, 0 starts
  (`TestMode_ExposureOnlyNoChurn`); only the
  list and the prompt change. Built-ins take either mode (D4); an agent
  instance takes either mode.
- **Instance change = stop + start.** Another connection.
- **Instance validity (D3)**, by the scope that switched the server on
  (`mcpserver.InstanceValid`):

  | on at | shared | tree | agent |
  |---|---|---|---|
  | global | yes (default) | yes | yes |
  | project, session, run flag | no: runs as tree | yes (default) | yes |

  The setter refuses shared for a server on below global and says why. A
  stored shared runs as tree. A stored `session` (the name before 6c)
  reads as `tree`. A built-in keeps its fixed instance.
- **D6 migration.** The default profile once read unset global as on for a scripted
  server. It now reads unset as off. `MigrateGlobalOn` runs once at a
  root's start: each server on at global only for being scripted gets
  an explicit global on; `lean_migrated: 1` in `$DUN_HOME/mcp.json` records
  it and it never runs again. Only the global layer is read.
- **`/mcp mode`** takes `direct|scripted|unset` and replies with the
  effect, or that the mode is unchanged. TUI `m` cycles scripted and direct
  where the mode is decided; `i` cycles only the instances valid for the
  enabling scope.

## One connection per server: dund's gateway (2026-11-06)

USER 2026-11-06: "global/shared mcp servers actually init as many times as
they are used in dun sessions -- we need dun to hold ONE connection for a mcp
server, and then route request/responses to the dun agents transparently,
such that /mcp add something_requiring_auth doesn't force the auth restart to
happen X active sessions -- this should also save startup time and memory."
Then: "it should work in mcpshell, and we should be able to toggle if it's
shared or per-session, or even per-subagent", and the switch set: "global,
project, session, (scripted, standalone), instance: (shared (default),
session, agent)".

**The switch.** `instance` is a third per-server switch beside on/off and
mode, set at global, project or session scope; the nearest scope that sets
it decides, as `via` does (`mcpserver.Scopes.Instance*`, `mcpserver.Spec.Instance`,
`SessionServer.Instance`). `/mcp instance <id> shared|tree|agent|unset
[--global|--project|--session]`, and a column in the `/mcp` table.

- `shared` (default): one connection in dund for every session and
  sub-agent whose resolved spec is the same.
- `tree`: one connection in dund per coordinator's tree: the root found
  by SpawnedBy, and every session it started, at every level (a brief's
  children, plan owners). dund sets the tree in the key from its registry
  (`mcpgw.go`); the engine's own value is not read. A session that started
  none is a tree of one. An in-process sub-agent shares its parent's
  manager.
- `agent`: one per session and one more per in-process sub-agent. The
  session's is the engine's own; a child's is a gateway key of its own
  (the session and the agent's path, "2" or "2.1") under dund, else the
  child's own start. It runs in a manager of the child's under the same
  server id, so the tool names the model sees do not change, and stops
  with the child.

Why tree (6c, measured; docs/notes/inc6-ischild.md "MCP per child,
measured"): a brief's child is a session with its own engine, and a
per-session poly-lsp proxy is 26.5 MB PSS per child. Keyed by tree, the
children of one coordinator share one proxy in dund.

Isolated sub-agents (USER 2026-11-06): an in-process child in a folder of
its own (isolation worktree or docker, or a spawn's `dir`) resolves its
servers against that folder. Each
server whose args or env name `{{workspace}}` (poly-lsp's manifest does) is
then an instance of its own for that folder, by the same rule as any other:
`shared` with the folder in the key (its spec names it) is one per
workspace, and poly-lsp's daemon gives it a root of its own. A server not
keyed on the workspace (raglit, a remote one) stays the parent's. A child
in its parent's folder keeps its parent's servers, as before (`childOwn`, `internal/harness/servers_share.go`).
A child's own instances start with it and do not follow a later switch in
the session; the next child, or the child's restart, reads the switches
again.

Not switchable: the built-in servers. Each built-in is one implementation
of the `Builtin` interface registered in one table
(`internal/mcpserver/builtin.go`), and declares its fixed instance there
(`Instance`); the refusal reads it, and the `/mcp` table shows it as
`<instance> (built-in)` (USER 2026-11-06). The same interface gives a
built-in's server for a workspace, whether a start probes its binary for
the index protocol, and what a start adds to its argv: the start path
(`startServer`) asks it and compares no server ids.

- poly-lsp: `workspace`, fixed, not one of the switch's values. Under dund
  it is the gateway's, keyed by its spec (which names the workspace) and
  the tree: one proxy per coordinator's tree and workspace. With no dund
  the engine starts a proxy per session. With `--daemon` the proxies share
  one daemon, which keeps one index and one LSP fleet per root.
- raglit: `shared`. `raglit serve` is a thin per-session client of the one
  per-user raglit daemon, which holds every project's index.
- structure: `session`, fixed: the engine's own, never the gateway's.
  `dun mcp structure` (docs/structure-mcp.md) from dun's own binary, with
  the session's plan file (`StartHost.PlanFile`), whose edits it checks.

Any mode may take any instance. With no dund (a test, a bare `dun
--engine`), `shared` and `tree` act as the engine's own.

**A session's servers are its grant's** (docs/security.md "Who enforces a
grant"). A root may run every server. A spawned session runs the ids its
spawner's grant named (`--mcp-servers`, set by dund at start; a built-in is
a server id too): the engine starts no other, `dun mcp add|enable
--session` of another is refused (`CodeNotAllowed`), and dund refuses its
`mcp_share` of another with `mcp_share: server <id> is not in this
session's grant (granted: …)`, before any upstream starts.

In the TUI's `/mcp` table, `i` cycles the instances valid for the scope that
switched the server on (D3 above); `m` toggles scripted and direct. Both
write at the
scope that decides the selected row's value now (global when nothing sets it;
the hint names it, "m mode at global"), so a globally configured server stays
global. `M` then g/p/s picks one scope for every row until changed. When a
write at a broader scope cannot change what the row does, because a project's
or session's value still decides, the flash names that value and the keys that
unset it.

**Default mode.** A server no scope sets a mode for is scripted. The
global default `/mcp default standalone|scripted` (2026-11-16, stored as
`"default_via"` in `$DUN_HOME/mcp.json`) was removed with mcpshell: dun
never read it, and honouring it would turn every server of a
`default_via: "direct"` user direct. The one-time migration
(`MigrateGlobalOn`) still reads it. A global direct set with `/mcp mode
<id> direct --global` is stored as `"via": "direct"`; `unset --global`
removes it.

`/mcp add` with an id that exists replaces its definition and keeps its mode
and instance when the new entry names none.

**The key** is the spec as the engine resolves it: the command as resolved (dun's
pinned copy or an override for its own tools, PATH for others),
args (placeholders expanded, so a `{{workspace}}` server is per workspace),
env with `$NAME` values read, url, headers and bearer resolved, the oauth
block, the timeout. dund starts engines in its own directory, so a stdio
server's working directory is the same for every session and is not part of
the key. Two sessions that resolve a server differently get two
connections; `agent` adds the session and the agent number to the key,
which is what makes it its own.

**The data path** is MCP. dund serves each shared server as a Streamable
HTTP endpoint on a loopback listener (`127.0.0.1`, a random port, the path
naming the key) and each client gets its own bearer, so the engine's
manager connects to it as to any remote server, with no new
transport and no change to agentkit. dund holds the one upstream connection
(agentkit's `mcpmgr`, as an engine does) and answers `initialize` from the
upstream's handshake, `tools/list` from its tools, and forwards
`tools/call`, `resources/*`, `prompts/*` and `ping`. A tool's result is
forwarded as the upstream sent it (2026-11-27, mcpx: content blocks,
`structuredContent`, `isError`), and `tools/list` carries each tool's
`outputSchema` and `annotations`, so a client through the gateway reads
what it would read from the server. Before, it was the text agentkit
renders. dund's mcp socket (`docs/mcpx-protocol.md`) calls the same
upstreams, without the HTTP hop.

**The control path** is the engine's stdio to dund (peer op `mcp_share`):
the engine sends the resolved spec and the instance; dund answers with the
endpoint's URL and a bearer for this client. The engine reads dund's
replies from the moment its peer link exists, before `harness.Start`: a
shared server starts inside Start's server grace and waits on that reply.
Until 2026-12-27 replies waited behind the handler for dund's other peer
frames, installed after Start, so a shared server never answered within
the grace and every start under dund waited all 5 s of it. Nor does a
user message stop the reader: dund writes a session's first message before
it answers `mcp_share`, and nothing takes a message before Start returns,
so the message waits in the input's queue (`inputStream.uq`) and the reply
behind it is read at once (2026-12-28). dund counts each client
against its session; a client's `DELETE` (the manager's close) and the
engine's exit release it. The upstream stops a grace period after its last
client is released, so a server switched off and on, or a session resumed,
does not pay the start again.

**Auth.** dund already holds every OAuth token (`internal/oauth/oauthbroker.go`); the
gateway's upstream asks the broker directly, so an OAuth server logs in once
for every session. A login's URL goes to the session that started the
upstream, and to every session attached while the login waits, as the
`mcp_login` event. The engine runs no OAuth for a shared server.

**Notifications** the upstream sends (`notifications/*`: tools changed, log
messages) go to every attached engine over its stdio (`mcp_notify`), which
hands them to its manager's handler as if its own server had sent them.

**Start and failure.** The first client's `mcp_share` starts the upstream
and waits for its handshake and tools, under the spec's timeout; later
clients get the running one at once. An upstream that exits is dropped; the
next `mcp_share` starts it again, and an engine whose call fails because the
gateway has no such server asks again once. A dund upgrade stops every
engine, so nothing outlives it.

**Code.** The gateway (endpoint, upstreams, clients, grace, OAuth through
the broker, notification fan-out) is `internal/harness/gateway.go` in package harness, beside the
broker and the start code it reuses (`waitServerTools`, `brokered`); dund
wires it (`internal/dund/mcpgw.go`: the peer ops `mcp_share` and
`mcp_release`, `mcp_login` to the sessions, `mcp_notify` to the engines,
release on the engine's exit). The engine's half is `internal/harness/servers_share.go`.

- The grace is `GatewayGrace` (2 minutes; a var for tests).
- A client is one bearer. Its MCP sessions (`Mcp-Session-Id`) are checked
  on each request; an unknown bearer, or a session id it did not open, is
  404 `no such server`. `mcp_release` gives a bearer back for a client that
  will not send `DELETE` itself.
- `tools/call` answers the text agentkit rendered; a tool error stays one
  (`isError`), worded as a direct server's. An upstream call that fails with
  a closed transport, or a remote that ended its session, drops the upstream.
- "Asks again once": the engine's dispatcher sees `HTTP 404 from <the
  endpoint>`, stops the server, shares again, starts it, and repeats the
  call (`regainShared`).
- A changed instance restarts a running server (the other connection).
- What a shared stdio server writes to stderr goes to dund's log, not the
  engine's activity log for it.

## Tool cost and toggles

`/mcp` and `/mcp tools` show per server `N tools - ~Xk tokens - M hidden`; each
tool's wire JSON is priced by the calibrated `promptMeter`. This is the meter
estimate, not the exact `/context` count (which covers enabled tools only). At
5k tokens or more a hint suggests hiding some or, for a direct server,
making it scripted. Engine control `mcptools` ("<id>" or "toggle <id> <tool> on|off")
answers with an `mcp_tools` event, so TUI and web share it.
Engine control `skillfile` (JSON `{"skill", "file"}`) answers with
a `skill_file` event: one file of a skill for the /skill reader, confined
to the skill's folder, with the folder's file list and its @includes' text.

- To leave one tool out (an A/B test, say poly-lsp's `node_edit`), name it
  in the server's `disable` list in a config file: `{"servers":[{"id":
  "poly-lsp", "disable":["node_edit"]}]}` in `dun.json` (omitted fields
  inherit, so nothing else is restated). The tool is not sent to the model.
  No env var does this; `/mcp tools poly-lsp` toggles it for the session.
  Test: `TestFilterTools_ConfigDisablesOneTool`.
- Disable entries may be globs (`path.Match`). Re-enabling a tool a glob hides
  is refused (edit the glob).
- Each scope stores its own list. **An emptied list is written as `[]`, not
  omitted**, so it still overrides a lower layer. A single tool switched at
  project or session scope overrides a project deny-list.

## Remote servers and OAuth

Transport: agentkit's mcpmgr speaks Streamable HTTP (POST per message, JSON or
SSE reply, `Mcp-Session-Id`, `MCP-Protocol-Version`, DELETE on close, headers
on every request). The older HTTP+SSE transport and the server-initiated GET
stream are not built. `url`, `bearer` (`$NAME` reads the environment at use,
never written resolved) and `headers` are on the spec.

OAuth (`mcpserver.Spec.OAuth`; `internal/oauth/mcpoauth.go`, `internal/harness/servers_oauth.go`). Targets that
shaped it: Snowflake's managed MCP (401 -> RFC 9728 -> RFC 8414, no dynamic
client registration, pre-registered client and **exact** redirect URI),
Superset (validates an external IdP's JWT; with Google that is the ID token),
and corporate tools behind a login gate.

- **Discovery**: the configured issuer, else the 401's `resource_metadata`
  (else the well-known URL) -> protected-resource metadata (its `resource`
  must cover the server URL, path prefix allowed; otherwise the login is
  refused, so one server cannot obtain a login meant for another) -> first
  authorization server -> its metadata.
- **The client** (`internal/oauth/oauthauto.go`; USER 2026-10-29: "auto-register dun, if
  that doesn't work, we ask for clientId"). A `client_id` in the oauth block
  is used as given. With none, in order: an authorization server that says
  `client_id_metadata_document_supported` (ElevenLabs) gets dun's URL,
  `https://dun.iodesystems.com/oauth/client.json` (`site/oauth/client.json`;
  its redirect URI is the default port's, so only with that port); one with
  a `registration_endpoint` gets a public client dun registers once (RFC
  7591) and keeps in `$DUN_HOME/oauth/<id>.client.json`; neither, and the
  login fails with the redirect URI to register and "set oauth.client_id".
  `/mcp add` of a URL with no credentials that answers with a 401 Bearer
  challenge naming `resource_metadata` gets an empty oauth block, so a
  person types only the URL. Google has neither: its client is registered
  by hand.
- **Redirect**: a loopback listener on a fixed port (default 33418,
  `redirect_port`), `127.0.0.1:<port>/oauth/callback`, because the redirect is
  registered exactly. Another process logging in to the server holds the
  token file's lock, so this one waits on the lock instead (below); a port
  still busy then is another program, or a dun that takes no lock, and this
  one waits for a token to land in the shared token file. Loopback only
  works where the browser and the engine share a host; a web login through
  dund's public callback is not built.
- **Login URL is surfaced** (`mcp_login` event, TUI line, plain-mode stderr)
  and also opened (`OpenBrowser`, off with `DUN_NO_BROWSER`), because the
  engine runs under dund, often with no display, and the person is wherever the
  TUI is. The login runs before the handshake, so it is outside the discovery
  timeout.
- **Resource and audience**: `resource` defaults to the discovered resource;
  with an explicit `issuer` it defaults to none, **because Google rejects
  unknown parameters**; `"none"` omits it; any other value is sent as given.
  `send` chooses `access_token` or `id_token` for the Authorization header.
  Nonce and `aud` are checked for ID tokens; the signature is not, because the
  token came straight from the token endpoint. Google needs `auth_params`
  `access_type=offline` (and `prompt=consent`) for a refresh token.
- **Token exchange**: a public client sends its id; a confidential one uses
  basic auth when the server lists it or lists nothing (RFC 8414's default),
  else post.
- **Storage**: `$DUN_HOME/oauth/<id>.json`, 0600, with issuer, token and
  revocation endpoints, auth method and resource, so a refresh needs no
  discovery. One OAuth client per server id; the file is shared by every
  session of the user. Tokens are plaintext (no keyring).
- **The token file's lock** (`$DUN_HOME/oauth/<id>.json.lock`, flock;
  Linux and macOS): every refresh and its save, every 401 and every
  interactive login runs under it, across processes, and so does a logout
  (waiting 5 s at most). Whoever takes it re-reads the file first and uses
  a token another process stored meanwhile, fresh and not the one a server
  just refused; only else does it refresh. **A server that rotates refresh
  tokens sees one refresh**: a second refresh with the spent token is
  refused, and a server with reuse detection revokes the family, logging
  every session out (2026-12-16, two sessions on one host). A login holds
  the lock while the person is in the browser: a process that needs one
  meanwhile waits (bounded by the login's 5 min), shown as a login another
  session started, and takes the token it stored. A refused refresh marks
  the refresh token dead only when the file still holds it. The in-process
  mutex guards only the cached token, and is not held while waiting on the
  lock, so `/mcp` does not wait out another process's login.
- **Refresh**: 60 s before expiry and on a 401; if refresh fails, interactive
  login bounded at 5 min. **A 401 within 30 s of a login is an error, not
  another browser tab.**
- **dund holds the tokens** (`internal/oauth/oauthbroker.go`, `internal/dund/oauth.go`; USER
  2026-10-29). Under dund, an engine runs no OAuth client of its own: it asks
  dund over its stdio (peer op `oauth`: token, ensure, unauthorized, login,
  logout, status), and dund keeps one client per server for every session.
  So one process refreshes (a server that rotates its refresh token cannot
  lose one to two engines racing), and one login serves every session. The
  login's URL goes to the asking session as an `mcp_login` event, and to a
  browser on dund's machine; the login finishes there (the redirect is its
  loopback). The engine keeps the token until it is about to expire or is
  refused; an `unauthorized` names the refused token, and dund refreshes only
  when that is still its current one, so ten engines' 401s are one refresh.
  With no dund (a test, a bare `dun --engine`) the engine's own client works on the
  token file as before. dund is not the only writer even so: `dun mcp
  login|logout`, `dun oauth token` and a one-shot `dun mcp call` with no
  dund answering run their own client on the file, and the broker makes a
  new client when a request's spec differs from the last (a client secret
  resolved in another environment); the file's lock keeps all of them to
  one refresh.
- **`dun oauth token --spec <base64 id, url, oauth> [--session <id>]`**
  prints an OAuth server's bearer: it asks dund over its socket (`oauth`
  command), or, with no dund, refreshes from the token file itself.
  `MCPSHELL_AUTH_RETRY=1` and `MCPSHELL_AUTH_REJECTED` (the variables
  mcpshell set when it ran this as a scripted server's `auth_cmd`) say the
  last token was refused. Nothing in dun runs it now; it stays for any
  program that takes a bearer command.
- **Login gate diagnosis** (`internal/oauth/mcpgate.go`): a server behind Google IAP,
  Cloudflare Access or oauth2-proxy answers with a redirect or an HTML login
  page, which used to surface as a JSON decode error or a discovery timeout.
  An unauthenticated `initialize` is sent without following redirects; a 3xx
  to another host or a login-looking path, a 200 `text/html`, or IAP's
  `X-Goog-IAP-Generated-Response` header is reported as a gate with the fix
  (IAP: Google ID token with the IAP client as audience; Cloudflare:
  `cloudflared access token` into a `cf-access-token` header). A 401 with
  `resource_metadata` on a server with no `oauth` block says to add one.
  A gate that answers 401 without the IAP header reads as an OAuth server.

## MCP docs, skills and prompts

(USER 2026-10-21.) Agent Skills plus MCP-served ones; docs ingested on add and
on refresh; servers saved for every project; HTTP transport built in agentkit.

- **Docs** (`internal/harness/mcpdocs.go`): a server's text resources are copied into
  `$DUN_HOME/mcp-docs/<id>/` and raglit index `mcp-<id>`, so the proactive
  search surfaces the matching one without the model knowing to call a tool.
  The copy runs on `/mcp add` and `/mcp refresh <id>` only, not every session:
  listing and reading every resource is network traffic nobody asked for.
  A resource the server stops listing is forgotten.
- **Skills** (`internal/harness/skills.go`): the format is Agent Skills (a directory with
  `SKILL.md`, frontmatter name and description). Only name and description ride
  each request; the body costs tokens when the model calls `skill`. Sources
  lowest first: `~/.claude/skills`, `$DUN_HOME/skills`, MCP resources
  `skill://.../SKILL.md`, the project's `.claude/skills`, then `.dun/skills`.
  The `skill://<name>/SKILL.md` layout is an assumption; there is no MCP
  standard. A local skill directory is a host path, so scripts in it are not
  visible to a Docker exec backend.
- **The skill list belongs in the `skill` tool's description, not the system
  prompt.** Measured (n=1 each): with the list in the system prompt the model
  did not load the matching skill for "triage ticket"; with the list in the
  tool description it loaded it first and followed all three steps. The model
  matches a task to the tools it has and never to a skill listed elsewhere.
- **Prompts** are `/<server>:<prompt>` slash commands.

## File tools

`agentkit/files` is mounted in `rebuildTools` next to exec (`internal/harness/files.go`):
`file_read`, `file_edit`, `file_write` on by default; `file_grep`,
`file_list`, `file_delete` and `file_move` opt in. USER wanted a toolset "minimal,
configurable, but efficient and complete". Why: without them the model reads
with `cat`, edits with `sed` and heredocs, and searches with `grep -r` through
exec, with unbounded output, no line numbers and an exit code as the only
receipt of an edit.

- Root is the session working tree (the worktree when one is in use), so a path
  that climbs out is refused unless `/file` opens it, or the person opens it
  when asked (above). Docker sessions work on the same tree through the
  mount.
- `file_edit` takes several replacements in one call (`edits: [{old, new},
  …]`, agentkit). The prompt line says to put several changes to a file in
  one call rather than a sed or python script, and to run builds and tests in
  an exec call of their own (USER 2026-11-18: 18 exec edits did both at once).
- Rebuilt on `Rehoist`, **kept across other rebuilds so read-tracking survives**
  (write's overwrite guard refuses to overwrite a file not read).
- Config is the `files` section of any dun.json layer, field by field;
  `tools: []` is off, `null` inherits (so no `omitempty`), `ignore` accumulates.
- `AfterWrite` is not wired: poly-lsp-mcp watches the tree itself (fsnotify,
  200 ms debounce), with `Index.LookupExisting` as the backstop for a missed
  event.
- **grep and list are not defaults** (2026-10-27, agentkit v0.14): `file_read`
  lists a directory and, with `grep`, searches a file or a tree, with the same
  engines and output. USER: "I thought it would be file_read(path, grep)". A
  benchmark had dun's model read the last 120 lines of a 218 KB CI log (~5.8k
  tokens, carried for four more requests) where pi's model grepped it for 265
  chars; a search in the tool the model already reaches for is one it makes,
  and two fewer definitions ride every request. A head or tail read of a file
  of 64 KB or more ends with a one-line note to grep it. A config that names
  grep or list still gets them, and the TUI renders `file_grep`/`file_list`
  steps as before.
- Sub-agents get the same set; no read-only research role exists to hook.
  The system prompt has one line naming the held file tools and preferring them
  to exec.

## Project registry and config layers

(USER 2026-10-22.) "we don't want to pollute git trees and we cannot tell
people to use dun": no `.dun/` created in a repo, no `.gitignore` entry asked of
anyone. Code: `internal/project/project.go`, `internal/mcpserver/config.go` (`serverConfigPaths`).

- `$DUN_HOME/projects.json` maps a key or an absolute source dir to an id,
  written temp-and-rename under flock. State lives in `$DUN_HOME/projects/<id>/`
  (`dun.json`, `dun.local.json`, `worktrees/`, `overlays/`); sessions,
  memory notes, strategies and dund's memories index are under the id too
  (`project.Stores`).
- **The id is minted at first sight** (`<slug>-<6 hex>`), not derived from the
  path: a path hash is unreadable by a human, and a bare directory name
  collides between two checkouts of one repo. It used to be found by path,
  so a moved repo got a new id and its old state was orphaned. Since
  2026-12-09 (decisions.md, "Project identity") a directory is found by, in
  order: a **group** assigned to it or an ancestor (`dun project group <dir>
  <name>`, `--clear`, `dun project groups`); its **repo's root commit**, as
  raglit's project id; its **path** when it is not a repo with commits. A
  moved clone keeps its id. `dun project list --orphaned` lists what no
  directory resolves to, and `dun project relink <old> <new>` gives it to a
  directory or renames it to another id; never merging two states, and
  refused while dund runs.
- **Two clones of one repo share the project.** The first seen is its home;
  another clone is treated as a linked worktree always was: it reads the
  project's settings, sessions and memory, and writes what is about itself
  (switches, `paths.json` grants on its own absolute paths, `acp.json`,
  session worktrees) to its own overlay. A clone that had state of its own
  under an older id keeps it, and is told how to move it.
- A git worktree of any kind maps to its source repo's id through
  `git rev-parse --git-common-dir`, and what dun writes for that worktree goes
  to an overlay that wins over the project's. Bare repos and submodules stand
  for themselves.
- **Config layer order**, lowest first: built-in, `$DUN_HOME/mcp.json`, repo
  `dun.json`, repo `.dun/dun.json`, repo `dun.local.json`, repo
  `.dun/dun.local.json` (older layout), project state, overlay; the session
  sidecar is above all. Reading never registers a directory.
- **Repo-side files are read-only to dun.** A project may commit `dun.json`,
  `.dun/dun.json` and `.dun/skills/` on purpose, so dun reads them and never
  creates them. Everything dun writes goes under `$DUN_HOME/projects/<id>/`.
- `go.mod replace => ../x` still resolves through a mount symlink beside the
  worktree; go.mod is never rewritten. Discovery reads `replace ( ... )` blocks
  and mounts `../x/sub` as `x`. `replace` that climbs past the worktree's
  parent, and a go.mod not at the repo root, do not resolve on the host.
- Migration: on first sight `.dun/dun.local.json` is
  **copied** in (the original is the user's file in the user's tree), logged
  once. Old `<repo>/.dun/worktrees/*` is still listed, reused and pruned;
  nothing new goes there.
- A `/rag auto` made in a linked worktree belongs to that worktree (its
  overlay); pruning a session tree also removes its overlay.
- poly-lsp-mcp keeps its index cache out of the repo: the daemon under its
  own home, an in-process (`--no-daemon`) index at
  `$XDG_CACHE_HOME/poly-lsp-mcp/<dir>-<hash of the root>/cache.gob` (since
  poly-lsp-mcp v0.1.0; it has no flag for the path). It would fall back to
  `<root>/.poly-lsp-mcp/cache.gob` only with no user cache dir at all (no
  `$XDG_CACHE_HOME`, no `$HOME`); dun then starts it with
  `XDG_CACHE_HOME=$DUN_HOME/cache` (internal/harness/polycache.go). The
  pruner still ignores a `.poly-lsp-mcp/` an old build left behind.

## dun's own tools in /mcp

/mcp lists dun's built-in tools beside the servers as a single always-on
group, `dun:core`, holding bash, read and write (signal_state falls into it
by the ungrouped-tool fallback). The row shows its tool count and cost, and
`t` lists its tools; turning the group or any of its tools off or unset, at
any scope, is refused as always-on. There are no other `dun:*` groups and no
`builtins.json`: the row is display only, since bash, read and write are
declared unconditionally (internal/harness/builtins.go).

## /lsp: the language servers (2026-10-29)

(USER 2026-10-28.) `/poly-lsp` became `/lsp` (`/poly-lsp` still routes to
it), and bare `/lsp` is a table like `/mcp`'s and `/rag`'s: one row per
language poly-lsp-mcp knows (`poly-lsp-mcp lsp list --json --root <ws>`,
v0.4.0), its child language server found or not (with the install hint),
where the language comes from (builtin, user, project), off by default,
format on edit.

- **Switches** (`internal/harness/lspkind.go`): each language on, off or unset at the global,
  project and session scopes, in `lsp.json` like the other kinds
  (internal/harness/switches.go). Unset, a language is on unless poly-lsp-mcp has it off by
  default. At spawn, a language switched off becomes `--lsp-off`, one off by
  default and switched on `--lsp-on`, to a build whose `mcp --help` lists
  them (`IndexSupport.LSP`). A change restarts a running code server. With no
  switch at any scope, `lsp list` is not run at spawn.
- **Custom servers** are poly-lsp-mcp's: `/lsp add <name> …` and `/lsp
  remove <name>` run `poly-lsp-mcp lsp add|remove` with the arguments as
  typed, which writes `servers.yaml` in its daemon home. dun never writes
  that file. Since v0.4.0 the shared daemon reads no `poly-lsp-mcp.yaml`
  from its start directory, so `lsp add` is the only way a custom server
  reaches it.
- `/lsp on <language>` is a language; `/lsp on` alone, or with a scope flag,
  is still the code server itself. exclude, include, budget, index-anyway
  and restart are the code index's, as before; `/lsp status` is its report.
- Not built: the per-client `--format-on-edit` / `--no-format-on-edit`
  switches (format on edit is shown, set by `lsp add --format-on-edit`), and
  the edit row's formatted / formatSkipped. Upstream limits: `--lsp-off` does
  not apply to node selectors or `/query`, and `--root-marker` is stored but
  unused.

## poly-lsp guards (2026-11-09)

Incident, 2026-11-09: on Carl's Mac, dun ran in `~/work/pr-analysis`, a
directory of many cloned repos. The model's `node_*` calls had poly-lsp index
all of it, and the machine went down twice. poly-lsp's gaps (no global child
cap, a didOpen of every file, a whole-root index bounded only by the 30 s
`--index-budget`, no daemon GOMEMLIMIT, no reaping when the daemon dies, a
PSI stop that does nothing on macOS) are fixed in poly-lsp v0.5.1. dun's
guards, which hold with or without those fixes:

- **No budget raise** (`internal/harness/indexstate.go` retryIndex). An index out of budget
  gets the obvious excludes (they can only shrink the index), else nothing:
  dun gives the person `/lsp exclude`, `include`, `budget`, and never raises
  `--index-budget` itself.
- **Child limits** (`internal/harness/lspsafe.go`): `--lsp-roots single`, to a build whose
  `mcp --help` lists it. dun's interim `--lsp-max-rss-mb 2048` and
  `--lsp-idle-stop 5m` are gone: v0.5.1 bounds the daemon by default (4
  children, RSS budgets, 10 min idle), the proxy ignores those flags with
  `--daemon`, and without it they force in-process mode. Override:
  `lsp_roots` in the server spec (project or global); dun writes none. The
  settings `lsp_max_rss_mb` and `lsp_idle_stop` are removed; a config that
  still has them loads, and the keys are ignored.
- **index-anyway is the person's** (`internal/harness/indexanyway.go`). A not-a-project root
  gets a line, not a question: an answer to `Config.Ask` can come from a
  model (`dun mcp`'s `dun_answer`) or a pipe. Only `/lsp index-anyway on`
  (a server command from a client) or the config file sets it; no tool does.
  Headless runs are always "not now".
- **Root guard** (`internal/harness/rootguard.go`, `internal/harness/codeguard.go`). Before poly-lsp starts on
  a root, dun counts repos to depth 3 and files to 50,000 (`git ls-files`
  in a repo, else a walk that skips what poly-lsp skips; 3 s at most). With
  3+ repos or over 50,000 files, poly-lsp starts on an empty placeholder
  root (tools listed, nothing indexed); a `node_*` call naming a path in one
  repo restarts it there, paths made relative to that repo; other calls are
  refused with the repo list. `index_anyway` lifts it. Cost, measured: 4 ms
  on dun's repo (860 files), 0.6 ms on 20 small repos, 0.6 s on a directory
  of 115 repos past the file cap (warm cache).
- **dund's code index** (`internal/harness/codesearch.go` codeIndexRoot) and the raglit
  workspace ingest skip a root the guard finds too big; logged once.
- `dun doctor` shows `poly-lsp-mcp status --json`: per root, the child LSPs
  running, their RSS, and the index's files.

## Your servers from a shell: `dun mcp <verb>` (2026-11-27)

`dun mcp list | status | tools <srv> | call <srv> <tool> [--flags | --json]
| gen python|ts <srv> [--out dir] | add | remove | enable | disable | login
| logout` (`cmd/dun/mcpcli.go`; protocol and lookup in
`docs/mcpx-protocol.md`). With no verb, or `serve`, `dun mcp` is still the
stdio server below: `claude mcp add dun -- dun mcp` keeps working.

- The socket: `$DUN_CTL` (the session's), else dund's mcp socket, else
  none (exit 4). Only `call` goes on with none: the server runs in the
  command's own process for the one call (`mcponeshot.go`), said on
  stderr. A dun session's command with no `$DUN_CTL` never uses dund's.
- `call`'s flags are made from the tool's schema (`internal/mcpx/argv`);
  `<tool> --help` lists them. `--output json`, `--out-dir`, `--timeout`.
  Images, audio and long text go to `--out-dir`, else a temp dir.
- `gen` without `--out` prints the module's path in dun's cache and
  writes nothing else; `--out` writes there and only there (dun writes
  nothing into a repo unasked).
- `add <id> [flags] <url | command [args…]>`, `remove|enable|disable <id>`,
  each at `--global` (default), `--project` or `--session[=<id>]`. Global
  and project are files (`mcpserver.PutServerAt`, `SetOnAt`, `RemoveAt`);
  a session's edit goes to the session (`mcp.scope`, with the person
  token in `$DUN_HOME/run/<session>.person`, never the model's). `/mcp add|remove|
  enable|disable` read the same words (`mcpedit.go`): `/mcp add <id>
  --project <command …>` works from arguments, `/mcp add` alone (or with
  a preset) is the form. A token typed as an argument is in the input
  history: write `$NAME` (`--bearer '$TOKEN'`, `--env K=$V`), read when the
  server starts.
- `login|logout` go through dund's broker when dund answers (the URL comes
  back to the command), else this process's own client on the token file.

## dun as an MCP server: `dun mcp` (2026-11-04)

USER 2026-11-04: "interface claude<->dun for making things cheaper". `dun mcp`
serves dun's sessions to another agent over MCP on stdio
(`claude mcp add dun -- dun mcp`). Tools: `dun_sessions`, `dun_start`,
`dun_send`, `dun_wait`, `dun_answer`, `dun_interrupt`, `dun_stop`
(`forget` deletes the session), `dun_usage` (tokens; cost only when the
provider reported it, from the latest `usage` event in a snapshot's state).
`dun mcp --help` is the user's documentation.

- `dun_start` passes `--worker`: the session runs in worker mode for its whole
  life, also when a person attaches. Its prompt has no reply formatting and no
  thinking headings, and it has no `dun_list`, `dun_msg` or `loop_ctl`
  (`ask_user` stays; `dun_answer` answers it). A standalone `dun --resume <id>`
  gets the full prompt. dund accepts `--worker` in `allowedFlags`.
- `dun_start` passes `--settle-delay=-1s` (settle off) unless its boolean
  `settle` is true: settle self-prompts an idle session after a tool-using
  turn, and an MCP client never signals presence. dund accepts
  `--settle-delay` only as a duration that is <= 0 or >= 30s.
- Tool groups (flags): `agent` (all but `dun_send`) and `msg` (`dun_sessions`,
  `dun_send`). No flag: all. `--agent`/`--msg` give only those; `--no-agent`/
  `--no-msg` all minus those; both kinds: positives minus negatives. The
  initialize `instructions` are assembled from the groups on; they carry the
  watch advice (start with timeout_s 0, `dun watch <id> --after N` under a
  Monitor, workers end with a short report) and the provider names, so the
  results do not repeat it.
- A subscribe from far behind (or past 256 events) gets a `snapshot`, not a
  replay (`dund/session.go` subscribe). `dun_wait` and `dun watch` read the
  turn from it (`mcpReply.fromSnapshot`): the history after the last user
  message is the reply, `turn_state` idle is done, `waiting_answer` is asking.
- Every result (and `dun_sessions`, `dun watch` lines) gives an event number
  with its epoch, the log's (`SessionSummary.epoch`, each event's `epoch`);
  `dun_wait` takes `epoch` and `dun watch` `--epoch` back with `after`. dund
  numbers events from 1 again when it restarts, so an `after` alone can name
  another turn's event once the new log is longer (i_1m7k6wf45dhmy9qv08qskk).
  An epoch that is not the log's is a restart: the read skips the past-end
  check, subscribes with the old epoch, and dund answers with a snapshot
  (`mcpReply.fromSnapshot`); the result says dund restarted and gives the new
  log's number and epoch (`mcpReply.see` moves to them, also to a smaller
  number). With no epoch the number is taken as the current log's, and one
  past its end is an error, as before.

- It is a dund client on the unix socket, like the TUI (`tui.DialDund`, which
  starts dund when nothing listens). No token: the socket's peer uid is the
  principal. The HTTP API stays experimental and is not used.
- A call opens its own connection: subscribe from the session's last event,
  send, read until `done`, an `ask`, an `error` or the timeout. A reply counts
  only after the `user` echo of this call's own message, so a turn already
  running ends no wait that is not its own.
- A timeout loses nothing: the result names the event number and `dun_wait`
  reads on from it. The session keeps working with no client attached.
- Provider keys never cross: `dun_start` takes a provider NAME and passes its
  URL to the engine (`--url`, dund's allowlist); the engine reads the key.
- JSON-RPC by hand (`cmd/dun/mcpserve.go`): initialize, ping, tools/list,
  tools/call are all an MCP server needs here; no SDK dependency.

## Messaging from a shell: `dun msg` (2026-11-04)

USER 2026-11-04: dun↔dun messaging from a CLI. `dun msg --who` lists live
sessions and listeners; `dun msg --name b` listens as b (prints
`token=<token>`, then `FROM>MESSAGE` lines; a message of several lines is
`FROM><h>` … `</h>`, h a hash of it); `dun msg [--as-token=x] <to> <text>`
sends, as the token's listener or as `cli`. `dun msg --help` documents it.

Owner's choices: a name is held by one listener and freed when it stops,
token and all; up to 200 messages wait for a slow reader, the oldest
dropped with a notice. Sessions see listeners in `dun_list` and reach them
with `dunctl msg`; the same rate limit (6 a minute per sender and target)
applies. Code: `proto/msg.go`, `internal/dund/mailbox.go`,
`cmd/dun/msgcmd.go`.

A dund restart does not end a listener (Carl 2026-12-09; it ended them
until then, decisions.md "dun msg survives a dund restart"):

- **On disk.** Each listener's box is `<dund dir>/mailboxes/<hash>.json`
  (owner, name, token, next seq, the unacked messages), written atomically
  on every change. A listener that stops while dund runs removes its file;
  one whose connection closes while dund stops keeps it.
- **Seq and ack.** Each message has a seq, rising per box. The listener
  acks (`msg_ack`) each message it printed, and dund drops a message only
  then. A dund restart loads the boxes unheld; a send to one says
  `listener, away since dund restarted`.
- **The client listens again.** `dun msg --name` redials when dund goes
  away (the socket only: a dund stopped on purpose is not started), for
  up to 10 minutes, and sends `msg_listen` with its token and `after`, the
  last seq it printed: dund drops those and sends the rest, so nothing is
  lost or printed twice. The token is kept; `token=` is printed again only
  if dund did not keep the name (its new token).
- **Bounds.** 200 messages a box (the oldest go, with a notice); a
  message older than 24 hours is dropped; a box a restart kept ends if no
  listener takes it back within an hour.
- **Protocol.** New optional fields (`msg_listen`'s `token`, `after`,
  `ack`; `msg_in`'s `msg_seq`; `msg_token`'s `resumed`) and a new command
  (`msg_ack`): no `proto.Version` bump. A client before it does not ack,
  and its messages go once queued to its connection, as before; a dund
  before it sends no seq, and this client then neither acks nor resumes.
