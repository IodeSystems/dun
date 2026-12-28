# The API stack, and the move to gat (2026-12-27)

source: Carl 2026-12-27, the brief for the architecture review of the API
stack; the review (ARC-2, 11 findings) and Carl's answer to it. Read on
dev at 98bfe962; gwag read at 903fdd7b. Increments a to d and f are
built, and e in part (below).

Carl: "We have a client server API, and we love typed and batched API
calls - I figured we would use trust link for transport and gwag/gat for
API." And: "Dunpeer should follow - gat allows grpc as well as openapi."
On the review: "Whatever is the most efficient and maintainable." All 11
findings accepted; dundpeer takes option B (decisions.md "The API stack:
gat's read surface is the model; dundpeer gets a typed registry").

Graph: `docs/graphs/api-stack.yaml` (today `current`, the change
`added`/`changed` with increments a to h); sequences:
`docs/graphs/seq/api-stack-desk.mmd`, `docs/graphs/seq/api-stack-peer.mmd`.
`bin/graph-view docs/graphs/api-stack.yaml` draws it.

Serves: tenet 9 (Instant) and F16, by the first load per host being one
read, the model snapshot; product.md phase 0 ("The gateway serves each
host's asks and tasks, computed from one read, and pushes changes"), by
gat typing the model and not the lists the model replaces; F18 (Another
host), by a typed peer request registry for Stage 2b; product.md "Known
future": "Schema changes" (new beside old) and "Phone on a poor network"
(small deltas, resumable by seq; deadlines the embedder sets); "How we
build" 7 (new beside old).

History: gwag was dund's API (internal/dundapi: huma + gat at /api/v1 and
/api/graphql, 130aaca8, 2026-10-21) until it went with the web client
(08e29b1f, 2026-12-12; decisions.md "The web client, dund's remote access
and the native app are removed"). dun-acp was then built on ACP and
hand-written routes; gat was not weighed for it. dun's go.mod had no gwag
until increment b (gwag v2.12.0, 2026-12-27).

## Inventory (today)

| hop | protocol | transport | auth | types | batching | streaming | files |
|---|---|---|---|---|---|---|---|
| desk → gateway: the conversation | ACP JSON-RPC 2.0; dun's extensions `_dun/*` (18 names) and the gateway's `_dunacp/*` (23) | a WebSocket per agent per host, `/h/<host>/a/<agent>/acp` | `s.gate`: origin, then `dun_acp_token` cookie, `Authorization: Bearer`, subprotocol `dun-acp.token.<t>`, or the OIDC session cookie `dun_acp_session` | by hand: desk/src/acp.ts; acpgw relays raw JSON (no SDK) | none | notifications both ways; host-wide pushes (`_dunacp/sessions`, `_dun/model`, `_dunacp/trust`) to a connection whose initialize set `_meta["dunacp/sessions"]` | desk/src/acp.ts; internal/acpgw/server.go serveACP, sidebar.go, model.go, archive.go, stopall.go, closeempty.go, restartengine.go, forms.go, loops.go, window.go, trust.go, browsermcp.go |
| desk → gateway: the rest | JSON over HTTP: 51 host-scoped routes (`hostRoute`, `setupRoute`) and 9 top-level (`/hosts`, `/login`, `/auth/`, `/desks`, `/favorites`, `/pinned`, `/opened`, `/debug/`, the desk) | HTTP; `/h/<host>/` serves this host or relays one hop | `s.gate`, as above | by hand: 58 `gwFetch` calls in 33 files (desk/src; no test file calls it), TS interfaces copied from Go structs (hosts.ts `AgentInfo` ↔ server.go `AgentInfo`); no codegen in desk/ | none: one request per route per host | polls (`setup?wait=1`) | internal/acpgw/server.go NewServer, ServeHTTP; hosts.go hostRoute; desk/src/net.ts, store.ts `api`, hosts.ts `hostPath` |
| desk → gateway: byte streams | own framings: `/term/ws` (JSON-RPC notes), `/term/shell/ws` (webterm frames), `/fs/ws` (JSON-RPC both ways; the gateway asks the desk for a buffer), `/browser/…/ws` (frames, CDP), `/forward/` (bytes) | WebSocket (gorilla) | `s.gate` | by hand | — | yes | internal/acpgw/term.go, shell.go, fshub.go, browserhttp.go, browservideo.go, forward.go |
| gateway → gateway | the same HTTP and WebSocket, one hop (`Dun-Acp-Relayed-By` refuses a second) | HTTP(S) to the URL in hosts.json | Bearer: that host's token_file | — | — | WebSocket relayed | internal/acpgw/hosts.go serveHost, remote.relay |
| desk (hostless) → host | tunnel streams `OpenMsg{kind: http\|ws, method, path, headers}` | securelink Noise_IK over the relay's mailbox WebSocket, loopback `ws://127.0.0.1:<port>/tunnel/<nonce>`, or a WebRTC data channel; resumed across paths | the device's static key on the system's signed list; hostlink calls the gateway with the gateway's token | — | — | streams | desk/src/relay/app.ts hfetch, hsocket, tunnel.ts, rtc.ts; internal/tunnel; internal/relay; internal/rtcpath; internal/hostlink hostlink.go handle, proxyHTTP, proxyWS, direct.go, rtc.go |
| desk → host: the system | ~20 `/_sys/*` routes, JSON, served by hostlink (not the gateway) | the tunnel | device key; lock (passkey or TOTP); TOTP on a change | by hand: desk/src/relay/syscalls.ts | — | — | internal/hostlink/hostlink.go serveSys, sys.go, keypart.go |
| host ↔ host gossip | `POST /_sys/gossip` | a tunnel through the relay | the host's X25519 key on the system's list | by hand | — | — | internal/hostlink/gossip.go |
| pairing | CPace (ristretto255) keyed by the code, then AES-256-GCM | the relay (nameplate) | the code: one guess | — | — | — | internal/pairing; desk/src/relay/pair.ts, cpace.ts |
| host trust | agentkit trust runs (pinned scripts, device signature); split key (keypart) | `/host/trust`, `/host/trust/{ask,approve,deny}`; `/_sys/keypart/*` | `s.gate`; the device's signature over the grant | by hand | — | `_dunacp/trust` on ACP | internal/hosttrust, internal/trustkp, internal/acpgw/trust.go |
| gateway → agent process | ACP JSON-RPC | stdio pipes | the process | internal/acp: coder/acp-go-sdk v0.20.0 | — | notifications | internal/acpgw/agent.go spawnExe; internal/acp/server.go Serve |
| dun acp, TUI, gateway → dund | proto NDJSON: Command `{v, cid, session, type, …}`, Event `{v, session, seq, epoch, ts, type, re?, …}`; v1; 170 frame types; an unknown type decodes to a map | dund's unix socket; the gateway dials per call (`dundAsk`) and holds one for `model_subscribe` | 0600 socket, the peer's uid | Go structs in proto/ | — | an event log with seq/epoch resume (Subscribe) | proto/proto.go; internal/dundcli/cli.go; internal/acpgw/msg.go dundAsk, model.go startModel |
| gateway → dund's share API | HTTP JSON, `/share/…` | loopback TCP | the local token in share.json (shareroute) | by hand | — | — | internal/acpgw/shares.go; internal/hostshare/user.go; internal/shareroute |
| gateway → dun's sessions | `dun sessions --all --json` | a subprocess | — | by hand | — | — | internal/acpgw/dundsessions.go listDund |
| dund ↔ engine | proto NDJSON, acked every 64 events or 1 MiB | the engine's own unix socket (`--listen`); adopted across dund's restart | socket mode | proto | — | events | internal/dund/enginelink.go; cmd/dun/enginelink.go |
| dunctl → engine harness | JSON line `{id, method, token, session, params, timeout_ms}` → `{v, id, result\|error}` | unix socket 0600 | a token per caller (role) | Go | — | — | internal/ctl |
| agents → the gateway's tools | MCP Streamable HTTP (`/sys/mcp`, `/sys/structure/mcp`, `/msg/mcp`); mcpx methods | HTTP on the gateway; the mcpx unix socket (`DUN_CTL`) | a per-session secret (Bearer); a per-process token | MCP | — | MCP's | internal/acpgw/sysmcp.go, msg.go, mcpx.go |
| dund → tools | MCP (one connection per server, shared by engines); mcp.* on dund's mcp socket | stdio/HTTP to servers; unix socket | named API token, SO_PEERCRED | MCP | — | — | internal/dund/mcpgw.go, mcpsock.go; internal/mcpx |
| dund ↔ dund | dundpeer Envelope `{id, re, type, body, error, more}`: `hs.*` (v3) in the clear, then sealed (ChaCha20-Poly1305 per direction) | WebSocket `/peer` on dund's HTTP listener; a hub's `fwd.*`; the dund relay | ed25519 keys paired by a short code; a signed transcript per connection | a type string and a Go struct per call; `caps` in peer.hello (since f: each a declared type, registry.go, snapshot-tested) | none: one call each; 64 work slots, 16 control | `st.*` streams; `more` replies | internal/dundpeer; internal/dundcli/web.go; internal/dundrelay |
| dund → a peer's provider or MCP server | `share.list` (request), `share.http` (one HTTP exchange in a stream: H, B, E messages) | the peer link | the owner's offer check per call | by hand | — | the stream | internal/hostshare |

Not found: a `/events` route. The desk's live updates are the ACP
notifications above, the five WebSockets, and `/model?since=&epoch=`.

## What gat gives, and what it does not

gwag at 903fdd7b (v2.11.0-450), module `github.com/iodesystems/gwag/v2`,
go 1.27.5 (dun's too). Paths below are in ~/local/src/iodesystems/gwag.

Gives:

- **One registration, three surfaces.** `gat.Register[I, O](api, g, op,
  handler)` (gw/gat/register.go) is `huma.Register` plus in-process
  dispatch: REST from huma, GraphQL and Connect/gRPC from gat.
  `gat.RegisterHuma(api, g, prefix)` mounts `POST`/`GET {prefix}/graphql`
  (GET upgrades to graphql-transport-ws) and `{prefix}/schema/{graphql,
  proto,openapi}`; `gat.RegisterGRPC(mux, g, prefix)` (grpc_ingress.go)
  mounts a connect-go handler per op; `RegisterHTTP` (http_register.go)
  does the same without huma.
- **No listener of its own.** Every surface is an `http.Handler` on the
  caller's mux. So it goes behind `s.gate`, under a host-scoped route, and
  through the tunnel, with no transport work. Native gRPC needs HTTP/2
  (h2c or TLS), which the caller wires; the Connect protocol does not.
- **Batching.** One document with many fields (`MaxOperations`, default
  64; `ParallelQueries(n)` runs query fields at once, parallel.go); a JSON
  array of documents (`decodeBatch`, `serveBatch` in gat.go) with
  `@export(as:)` passing a result into a later operation (export.go);
  `Attrs` (attrs.go), a per-request bag for lookups shared by the fields.
  No REST batch.
- **Subscriptions.** `gat.RegisterSSE` (sse.go): one handler is SSE, a
  GraphQL subscription (graphql-transport-ws, graphql_ws.go) and a gRPC
  server stream. `ConnectionInitPayload(ctx)` reads connection_init.
- **Typed clients, generated by others.** GraphQL SDL at
  `/schema/graphql` (graphql-codegen: examples/gat/ui/codegen.ts), OpenAPI
  at `/schema/openapi` (openapi-typescript: examples/clients/ts-openapi),
  a FileDescriptorSet at `/schema/proto` synthesized from the huma types
  (protoc: examples/clients/go-proto/gen.sh). gat ships no generator.
- **Auth hooks, no auth.** net/http middleware around the mux, huma
  middleware (run on in-process calls too, huma_middleware.go),
  `PreRequest`, `WSUpgrade` (ingress_hooks.go), `PreCall` for gRPC
  (grpc_routes.go), `HookDispatch`.
- **Versions.** `RegisterHumaVersion(api, g, "v1", …)` (versions.go):
  GraphQL `ns{op}` and `ns{vN{op}}`, older ones `@deprecated`; proto package
  `ns.vN`.
- **Use elsewhere.** veliode-go (80 files import gw/gat), redline (20),
  raglit (4), para (3), poly-lsp-mcp (2), landlord (1), corrallm (1).
  gw/gat has 62 test files.

Does not:

- **No raw byte streams.** Typed messages only; bytes are base64. In-process
  calls get no body reader and no multipart (huma_middleware.go): file
  bytes, uploads, terminals, forwards and cobrowsing stay plain routes and
  WebSockets.
- **No client-streaming or bidi gRPC** (docs/gat.md: "Client-streaming and
  bidi methods are refused"), and no server-to-client request: the file
  hub's "send me your buffer" stays on its WebSocket.
- **PubSub is best effort.** `g.PubSub()` (pubsub.go): 64 queued per
  subscriber, the oldest dropped, no history; marked experimental. Ordering
  and resume stay the gateway's (epoch, seq), as `/model` does now.
- **Proto field numbers follow declaration order** for synthesized types
  (gw/ir/render_proto.go): a field inserted renumbers the rest and breaks a
  compiled client. docs/versioning.md: freeze each version's spec and check
  it (`gwag ctl schema snapshot check`, `schema diff --strict`).
- **gat's own ops cannot be served on a grpc-go server** (only
  `SetGRPCRoutes` routes, experimental); they are connect-go handlers on an
  http.Handler.
- **Cost.** Connect/gRPC through gat costs 1.7 to 3 times a hand-written
  connect-go service (dynamicpb and reflection; docs/gat.md "What it
  costs"). `go list -deps ./gw/gat`: 408 packages (huma, the graphql-go
  fork, connect, grpc, protocompile, kin-openapi); no NATS. Against dun's
  own (cmd/dun and cmd/dun-acp), gw/gat adds 187: grpc-go 64, protobuf
  46, bufbuild/protocompile 13, connect 2 (125, 67%, for the gRPC
  surface), kin-openapi and yaml 14, graphql-go 11, huma 6, x/text and
  x/net 17. grpc-go and protocompile come from proto.go (dialing a
  brought proto service, compiling descriptors) and grpc_routes.go (only
  codes, status and metadata, which connect also has); kin-openapi from
  gat.go, openapi.go and register.go. dun serves no gRPC: gwag request 4
  (below) makes the gRPC surface and OpenAPI ingest opt-in. Landed in
  v2.12.0 (gw/gat/grpcgat, gw/ir/oas); measured with b, gat's core adds
  29 to dun-acp (538 to 567 packages: graphql-go 11, huma 8, gwag 6,
  nhooyr.io/websocket 4; no grpc, protobuf, connect or kin-openapi).
- **WebSocket timers were fixed**: graphql_ws.go gave connection_init 3 s
  and each write 5 s (gwag request 1; v2.12.0: `WSInitTimeout`,
  `WSWriteTimeout`).
- **The origin was gat's**: graphql_ws.go accepted with nhooyr's default
  origin check (Origin == Host, or OriginPatterns), which the embedder
  could not set (gwag request 2; v2.12.0: `WSOriginPatterns`,
  `WSSkipOriginCheck`).
- `Register` after the build was dropped without an error (gwag request
  3; v2.12.0: `StrictRegister(true)` panics, naming the op).

## The review, and what changed

The first proposal put each list route on gat as an op, batched the
lists into one first-load document per host, and gave the side bar, the
model and trust one subscription with one cursor. The review (ARC-2)
found the fault in what the typed surface was put on: the routes are
copies of the model's state, which the model is retiring, and a frozen,
versioned op per route makes them harder to remove. Its 11 findings, and
what each changed here:

1. gat's read surface is the host's model, not the lists.
2. One log: the side bar's facts become model records; trust gets its
   own subscription (below, with why).
3. One host-event hub before any gat subscription (increment a).
4. `_dunacp/session/leave` and `close_empty` stay on ACP: they read the
   calling connection.
5. pinned, opened and favorites stay top-level routes: they are the
   person's state, and in the hostless app the browser serves them.
6. The desk decides per host by the path's own answer, not a copied
   field.
7. Stage 2b carries dund's proto frames on a link stream: proto is its
   schema.
8. peer.list stays a link request; no peer.rpc.
9. A coalescing batcher in the desk's transport, not one central
   first-load document; gat's WebSocket deadlines set by the embedder; a
   failed subscription falls back to ACP's pushes while the desk runs.
10. The origin check stays s.gate's (a gwag change).
11. Per-op policy (setup mode) is op metadata, read by one middleware.

## Proposed

- **Transport: the trust link carries bytes, unchanged.** Tunnel (relay,
  loopback, WebRTC) for a device; `/h/<host>/` HTTP for gateway to
  gateway; dundpeer's handshake, sealing, paths and Ready for dund to
  dund. No API logic moves into them.
- **gat in the gateway, one host-scoped route `/api/`**, behind `s.gate`.
  `/h/<host>/api/graphql` relays to that host's gat and the tunnel
  carries it, with no new code in either. Host-scoped ops only: the
  desk-wide state (pinned, opened, favorites, desks, hosts) stays on its
  top-level routes, which the hostless app's hfetch answers from the
  browser's sealed localStorage (relay/app.ts); a GraphQL document sent
  to a host's tunnel would skip hfetch and read the host's copy.
- **gat's read surface is the host's model.** Two ops: the query
  `model(since, epoch)` (a snapshot, or the deltas after `since` in
  `epoch`, as `/model?since=&epoch=` answers now) and the subscription
  `modelDeltas(since, epoch)` (dund's epoch and seq; a reset on a gap or
  a new epoch). The first load per host is one read, the model snapshot:
  nothing to batch. Views move onto the model, which is product.md
  phase 0's work already (the Asks view moved in 7e0544d2). A list
  becomes an op only if its state is not, and will not be, in the model:
  usage, setup, updates. The list routes the model replaces (`/sessions`,
  `/plans`, `/asks/yours`, `/projects`) get no op; they are served for
  an old desk until g.
- **One log for the side bar.** The side bar's facts (the cost, line,
  activity and next firing of a session the gateway has attached, that is
  whose agent process runs it through the gateway; the host's loops)
  become model records, put by the gateway source (pushSide already
  marks it: `s.modelMark()`). Then `modelDeltas` carries them with dund's
  epoch and seq, and `_dunacp/sessions` is a copy for an old desk.
- **Trust gets its own subscription, `trustEvents`: snapshot, then
  live.** Not model records, because trust's owner is the gateway: the
  trust Authority (hosttrust) and trust-events.jsonl are the gateway's,
  and dund's model is dund's log with dund's epoch. In the model, the
  gateway's security records would pass through dund and live on as a
  second copy, and a dund restart (a new epoch) or a dund that does not
  answer would hide a pending approval. The subscription first sends the
  trust state as `GET /host/trust` answers it, then each event as
  `_dunacp/trust` carries it; no cursor is shared with the model. A desk
  that resubscribes gets the snapshot again.
- **One host-event hub** (increment a):
  pushSide, pushModel and PushTrust publish to it once; subscribers
  register with the topics they asked for. An ACP desk connection is one
  kind (registered at initialize, unregistered on close); `modelDeltas`
  and `trustEvents` register as the second kind. g removes a kind of
  subscriber, not three loops.
- **ACP stays for the conversation**: `session/*`, `_dun/*`, and the
  per-session notes that order with `session/update` on the same socket
  (`_dunacp/prompt_started`, `prompt_done`, `form`, `form_done`, `window`,
  `loop`, `browser`, `session_mark`, `session_stopped`,
  `session_restored`, `agent_exited`). Also the methods that read the
  calling connection: `_dunacp/session/leave` (calls `s.detach(c)`) and
  `close_empty` (decides "another desk has it" by `p != c && a.peers[p]`).
  An HTTP mutation has no connection to name; sending a connection id
  would be a second record of attachment.
- **Mutations**: the write routes (`sessions/rename`, `plans/answer`,
  `plans/withdraw`, …) and the session-admin methods that do not read the
  connection, checked one by one: `archive`, `unarchive`, `downstream`,
  `stop_all`, `restart_engine`, `stop_engine` and `_dunacp/loop/stop` use
  the connection only to send the answer. `delete` also leaves the caller
  out of its `session_mark` broadcast and answers through an outReq from
  `c` (restore.go closeWith): its mutation uses an in-process peer, as
  msg.go's does, and its broadcast leaves no desk out (the caller's own
  connection gets the mark; it is idempotent). The desk-wide writes (`PUT
  /pinned`, `PUT /opened`, `/favorites`) stay routes (above). File bytes,
  images and uploads stay routes.
- **The desk decides per host by the path.** The desk's first gat call
  to a host is a POST to `/h/<host>/api/graphql`; a 404 (an old host, or
  an old gateway on the path, which relays only routes it registered:
  hosts.go serveHost) means the old routes. The answer is remembered until
  that host's version changes. No field in `/agents` says it: every
  gateway on the path would have to copy it (remote.status into
  HostStatus, relay/app.ts hostsAnswer), and one that does not would
  break it. Separately, HostStatus embeds agentsAnswer whole, so the
  aggregation has one type.
- **Per-op policy is op metadata.** Setup mode answers 503 except a few
  reads; for the old routes that is `hostRoute.setupOK`. One `/api/`
  route cannot carry it, so each op that setup mode serves says so in its
  huma operation's metadata, and one huma middleware (it runs on gat's
  in-process calls too: huma_middleware.go) answers the rest with 503 in
  setup mode. The route table is not copied.
- **The desk's client**: graphql-codegen's typed documents, each module
  owning its own query, sent by a small fetcher on `gwFetch`. A
  **coalescing batcher** in that fetcher sends the calls made in the same
  tick to the same host as gat's JSON-array batch. No central first-load
  document: it would give each module's data two loaders, and one answer
  waits for its slowest field. A slow read (a subprocess, a remote) is
  marked to go alone. A graphql-transport-ws client written here (the
  protocol is small) on `gwSocket`, so the hostless bundle stays small.
- **Subscription failure falls back to ACP's pushes.** A desk with a
  working `modelDeltas` (and `trustEvents`) initializes its ACP
  connections without `_meta["dunacp/sessions"]`. If the subscription
  fails or closes and does not come back, the desk asks for the pushes
  again (a new initialize on its connection; the hub's register replaces
  what the connection asked before) and reads the model as on a gap.
  Rollback works while the desk runs, not only by release.
- **dundpeer: option B, a typed request registry.** No peer.rpc and no
  gat in dund for now. Each request type is declared once: its name, its
  Go request and response structs (or a stream's message structs), its
  class (control: the link's own, counted against controlMax; or work:
  the 64 slots) and its resend rule (runs again, or the reply is
  cached). The link reads its `control` map and `runsAgain` from the
  registry; `Manager.Handle` takes a declared type; caps stay each
  handled type. A schema snapshot test renders the registry (names,
  classes, rules, each struct's JSON fields and types) and compares it to
  a committed file: a change to a type fails the test until the file is
  updated, so the change is a reviewed diff. peer.list stays a link
  request (control, runs again; decisions.md "The peer link: Ready, a
  control plane, one hello sender"). Why not gat in dund: the `dun`
  binary is dund, the engine and `dun acp`, so gat's packages would land
  in every engine; Stage 2b's bulk is proto; the admin calls are few
  (share.list). Revisit gat in dund when dund is its own binary or its
  cost is measured. With gwag request 4 (v2.12.0), gat's core adds 29
  packages to dun-acp instead of 187 (measured with b), which makes that
  revisit cheaper.
- **Stage 2b carries proto on a link stream.** One stream type whose
  `st.data` carries dund's proto Commands and Events as they are, with
  proto as the schema (proto.Version) and resume by seq (Subscribe) after
  a lost path. No second schema for the same commands, and no layer that
  translates proto to an RPC and back.
- **Not moved**: dund's unix socket (proto: an event log with resume,
  same machine, versioned by `proto.Version`), the engine link,
  internal/ctl, MCP and mcpx, `/_sys/*` (Decided, 5), `/fs/ws` (Decided,
  6).

## Increments

Each releasable alone; old beside new; the desk picks per host by the
path. The compatibility cases: an old desk on a new gateway (the hostless
app is a static, versioned bundle: relay.md "Where the desk's code comes
from"), a new desk on an old gateway, a desk reaching `/h/<host>/` of an
older host or through an older gateway, an old dund peer.

- **a. The host-event hub.** Built 2026-12-27 (internal/acpgw hub.go;
  docs/dun-acp.md "Host-wide pushes"; decisions.md "The host-event hub"):
  the three pushes publish to it; ACP desk connections register at
  initialize. No wire change: the same messages to the same desks. No
  gwag change.
- **b. gat in the gateway: `model(since, epoch)`.** Built 2026-12-27
  (internal/acpgw api.go; docs/dun-acp.md "The typed API (as built)"),
  on gwag v2.12.0: `/api/` mounted; every op registered in NewServer,
  with `StrictRegister(true)` (a late Register panics, naming the op), so
  no test counts them; the per-op setup middleware; the SDL committed and
  a Go test that fails when the build's SDL differs; the desk's fetcher,
  batcher and generated documents, and a desk test that fails when they
  are stale; the desk's per-host choice by the path. HostStatus embeds
  agentsAnswer. Rollback: the desk treats `/api/` as absent. gwag
  request 4 landed first: dun-acp gains 29 packages (538 to 567), not
  187. The desk's documents are generated by graphql-codegen's core and
  two plugins (dev dependencies), run by a vitest test that is also the
  staleness check; the coalescing tick is one microtask checkpoint.
- **c. The side bar's facts in the model.** Built 2026-12-27
  (proto/model.go Chat; internal/acpgw model.go modelSource;
  desk/src/recent.ts withModel; docs/dun-acp.md "The side bar's data";
  decisions.md "The side bar's facts in the model"). Fields of the chat
  record, no new record type: `attached`, and on an attached chat `cost`,
  `line`, `activity`, `next`; on any chat a loop names, its `loops`. The
  gateway source puts them (`ModelSession` and `ModelInput.Loops`); a
  session no listing names gets a `FactsOnly` row (a chat, no ask), only
  to a dund whose model replies say `reads_facts_only`. The
  model's answer says `sidebar: true` (GET `/model`, the query model and
  the `_dun/model` deltas) when that dund reply says
  `reads_facts_only`: the desk's per-host signal. On such a host the
  side bar's rows take an attached chat's facts and the loops are the
  chats'; `_dunacp/sessions` is not applied. Without it (an older
  gateway, or an older dund) the side bar reads `/sessions` and the
  pushes, as before.
  `_dunacp/sessions` is still sent, unchanged, to a desk that asks. The
  schema gains `sidebar: Boolean` (api.graphql and the desk's documents
  regenerated); a record's `body` is `JSON`, so the chat's new fields are
  no schema change. No gwag change.
- **d. The subscriptions: `modelDeltas` and `trustEvents`.** Built
  2026-12-27 (internal/acpgw apisubs.go; desk/src/gql/ws.ts,
  desk/src/model/live.ts; docs/dun-acp.md "The subscriptions";
  decisions.md "The subscriptions and the desk's fallback"). Both
  `gat.RegisterSSE` ops and hub subscribers, registered before they
  read. `modelDeltas` sends what the query model(since, epoch) answers,
  then each `_dun/model` push (deltas sent once, a gap or another epoch
  as a reset); `trustEvents` sends GET `/host/trust`'s body, then each
  event. gat's deadlines 90 s (readWait); `WSSkipOriginCheck` behind
  s.gate (gwag requests 1 and 2). The desk's own graphql-transport-ws
  client on `gwSocket`. A desk with both live, on a host whose model says
  `sidebar`, initializes its ACP connections without
  `_meta["dunacp/sessions"]`; the flag also brings `_dunacp/sessions`,
  which a host without `sidebar` still needs, so there it stays. A
  stream that ends: the flag again, then the model read from its seq.
  Not served in setup mode. The schema gains the Subscription type
  (api.graphql and the desk's documents regenerated). No gwag change.
- **e. Mutations, and the reads the model will not hold.** The write
  routes and the session-admin methods listed above become mutations;
  usage, setup and updates become queries. Old routes and methods stay
  served. No gwag change. Built 2026-12-27 (internal/acpgw
  apiops.go; docs/dun-acp.md "The mutations and the reads" and "The other
  writes (as built)"; decisions.md "The mutations and the reads", "The
  other writes"): queries usageSession, usageRun,
  usagePeriod, usageChat, usageSpend, setup, updates, downstream (a
  read), modelCheck; mutations renameSession, cleanupSessions,
  answerPlan, withdrawPlan, discussReview, startSetup, checkUpdates,
  runUpdate, setUpdateChannel, setUpdateAuto, updateSelf,
  archiveSession, unarchiveSession, deleteSession (an in-process caller:
  its mark reaches every desk), restartEngine, stopEngine, stopAll,
  stopLoop; e's rest: refreshAgents, setDefaultAgent, followAgent,
  installDun, setupModel, editModel, blessProvider, upgradeHost,
  hideAgent, askTrust, approveTrust, denyTrust, setMCPGlobal,
  setMCPProject, setMCPSession, clearMCPProject, markProject,
  unmarkProject, setProjectStatus, newSubproject, useShare, stopShare,
  subscribePush, unsubscribePush, pokeLiving, pauseLiving,
  writeLivingRaw, editLivingScript, bindArtifactChat, resolveRefs (a
  mutation: it opens previews). Each op and its old entry call one
  function. The desk asks each op where the path serves `/api/`
  (gql/client.ts `orOld`), the old route or method on a 404. Stay
  routes: the offers relay (`/shares/offers` PUT, check, DELETE: the
  gateway passes dund's bytes unread); `/host/sandboxes` has no write.
  Found in gat v2.12.0 and fixed in v2.13.0 (gwag change request 5): an
  input's embedded struct left unset; a `default:` tag, a header param,
  int8, uint32, `[]byte` and a custom UnmarshalJSON bound wrong; an
  int64 past 2^53 sent as a number rounded. Until v2.13.0 a test here
  walked every op's input for them; gwag's conformance suites are the
  guard now. Still open: an answer's int64 past 2^53 comes back rounded.
  huma makes a field without omitempty required: `required:"false"` keeps
  a route's optional field optional. huma leaves an unexported embed out
  of the schema.
- **f. dundpeer's typed request registry.** The registry, the link's
  control map and resend rule read from it, Manager.Handle taking a
  declared type, the schema snapshot test and its committed file. No wire
  change: the types, bodies and caps are as they are. No gwag change.
  Built 2026-12-27 (internal/dundpeer registry.go, peerschema;
  docs/multi-host.md "Request types"; decisions.md "dundpeer's typed
  request registry"): `NewRequest[Req, Resp](name, class, resend)` and
  `NewStream[Head](name, messages)`, package vars; peer.hello has its own
  class, hello (no slot); a name the registry lacks is work, its reply
  cached. Callers send by the type (`Request.Call`, `StreamType.Open`);
  `Link.Call`, `OpenStream` and `HandleStream` went (no caller outside
  dundpeer needed them). The snapshot: peerschema's test and schema.txt,
  `DUN_UPDATE_GOLDEN=1 go test ./internal/dundpeer/peerschema/`. The
  wire proof: TestWireUnchangedForAnOldPeer and
  TestWireUnchangedForShares, literals committed and passing before the
  registry.
- **g. Stage 2b on a proto link stream** (when Stage 2b is built; the
  stream type is declared in the registry). No gwag change.
- **h. Retire.** An old route, ACP push, ACP method or peer type goes when
  no supported desk or dund sends or reads it (decisions.md "Compatibility
  shims removed": a shim stays with a dated comment naming the release
  that lets it go). A schema removal goes through a version
  (`RegisterHumaVersion`) while a supported client reads the old one.

## gwag change requests

dun does not edit gwag; each goes to its owner with the file, the lines
and a proposed API:

1. Settable WebSocket deadlines (connection_init 3 s, each write 5 s
   before). Needed by d. Landed in v2.12.0.
2. The embedder owns the origin check (nhooyr's accept forced Origin ==
   Host). Needed by d. Landed in v2.12.0.
3. A Register after the build fails loudly. Wanted by b. Landed in
   v2.12.0 (`StrictRegister`); b uses it instead of a count test.
4. A light core: the gRPC/Connect surface and OpenAPI ingest opt-in
   (187 packages to 29, measured with b). Landed in v2.12.0; it also
   makes gat in dund cheaper to revisit.
5. In-process calls run huma's own request pipeline (defaults, header
   params, `[]byte`, UnmarshalJSON, range checks, exported embeds, ints
   past 2^53 on input, uint32 as Long), guarded by gwag's conformance
   suites (gw/gat/conformance_test.go, stream_conformance_test.go).
   Landed in v2.13.0, 2026-12-27. dun's schema did not change: no op
   declares an Int, no input a `default:` or `header:` tag. Open: an
   answer's int64 past 2^53 still comes back rounded (normalizeJSON in
   gw/gat/dispatch_inproc.go decodes the answer into float64). No dun
   answer carries one. With the bump, dun-acp's `go list -deps` is 567
   packages before and after; go-oidc moved v3.21.0 to v3.22.0 (gwag's
   requirement).

## Decided (the first proposal's open questions)

1. **Generated client: GraphQL**, as typed documents with a small fetcher
   on gwFetch and the coalescing batcher; no central first-load document.
   The graphql-transport-ws client is written here.
2. **peer.rpc's codec**: moot, no peer.rpc. Had it been built, JSON:
   synthesized proto field numbers follow Go declaration order, so a field
   moved in a struct would break the wire.
3. **A second gat in dund: no, for now** (Carl: option B, above).
4. **WebSocket auth: cookie and Bearer**, as today; the origin check stays
   s.gate's (gwag request 2); connection_init carries no token.
5. **`/_sys/*` on gat: later, apart.** It is below the gate, with its own
   auth (device key, lock); keeping it apart is part of its security.
6. **`/fs/ws` stays**: the gateway asks the desk for a buffer, which gat
   cannot carry.
7. **dund's socket stays** on proto, which Stage 2b also carries.
8. **No federation**: each host's gat answers its own host-scoped fields
   at `/h/<host>/api/graphql`.

## For code review

- desk/src has 58 gwFetch calls in 33 files (net.ts defines it; no test
  file calls it), counted at 25633251. The first draft said 59 in 35; the
  review said 52.
- relay/app.ts waitOpen polls every 50 ms for the tunnel to open: a wait
  with no event behind it.
- serveSessions answers `map[string]any`: an op needs a declared output
  type (moot for `/sessions`, which gets no op; it holds for usage, setup
  and updates).
- link.go keeps up to 1024 answered replies of up to 16 MiB (maxFrame).
- gat drops a Register made after the build without an error: every op
  registers in NewServer, and `StrictRegister(true)` (gwag v2.12.0)
  panics on a later one.
- remote.status copied agentsAnswer field by field into HostStatus:
  embedded with b.
