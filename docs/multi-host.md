# Multi-host: peer dunds

Design: aw4 issue `i_1m9ekyymv4zhqswrm8y6h1` (read it from
~/local/src/iodesystems/aw4: `aw4 issue show i_1m9ekyymv4zhqswrm8y6h1`), with
its transport revision and Carl's decisions (2026-12-09). Decisions:
decisions.md, "Multi-host: peer dunds, stage 1".

Carl: "some sort of ssh session, and connecting another dund instance. And
any of the dund instances could address/start sessions on another host, and
you can transfer a session with /dund transfer <dund_name_default_named_hostname>".
And: "I could imagine that I would ssh <host> PORTFORWARD_FLAGS, and
"/dund connect host/port", and get some kind of auth".

There is no main dund. Each dund links to the others it is paired with, and
the link is symmetric once up. The person makes the path (ssh -L or -R, a
VPN, a LAN address); dun runs no ssh. A one-way forward is enough: one
connection carries both directions.

Build order: (1) connect and pair, (2a) the sealed link, transports,
candidates and hub forwarding, (2b) addressing and forwarding sessions
(`<id>@<dund>`, `/new --on`), (3) `/dund transfer`. Stages 1 and 2a are
built; 2b and 3 are planned below.

## Ground rules (Carl 2026-12-09)

These hold for every peer link, whatever carries it:

