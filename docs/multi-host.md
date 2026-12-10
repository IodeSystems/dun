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

Build order: (1) connect and pair, (2) addressing and forwarding
(`<dund>:<id>`, `/new --on`), (3) `/dund transfer`. Stage 1 is built; 2 and
3 are planned below.

## Ground rules (Carl 2026-12-09)

These hold for every peer link, whatever carries it:

1. **No plain text.** Every byte after the handshake is sealed end to end
   between the two dunds' keys. A transport's own TLS (wss, a relay's,
   a VPN's) is extra, never relied on. Stage 1 seals only the handshake;
   stage 2 must fix that before anything else crosses the link.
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

Code: `internal/dundpeer` (identity.go, store.go, wire.go, manager.go,
dial.go, link.go); the commands in `internal/dundcli/peercmd.go`; /dund in
`internal/tui/dundpeers.go`; the frames in `proto/dundpeer.go`.

### Identity

- **Name**: the host name's first label, lowercased (`DefaultName`), until
  `dun dund name <N>` sets one (`<home>/dund/name`). A name is a host label:
  `[a-z0-9][a-z0-9-]*`, up to 63, never a `:` (stage 2's `<dund>:<id>`).
- **Key**: ed25519, made at dund's first start, `<home>/dund/peer-key.pem`
  (PKCS#8 PEM, 0600). It never leaves the host; only the public half is
  sent.
- **Fingerprint**: the first 8 bytes of SHA-256 of the public key, hex in
  fours (`1a2b:3c4d:5e6f:7081`). `dun dund status` prints the name and the
  fingerprint (and whether dund runs, and the web listener).

### /peer

A WebSocket at `/peer` on dund's HTTP listener (`dun dund enable web`). It
is an open path in dundapi (no cookie, no bearer token): the handshake is
its authentication. A request with an `Origin` header (a browser page) is
refused at the upgrade. It is also kept off the `dun.localhost` redirect.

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
`23456789ABCDEFGHJKMNPQRSTUVWXYZ`, shown `ABC-DEF`) and the other dund's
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
  it as a note. The web app does not show it yet (it would ignore the
  kind). `dun dund status` and `peers` list waiting pairings too.
- **What the dialler trusts**: until the code is typed on the other side,
  the dialler has only the other dund's word for its name and key. The
  dialler records the peer when the other side says the code was typed; a
  middleman could say that falsely. So connect shows the fingerprint to
  check against `dun dund status` on the other host. (A PAKE would close
  this; not worth it here.)

### Names

The first dund to hold a name keeps it (Carl 2026-12-09). A new peer whose
name is taken, by another peer or by this dund itself, is recorded as
`name-2`, `name-3`, …, and `claims` keeps the name it gives itself. The
suffix is local to the recording side: each dund names its own peers, and
the other side calls this one what it likes. A peer that renames itself
later keeps the name it was recorded with.

### The link

After the handshake the connection stays up as a `Link`. Either side sends
requests on it (`Link.Call`), and `Manager.Handle(type, handler)` is where
stage 2 adds its requests. Stage 1 has two:

- `peer.hello` `{name, build, v}`: each side says it first, and it is
  answered at any `v`. A peer whose `v` is not this build's
  (`proto.Version`) shows as "linked, needs upgrade" and gets nothing
  else: every other request to or from it is refused.
- `peer.ping`: answered `{"pong": true}`.

Until a peer has said hello, only hello is answered. WebSocket pings every
30 s keep the link alive; a read that waits past two of them ends it.

**Reconnect**: the side that dialled redials with backoff (1 s doubling to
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

## Stage 2, planned: addressing and forwarding

- A session is `<dund>:<id>`; bare `<id>` is local. Everything that takes a
  session takes this: `dun --resume basalt:abc`, `/sessions` (grouped by
  dund), `dun msg`, `/schedule --to`, the web app, the ACP bridge's
  `session/load`.
- The local dund proxies: a client stays connected to its own dund, which
  forwards commands over the link and streams the peer's events back (the
  envelope's `more` replies; seq replay per session as now). The ACP bridge
  needs no remote transport.
- Starting a session on a peer: `dun --on basalt --workspace <path>` or
  `/new --on basalt`. With no path, the peer finds its own checkout of the
  local project by identity (git root commit), and refuses with its
  project list when it has none.
- No transitive routing: to reach C from A, connect A to C.
- **First, before any command crosses the link: protect the channel.**
  Stage 1 authenticates the handshake only; the messages after it travel
  as plain WebSocket frames, unencrypted and unsigned. That is harmless
  while the link carries hello and ping, but stage 2's requests start
  engines and run commands, so anyone able to alter traffic on a LAN or
  plain-ws path could inject them. Derive a session key in the handshake
  (X25519 bound to both signed transcripts) and seal every envelope with
  an AEAD and a sequence number; refuse unsealed frames. An ssh tunnel
  already protects its own leg, but the link must not depend on how the
  person routed it.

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
