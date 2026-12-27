# The API stack, and the move to gat (2026-12-27)

source: Carl 2026-12-27, the brief for the architecture review of the API
stack. Read on dev at 98bfe962; gwag read at 903fdd7b. Docs and graphs only:
nothing is built.

Carl: "We have a client server API, and we love typed and batched API
calls - I figured we would use trust link for transport and gwag/gat for
API." And: "Dunpeer should follow - gat allows grpc as well as openapi."

For the architecture review. Graph: `docs/graphs/api-stack.yaml` (today
`current`, the change `added`/`changed` with phases a to g); sequences:
`docs/graphs/seq/api-stack-desk.mmd`, `docs/graphs/seq/api-stack-peer.mmd`.
`bin/graph-view docs/graphs/api-stack.yaml` draws it.

Serves: tenet 9 (Instant) and F16, by the desk's first load as one request
per host; F18 (Another host), by one typed peer API for Stage 2b; product.md
"Known future": "Schema changes" (new beside old) and "Phone on a poor
network" (small deltas, resumable by seq); "How we build" 7 (new beside
old). Nothing in product.md changes until the review accepts this: then a
line under "Known future" or a decision records it, before code.

History: gwag was dund's API (internal/dundapi: huma + gat at /api/v1 and
/api/graphql, 130aaca8, 2026-10-21) until it went with the web client
(08e29b1f, 2026-12-12; decisions.md "The web client, dund's remote access
and the native app are removed"). dun-acp was then built on ACP and
hand-written routes; gat was not weighed for it. dun's go.mod has no gwag
today.

## Inventory (today)

| hop | protocol | transport | auth | types | batching | streaming | files |
|---|---|---|---|---|---|---|---|
| desk → gateway: the conversation | ACP JSON-RPC 2.0; dun's extensions `_dun/*` (18 names) and the gateway's `_dunacp/*` (23) | a WebSocket per agent per host, `/h/<host>/a/<agent>/acp` | `s.gate`: origin, then `dun_acp_token` cookie, `Authorization: Bearer`, subprotocol `dun-acp.token.<t>`, or the OIDC session cookie `dun_acp_session` | by hand: desk/src/acp.ts; acpgw relays raw JSON (no SDK) | none | notifications both ways; host-wide pushes (`_dunacp/sessions`, `_dun/model`, `_dunacp/trust`) to a connection whose initialize set `_meta["dunacp/sessions"]` | desk/src/acp.ts; internal/acpgw/server.go serveACP, sidebar.go, model.go, archive.go, stopall.go, closeempty.go, restartengine.go, forms.go, loops.go, window.go, trust.go, browsermcp.go |
| desk → gateway: the rest | JSON over HTTP: 51 host-scoped routes (`hostRoute`, `setupRoute`) and 9 top-level (`/hosts`, `/login`, `/auth/`, `/desks`, `/favorites`, `/pinned`, `/opened`, `/debug/`, the desk) | HTTP; `/h/<host>/` serves this host or relays one hop | `s.gate`, as above | by hand: 59 `gwFetch` calls in 35 files, TS interfaces copied from Go structs (hosts.ts `AgentInfo` ↔ server.go `AgentInfo`); no codegen in desk/ | none: one request per route per host | polls (`setup?wait=1`) | internal/acpgw/server.go NewServer, ServeHTTP; hosts.go hostRoute; desk/src/net.ts, store.ts `api`, hosts.ts `hostPath` |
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
| dund ↔ dund | dundpeer Envelope `{id, re, type, body, error, more}`: `hs.*` (v3) in the clear, then sealed (ChaCha20-Poly1305 per direction) | WebSocket `/peer` on dund's HTTP listener; a hub's `fwd.*`; the dund relay | ed25519 keys paired by a short code; a signed transcript per connection | a type string and a Go struct per call; `caps` in peer.hello | none: one `Link.Call` each; 64 work slots, 16 control | `st.*` streams; `more` replies | internal/dundpeer; internal/dundcli/web.go; internal/dundrelay |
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
  fork, connect, grpc, protocompile, kin-openapi); no NATS.
- `Register` after the build is dropped without an error.

## Proposed