1. **No plain text.** Every byte after the handshake is sealed end to end
   between the two dunds' keys. A transport's own TLS (wss, a relay's,
   a VPN's) is extra, never relied on. Stage 1 sealed only the handshake;
   stage 2a seals every frame (below).
2. **Verified peers.** A peer is known only by a key a person approved
   with the shown code and fingerprint. A path (hub, relay, tunnel) never
   vouches for a peer: a hub that forwards a pairing cannot change the
   code both ends show.
3. **Abstracted transport.** The link runs over a transport interface:
   TCP (WebSocket on dund's listener) first, then bridge strategies
   (forwarding through a hub peer, a relay, overlay networks, punched
   UDP) behind the same interface. Identity, sealing and the envelope do
   not change with the transport.

This peer layer is what every multi-host feature uses: addressing, nodes,
spend, transfer.

## Stage 1, as built

Stage 2a (below) replaced parts of this: the handshake gained ephemeral
keys and a version, every frame after it is sealed, hello's `v` became a
range with caps, and either side redials. What follows is stage 1 as it
was, with those parts marked.

Code: `internal/dundpeer` (identity.go, store.go, wire.go, manager.go,
dial.go, link.go); the commands in `internal/dundcli/peercmd.go`; /dund in
`internal/tui/dundpeers.go`; the frames in `proto/dundpeer.go`.

### Identity

- **Name**: the host name's first label, lowercased (`DefaultName`), until
  `dun dund name <N>` sets one (`<home>/dund/name`). A name is a host label:
  `[a-z0-9][a-z0-9-]*`, up to 63, never a `@`, `#`, `.` or `:` (an
  address's `…@<dund>`).
- **Key**: ed25519, made at dund's first start, `<home>/dund/peer-key.pem`
  (PKCS#8 PEM, 0600). It never leaves the host; only the public half is
  sent.
- **Fingerprint**: the first 8 bytes of SHA-256 of the public key, hex in
  fours (`1a2b:3c4d:5e6f:7081`). `dun dund status` prints the name and the
  fingerprint (and whether dund runs, and the web listener). (2a: 16 bytes,
  after the security review.)

### /peer

A WebSocket at `/peer` on dund's HTTP listener (`dun dund enable web`). It
needs no cookie or bearer token: the handshake is its authentication. A
request with an `Origin` header (a browser page) is refused at the upgrade.
Since 2026-12-12 the listener serves only `/peer` and `/healthz`
(`internal/dundcli/web.go`): the web client and the HTTP API that shared it
were removed (decisions.md).

### The envelope

Every frame, in the handshake and on the link, is one JSON object per text
message (`dundpeer.Envelope`):

```
{"id": 7, "type": "peer.ping", "body": {...}}   a request; ids count up per sender
{"re": 7, "body": {...}}                        its reply
{"re": 7, "error": "..."}                       a failed reply
{"re": 7, "more": true, "body": {...}}          a stream item (stage 2); the reply without more ends it
{"type": "hs.open", "body": {...}}              a notice: no id, nothing answers it
```

Each side numbers its own requests, so the two directions never collide.
The envelope does not change with the protocol version.

### The handshake

```
dialler → hs.open   {name, key, commit}         commit = SHA-256(dialler's nonce)
dialled → hs.open   {name, key, nonce, known}   known: the dialler's key is paired here
dialler → hs.reveal {nonce}                     must match the commit
dialler → hs.auth {sig}                         both know each other; or
dialler → hs.pair                               pair (connect only):
          dialled → hs.pending {expires}, waits for the code;
          dialled → hs.paired; then hs.auth as above
dialled → hs.auth {sig}                         after checking the dialler's
either  → hs.error {error}, and closes
```

The signed transcript is both names, both keys and both nonces,
length-prefixed, with a role ("dialler", "dialled"). Each side's nonce is
fresh, so a signature is good for one connection; the role keeps a
signature from being reflected as the other side's. Nothing replayable is
stored or sent. A key not in peers.json gets only the pairing handshake: its
hs.auth is answered with hs.error.

### Pairing

`dun dund connect <host:port>` (or `/dund connect <host:port>`) asks the
local dund to dial. When the two are not paired, it shows a code (6 of
`23456789ABCDEFGHJKMNPQRSTUVWXYZ`, shown `ABC-DEF`; 2a: `ABC-DEF-GHJK`, below) and the other dund's
name and fingerprint. On that host, `dun dund pair <code>` approves, within
5 minutes. Then each side records the other in `<home>/dund/peers.json`
(0600, atomic write): its name, public key, the address (dialled, or last
seen from), when paired and last seen. The dialling side marks the peer
`dial` and redials it.

- **The code is derived, not sent.** Both sides compute it from the
  transcript. A man in the middle has one transcript with each side, so the
  code the dialler shows is not one the dialled side has waiting. The
  dialler commits to its nonce before it sees the other's, and the dialled
  side sends its nonce before it sees the dialler's, so neither end of a
  middleman can grind a matching code. One try in 31^6 (about 2^30) per
  attempt, and attempts are limited.
- **Limits**: 5 attempts per remote host per 5 minutes; an attempt is a
  pairing asked for, or a wrong code typed while that host's pairing waits
  (a wrong code counts against every host with one waiting). At most 16
  pairings wait at once. Codes expire in 5 minutes. Behind a tunnel every
  dialler is 127.0.0.1, so the limit is then per tunnel.
- **Notice**: a pairing that waits is said to every client of the dialled
  dund, as a session-less `notification` of kind `dund_peer`; the TUI shows
  it as a note. `dun dund status` and `peers` list waiting pairings too.
- **What the dialler trusts**: until the code is typed on the other side,
  the dialler has only the other dund's word for its name and key. The
  dialler records the peer when the other side says the code was typed; a
  middleman could say that falsely. So connect shows the fingerprint to
  check against `dun dund status` on the other host. (A PAKE would close
  this; not worth it here.) 2a closed it without one: the code's secret
  part (see "The handshake (version 3)").

### Names

The first dund to hold a name keeps it (Carl 2026-12-09). A new peer whose
name is taken, by another peer or by this dund itself, is recorded as
`name-2`, `name-3`, …, and `claims` keeps the name it gives itself. The
suffix is local to the recording side: each dund names its own peers, and
the other side calls this one what it likes. A peer that renames itself
later keeps the name it was recorded with.

### The link

After the handshake the connection stays up as a `Link`. Either side sends
requests on it (a declared type's `Call`, "Request types" below), and
`Manager.Handle` is where stage 2 adds its requests. Stage 1 has two:

- `peer.hello` `{name, build, v}` (2a: `{name, build, min, max, caps,
  candidates}`, below): each side says it first, and it is
  answered at any `v`. A peer whose `v` is not this build's
  (`proto.Version`) shows as "linked, needs upgrade" and gets nothing
  else: every other request to or from it is refused.
- `peer.ping`: answered `{"pong": true}`.

Until a peer has said hello, only hello is answered. WebSocket pings every
30 s keep the link alive; a read that waits past two of them ends it.

**Reconnect** (2a: whichever side has a dialable candidate redials; see
"Dialling either way"): the side that dialled redials with backoff (1 s doubling to
a minute), from dund's start and after a link drops. The dialled side never
dials back: the tunnel may only go one way. A second connection from the
same peer replaces the first (the other side noticed a drop first).

### Commands

- `dun dund status`: name, fingerprint, running, the web listener, peers.
- `dun dund name [<N>]`: show or set the name.
- `dun dund connect <host:port>`: dial, pair if needed, link.
- `dun dund pair <code>`: approve a waiting pairing.
- `dun dund peers`: name, fingerprint, state (connected, offline, "linked,
  needs upgrade"; offline says why the last redial failed), address, last
  seen; then waiting pairings.
- `dun dund unpair <name>`: forget at once, closing its link. The other side
  keeps its record; if it dialled, its redials are refused ("does not know
  this dund").
- `/dund [peers | connect | pair | unpair | name]` in the TUI does the same.

With no dund running, status, peers, name and unpair read and write the
files; connect and pair need dund (it holds the links and the codes).

## Stage 2a, as built: sealed link, transports, candidates, hub forwarding

Code: `internal/dundpeer`: wire.go (frames, transcript, code), handshake.go
(both sides, over any Conn), seal.go, transport.go, link.go (paths,
migration, requests), candidates.go, dial.go (connect, keepers, parallel
dial), forward.go (hub forwarding), manager.go. Tests: dundpeer_test.go
(stage 1's, updated), stage2_test.go. Decision: decisions.md, "Multi-host
stage 2a".

What changed from stage 1: the handshake (ephemeral keys, version 3), every
frame after it is sealed, `peer.hello` carries caps and a version range in
place of `v`, either side redials, and a link may run on any of several
paths, through a hub too. A stage-1 dund and a 2a one do not link: each is
told which side to upgrade.

### Layers

```
requests, replies, notices   the registry's types, Manager.Handle   (registry.go, link.go)
the envelope (JSON)          Envelope                      (wire.go)
sealing, per path            ChaCha20-Poly1305, counters   (seal.go)
the handshake, per path      ed25519 signatures + X25519   (handshake.go)
a transport's Conn           WebSocket | hub stream | relay stream | QUIC (later)
```

Identity, the handshake, sealing and the envelope are the same on every
transport (ground rule 3).

### Transports

```go
type Conn interface { // whole messages, in order, both ways
    ReadMsg() ([]byte, error)
    WriteMsg([]byte) error
    SetReadDeadline(time.Time) error
    Close() error
    RemoteAddr() string
}
type Transport interface {
    Dial(ctx context.Context, c Candidate, to ed25519.PublicKey) (Conn, error)
}
```

Listening is whatever a transport accepts, handed to `Manager.Accept(conn,
host)`, which runs the dialled side's handshake. One transport per
candidate kind:

- **WebSocket** (lan, public, overlay, tunnel): `ws://addr/peer`, or the
  https/wss URL of a reverse proxy in front of the listener (hz,
  cloudflared); TLS there is extra, never relied on. Its listener is
  `/peer` on dund's HTTP listener (`ServeHTTP`).
- **hub** (forward.go): a stream through a peer both ends are linked to.
- **relay**: a hub dial through a linked relay (`relayTransport`); see
  "Relay" below.
- QUIC over a punched UDP path would be one more Transport whose Conn is a
  QUIC stream; nothing above it changes.

### The handshake (version 3)

Version 2 was 2a's first build; the security review (decisions.md,
"Multi-host 2a: pairing fixes after the security review") replaced it
with version 3:

```
dialler → hs.open   {hs: 3, offer: [3], name, key, commit}
                    commit = SHA-256("dun-peer/3 commit" | hs | offer | name | key | nonce | eph)
dialled → hs.open   {hs: 3, offer: [3], name, key, nonce, eph}
dialler → hs.reveal {nonce, eph}                         must match the commit
dialler → hs.auth {sig}                                  it has the dialled side's key paired; or
dialler → hs.pair                                        to pair (connect only):
          dialled → hs.pending {expires}; the person types the code there
          dialled → hs.paired {mac}; the dialler checks mac, then hs.auth
dialled → hs.auth {sig}                                  after checking the dialler's
either  → hs.error {error}, and closes
then, as the first sealed frame each way:
dialler → hs.link {sid, path, seq, replaces}
dialled → hs.link {sid}
```

- `eph` is each side's fresh X25519 key; `sid` is the link id each side
  means (below); `path` is the candidate kind the dialler used (a known
  kind, or refused) and `seq` its count of dials; `replaces` is the id of
  the path the dialler had and lost (empty or 16 bytes, or refused).
- **The transcript** each side signs (with its role) is the version, both
  sides' offers, both names, identity keys, nonces and ephemeral keys,
  length-prefixed under "dun-peer/3". Binding the offers means a later
  build that speaks two versions cannot be talked down to the older by a
  middleman that strips one.
- **Nothing in it can be ground.** Every value the dialler puts in is
  fixed by its hs.open and the commitment before it sees the dialled
  side's; the dialled side's nonce and eph answer that before it sees the
  dialler's; after the reveal neither side adds anything. What the dialler
  chooses later is not in the transcript: auth or pair is the message it
  sends, and the link's values (sid, path, seq, replaces) travel sealed in
  hs.link, after both sides have authenticated. Handshake bodies are read
  strictly (an unknown field is refused). In version 2 the reveal also
  carried sid, path, seq and replaces, unchecked and in the code, so a
  middleman could vary them until the two codes matched
  (TestMiddlemanCannotSteerTheCode).
- **The code** is `ABC-DEF-GHJK`. The first six are derived from the
  transcript and checked by the dialled side: a middleman, or a hub that
  forwards a pairing, has one transcript with each side, so the code the
  dialler shows is not the one the dialled side waits for
  (TestHubThatSwapsKeysShowsAnotherCode), but by 31^-6 per attempt. The
  last four are random, chosen by the dialler and never sent: they reach
  the dialled side only through the person, and with them it proves the
  code was typed there. hs.paired's `mac` is HMAC-SHA256 over the
  transcript and those four, keyed by HKDF of the handshake's X25519
  secret ("dun-peer/3 pair confirm"). A middleman that answers the
  dialler itself holds that secret, so a key-confirmation MAC alone would
  prove nothing; it does not hold the four, which it gets one guess at
  per connect (31^-4). The dialler records the peer only after the mac
  checks and the other side's hs.auth verifies; the dialled side only
  after the code was typed and the dialler's hs.auth verifies
  (TestDiallerRecordsOnlyAfterProof, TestApproveRecordsOnlyAfterSignature).
  `dun dund pair` waits for that, and says how it ended.
- **Nothing before authentication.** The dialled side's hs.open says
  nothing about the dialler: not whether its key is paired there, not a
  link id. An hs.auth it does not take gets one answer for an unknown key
  and a bad signature alike (`msgNotAccepted`), and it stores no state for
  the dialler before it authenticates (only the pairing rate limit and
  the waiting pairing). A dialler whose hs.auth is not taken while
  connecting pairs again on a new connection (the other side forgot it).
- **Pinning**: `connect --fp <fingerprint>` refuses any other key before
  a code is shown; `connect <hub>/<fingerprint>`, and `<hub>/<name>`,
  pin the key the hub lists.
- An `hs` the dialled side does not offer (stage 1 sends none, 2a's first
  build `hs: 2`) is refused, saying which side to upgrade.

### Limits before and after authentication

- A handshake message is at most 64 KiB: the WebSocket transport's read
  limit refuses a larger one from its header, before reading it. After
  hs.link the limit is a sealed frame's ceiling, 16 MiB, which a sender
  checks before sealing and a receiver before opening.
- Handshakes under way on the dialled side: 64 at once, 8 per remote
  host (a hub counts as one host); past them /peer answers 503 before the
  upgrade.
- Pairings waiting: 16 at once, 4 per host; 5 attempts per host per 5
  minutes.
- On a link, 64 of the peer's work (what `Manager.Handle` serves) run at
  once; one more is answered with an error and not run. The link's own
  requests (peer.ping, peer.list, fwd.open, st.open) have a cap of 16 apart
  from it, so a full work cap refuses none of them; fwd.open and st.open
  have their own stream caps too. A hello takes no slot (2026-12-27).

### Sealing

After hs.auth both sides derive, per path:

```
shared = X25519(dialler eph, dialled eph)
salt   = SHA-256(transcript, role "keys")
d2s    = HKDF-SHA256(shared, salt, "dun-peer/3 dialler to dialled"), 32 bytes
s2d    = HKDF-SHA256(shared, salt, "dun-peer/3 dialled to dialler")
```

A sealed frame is `counter (8 bytes, big-endian) | ChaCha20-Poly1305(key,
nonce = 0^4 | counter, plaintext = the envelope's JSON, ad = counter)`.
Each direction counts from 0, and the receiver takes only the next
counter: a frame replayed, dropped, reordered, tampered with, sealed for
the other direction, or not sealed at all ends the path. The ephemeral
private keys are not kept past the handshake, so a recorded path does not
open with the identity keys (forward secrecy).

### The link and its paths

A `Link` is the sealed relationship with one peer; a path is one transport
connection of it. At most one path is current.

- **Link ids**: each side keeps one random sid per peer while it has a
  link to it, and both are in the handshake. A path whose sids match the
  live link joins it; otherwise (a restart on either side) a new link
  replaces the old, whose waiting requests fail.
- **Choosing a path** (`better`), decided alike on both sides: a path whose
  `replaces` names the current one wins (its dialler lost that path, and
  the other side may not know yet); then the better candidate kind; then
  the path dialled by the lower identity key; then, of one dialler's, the
  later dial. The loser is drained: `link.drain` says nothing more comes
  on it, and it closes when the other side says the same (or after 5 s).
  When both sides dial at once, this leaves one path, the same on both.
- **Requests survive a path change**: ids are the link's, not the path's.
  Every request still unanswered is sent again, with its id, on a new
  current path; the receiver runs an id once (one in flight is not run
  again; one answered gets its kept reply, of the last 1024), so a request
  is neither lost nor run twice. hello, peer.ping and peer.list are not
  kept: each answers the state now and changes nothing, so one sent again
  runs again (a kept hello reply would say the old candidates). Replies go on whatever path is current
  when they are written.
- **A link id is never used again**: since ids count from 1 on each new
  link, and the peer keeps its replies by id, a handshake whose `sid` is
  not this side's current one (it took the id of a link that has closed
  since: a dial in flight at the close) is refused, not put on a new link
  under the old ids, where the peer's kept replies would answer its calls.
  The next dial takes a new `sid`, and the peer a new link for it.
- **Lingering**: a link whose current path drops waits 30 s for a redial
  before its requests fail (`ErrLinkClosed`).
- **Keepalive**: a sealed `link.ping` every 30 s on each path; a read that
  waits past two of them ends the path.

### Hello, caps and versions

`peer.hello` `{name, build, min, max, caps, candidates, gen}`: said first
on a link, again when the name or the candidates change, and answered at
any version.

- **Ready** (2026-12-27): a link is usable once the peer answered this
  side's hello. The answer is the peer's hello, so from then on each side
  has the other's. `Up` is Ready and a current path; `Serves` is Ready and
  the cap; a request's `Call` (but hello's) and a stream type's `Open` wait for Ready, the link's
  close or ctx. Ready stays closed across path changes. The keeper's "has a
  path" and `LinkedKeys` do not wait for it. Before, `Up` was true at
  attach and `Serves` at the peer's hello alone, so this side sent work
  while its own hello still ran on the peer (docs/decisions.md, "The peer
  link: Ready, a control plane, one hello sender").
- The peer's hello is kept in the read loop, before the next frame is
  read; its reply goes from a goroutine. So a request the peer sends after
  its hello finds it. One from an older build, which does not wait for
  Ready, can come first: it waits for the hello until the link closes. No
  timer: the 5 s `helloWait` is gone.

- One hello is in flight per link (2026-12-27): the link's helloer says
  it at the first attach and at a name or candidates change. A change
  while one is in flight drops that one and says the newer at once: the
  answer to the one in flight may be lost with a dead path, and the newer
  may be what names the path to move to. A hello refused or failed is
  logged and said again after the backoff (1 s doubling to a minute), or
  at once when a newer is asked for; before, its error was dropped and the
  change lost until the next.
- `gen` counts the hellos the sender has made. A hello and the reply to
  the peer's (each a hello) can still cross, and an older build sends
  several at once, so one made before the candidates changed can land
  after the one that says the change; a link keeps the hello with the
  highest `gen`. The peer's record and peers.json are written from the
  link's kept hello under the manager's lock, so the last write is the
  newest. No `gen` (an older build): always kept.

- The two use the highest version both ranges hold (this build: 2..2).
  With none, the link is up for hello only ("linked, needs upgrade"), and
  says which side: the one whose max is below the other's min.
- `caps` is every request type the side serves (hello, ping; fwd.open and
  peer.list on a hub; whatever `Manager.Handle` adds). A `Call` refuses
  a type the peer does not serve before sending it (`ErrNotServed`). This
  replaces stage 1's "every request refused at another v".

### Request types (built 2026-12-27)

`internal/dundpeer/registry.go`; docs/notes/api-stack.md increment f;
decisions.md "dundpeer's typed request registry". Each request and
stream type is declared once, as a package var:

- `NewRequest[Req, Resp](name, class, resend)`: the body and reply
  structs, the class (`hello`: peer.hello alone, answered in the read
  loop, no slot; `control`: the link's own, 16 at once; `work`: the
  peer's, 64 at once) and the resend rule (`runs again`, or `reply
  cached`: the kept reply answers a request sent again).
- `NewStream[Head](name, messages)`: the head struct and the messages.
- A name declared twice panics at init. A name the registry lacks (a
  newer peer's type) is work with its reply cached, and is answered
  "unknown request".
- A caller sends by the type: `ReqPing.Call(ctx, l, struct{}{})`,
  `StreamHTTP.Open(ctx, l, head)`; `l.Serves(t)` reads the caps. A server
  registers `m.Handle(t.Handler(f))`; `f` gets the decoded body and
  returns the reply struct.

| type | class | resend | body | reply |
|---|---|---|---|---|
| peer.hello | hello | runs again | Hello | Hello |
| peer.ping | control | runs again | {} | Pong `{pong}` |
| peer.list | control | runs again | {} | []HubPeer |
| fwd.open | control | reply cached | fwdOpenBody | {} |
| st.open | control | reply cached | stOpenBody | {} |
| share.list | work | reply cached | {} | []listed |
| share.http | stream | | head callHead | messages H, B, E |

`internal/dundpeer/peerschema`'s test renders the registry, each struct's
JSON fields and types too, and compares it to its `schema.txt`: a changed
type fails until it is regenerated (`DUN_UPDATE_GOLDEN=1 go test
./internal/dundpeer/peerschema/`), so the change is a reviewed diff. The
test imports each package that declares a type. The wire is pinned
apart: `TestWireUnchangedForAnOldPeer` (dundpeer) plays a peer of the
build before the registry on a sealed path, every frame both ways a
literal; `TestWireUnchangedForShares` (hostshare) holds share.list's and
share.http's frames. Notices (`link.*`, `fwd.data`, `st.data`, …) are not
requests: they are not in the registry, and the wire tests pin them.
- `dun dund peers` shows each peer's build and path, and marks the older
  side (by protocol, then by build version).

### Candidates

`{kind, addr, via, dialable}`, ranked best first:

| kind | what |
|---|---|
| lan | a private address on an interface the listener is on |
| public | a global address on such an interface |
| overlay | Tailscale (100.64.0.0/10, fd7a:115c:a1e0::/48), or an interface named zt\*, wg\*, tailscale\*, nebula\*, utun\* |
| tunnel | an address set with `dun dund address add <url>` (hz, cloudflared, ssh -L), and the address connect dialled |
| hub | a peer that forwards (via: its key) |
| relay | a relay (`internal/dundrelay`) |

- A dund announces its listener's interface addresses (a wildcard
  listener: every interface's; a loopback one: none) and its configured
  addresses. A laptop with no listener and no address announces none and
  only dials. Nothing embeds a VPN: an overlay is noticed by its
  addresses.
- Announced in hello; `dun dund status` lists them. Each peer's
  last-known are kept in peers.json (`candidates`), with the hubs this
  side reached it through (a peer's hello never sets a hub).
- Interfaces are polled every 30 s (`NetworkChanged`); a change is
  announced on every link, and every peer is tried again for a better
  path.

### Dialling either way

Each peer has a keeper: whenever this side has a dialable candidate for
the peer better than the link's current path (any, with no path), it dials
them in parallel, happy-eyeballs style: best first, the next after 250 ms
or as soon as one fails; the first to authenticate carries the link, and
the others are called off. Without a link it backs off (1 s doubling to a
minute); with one, a better path that does not answer is tried again on
the next change. So whichever side can dial the other redials, and both
may.

A peer's candidates: what it announced, the address connect dialled, the
hubs it was reached through, and every other linked peer whose caps have
fwd.open (a hub it may be reachable through; the hub refuses if not).

### Hub forwarding

A dund linked to both A and C carries an A↔C connection as an opaque
stream inside its own sealed links:

```
A → hub  fwd.open  {to: C's key, s}     request; s is A's stream id on the A–hub link
hub → C  fwd.open  {from: A's key, s}   request; C answers once it takes the stream
either   fwd.data  {s, own, d}          notice: d is one message of the stream
either   fwd.close {s, own, error}      notice: the stream is over
```

- A stream id is the opener's on that link; `own` says the frame's sender
  chose it, so the two sides' ids never meet.
- The stream carries A and C's own handshake, then frames sealed with A
  and C's keys. The hub sees the handshake's public values (names, keys,
  nonces, ephemeral public keys), never a link's plaintext (test: a known
  payload is in nothing the hub opens). C runs the dialled side's
  handshake on the stream: a paired peer links; any other gets only
  pairing, rate-limited per hub and key, with the code typed on C.
- Policy: the hub forwards only between two peers it is paired with and
  linked to, only when the opener names the other by key
  (`fwd.open {to}`), and only when the other takes it. Per opener: 30
  opens a minute and 16 streams at once. A stream whose reader falls
  behind (256 messages, or 32 MiB, queued) is closed, and so is one that
  carries a message over 8 MiB.
- The far end does not trust the hub's `from`: it holds each hub link to
  the same 30 opens a minute and 16 streams, counts its handshakes and
  pairings against the hub (`via <hub's key>`), never against `from`,
  and refuses a stream whose handshake is from another key than `from`
  (TestHubVaryingFromIsCappedPerHub).
- `dun dund connect <hub>/<peer>` pairs through a linked hub: `peer.list`
  asks the hub for its linked peers (name and key); `<peer>` is a name
  there, or a fingerprint. The peer is kept with the hub as a candidate.
- `Config.NoForward` turns the hub role off (the dund then neither
  forwards nor takes forwarded streams).

### Commands (added)

- `dun dund address [add|remove <url>]`, `/dund address`: the configured
  addresses; announced at once when dund runs.
- `dun dund status`: also this dund's build and candidates.
- `dun dund peers`: also each peer's path and build (the older side
  marked), and which side needs the upgrade.
- `dun dund connect <hub>/<peer>`: pair or link through a hub.
- `dun dund connect <addr> --fp <fingerprint>` (`/dund connect <addr>
  --fp <fingerprint>`): link only with that key.
- Fingerprints are 128 bits (the first 16 bytes of SHA-256 of the key, in
  hex by fours), in status, peers, connect and the waiting-pairing notice.
- The state dir is closed to 0700 on load when group or others can open
  it, and a peer-key.pem that group or others can read or write is
  refused (it may have been read: replace it).

### Not in 2a

- Session addressing and forwarding (`<id>@<dund>`, `/new --on`): stage
  2b, on `Manager.Handle` and the `more` replies. A stream of `more`
  replies is not resent on a path change (only whole requests are); 2b
  resumes event streams by seq, as dund does now.
- A forwarded stream's frames are notices, not requests: if the hub's own
  link changes path mid-stream, a lost frame breaks the inner path's
  counter, and the inner link redials. No byte-rate limit on a hub yet.
- A dialled side that loses its path and cannot dial back (a laptop's
  home) waits for the dialler to notice (its read deadline, about a
  minute), as in stage 1.
- The web listener's public URL is not announced by itself: set it with
  `dun dund address add`.

## Bridges

Ways two dunds that cannot dial each other directly still link. All sit
behind the Transport interface, and all carry only sealed streams:

- **Overlays** (Tailscale/Headscale, ZeroTier, Nebula, WireGuard): used
  where installed, never embedded; their addresses are candidates.
- **Tunnels the person sets up** (ssh -L/-R, hz, cloudflared): a tunnel
  candidate, `dun dund address add`.
- **Hub forwarding** (built in 2a): any peer linked to both.
- **Relay**: a hub that holds no sessions (`internal/dundrelay`, "Relay"
  below). A relay candidate is `{kind: relay, addr: <its URL>, via: <its
  key>}`; dialling one is: link to the relay, then fwd.open to the peer's
  key.
- **Punched UDP** (later): STUN for the reflexive address, ICE, then QUIC
  over the punched path, signalled through a hub or the relay.

## Relay (the dund relay, built 2026-12-11, landed 2026-12-18)

`internal/dundrelay`. Not dun-acp's relay (docs/relay.md, `internal/relay`:
mailboxes and pairing for the desk and its hosts); this one carries
dund-to-dund links, the Bridges kind above. Salvaged from
aw4-clone-unlanded (95e7ab0c, 9b0bd54d, 1d368571), whose docs/relay.md
section it was before dun-acp's relay took that file. Nothing runs it yet:
no command starts one (a `dun relay` is later).

- **Shape.** One process behind a reverse proxy that ends TLS on 443, the
  shape of a public dund. It speaks the WebSocket transport: `/peer` on its
  HTTP listener, the handshake and sealing of every other dund link, and
  `fwd.open` to a peer's key for every forwarded stream, exactly as through
  a hub. Unlike a hub it stores no sessions and no peers: its state is the
  invite list and per-key counters, in memory. Losing it loses nothing.
- **Limits**, all at the relay, never asked of the dund; each refusal is
  counted in `dund_relay_rate_limited_total{kind}`:
  - handshakes: a window of `HSCap` (4) per `HSWindow` (5 min) per remote
    address *and* per key (one key roaming across addresses is held as
    one address is); existing links are untouched;
  - frames: `hsMaxMsg` (64 KiB) until the handshake completes, then
    `maxFrame` (16 MiB), as on any link; streams queue as a hub's do
    (`fwdQueueMax`);
  - bandwidth: a per-stream byte rate (`StreamKbps`) and a per-day byte
    total per key (`DailyBytes`); either closes the offending stream on
    both legs (`kind="bandwidth"`, `kind="quota"`), never the link.
- **Standing.** It forwards already-sealed streams only and never ends a
  link's Noise. Its metrics carry counts, no address, key, URL or secret.
  Down, it is down: dunds fall back to their other candidates; it is
  never load-bearing for a link with another path.
- **Gates, in order:** the invite gate (an uninvited key is refused at
  the handshake, before any framing, and no rate counter moves), then the
  handshake buckets, then the frame caps. A gate refuses; it never
  degrades.
- **Invite gate.** An operator invites a host key (`Relay.Invite`); there
  is no open mode. Revoking drops the key: its live links close at the
  next sweep and its next handshake is refused.
- **Seams in dundpeer.** `Config.Gate` (Admit at the handshake) and
  `Config.StreamBytes` (every frame a hub forwards between two linked
  peers); `Manager.LinkedKeys` and `CloseLink` for the sweep. A dund's own
  manager sets neither. `relayTransport` is `fwdTransport` through the
  candidate's Via.
- **The claim binds the relay URL.** A dund with `Config.RelayURL` puts it
  in its hello's candidates as `{kind: relay, addr: <URL>}` (not
  dialable: it says where, not how), and a peer keeps it in peers.json;
  `Peer.RelayAddress` reads it from there, so it survives a restart.
- **The relay-bound peer is a relay candidate.** When the peer's claim
  names a relay that is linked here and forwards (the linked peer whose
  address is the claim's URL), `dialCands` offers it as `{kind: relay,
  addr, via}` instead of a hub: the same fwd.* wire, ranked last, so any
  announced address wins, and the link readdresses onto one in place when
  it appears. A peer whose claim names no relay never gets one. A path a
  peer accepts as relay (like hub) does not become its address.
  `CloseLink` wakes the peer's keeper (a closed link wakes none by itself).
- **Metrics** (`/metrics`): `dund_relay_links{result}`,
  `dund_relay_streams`, `dund_relay_bytes_total{direction}`,
  `dund_relay_rate_limited_total{kind}` (named apart from dun-acp's
  `dun_relay_*`).
- **Tests.** dundpeer's `TestClaimBindsRelayUrlAndDeviceResolvesRelayAddressFromTheClaim`
  and `TestHostToHostOverRelayUsesLocalFirstPathsAndReaddressesOnAddressChange`
  (sealed over the relay, the readdress, a peer with no claim); dundrelay's `TestRelayPhase1` (invite refusal, two invited hosts and an
  echo, revocation, each limit) and `TestRelayEnforcesDesignLimitsStandingAndGatesAndReportsFullerMetrics`
  (idle metrics at zero, invite before buckets, per-key and per-address
  buckets each refusing, no address or key in the metrics body).

## Streams on a link (built 2026-12-15)

`internal/dundpeer/stream.go`. A two-way run of messages between a dund
and one peer, for what one request and its reply cannot carry (a
provider's streamed answer, an MCP session). Unlike a hub's `fwd.*`
streams they are the link's own: sealed with its keys, never forwarded.

```
opener → st.open  {type, s, head}     request; the far end answers once it takes it
either → st.data  {s, own, n, d}      notice: one message; n counts them per direction from 1
either → st.close {s, own, error}     notice: the stream is over ("" a clean end: EOF)
```

- A stream type is declared (`NewStream`, "Request types") and served by
  `Manager.Handle(t.Handler(h))`; it is said in hello's caps beside the
  request types, so its `Open` refuses a peer that does not serve it
  before sending anything. The handler's return closes the stream (nil
  cleanly, else its error to the opener).
- `n` catches a frame lost with a path that dropped (notices are not
  resent): the stream closes with an error rather than handing its reader
  a hole. A link that goes down closes its streams.
- Limits: 64 streams a peer holds open on a link; a message of at most
  1 MiB; a reader that falls behind (256 messages or 32 MiB queued) closes
  it. No byte-rate limit.
- `Manager.SetTap` shows a test every frame a dund opens, in the clear.

## Sharing providers and MCP servers (built 2026-12-15)

aw4 `i_1m9ym2mga4x82d004myfyd`; mockup `docs/mockups/routing.html`;
decisions.md "Hosts share providers and MCP servers"; the gateway's
endpoints in dun-acp.md "Sharing between hosts". Code:
`internal/hostshare`, `internal/shareroute`, `internal/dundcli/share.go`.

Carl: a provider or an MCP server runs on the host that has it (its key,
its token, its network) and other hosts call it there; nothing secret is
copied. A host offers it to named hosts; each call is checked where it
runs.

### The owner

- **Offers** are, on a host in a system, the system log's (an
  `acpsys.OpOffer` approved like any change; dund folds the gateway's
  `system-log.json`: docs/dun-acp.md "Sharing between hosts" →
  "Approval"), and on a host in no system `<home>/dund/offers.json`:
  `{kind: provider|mcp, name, hosts, models, capUSD, at, approval}` (an
  older offer's `zdr` vouch is read and ignored). A provider is one in dun's
  `config.json` (not a peer one); an MCP server is one defined in the
  gateway's global `mcp.json`, else dun's `mcp.json` (command, url or
  image). Nothing is offered by default. A provider needs `capUSD`.
- **Every call is checked against the offer as it is then**: the caller
  (by this host's name for the peer) is in `hosts`; a provider call's path
  is a model call (`/models`, `/models/<id>`, `/chat/completions`,
  `/completions`, `/embeddings`, `/responses`, `/messages`: never an
  admin or key path the owner's key would open); its `model` is in
  `models` (none: all), and `/models` lists only those; the caller's spend
  today is under `capUSD` (else 429); a call asking for zero data
  retention goes to a model that honours it by the owner's own config
  (OpenRouter's field added for OpenRouter or a gateway; a plain local
  server as it is) or one the owner's person blessed (as it is), else
  403 `zdr_not_honoured`; a call that does not ask (the person confirmed
  the model without ZDR on the user's host) is never refused for it
  (docs/dun-acp.md "Sharing between hosts" → "ZDR on a shared provider").
  Refusals are answered as HTTP errors,
  OpenAI-shaped (`{"error": {"message", "type", "code"}}`), with a reason
  that names the hosts and the terms.
- **The key or token is added on the owner**, after the stream: a
  provider's `Authorization: Bearer <key>`, an MCP server's bearer and
  headers; a command's or image's env is the process's. No header the
  caller sent its own listener crosses but `Content-Type`, `Accept` and
  MCP's session headers. Tests check that no secret is in any frame
  either dund opened, or any file on the user's host.
- **The meter** (`<home>/dund/share-usage.json`, 8 days): by the owner's
  local day, caller and offer: USD as the provider reported it
  (`usage.cost` in the body or the last stream chunk, or LiteLLM's
  `X-Litellm-Response-Cost`), calls, tokens, refusals. A provider that
  reports no cost counts calls and tokens, and its cap is never reached.
  Concurrent calls can each pass the cap check and overshoot by what is
  in flight.
- **MCP servers**: a remote one's exchanges go through to its URL. A
  command or an image (rootless podman) runs on the owner, one process per
  MCP session (a caller's `initialize`), and the owner speaks Streamable
  HTTP for it, each request answered with JSON. Not carried: the server's
  messages outside a request's answer (notifications dropped; its
  requests, sampling or elicitation, answered "not supported"), the GET
  stream (405). A session idle 30 minutes is ended.
- **A withdrawal** (or an offer that no longer names the caller) ends the
  calls under way on it (a stream is cut, not finished) and its MCP
  sessions; the next call is refused.

### The user

- dund's **share listener**, on loopback, `<home>/dund/share.json`
  `{addr, token}` (0600; the port is kept across restarts so an engine's
  provider URL stays good): every route takes `Authorization: Bearer
  <token>` and refuses a request with an `Origin`.
  - `/p/<host>/<name>/…`: host's provider, OpenAI-compatible (the base
    URL a dun provider of kind peer resolves to); `/p-zdr/…` (or a header
    `X-Dun-ZDR: 1`) asks for zero data retention.
  - `/m/<host>/<id>`: host's MCP server, Streamable HTTP (what a
    host-provided server in the gateway's scopes resolves to).
  - `/share/…`: the control API the gateway's `/shares` wraps.
- Each call is one `share.http` stream on the link to the owner: the head
  `{kind, name, method, path, query, header, zdr}`, then the body as `B`
  pieces and an `E`; the answer `H {status, header}`, then `B` pieces, then
  a clean close. A message's first byte is its tag; a piece is at most
  64 KiB, a request at most 64 MiB.
- `share.list` (a request) is what the owner offers the asker, with the
  asker's use of each today: the user's state shows it beside the link's
  path and a ping's latency.
- **Offline**: no link, or a link with no path, fails the call at once
  with 503 "desktop is offline". A link that drops mid-answer cuts it.
  Nothing falls back.
- Calls go over whatever path the link has (LAN, a tunnel, a hub; the
  relay once it carries links): the desk need not be open, and the
  desk's `/h/` relay is not used.

## Stage 2b, planned: addressing and forwarding sessions

- A session is an address, `[<kind>:]<id>[#<step>][@<dund>]`
  (Carl 2026-12-17, 2026-12-28; `proto.ParseAddress`, docs/notes/
  coordinators-and-asks.md "The address"): `3.5@basalt` is session 3's
  sub-agent 5 on basalt; the kind defaults to a dun session, a bare `<id>`
  is local, `.<sub>` a sub-agent's session (one level), `#<step>` a step of
  its plan. This replaces the `<dund>:<id>` this stage first
  planned: one form for host and sub-agent. Everything that takes a session
  takes it: `dun --resume abc@basalt`, `/sessions` (grouped by dund), `dun
  msg`, `/schedule --to`, the ACP bridge's `session/load`. Built now: the
  parse, and dund's lookup of a local address (`…@<this host>`, a
  sub-agent's `.<n>`); another host's is refused
  until the forwarding below.
- The local dund proxies: a client stays connected to its own dund, which
  forwards commands over the link and streams the peer's events back (the
  envelope's `more` replies; seq replay per session as now). The ACP bridge
  needs no remote transport.
- Starting a session on a peer: `dun --on basalt --workspace <path>` or
  `/new --on basalt`. With no path, the peer finds its own checkout of the
  local project by identity (git root commit), and refuses with its
  project list when it has none.
- No transitive routing of sessions: to reach C's sessions from A, A links
  to C (directly, or through a hub that forwards the sealed link, 2a).
- The channel is protected first: stage 2a seals every frame, so 2b's
  session commands travel sealed end to end.
- **Idempotency ids** (from the 2a security review): a link's table of
  answered request ids is in memory only, so after a restart on the
  receiving side a request sent again runs again. Every request that
  starts a process (a session, an engine, a command) carries an
  idempotency id the caller chooses, and the receiver persists it with
  the result, so a retry after a restart on either side gets the first
  result and starts nothing.
- **In-flight cap**: a link runs at most 64 of the peer's requests at once
  (built in 2a: one more is answered with an error and not run). 2b keeps
  it per link, and its long-lived event streams count against it.

## Stage 3, planned: /dund transfer

`/dund transfer <dund> [dir]` moves the current session to another dund;
its id stays the same (Carl's decisions, 2026-12-09):

1. Wait for a turn boundary (`--now` interrupts); refuse while jobs or
   sub-agents run, or `--kill`.
2. The workspace goes as a tar stream over the link: what git sees (tracked
   files, untracked files not ignored, and .git), so history and
   uncommitted work arrive exact; `--all` adds ignored files; a directory
   that is not a git repo is tarred whole.
3. Target directory: `[dir]`, else `~/.dun/work/<name>` (the dund setting
   `work_dir`). The same rule both ways; no in-place reuse of an original
   checkout.
4. The session file and its sidecars travel (plan, session memory notes,
   session-scope grants, folds, reviews, until and loop entries). Paths
   outside the workspace are asked again on the target.
5. The target resumes the engine; the source keeps a forwarding stub for a
   day so attached clients follow. The model comes from the target's
   config; a model it lacks is said before the transfer starts.

Not in v1: sub-agents across hosts, submodules or LFS in uncommitted work,
shared project or global memory across hosts.
