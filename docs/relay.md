# Relay: phase-1 design

The relay is the seam `ErrRelayPlanned` marks in
`internal/dundpeer/transport.go`: a process that carries sealed streams
between dunds that cannot reach each other directly. This document is
phase 1's design — its limits, standing, gates, shape, and the invite gate
that decides who may claim a host through it. Phase 2 (device lifecycle,
host-to-host over the relay, WebRTC direct paths) builds on it; the RL
feature rows for that work are the promise phase 2 completes.

Ground rules this design inherits, not restates:

- A relay is a hub that holds no sessions: hub and relay share the `fwd.*`
  framing of `internal/dundpeer/forward.go`, and a candidate for one is
  `{kind: relay, addr: <its URL>, via: <its key>}` (docs/multi-host.md,
  Bridges).
- A path — hub, relay, tunnel — never sees a link's plaintext
  (docs/multi-host.md, ground rule: sealing sits above the transport).
- The gateway's `/h/<host>/` raw WebSocket relay
  (docs/decisions.md, 2026-12-10) is a different thing: it relays raw
  terminal bytes for the web desk. The relay here carries Noise-sealed
  dund streams only.

## Shape

Phase 1 is one process, `internal/relay`, deployed behind a reverse proxy
that ends TLS on 443 — the same deployment shape as a public dund
(cloudflared/hz; docs/multi-host.md). It speaks the WebSocket transport:
`/peer` on its HTTP listener, the handshake and sealing of every other
dund link, and `fwd.open` to a peer's key for every forwarded stream. A
dial is: link to the relay, then `fwd.open` to the peer's key, exactly as
through a hub.

Unlike a hub, it stores no sessions and no peers: its state is the invite
list (§ Invite gate) and per-key limit counters, in memory. Losing the
process loses nothing that must survive.

The relay transport in `internal/dundpeer` stops answering
`ErrRelayPlanned` when this lands; the wire is unchanged, because it was
designed here first.

## Limits

Every limit is enforced at the relay, not asked of the dund. Counters are
per admitted key; a limit exceeded closes that key's connections and is
counted in `dun_relay_rate_limited_total{kind=...}`.

- **Handshake rate.** A token bucket per remote address and per key for
  handshake and pairing attempts, sized as the hub's pairing rate limit
  already is (`internal/dundpeer/security_test.go`, `pendingPerHost`).
  Exhaustion refuses new handshakes; existing links are untouched.
- **Frame size.** The handshake read limit stays `hsMaxMsg` (64 KiB)
  until the handshake completes, then `maxFrame` (16 MiB) — the same
  caps as any dund link (`internal/dundpeer/wire.go`). The relay adds no
  larger frame.
- **Stream queue.** A forwarded stream's queue is bounded in messages and
  bytes as the hub's is: `fwdQueueMax` (32 MiB) per stream
  (`transport.go`, msgQueue). A slow reader drops that stream's writer,
  not the link.
- **Bandwidth.** A per-stream byte-rate cap (`relay.streamKbps`) and a
  per-day byte cap per key (`relay.dailyBytes`), both set in config with
  defaults; exceeding either closes the offending streams and counts
  under `dun_relay_rate_limited_total{kind="bandwidth"}`. Phase 1
  enforces the caps; the metrics row of RL's "fuller metrics" is what
  phase 2 reports against them.

## Standing

What the relay may and may not do, enforceably:

- It forwards already-sealed streams only. It never terminates a link's
  Noise, never sees names, keys exchanged in cleartext, or payloads.
- It logs and metrics nothing that identifies a stream's content: no
  addresses from inside the tunnel (LAN/VPN candidates included — RL's
  direct-path row requires the same for phase 2), no per-stream payload
  metadata beyond byte counts and the two ed25519 keys of a link.
- It holds no sessions: no history, no re-delivery, no state beyond the
  invite list and counters. A device that misses a stream misses it.
- Down, it is down: dunds fall back to their own candidates (hub, direct
  paths). The relay is never load-bearing for a link that has another
  path.

## Gates

The relay gates, in order:

1. **Invite gate.** A dund may link only if its key is invited (§ below).
   Uninvited keys are refused at handshake, before any framing.
2. **Handshake and pairing limits** (§ Limits) per address and key.
3. **Frame caps** (`hsMaxMsg`, then `maxFrame`) per connection.

A gate refuses; it never degrades. There is no authenticated-but-throttled
half-state beyond closing the offending streams for the bandwidth caps.

## Invite gate

Hosts are claimed through the relay: a host's claim carries the relay URL
bound in (RL's claim row), and a device resolves the host's relay address
from the claim itself. The relay gates that claim by invite:

- An operator invites a host key out of band (`dun relay invite <key>`,
  config-only in phase 1): the key joins the invite list. This is the
  allowlist `ErrRelayPlanned`'s comment already sketches — "an optional
  allowlist keeps it private" — made mandatory: phase 1's relay admits
  invited keys only, no open mode.
- A link whose key is not on the invite list is refused at handshake.
- A claim (the host's first link to the relay) from an uninvited key
  fails the same way; the invite is what makes a host claimable at all.
- Removal is revocation: dropping a key from the invite list means its
  next link is refused and its current links close at the next gate
  check.

Invite tokens are secrets in the clear only inside the operator's
terminal and the relay's config; they never appear in relay logs or
metrics, matching the standing above.

## Metrics

Phase 1 emits, as Prometheus counters/gauges on the relay's listener:

- `dun_relay_links` (gauge, by admit/refuse)
- `dun_relay_streams` (gauge, open forwarded streams)
- `dun_relay_bytes_total{direction}` (sealed bytes forwarded; counts
  only, no content)
- `dun_relay_rate_limited_total{kind}` (handshake, bandwidth, quota)

No label carries an address from inside a tunnel, and none carries an
invite token.

## Proven

`TestRelayPhase1Docs` (`internal/dundpeer/relaydocs_test.go`) proves this
document exists and states all five of its parts — limits, standing,
gates, shape, invite gate. The relay server's own enforcement and invite
gating are proved by the relay's tests, not by the doc test.