- **Transport: the trust link carries bytes, unchanged.** Tunnel (relay,
  loopback, WebRTC) for a device; `/h/<host>/` HTTP for gateway to
  gateway; dundpeer's handshake, sealing, paths and Ready for dund to dund.
  No API logic moves into them.
- **The gateway's own API on gat**, mounted as one host-scoped route,
  `/api/`, behind `s.gate`. So `/h/<host>/api/graphql` relays to that
  host's gat and the tunnel carries it, with no new code in either. Each
  hand-written route's handler splits into a typed function (the op) and
  the old route's parse-and-write around it: one function, two mounts,
  until the old one goes.
- **The desk's client is generated**: graphql-codegen's client preset over
  the committed SDL, sent through `gwFetch` (POST) and a
  graphql-transport-ws client on `gwSocket`. The first load per host is one
  document: agents, sessions, host, model, plans, pinned, opened,
  favorites, usage.
- **One subscription per host, `hostEvents(epoch, seq)`**: side-bar rows,
  model deltas (with reset), trust events. The handler starts from the
  desk's (epoch, seq) and reads the gateway's own publisher; gat carries
  the frames.
- **ACP stays for the conversation**: `session/*`, `_dun/*` (dund's own
  commands, which `dun acp` serves to any ACP client), and the
  per-session notes that order with `session/update` on the same socket
  (`_dunacp/prompt_started`, `prompt_done`, `form`, `form_done`, `window`,
  `loop`, `browser`, `session_mark`, `session_stopped`, `session_restored`,
  `agent_exited`). Off ACP: the host-wide pushes (`_dunacp/sessions`,
  `_dun/model`, `_dunacp/trust`) and the gateway's session-admin methods
  (`_dunacp/session/{archive, unarchive, delete, close_empty, leave,
  stop_all, downstream, restart_engine, stop_engine}`, `_dunacp/loop/stop`):
  they are the desk's calls to the gateway and ride ACP only because the
  socket was there. Nothing of ACP's standard part moves.
- **dundpeer: the link layer stays whole**: identity, pairing, `hs.*`,
  sealing, the Envelope, paths, candidates, the keeper, Ready, `peer.hello`
  (caps, versions, gen), `peer.ping`, the work and control caps, the reply
  cache, `Link.Call`'s resend, `st.*` streams, `fwd.*`. One new request
  type, **`peer.rpc`**: body `{procedure, header, body}`, the far dund runs
  its peer gat (a second `gat.Gateway`, mounted on no listener) on a
  recorded request and replies `{status, header, body}`. Unary calls ride
  `Link.Call` (resend on a new path, the reply cache, the 64 work slots);
  server-streaming calls ride `OpenStream("peer.rpc")` with Connect's
  enveloped messages in `st.data`. The Connect protocol, not HTTP/2 over a
  stream: a stream closes with its path, a `Link.Call` does not, and
  multiplexing every call onto one HTTP/2 connection would make one lost
  path fail them all.
- **What becomes gat on the peer link**: `share.list`, `peer.list`, and
  every Stage 2b call (sessions, engines), which are written as gat ops
  from the start. **What stays a request type**: `peer.hello`,
  `peer.ping` (control), `fwd.open` (the hub transport's setup), `st.open`
  (the stream carrier), `share.http` (a foreign HTTP exchange). The brief
  listed fwd.open and st.open as gat candidates; they are what gat's calls
  ride on, so they stay.
- **Not moved**: dund's unix socket (proto: an event log with resume, same
  machine, versioned by `proto.Version`), the engine link, internal/ctl,
  MCP and mcpx, `/_sys/*` (Open questions).

## Increments

Each releasable alone; old beside new; the desk picks per host. The
compatibility cases: an old desk on a new gateway (the hostless app is a
static, versioned bundle: relay.md "Where the desk's code comes from"), a
new desk on an old gateway, a desk reaching `/h/<host>/` of an older host,
an old dund peer.

