# Desk features and the hosted origin

Research for the "desk runs locally with no special domain names" work
(base main@a59f47bf7). Question: which desk features depend on a hosted
origin today, and what is the local fallback for each? Answer in one
line: **the desk itself needs no hosted origin; what needs one is
cross-device reach (the relay), public per-system origins, and the
split-key ceremony's tunnel — and each of those already has a local
path or a plain refusal, except the ceremony's tunnel route.**

Evidence is code read on this base, not a device run. File names are
the proof; the two dev pieces that build on this note name the exact
refusal wording they implement.

## Works on a plain local origin today

- **The desk, agents, sessions, editor, files, plans, terminals.**
  `dun-acp serve` defaults to `127.0.0.1:7477` (`cmd/dun-acp/main.go`),
  serves the embedded desk, and gates requests on a local token file
  (`internal/acpgw/server.go`: `LoadOrCreateToken`, `authorized`,
  `gate` — "a token is required", "origin not allowed"). No relay, no
  system, no DNS is consulted to start it: with no relay paired,
  `startLink` returns without dialling. `--addr` on a LAN address
  serves the same desk, still token- and Origin-gated.
- **A person terminal and an agent's terminals.** The person's shell
  is a pty on the gateway's host at `/term/shell/ws`
  (`internal/acpgw/shell.go`); agents get ACP `terminal/*`
  (`internal/acpgw/term.go`). This is the desk's answer to the TUI's
  terminal use — on the gateway's host, not on the browser's.
- **Other hosts and ssh-only agents.** Hosts are added by URL and
  relayed through the local gateway at `/h/<host>/`; an agent's
  command may be `ssh <host> <agent>` in `agents.json` (ACP over stdio
  carried by ssh, `docs/dun-acp.md`); a gateway on another machine is
  reached by `ssh -L`, a VPN, or TLS the person configures. What the
  desk does *not* cover is a machine with only ssh and no gateway
  anywhere: running `dun` itself interactively in that ssh shell is
  still TUI-only. The desk answer is to install `dun-acp` there (one
  binary, embedded desk) or run a gateway elsewhere with the ssh-agent
  form. The deprecation notice must say that, not claim parity.
- **OIDC sign-in is optional, not a hosted-origin dependency.** With
  no `--oidc-*` flags the token is the sign-in; with them, sign-in
  depends on that provider (its issuer, client id, callback derived
  from the address the browser used) and the desk still works without
  it via the token.
- **Level-1 notifications** (while a desk runs: `desk/src/notify.ts`,
  `Notification` from the settings row). Needs a secure context, so
  `localhost`/`127.0.0.1` qualifies and a plain `http://<LAN IP>`
  does not. No hosted origin is involved; the browser's push service
  is only used at level 2, below.

## Needs a hosted origin (or a system), with the local fallback

- **Per-system origins.** Already local for one machine:
  `sysorigin.LocalApex` is `localhost`, `Apexes.With` always adds it,
  and `desk/src/shell/origin.ts` `ownOrigins` returns true for
  `localhost`/`*.localhost` — `<label>.localhost:<port>` is a secure
  context browsers send to loopback. The `Guard` (`internal/sysorigin`)
  passes plain Host/Origin and refuses another system's label
  (421/403, `ErrOtherHost`/`ErrNoSystem`/`ErrOtherOrigin`). Hosted-only
  is: many systems distinguished on one *public* apex, which needs
  wildcard DNS and a wildcard certificate, plus the apex landing page
  (`sysorigin.App`). A host in no system has `Label() == ""`
  (`internal/acpsys`), so labelled requests are refused by design.
  **Refusal the local build must name:** "this host is in no system;
  a system's origin names one — join a system (`dun-acp pair`), after
  which `<label>.localhost:<port>` works locally."
- **The relay tunnel (anywhere access, pairing, devices).**
  `serve --relay` dials out to a relay (hosted or self-hosted
  `serve --hostless`); pairing codes, device keys, WebRTC signalling
  and readdress all travel through it (`docs/relay.md`). Local
  fallback, in the order the desk already tries: loopback
  `ws://127.0.0.1:<port>`, then WebRTC direct on a shared network
  (no TURN — a pair that cannot connect directly stays relayed), then
  the relay. On one machine or one LAN, the first two need no relay
  at all; pairing itself does. **Refusal:** "reaching this host from
  another device needs a relay: pair with `dun-acp pair <code>
  --relay <URL>`, or reach the gateway directly (127.0.0.1,
  `ssh -L`, VPN)."
- **PWA install.** The manifest and icons are static files served by
  the gateway; `desk/src/pwa.ts` offers the browser's prompt or a
  Safari/iOS hint. The only hosted-origin-shaped requirement is a
  secure context: `installOffer` returns nothing on a non-secure page
  ("not a secure page"). `localhost`/`127.0.0.1` is a secure context;
  a plain `http://<LAN IP>` is not. **Fallback:** the desk as a
  browser tab — nothing functional is lost, only install and the app
  badge. **Refusal/hint:** "install needs a secure context: use
  `localhost` or an https address, not plain http on a LAN address."
- **Level-2 Web Push notifications.** Subscriptions are per host
  (`GET /h/<host>/push/key`, one service-worker scope per host,
  `desk/src/notify.ts`), so the gateway need not be hosted — but a
  service worker and `PushManager` need a secure context, which a
  plain `http://<LAN IP>` lacks, and iOS requires the Home Screen
  install first (`blocker()` in `notify.ts`). **Fallback:** level 1
  while a desk runs; level 2 silently does not subscribe where it
  cannot. No hosted-origin refusal is needed beyond the existing
  `blocker()` lines.
- **Trust and the split-key (keypart) flow.** Host trust itself
  (`internal/hosttrust`, local socket, approvals in the system log)
  works locally. The split-key ceremony does not have a direct
  gateway route: `internal/hostlink/keypart.go` serves
  `/_sys/keypart/…` only through the host's link (the tunnel), and
  its RP check (`sysorigin.WebOrigin`) requires a joined system and
  an origin of `<label>.localhost:<desk's port>` (local, port
  checked) or `https://<label>.<app host>`. A joined host reached
  directly (loopback/WebRTC tunnel) can therefore run ceremonies
  locally; a host in no system, or with no tunnel, cannot.
  **Refusal:** "the split-key ceremony needs a system and a tunnel
  to its primary host: join a system, then use the desk at
  `<label>.localhost:<port>`; host trust without the split key is
  available locally."

## What this decides for the siblings

- The plain-local-origin piece needs no new origin machinery: it
  proves `serve` with no relay, no system and no DNS on `127.0.0.1`
  and a LAN address, token sign-in, and the fallback paths above.
- The hosted-origin piece implements the five refusals above, with
  the wording as written here, instead of the generic 421/403/401
  the guards return today.
- The TUI deprecation notice can claim terminal use and ssh agents
  as desk answers, and must keep the no-gateway-anywhere ssh shell
  as the remaining TUI case.