- **a. gat in the gateway, one op.** `/api/` mounted; one read (host
  info); the SDL committed and a Go test that fails when the build's SDL
  differs; the desk's generated client and a test that fails when it is
  stale. The host says it serves `/api/` (a field in `/agents`' answer);
  a desk sees no field and calls the old route. Rollback: the desk ignores
  `/api/`.
- **b. Reads.** Each read route becomes an op calling the route's own
  function; the desk's first load is one batched document per host that
  serves `/api/`, the old fetches for one that does not. Measure the first
  screen before and after (slow is a defect: report it).
- **c. Events.** `hostEvents` serves rows, model deltas and trust events.
  A desk that subscribes leaves `_meta["dunacp/sessions"]` out of ACP's
  initialize, so the gateway sends it no host-wide pushes there
  (`wantsSide`); an old desk sets it and gets them as today. No version
  check: each desk asks for what it reads.
- **d. Writes.** The write routes (`sessions/rename`, `plans/answer`,
  `plans/withdraw`, `PUT /pinned`, `PUT /opened`, `/favorites`, …) and the
  session-admin ACP methods become mutations; the old routes and methods
  stay served. File bytes, images and uploads stay routes.
- **e. `peer.rpc` on dundpeer.** The request type and stream type, the
  dispatch into an in-process peer gat, `peer.rpc` in hello's caps; one
  test op. An old dund does not list the cap: `Serves("peer.rpc")` is
  false and nothing calls it. No wire change for the old types.
- **f. The peer API on gat.** `share.list`, `peer.list` as ops beside
  their types; a caller uses `peer.rpc` when the peer serves it, else the
  old type. Stage 2b's calls are added only as ops.
- **g. Retire.** An old route, ACP push, ACP method or peer type goes when
  no supported desk or dund sends or reads it (decisions.md "Compatibility
  shims removed": a shim stays with a dated comment naming the release that
  lets it go). The schema's removals then go through a version
  (`RegisterHumaVersion`) while a supported client reads the old one.

## Open questions

1. **Generated TS client: GraphQL or OpenAPI?** Recommend GraphQL
   (graphql-codegen client preset): batching and the subscription exist
   only there; the desk selects fields, so a new field breaks no old desk.
   Con: two dev dependencies and a graphql-ws client in the bundle (or one
   written here: the protocol is small). Confidence: high.
2. **peer.rpc's codec: protobuf or JSON?** Connect allows both. Protobuf
   needs the peer schema frozen per version (field numbers by declaration
   order); JSON needs nothing frozen and matches every other dun wire.
   Recommend JSON first; protobuf only if a measured cost asks for it.
   This is Carl's call: "gRPC" may mean the binary codec. Confidence:
   medium.
3. **Is dund's peer API worth a second gat?** Both ends are Go from one
   repo, so the bodies are typed today by shared structs. What gat adds:
   a declared, diffable schema across versions; the same op served to the
   desk later; one registration style. What it costs: 408 packages in
   dund (dundapi carried them until 2026-12-12) and Connect's overhead per
   call. Recommend doing e and f only when Stage 2b starts, so its calls
   are the first ops. Confidence: medium.
4. **Auth of the graphql-transport-ws socket on a host's own desk.** gat
   answers only subprotocol `graphql-transport-ws`, so the token cannot
   ride `dun-acp.token.<t>`. The cookie covers the browser; the tunnel's
   hostlink sends Bearer. A non-browser client sends the token in
   `connection_init` (`ConnectionInitPayload`, checked in `WSUpgrade` or
   the op). Recommend cookie and Bearer only, as today. Confidence: high.
5. **`/_sys/*` on gat**, as a third gat in hostlink, answered before the
   gateway's auth. Recommend later, after g: it is the lock and approval
   path and works. Confidence: medium.
6. **The file hub (`/fs/ws`)**: its open, close, dirty and changed fit a
   subscription and mutations; "send me your buffer" (the gateway asks the
   desk) does not. Recommend it stays as it is. Confidence: medium.
7. **dund's socket on gat**: the gateway's `dundAsk` calls are RPCs on an
   event protocol. Recommend it stays: same machine, same build pair,
   versioned. Revisit after g. Confidence: medium.
8. **The batch across hosts.** Recommend one document per host through
   `/h/<host>/api/graphql`: each host's gat answers its own; no federation
   in the gateway. Confidence: high.
