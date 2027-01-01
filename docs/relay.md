# The relay: reaching your gateways from anywhere, end to end encrypted

Design (Carl 2026-12-11); phase 1 is built: see "As built (phase 1)"
and "Self-hosting" near the end. Carl: "public relay endpoint
with encrypted coordination. I really don't want any plaintext to go
through, but two computers (my phone, and my laptop, and my computer at
desk at work) should be able to coordinate securely", then: "a
relay.dun.iodesystems.com - private to me, and perhaps other users can
register and be rate limited - pay angle? … it's open source so self
hosting is an option, and I want good out of the box experience, but I
don't want users to impact [each other] or for me to lessen their
security."

## The promise

Whoever runs a relay (Carl for relay.dun.iodesystems.com, or a person
self-hosting) cannot read or change what passes through it, and cannot
make a person's desk do so. The relay sees which mailboxes talk, when,
and how much; never content. Everything below follows from keeping that
true for the hosted relay, so that hosting it for others costs them no
security.

## Parts

- **Relay** (part of `dun-acp`, its hostless mode, an internal package;
  no separate binary — Carl 2026-12-11): WebSocket
  mailboxes. A gateway dials out and claims its mailbox by signing a
  challenge with its key; devices dial the mailbox by its id (a hash of
  the gateway's public key). The relay forwards opaque frames between
  them. No keys, no content; the desk the hostless mode serves is a
  signed release ("One binary", below). Self-hosting is `dun-acp serve
  --hostless` with a config file.
- **Gateway** (`dun-acp serve --relay https://<app>`, any relay's address):
  dials out, so a host needs no open port, VPN or NAT rule. It keeps its
  paired devices' public keys and is the only party that accepts or
  revokes them.
- **Device**: a browser (phone, laptop, a work desktop) with its own
  keypair, made in WebCrypto as non-extractable and kept in IndexedDB.
- **The desk's code** is served from an origin that is not the relay
  (below).

## The tunnel

A Noise handshake (`Noise_IK`: the device knows the gateway's static key
from pairing) device ↔ gateway, inside the relay's WebSocket; then every
frame AES-GCM (WebCrypto has it; ChaCha20 it does not) with forward
secrecy and rekeying. Inside runs what the desk carries now: the ACP
WebSocket, terminals, files, browser frames and video, `/h/<host>/` to
the person's other hosts. A paired device key stands in for the OIDC
sign-in on the relay path; OIDC stays for the direct (VPN) path.

**Pairing**, once per device, by a short code, wormhole style (Carl
2026-12-11: "I like short codes, wormhole style (if secure)"). A desk
already signed in to the gateway (directly over the VPN, or from a paired
device) shows a code like `7-guitar-orbit-velvet`: a nameplate number
(which pending pairing, so the relay can match the two sides) and words
from a fixed list. The new device types it (or scans the same code as a
QR). Both sides run a PAKE (CPace over ristretto255: Go on the gateway,
@noble/curves in the browser) keyed by the code, through the relay, and
end with a shared key that only the two holders of the code can have;
under it the gateway sends its public key and mailbox, the device its
own, each confirmed. Then the gateway adds the device's key, named
("Carl's phone").

Why a short code is secure here, as in magic-wormhole: the PAKE gives an
attacker, the relay included, exactly one online guess per code and
nothing to test offline. The code is single use, expires (5 min), and a
failed attempt kills it and says so on the gateway's desk ("someone tried
a wrong code"), so the person sees an attack rather than having it
succeed quietly. With three words from a 256-word list plus the nameplate
that one guess succeeds 1 in 16.7 million times. A QR code carries a
full-length secret instead and skips the guessing question.

The device list shows each device's last use; revoking one drops its key
and its open tunnels.

**The channel is agentkit's `securelink`** (since 2026-12-12; before, it
was `internal/tunnel`'s own code on flynn/noise). It is the same wire byte
for byte: the handshake, the transport, the session frames and the resume
hello and welcome in the Noise payloads, with the prologue
`dun-tunnel-v1`; `vectors.json` and a live flynn-against-securelink test
in `internal/tunnel` show it. dun keeps the stream mux (`mux.go`) and the
device's and host's sides (`tunnel.Client`, `tunnel.Server`). The move
fixed four defects in the old session code (aw4 i_1m9q69nxy75j9jefkgsxg7):

- A replayed first handshake message (Noise IK's msg1 has no freshness
  from the host) naming a live session detached that session's
  transport: anyone on the path could cut a device off. A resume now
  replaces a live transport only once the new one sends a valid frame
  under its keys.
- Replayed new-session hellos each made a session and could fill the
  host's table. A key now keeps at most one session that has not yet
  proven itself, and one unproven for 30 s is closed.
- A session detached for a newer transport that never came had no Linger
  timer and stayed forever.
- Across a reconnect the new transport's reader could deliver while the
  old one was still inside OnData; payloads are now delivered one at a
  time, in order.

Since a resume onto a half-open session waits for the device's first
valid frame, both sides send an ack frame (type 2, seq 0, ack = what they
have received) first on every attach, and the desk's `session.ts` does too.

The host-agent link (dun-agent, to a cloud box's isolation host) will use
a plain securelink `Transport` under agentkit's `isolation.RemoteHost`,
not a `Session`: a drop there must be visible, so the host agent's
orphan timer decides the box's fate and a client never re-attaches to a
half-run job.

## The shortest path: local first, the relay last

Carl 2026-12-11: "If a host agent is available locally, it doesn't go
through relay." The tunnel (Noise, above) is the same on every path, so
the path is only a matter of speed and reach, never of trust; the desk
tries them in order and moves up when a shorter one appears:

1. **The same machine**: the app (an https page) opens
   `ws://127.0.0.1:<port>` to the gateway. Browsers treat loopback as
   secure (no mixed-content block); Chrome's private network access
   check needs the gateway to answer its preflight
   (`Access-Control-Allow-Private-Network: true`) for the app's origin.
   (Built: "As built (direct: loopback)". Chrome has since replaced
   that preflight with a permission, Local Network Access.)
2. **Any network the two share** (a LAN, the VPN, the internet past NAT
   with a STUN server): a WebRTC data channel between the browser and the
   gateway, the relay carrying only the signalling (offers, answers,
   candidates, all inside the tunnel). ICE finds the direct route; an
   https page cannot open `ws://` to a LAN address, and a data channel is
   the browser's way to reach one. No TURN server: a pair that cannot
   connect directly stays on the relay. (Built: "As built (direct:
   WebRTC)". Carl 2026-12-11: "I'm on the same wifi as my host, why must
   I go through relay?", then "why not any network accessible machine?")
3. **Anywhere else**: the relay.

So the order is **loopback → WebRTC → relay**. A tunnel starts on
whichever connects first (the relay, usually; loopback when the browser
may reach this machine), tries the shorter paths in the background, and
moves the whole session up when one answers.

**A host has several addresses, and they move** (Carl 2026-12-11:
"each host has multiple addresses, and readdressing is done on relay for
realigning local movements"). A host's current set is its loopback port,
its LAN and VPN addresses, and the WebRTC candidates it gathers. When it
changes (a laptop joins another network, DHCP renews, the VPN comes up,
the gateway restarts on another port), the host sends a readdress over
the relay, inside the tunnel to each connected device and as an
encrypted notice in its mailbox for devices that connect later; the
relay forwards it without being able to read it, so it learns no LAN
address. A device that gets one tries the new addresses (an ICE restart
for the data channel) and moves to the shortest path that answers. The
relay is the one fixed point both sides can always find; everything
local is re-found through it.

**Falling back and back again** (Carl: "But it falls back when
unavailable"): the relay path stays open in the background while a
shorter one is used. When the short path fails (the laptop leaves the
LAN, the data channel drops, the gateway restarts on another port), the
desk moves to the next path at once, and when a shorter path answers
again it moves back. A move does not end anything: the tunnel carries
numbered frames and each side resends what the other has not
acknowledged, so a session, a terminal or a browser view continues
across the switch, as it does now across a reconnect. The desk shows
which path a host is on (local, direct, relayed). A
gateway's own desk reached directly (over the VPN, as now) needs none of
this.

## Where the desk's code comes from

If the relay's origin served the desk, its operator could serve a desk
that reads everything after decryption; the encryption would only stop
a passive observer. So:

- **The desk is served from a static origin apart from the relay**, e.g.
  `app.dun.iodesystems.com`, published with dun's releases: every version
  under its own path, immutable. The page connects to the relay's
  WebSocket and checks the gateway's protocol version over the tunnel.
- **Release hashes are signed** with dun's release key (the same signing
  as dun's manifest, websign + 1Password), so the bundle a browser runs
  can be checked against what was released, and a build is reproducible
  from the tag.
- **A person can serve the desk themselves** (from their gateway over the
  VPN, or any static host of theirs) and still use the hosted relay: the
  relay does not care where the page came from.
- **Later, an app** (a phone wrapper, a desktop app) ships the desk inside
  it, fixed at install: no web origin to trust at all. Same protocol.

What a hosted-desk user still trusts is the static origin and dun's
release signing — the trust they already give dun's releases — never the
relay.

## The app, hostless, and adding hosts

Carl 2026-12-11: "that app is hostless w/ bash curl and download
instructions for setting up your host agent, and you can add more host
agents to your existing system."

- **The app** (`app.dun.iodesystems.com`) is static and has no host of its
  own. A first visit makes this device's key and an empty **system**: the
  person's set of devices and hosts.
- **Add a host**: the app shows a pairing code and the line to run on the
  machine, e.g.
  `curl -fsSL https://<app>/install.sh | sh -s -- --pair 7-guitar-orbit-velvet --relay https://<app>`
  (`<app>` is wherever the hostless mode runs: Carl's instance or a
  self-hosted one; the line always carries the relay, since a code means
  nothing without it),
  with a "download and check it first" alternative beside it (the
  release archive, its sha256, and the signed manifest it is listed in;
  the script verifies the same before installing). The script installs
  `dun-acp` (and `dun` if wanted) for the user, starts it as a user
  service (systemd user unit with linger, launchd on a Mac), which dials
  the relay and completes the pairing with the waiting app. No root, no
  open port. The code in the shell's history is spent once used.
  As built (2026-12-15): Add a host is the New host window, a host
  window as a setup whose steps tick as the host reports (paired,
  approved and named, dun found or installed, a model, the first
  session); the first visit is the Welcome page's three steps. Both, and
  each step's failure, are in docs/dun-acp.md "A window per host (as
  built)"; the approval comes after the host's hello until the systems
  wiring approves first.
- **The system**: a list of device and host public keys, each entry
  signed by a device already in it. Hosts keep the list and accept a
  tunnel from any device on it; a device sees every host on it. So adding
  a host from the phone makes it reachable from the laptop too, and a
  new device (paired from any existing one by the same short code) reaches
  every host. Removing a device or host is a signed entry every host
  applies. The relay never holds the list; it only routes mailboxes.
- **A second factor for changing the system** (Carl 2026-12-11: "totp
  for host registration?"). A stolen, unlocked phone holds a device key;
  without more, it could add a host or another device and keep access
  after the phone is revoked. So every change to the system's list (add
  or remove a device or a host, export a server to another host, make an
  invite) also carries a **TOTP code**:
  - The TOTP secret is made when the system is created, shown once as a
    QR for an authenticator app (1Password, a hardware key's TOTP), and
    kept by the system's **hosts**, in the encrypted list, never by the
    relay. Each host checks the code before it applies the change, and
    remembers used codes so one cannot be replayed within its window.
  - The relay cannot check it and does not need to: it is untrusted for
    this, and the hosts are the ones who accept or refuse.
  - So a change needs the device key **and** the authenticator. Keep the
    authenticator somewhere other than the phone the app is on (or
    behind its own lock) for this to count.
  - Losing the authenticator: a change approved on two existing devices
    (each signs) resets the TOTP secret; with only one device left, the
    reset is from a host's own desk over the VPN or at the machine
    (`dun-acp system totp reset`).
  - **TOTP first** (Carl 2026-12-11: "other device approve as an alt,
    but first one should be totp"): creating a system requires setting
    up TOTP, and a TOTP code is the default for every change. **Approve
    on another device** is the alternative: the change is shown on the
    person's other devices and one tap there signs it, as messaging apps
    do for linking. With a single device only TOTP is possible, so the
    first device always has it.
  - **Or a passkey** (Carl 2026-12-15: "passkeys and totp validated host
    changes (auth or attaching more hosts)"): a WebAuthn assertion from
    the system's passkey on this device approves a change as a code
    does, and is preferred where the device has one. Every change needs
    one or the other: adding a host or a device, an invite, a share or
    offer, a rename, a TOTP reset, a removal ("Every change is
    approved", under "Several systems").
  The relay account itself (standing, tier, deleting it) is changed by a
  device of the system signing the request; the same TOTP is asked there
  too, checked by the relay against a copy the system gives it for that
  purpose only (a separate secret, so the relay's copy opens nothing in
  the system).
- **Several systems in one app** (Carl 2026-12-11: "two accounts on
  app.dun, my work and my personal"; decided 2026-12-15): each system is
  its own origin, locked until a passkey or TOTP unlocks it, and nothing
  of one is ever shown, kept or sent in another. "Several systems" below
  is the design.
- **More hosts** are added the same way from any device; the hosts of a
  system also reach each other through it (the `/h/<host>/` path), so
  one host's desk can open another's terminal or browser as today.
- **Without the hosted app**: the gateway's own desk (direct or VPN)
  offers the same "add a device" and "add a host".

## One binary: dun-acp, hosted or hostless

Carl 2026-12-11: "dun-acp should be what powers app.dun in hostless mode,
and the host system should be stripped out, and dun-acp gets the account
system that relay uses."

- **`dun-acp serve --hostless`** is app.dun: the desk, the relay
  (mailboxes, limits, standing, registration gates, metrics) and the
  account system, with no agents of its own. A self-hoster runs the same
  command.
- **`dun-acp serve`** (with agents) is a host: it registers into a
  system, dials its relay, and serves its own desk on its own address
  for direct use.
- **The old host system goes**: `hosts.json`, the static host list, the
  `/h/<host>/` relay between gateways configured by hand, and the
  per-gateway token and OIDC sign-in for the desk. A system's hosts find
  and reach each other as members of the system (direct, else the
  relay), and a desk signs in with the system's device keys (below), on
  app.dun or on a host's own address. `dun-acp token` stays for scripts
  on the host itself.
- **One account system** in dun-acp, used by both modes: systems, their
  signed member lists, TOTP, device approval, the login below; the
  hostless mode adds the relay's side (accounts, standing, limits).
- **The desk's code** (above): with app.dun served by the same process
  as the relay, the code's integrity rests on it being a signed,
  reproducible release (the desk checks itself against the signed
  manifest it was built in, and the app shows the release it runs), not
  on two origins. For Carl's relay the operator and the person are the
  same; anyone who does not trust an operator self-hosts the hostless
  mode or uses a host's own desk.

## Signing in on another device

Carl 2026-12-11: "What's the story for multi device login?" Three ways,
any of which adds this device's key to the system:

1. **From a device already in**: it shows a short code (wormhole style,
   above); the new device types it; TOTP (or approval on another
   device) confirms. The usual way.
2. **From nothing but what you know and have**: the system's name, its
   **passphrase**, and a **TOTP code**, typed on app.dun from any
   browser. The passphrase is checked with **OPAQUE** (an asymmetric
   password exchange): the system's hosts store only a value that does
   not reveal it and cannot be tested offline without breaking into a
   host, and neither the relay nor the app server ever sees it. Hosts
   allow a few tries an hour per system and show every failure. This is
   what a lost phone or a new laptop uses when no other device is at
   hand.
3. **At a host**: its own desk (on the VPN, or at the machine) adds a
   device directly, after TOTP; the recovery path.

The passphrase is set with the system, can be changed with TOTP from any
member device, and is not stored on devices. Each device keeps its own
key (non-extractable) and is listed with its name and last use;
removing one is a signed change every host applies, and closes its
tunnels at once.

## Several systems (Carl 2026-12-15)

Carl: "we want multi dun systems", fully isolated, a device in two, and
"We need a good way to prove and show that there is NO mixing, cross
connecting, sharing ANYTHING between the two. It is preferable to make
this a compile time error." Built in this order (Carl: "system switcher,
the UI upgrades, multi system, passkeys and totp validated host
changes"): this design and the membership log, then the gateway and relay
wiring, then the UI.

| Part | State |
| --- | --- |
| The membership log: entries, approvals, fold, conflicts, superseded archive, checkpoints, gossip merge (`internal/acpsys`: `log.go`, `fold.go`, `logbook.go`) | built |
| The log on hosts: migration from the list, proposals, TOTP and passkey approvals, acks, checkpoints, gossip between hosts, the lock and unlock (`acpsys/hostlog.go`, `hostlink/sys.go`, `hostlink/gossip.go`) | built ("The wiring, as built" below) |
| Passkeys checked by hosts: registration, ES256 and EdDSA assertions (`internal/webauthn`) | built |
| One origin per system at the gateway, the direct path and the relay; apexes (`internal/sysorigin`) | built |
| The canary test (`internal/isolation`), and "Prove isolation" as host calls | built (Go, no browser) |
| `tools/statelint`: no package-level state in the relay and a system's packages | built; checks `internal/acpsys`, `relay`, `hostlink`, `pairing`, `tunnel`, `sysorigin`, `webauthn`, `isolation` |
| The desk: the landing page, the switcher, the lock, every change through Approve, device management, History, Prove isolation, the log's calls instead of the list's | built ("The desk, as built" below) |
| The desk's compile-time checks: the shell its own project, `Sys<S>` per system, the negative fixtures | built (`desk/tsconfig.shell.json`, `relay/sysscope.ts`, `desk/typecheck-fail/`) |
| The browser's half of the canary test | built (`tools/e2e-systems.mjs`, `make e2e-systems`) |

### One origin per system

A system is an origin. The same-origin policy then separates its storage,
its keys (non-extractable WebCrypto keys belong to an origin), cookies,
service state, BroadcastChannel and JS memory from every other system's,
with no code of ours in the way. Carl: "The wildcard is a bit complex.
But it is the right solution."

- **Hosted**: `<id>.app.dun.iodesystems.com`, the id random (it names
  nothing; not "work"). One wildcard certificate,
  `*.app.dun.iodesystems.com`, from Let's Encrypt by DNS-01 (the only
  challenge that issues wildcards), and a wildcard DNS record. The app is
  static: every subdomain serves the same files; the subdomain is only the
  boundary.
- **On one machine**: `<id>.localhost:7477`. Browsers send `*.localhost`
  to loopback and treat it as a secure context: no certificate, no DNS.
- **Self-hosted**: a subdomain each (a wildcard as above), else a port
  each as the fallback (a port is another origin too).
- **A device in two systems** is two origins' keys, unrelated by
  construction: two device keys, two passkeys, two tunnels.
- **One host, one system**: a host is one gateway process with its own
  home; two systems on one machine are two processes, two homes, two user
  units. No code path holds two systems.

### The switcher and Ctrl+K only switch

Carl: "You may be able to Ctrl+K to switch to a system, but that is IT."
The switcher (top of the side bar, the phone's drawer) and Ctrl/Cmd+K
list this system's things plus one entry per other system, by the name
this origin was given for it, whose only action is a plain navigation to
that origin, carrying nothing. No session, host, file, window, count,
badge or title of another system appears, and no search reads another
system's data. The list of other systems is the one thing an origin
knows of the others: kept by the person per origin, as names and URLs.

### Locked until unlocked

Carl: "the preference would be that a passkey or otp unlocks a system".

- **Locked**, the origin shows only the system's name and Unlock: no
  session, host, title or count, and no tunnel is open but the one the
  unlock goes through. With the system's `lock.enforce` setting on, a
  host serves a locked device's tunnel nothing but the unlock calls
  (`423 Locked` to everything else), so a stolen profile's device key
  opens nothing without the passkey or the code.
- **Unlocking unwraps the device's key** for this system: by a passkey
  (WebAuthn, preferred: its PRF output, or a largeBlob secret, wraps the
  key), else by the system's TOTP (a host checks the code and releases
  the wrap). A stolen, locked browser profile holds nothing usable.
  As built, every unlock at a host (passkey or code) releases the same
  **wrap**: 32 bytes, HKDF-SHA256 of the system's TOTP secret (the one
  secret every host holds), salted with the system's id, info
  `dun-unlock-wrap-v1\n` and the device's Ed25519 key. The desk keeps the
  system's secrets on the device under it (AES-GCM), and may wrap it
  again under the passkey's PRF output to unlock offline; it holds the
  wrap in memory only while unlocked. An unlock also gives a **ticket**
  the system's other hosts accept, so one unlock opens every host.
- **Per system**: the passkey is per origin by construction, so a device
  in two systems has two; unlocking one never unlocks another.
- **It locks again** after an idle time, on Lock, and when the browser
  closes (a setting per system, `lock.*` in the log).

### Every change is approved

Every change to a system (adding a host or a device, an invite, a share
or offer, a rename, a TOTP reset, a removal) carries an approval: a TOTP
code or a passkey assertion, checked by the host the device sends it to.
The host's signature over the entry and the method is the approval in the
log ("verified" set by the verifier); the assertion itself is kept with
it, opaque to the log. A device key alone changes nothing.

### A system's membership: the signed log

The linear list ("The system", above) assumes one host applies each
change in turn. With hosts cut off from each other that breaks: each side
must keep working, and when they meet they must agree with no leader and
no vote. So the list becomes a log of signed entries that name the hashes
of the entries they follow (a DAG, as git), and the state is a fold of
all of them by rules every host computes the same, in any order.
Carl, refining "growth needs a majority": "I think we can deal with evens
and minority joins, as long as edits are non conflicting", "And the
conflicting data is archived as superceded."

- **An entry** (`acpsys.Change`): the system id, its parents' hashes, the
  op (create, add, remove, rename, set, offer, withdraw, ack), the member
  or subject and value it is about, the signer's clock (shown, never
  compared), the signer (a device; a host for ack) and its signature. Its
  hash covers all of that and the signature. **Approvals**
  (`acpsys.Approval`: method `totp` or `passkey`, the opaque proof, the
  host, its signature over the hash, method and proof's hash) sit outside
  the hash, so a host adds its approval to what a device signed, and two
  copies of an entry merge by uniting them.
- **Acks**: a host that holds entries signs an ack whose parents are its
  heads. Acks change nothing; they say where each host has been, which is
  what a side is, and when every host has a change, which is when a
  checkpoint may cover it.
- **Gossip**: hosts send each other (and devices carry) the entries the
  other lacks (`Since(heads)`); an entry whose parents have not arrived
  waits (`Pending`). Any host can relay; a device can bring a revocation
  to a host that heard of it from no one.

**The fold** (`Log.Fold`), in topological order, ties by hash:

1. **Void**, never in effect, judged by the entry's own past: its signer
   is not a member there (a device signing after its own revocation), no
   host of the system approved it, it changes a member that is not there,
   it re-adds a removed key (a removed key never returns: pair again as a
   new key). Later, in the apply: its signer's addition lost, its
   approver is no host, it would remove the last device.
2. **Removal wins**: a removal (remove, withdraw) supersedes anything
   concurrent about the same member or offer; and a removed member's
   concurrent entries are superseded too (signed by it, or approved only
   by it, for a host). Two removals never conflict, except two devices
   removing each other: that goes to the side rule.
3. **Two changes to the same thing** (two renames of a host, two settings
   of one key, two offers of one server) that say different things: the
   side with a majority of the hosts both sides had wins; with no
   majority (an even split, two minorities), the side whose lowest host
   id is lower (`HostID`, the hash of its key, fixed when it joins); when
   both tie, the lower entry hash. A side is the hosts that acked or
   approved an entry on its branch that does not follow the other.
   Changes that say the same do not conflict.
4. **Everything else applies**: two sides that add different devices or
   offer different servers both keep theirs.

The cost Carl accepted: a cut-off side with a device and the TOTP can add
a member on its own; the approval is required for every addition, and the
majority rule was not the guard against a stolen device anyway.

**Superseded, not deleted**: the losing entry stays in the log marked
superseded, with the entry that won and why (`Fate`: removal wins, signer
removed, approver removed, majority, lower host id). It never takes
effect; History shows it ("superseded by …"), and the person can apply it
again as a new change, with its own approval.

**Checkpoints** ("unless the whole system has it"): once every host has
acked every change up to some heads, a host signs a checkpoint: the
folded state, the hashes of every entry covered (its predecessors'
included), the archive of the covered changes (hash, summary, signer,
time, approval method, fate: superseded ones survive compaction), its
sequence number and the previous checkpoint's hash. Covered entries are
dropped.

- **No rollback**: a host refuses a checkpoint that does not descend from
  what it has (a lower sequence number, one that does not cover all its
  own checkpoint covers, or, with none, its create), one signed by a key
  that is not a host now, and, when it holds the entries newly covered,
  one whose state is not what they fold to. An old copy of the log merged
  in adds nothing: the merge is a union, so a revocation already here
  stays.
- **Late entries**: an entry that follows covered entries but arrived
  after the checkpoint (a phone offline across it) is folded on top of
  it, as if made after: a revoked signer's is void, a re-add of a removed
  key is void, anything else applies. Its approval is checked when it
  arrives, so it is a change made now in every sense that matters.
- **Latest state alone is not enough**: it cannot tell stale from new, so
  an offline host could bring back a revoked device, and it loses
  concurrent changes. The covered hashes are what refuse a rollback.
- **From the chain**: a host's linear list becomes its first checkpoint,
  signed by the host (`CheckpointFromList`), when the wiring lands.

**The bytes** (for the desk's copy, as `list.go`'s chain has
`system.ts`): every signature covers a label then each field as a 4-byte
big-endian length and its bytes; integers are 8-byte big-endian, lists
an 8-byte count then each item.

| Signed | Label | Fields, in order |
| --- | --- | --- |
| entry | `dun-system-change-v2\n` | system, parents (list, sorted), op, kind, key, dh, name, sysname, subject, value, at, by |
| approval | `dun-system-approval-v2\n` | entry hash, method, sha256(proof) |
| checkpoint | `dun-system-checkpoint-v2\n` | system, seq, prev, heads (list), covered (list), state, archive (count, then each: hash, op, summary, by, at, method, status, reason, superseded_by), at, by |

The state's fields: id, name, members (count, then each: kind, key, dh,
name), removed (list, sorted), settings and offers (each a count, then
key and value, keys sorted). An entry's hash is SHA-256 of its signed
bytes and its signature; a checkpoint's likewise. The JSON shapes are the
structs' tags in `log.go` and `logbook.go`.

### Isolation: proving nothing mixes

| Layer | What it guarantees | What proves it | State |
| --- | --- | --- | --- |
| A process per system on hosts | no code path holds two systems | "One host, one system": a second system is a second gateway with its own home | built |
| An origin per system in browsers | storage, keys, cookies, workers and memory are the browser's to keep apart | the same-origin policy; the switcher is a navigation | built: hosts and the relay refuse another system's origin; the desk runs a system only at its own origin, the apex only the landing page |
| No package-level state in the relay and a system's Go packages | nothing in a process outlives or spans the value that owns one system | `tools/statelint`, run by `make test` and `make test-changed` | built (acpsys, relay, hostlink, pairing, tunnel, sysorigin, webauthn, isolation) |
| The desk shell cannot import per-system code | only `switchTo(url)` crosses | a TS project reference: an import is a build error (TS6307); `withSystem` gives each system a fresh type parameter so one system's `Scoped<S, T>` does not type-check in another's (TS2345) | built: `pnpm typecheck` runs `desk/typecheck-fail/` and fails if either fixture compiles |
| The relay keeps mailboxes per system, no index across them | a relay holds nothing that joins two systems | review, and the canary test against the relay's state | as built: mailboxes and admissions are per system |
| The canary test | no byte of one system reaches the other | two systems, each seeded with unique canary strings everywhere data lives (names, sessions, folders, hosts, key ids, MCP, providers); every request, WebSocket frame, storage key and value, log line and notification of each recorded; no canary of one appears in anything of the other; the switcher and Ctrl+K checked too | built: the hosts' half `internal/isolation` `TestTwoSystemsShareNothing` (below); the browser's half `tools/e2e-systems.mjs` ("The desk, as built") |
| "Prove isolation" | the person sees it on their device | the canary check as a button in device management, its result shown | built: the hosts' calls (`/_sys/isolation/plant`, `/_sys/isolation`) and the Devices window's section, which also searches this origin's storage |

`tools/statelint`'s rule: in a checked package's own files, a
package-level var is a finding unless it is `_`, or unexported, never
written (assigned, incremented, a field or element of it assigned, its
address taken, given to delete, clear or copy, in any of the package's
files, tests included) and of no sync or atomic type, or an exported
sentinel error never written. Not yet checked, with findings:
`internal/acpgw` (26: test knobs, caches under package mutexes, exported
tables); the canary test runs two of its gateways in one process and
finds nothing crossing on the paths it drives. `internal/tunnel` is
checked since its knobs became constants and a `Session` field. The relay's pairing TTL, which a
test swapped, is now `relay.Server.PlateTTL`.

### Device management

In each system, for that system only: its devices and hosts (name, kind,
last seen), Rename, Revoke (Cancel on the left, Revoke on the right, with
the approval), History (every change: what, by which device, approved
how, when; "superseded by …" on the losers, with Apply again), and Prove
isolation. Built: the log's side of it (`LogState.Of`, `OpRename`,
`OpRemove`, `Log.History`, `Log.Preview` for a host to check a change
before approving it), and the Devices window ("The desk, as built").

### The wiring, as built (2026-12-15)

**The log on hosts.** A host keeps its system's log in
`system-log.json` beside `system.json` (which keeps the TOTP secret, the
last step used and the relay). A host whose system began as the linear
list makes the list its first checkpoint (`CheckpointFromList`, its
sequence the list's length), and membership (who may open a tunnel, who
is a host) is the log's fold from then on. While the log holds nothing but
a checkpoint made from a list, the list's calls (`/_sys/list`,
`/_sys/change`, `/_sys/sync`, pairing with `entries`) still work, and each
remakes the checkpoint from the longer list; the first change made as a
log entry moves the system to the log, and the list's calls answer
`ErrLogMoved` (403 or 409) from then on. Pairing takes the log instead of
the list when the desk sends it (`Join.log`, a `LogCopy`; `Done.log`
answers with it): the new host checks the code and approves its own
addition, as with the list.

- **Proposing and approving.** A device drafts a change (the host fills in
  the system, the parents, the clock, the signer), checks the signed bytes
  against what it asked for ("The bytes" above), signs, proposes, and
  approves with a TOTP code or a passkey assertion over the proposal's
  challenge. The host refuses at the proposal what would not take effect
  (`Log.Preview`), and at the approval checks the code (the system's replay
  window: the step used is in the approval's proof, `{"step": n}`, and
  every host that learns of the approval refuses that step and those
  before it) or the assertion (the device's own passkey, user presence and
  verification, the counter growing). Ten wrong codes or passkeys in ten
  minutes at a host, and it refuses for the rest of the window.
- **Passkeys** are in the log: a device's is the setting
  `passkey.<HostID of the device's key>`, its value the credential's JSON
  (`webauthn.Credential`: id, alg, x, y, rp), set by the device itself
  with a change approved by the code. The relying party id is the
  system's origin's hostname, whole (`<label>.localhost`,
  `<label>.<apex>`), never a shared suffix. Attestation is not checked:
  the approved entry is what makes it the system's.
- **Acks and checkpoints.** After taking in entries, a host signs one ack
  of its heads if an entry is followed by nothing of its own (never for
  acks alone, so two hosts' acks end). The host with the lowest id makes a
  checkpoint once 64 entries every host has are held (`CheckpointEvery`).
- **Gossip.** After every change to its log, and every 5 minutes, a host
  opens a tunnel to each other host of its system through the relay (the
  other's mailbox, as a device would, with its own X25519 key) and
  exchanges with `/_sys/gossip`: its heads out, what it lacks back, then
  what the other lacks. A host lets another host of the system call
  `/_sys/gossip` and nothing else. A host learns of a new host only from
  an entry (it refuses a tunnel from a key it does not know), so **the
  desk carries a pairing's `Done.log` to the system's other hosts**
  (`/_sys/gossip` with its entries); devices carry entries in general the
  same way. Hosts reach each other through the relay only (no direct path
  between hosts yet).
- **Last seen** is per host: when it last heard from each member (a
  tunnel stream, a gossip), merged with what the hosts it gossips with
  say (`seen` in the gossip).
- **Unlock and lock.** A device unlocks at a host with a passkey (a
  challenge for `unlock`), a code, or another host's ticket (signed by a
  host of the system, for this device, unexpired, issued after the
  device last locked at this host); the unlock lasts 12 hours at most
  (`UnlockTTL`), and the desk locks sooner (idle, Lock, closing). Lock
  ends the unlock at that host, refuses its earlier tickets there, and
  (with `lock.enforce`) closes the device's tunnel there after the
  answer; the desk calls it on every host it has a tunnel to.
  `lock.enforce` is off until the system sets it (a `set` change), so the
  desk that does not unlock yet keeps working; the desk turns it on once
  it ships the unlock.

**Origins: apexes.** A system's origin is exactly `<label>.<apex>`, the
label the system's relay id (`acpsys.RelaySystemID`, 32 hex; on an
invite-only relay the id the relay admitted). The apexes are
`localhost` always and `serve --apex NAME` (repeatable; `--hostless` adds
`--public-url`'s host): `beta.dun.iodesystems.com` first,
`app.dun.iodesystems.com` later. The proxy may route every name ending in
an apex (hz matches by suffix); the wildcard certificate covers one
label, so:

| Host | The hostless app | A gateway |
| --- | --- | --- |
| the apex itself | the landing page (the desk) | the desk, as on its address |
| `<label>.<apex>`, an admitted system (any id on an open relay) | the desk, that system's origin | served only when the label is its own system's; 421 otherwise |
| `<label>.<apex>`, an id an invite-only relay has not admitted, or revoked | the desk, that system's origin (it learns "not admitted" or "removed" from the relay) | 421 |
| a deeper name (`a.<label>.<apex>`, `a.b.<apex>`) | 421 | 421 |
| one label that is no id (`hzcheck.<apex>`) | 404, but `GET /healthz` is `ok` | 421 |
| under no apex (an address, another name) | as before | as before |

**An id the relay does not admit gets the app.** The desk at that origin
is the only place its fix is: Redeem an invite (a system made before the
relay was invite-only, or one whose create stopped before its invite was
redeemed), or Forget (a revoked system). A 404 there left a page the
person could not fix or remove. Serving it reveals nothing: ids are
random (a hash of 16 random bytes), the page is the same static bundle
for every id, and it is served before any admission is looked at, so
the answer is the same for an admitted, an unadmitted, a revoked and a
never-made id. Whether an id is admitted is what `GET
/relay/admitted?sys=` says (the user only to a member who signs) and the
4403 at a mailbox; the 404 hid nothing those do not say.

`GET /healthz` answers `ok` on the apex and on any one-label name under
it, before the id is looked at (hz's HTTPS check uses a fixed name such
as `hzcheck.beta.dun.iodesystems.com` to exercise the wildcard
certificate), and says nothing about any system. A request whose Origin
is another system's (`<other label>.<apex>`) is refused: by the gateway
(403), by the direct path (403), and by an invite-only relay at a device
channel to a mailbox of another system (403; an open relay knows no
mailbox's system, and there the tunnel's handshake refuses a device of
another system). `/relay/info` says what a system's origin looks like:
`"system_origin": "https://{label}.<public host>"`.

**The canary test** (`internal/isolation`, `TestTwoSystemsShareNothing`):
two systems, each of two hosts (a real gateway with its own home, the
host's relay link) and a device, one relay between them. Each is seeded
with canaries wherever its data lives: the system's, devices' and hosts'
names, its keys' ids and the origin label, offers of an MCP server and a
provider, a setting, the gateway's favorites (sessions, folders, titles),
the TOTP secret. Recorded: every request and answer of each gateway and of
the system's calls, the gossip each host sends and gets, the device's
calls, every log line, every file in the homes, and at the relay every
request and log line. Asserted: no canary of one system (in itself, base64
or hex) is in anything of the other's or in the relay's; every canary of
a system is in its own (the recorder sees). Then the crossings, each
refused: another system's Host and Origin at the gateway, its origin at
the direct path, its device's tunnel to the host, its log carried in by a
device; and "Prove isolation" through the hosts' calls (plant in one,
nothing found in the other). It runs in-process with no browser; the
browser's half (storage, the switcher, Ctrl+K) is the UI's.

### The desk's calls

Each is an HTTP request on a stream of the device's tunnel to a host
(`{kind: "http", method, path}`, a JSON body), so the caller is the
tunnel's device. Byte fields are base64 (standard, padded) in JSON. An
error is `{"error": "…"}` with: 400 malformed; 401 a wrong or spent code,
passkey or ticket; 403 another system's ids, or not the device that
signed; 409 the host is in no system, behind (send entries first), or the
list's call after the log moved; 410 no such proposal or challenge (it
expired: start again); 422 the change would not take effect; 423 locked;
429 too many wrong approvals here.

A change (`acpsys.Change`) is
`{system, parents, op, kind, key, dh, name, sysname, subject, value, at, by, sig, approvals}`.

| Call | Body | Answer |
| --- | --- | --- |
| `GET /_sys/state` | | `{id, label, name, members: [{kind, name, key, dh, id, last_seen, passkey, you, this}], heads, checkpoint, entries, pending, settings: {subject: value}, offers: {subject: value}, lock: {enforced, unlocked, until}, legacy}`: `id` of a member is its HostID; `last_seen` unix ms; `you` the asking device, `this` the answering host; `checkpoint` its sequence; `legacy` the list's calls still work |
| `GET /_sys/history` | | `{history: [{hash, op, summary, by, by_name, at, method, fate: {status, reason, by}}]}`: every change, the checkpoints' archive first; `status` applied, superseded (`by` the winner, `reason` why), void or pending; `method` totp, passkey, or "" (the create) |
| `POST /_sys/draft` | `{op, kind?, key?, dh?, name?, subject?, value?}`: op add, remove, rename, set, offer, withdraw | `{change, signed_bytes, summary}`: the change unsigned, its parents this host's heads, `by` this device; sign `signed_bytes` with the device's Ed25519 key into `sig` |
| `POST /_sys/revoke` | `{key}` | a draft of the removal (kind and name filled in) |
| `POST /_sys/rename` | `{key?, name}` (no key: the system) | a draft of the rename |
| `POST /_sys/propose` | `{change}` signed | `{hash, summary, fate, needs, challenge?, credential?, expires}`: `needs` ["totp"] or ["totp","passkey"]; a passkey approval signs `challenge` with the credential `credential`: the change's hash (32 bytes) then 16 random ones, so the assertion names the change it approves (a host before 2026-12-28 gives 32 random bytes); it waits 5 minutes. A change the log has already answers its fate with `needs` empty |
| `POST /_sys/approve` | `{hash, totp}` or `{hash, passkey: {credential_id, client_data_json, authenticator_data, signature}}` | `{hash, summary, method, fate, totp_secret?}`; the host gossips it on. `totp_secret` (base64) only when the change added a host and applied: the desk hands it to the new host in the pairing's `Join` (a host keeps the system's secret; nothing else gives it to a later host). It is never in the host's recorded answer or log |
| `POST /_sys/challenge` | `{purpose}`: unlock or register | `{challenge, rp}`: `rp` the relying party ids this system's passkeys may have (use the one that is the page's hostname) |
| `POST /_sys/passkey/register` | `{client_data_json, attestation_object}` from `navigator.credentials.create()` over a register challenge (user verification required) | `{subject, value}`: then draft `{op: "set", subject, value}`, sign, propose, approve with the code |
| `POST /_sys/unlock` | `{totp}`, `{passkey: assertion}` over an unlock challenge, or `{ticket}` from another host | `{ticket: {system, device, issued, expires, host, sig}, wrap, method, expires}` |
| `POST /_sys/lock` | `{}` | `{locked: true}`; with `lock.enforce` the tunnel closes after it |
| `POST /_sys/gossip` | `{system, heads, seq, checkpoint?, entries?, seen?}` (`acpsys.Gossip`) | the same shape: this host's heads and sequence, the entries the sender's heads do not cover, the checkpoint when the sender's `seq` is older. A device carrying entries sends them in `entries` |
| `POST /_sys/isolation/plant` | `{}` | `{canary}`: `dun-canary-` and 32 hex, written into this host's home (`isolation-canaries.json`) and log |
| `POST /_sys/isolation` | `{canaries: [...]}`, 1 to 16, each a planted canary's shape | `{host, system, report: {files, bytes, lines, records, found: [{canary, where}], skipped}}`: where in this host's home and log lines each was found; it searches for canaries only |

"Prove isolation", as the desk does it: plant at a host of this system,
show the canary, switch (a navigation carrying nothing; the person takes
the canary across), and in the other system ask each of its hosts to look
(and look in that origin's own storage): `found` must be empty. Rename and
revoke are drafts like any other change; while locked (`lock.enforce`),
only `/_sys/challenge`, `/_sys/unlock` and `/_sys/lock` answer.

### A host's privileged steps are approved changes too (2026-12-16)

A host installed as a separate user (`install.sh --user dun`) asks for
root once and sets up trust. After that, each privileged step (a folder
granted, a restart) is a trust run. Its approval is a system change,
op `set`, subject `trust.<HostID[:16]>`, value `{"request", "grant",
"step", "summary"}`, approved at that host like any change, so History
has it. The device's signature over the grant is what root checks.
docs/dun-acp.md "Trust: the one elevation".

### The desk, as built (2026-12-15)

**Where a page is** (`desk/src/shell/origin.ts placeOf`): at
`<label>.<apex>` (the label 32 hex) a system's origin; at a name that is
no IP address, an apex; at an IP address (`127.0.0.1:7477`, a gateway's
own address) as before. `main.tsx` decides before the desk loads:

| The page | What runs |
| --- | --- |
| an apex of the hostless app, no system kept here, and origins per system work there (`localhost` always; else `check.<apex>/healthz` answers) | the **landing page** (`shell/Landing.tsx`), nothing else |
| an apex that still keeps a system (the desk before this) | that desk, as before: nothing is moved or lost |
| a system's origin with no system kept | Welcome: **Join this system** only (its id is the address's), and a link to the apex to make a new one; with a `#create=` hand-off, Make your system with that id |
| a system's origin with its system | locked, or its desk |
| a gateway's own address | the gateway's desk, as before |

**The landing page** keeps no system: it lists only what the person kept
on it (`dun.systems` in its localStorage: a name and an origin each, nothing
else), with Forget here; two choices, **Join one I have** (below,
"Joining a device") and **Make a new one**, which
asks a name and "List it on this page" (on by default), makes the id here
(16 random bytes), and navigates to `<label>.<apex>/#create=<id, base64url>&name=…`.
The system's origin takes the fragment only when the id's label is its
own, removes it from the address at once, and makes the system with that
id (`createSystem(…, id)`): the device key, the authenticator and the log
are made at the system's own origin, never at the apex.

**The switcher** (`nav/SystemSwitch.tsx`, the top of the side bar and the
phone's drawer): this system's name and colour (a hue from its label);
opened, the other systems this origin was given (its own `dun.systems`:
"Add a system…" here keeps the new one in this switcher) by name, each a
plain navigation to its origin's root, under any apex (a corp relay's
system and one on beta.dun.iodesystems.com sit in one switcher); then
Add a system… (Join one I have, or Make a new one where this apex makes
its own origins), Devices…, System settings…, Lock. Ctrl+K lists other systems only as **Switch to
<name>** (the same list; nothing of them is searched), and has Devices and
"> Lock this system". The canary test allows another system's label in one
place: that origin's `dun.systems`.

**Joining a device** happens at the system's own origin: Add a device
shows the address to open and the code; the new device's hello carries its
page's label, and the issuer refuses a device whose label is not the
system's (a code typed at another system's address joins nothing).

As built (2026-12-23, Carl: his personal system wanted on the corp desk's
browser, with only the address, the code and nowhere to put them): Add a
device offers **one link**, `<the system's origin>/#join=<code>`
(`shell/systems.ts joinLink`), its QR, and the address and the code apart
for typing. The code is in the fragment, which a browser never sends to a
server; it is as before single-use, expires in minutes, and only its
nameplate (a number) reaches the relay; the words are the CPace secret.
The system's origin, opened with it, takes the code from the address
before anything else runs (`main.tsx`, `takeJoin`: `history.replaceState`,
so no history entry keeps it; a `#join=` is dropped wherever the page
is), holds it in memory (`app.ts join`), and shows Join this system with
the code filled and Join focused (from the QR it joins at once: "Joining a device: who sends what" below); joining uses it once. The issuing
device still approves the newcomer ("Device … wants to join …", Approve
with the authenticator or a passkey, Refuse on the left), and both sides
still check the label. **Join one I have** (the switcher's Add a
system…, the landing page) takes the link, or the address and the code
apart, and a name for the list; it sends nothing from the page it is on:
it keeps only the name and the address in that origin's `dun.systems`
and navigates to `<origin>/#join=<code>`, where the join happens at that
system's own relay. A code is never in a query string (a `?join=` is
not read), a log line, a request, or another origin's storage
(`desk/src/relay/join.test.tsx` checks each, and runs Prove isolation's
`scanOrigin` after a join from the switcher). The browser's own visited-URL
history may still list the link as first opened; the code in it is spent
once used and expires in minutes either way.

Joining from the app's address (2026-12-28, Carl: "Won't let me join the
https://beta.dun.iodesystems.com"): people know the app's address, not
the system's. Add a device shows the system's own link and QR on every
page, the apex and a gateway's own address included: the system's
origin is `<label>.<the host of its relay>` (`shell/systems.ts
systemAt`, the desk's twin of the relay's `system_origin`), from the
system's label and its relay's address. Only a relay at an IP address
has no names under it: there the dialog says so, and shows the address
and the code apart, as before. Join one I have refuses the app's
address, with a code or without: "That is the app's address. Open Add a
device on a device already in the system: its link or QR has the
system's address." It does not ask the relay which system a nameplate is
for: nameplates are small numbers in sequence, so such a lookup would
list the labels of every system pairing now to anyone who counts, and
it would send a part of the code from another origin.

**Joining a device: who sends what, and what each step proves** (2026-12-28).

The new device can show the code too (proposed): "Either side shows the code" below.

Carl: join as soon as the scan opens the page, and approve on the device
already in with one passkey tap. Flow F18 (pairing); tenet 2 (judgment
only: the approval is the one step that needs the person).

D1 is a device in the system, D2 the new one, H a host of the system, R
the relay. **Before:**

1. D1, Add a device: R gives a nameplate N (an invite-only relay first
   has D1 sign a nonce). D1 shows `<origin>/#join=N-w-w-w`, its QR, and
   the address and the code apart.
2. D2 opens the link (scanned, copied or typed). `takeJoin` takes the
   code from the fragment before anything runs (`replaceState`). The Join
   form opens with the code filled; the person presses Join.
3. D2 claims N at its origin's R; D1 and D2 run CPace keyed by the code;
   under its key D2 sends hello: kind device, name, Ed25519 and X25519
   public keys, its page's label.
4. D1 refuses a label that is not the system's, or keys already in it;
   else shows "Device <name> wants to join <system>", Refuse left, Add
   the device right.
5. D1 drafts `add device <keys> <name>` at H, checks the draft says
   that (`draftSays`), signs, proposes. H answers the hash and a challenge
   (32 random bytes) it keeps with that proposal.
6. The person approves at D1: the passkey where D1 has one (built
   2026-12-18, "Passkey first"), else the authenticator's 6-digit code.
7. H checks it, adds the entry, gossips it. D1 sends D2 `join` (the log,
   the relay, the members); D2 checks it is a member and the label, and
   answers `done`.

What each step gives, and against what:

| | Property | Against |
| --- | --- | --- |
| P1 (1, 2) | The code is only in the fragment: never sent to a server, out of the address before anything runs | the relay, a server log, the page's history entry |
| P2 (3) | CPace: one online guess per code, nothing to test offline; spent on its first claim; 5 minutes | the relay, someone watching the wire |
| P3 (3, 4, 7) | Both sides check the label | a code typed at another system's address |
| P4 (4, 6) | The person sees the arrival on a device already in and approves it | a code shoulder-surfed, or a QR photographed and opened elsewhere: the stranger waits for a person who expects one device, and the person's own device's claim fails ("used") |
| P5 (6) | The approval is the authenticator's code or the passkey with user verification | a stolen, unlocked D1: its device key alone changes nothing |
| P6 (5, 6, 7) | The approval is for this newcomer: the change carries the keys D2 sent under CPace, D1 signs it, H spends the approval only on that proposal | an approval moved to another device's addition |
| P7 (2) | D2 makes no key and claims nothing until the person on D2 asks | a forwarded link opened by a mail or chat scanner that runs pages: it would claim the code, the person's device would fail, and D1 would show a stranger named like a browser |

The 6-digit code proves P5 only: whoever approves holds the
authenticator. It says nothing about which device arrived; P4 and P6 do
that. A passkey gives P5 as well (the decision of 2026-12-18), and is
bound to this system's address, which a typed code is not.

**After** (the diff):

- 1: the QR's link is `<origin>/#join=N-w-w-w&scan=1`. The link shown
  and copied stays without `scan`.
- 2: opened with `scan=1`, D2 joins at once under its browser's name
  (Rename in Devices later). Without it (the copied link, a typed or
  pasted code, Join one I have's hand-off, which never carries `scan`)
  the Join press stays.
- 3: while it waits (scanned, or after the Join press), D2 shows no form:
  no field, no Join. Under Join this system and its address: "Waiting
  for the other device to approve.", "It shows this device's key: `ab12
  cd34 ef56 7890`. If it doesn't, don't approve.", "This device: Chrome
  on Linux. You can rename it in Devices later.", and Cancel, quiet, on
  the left. Cancel tells D1 (`error`: "the new device gave up the
  join"), closes the pairing, and shows the form again; a refusal or a
  lost pairing shows the form with the reason. D1 reads D2's next
  message from the hello on (`Pending.gone`): an error or a closed
  pairing before the approval turns its dialog to "<name> gave up the
  join." (or "<name> left before it was approved: <why>.") with Close
  only, so nothing is left to approve.
  A cancel and an approval at once (2026-12-28, aw4
  i_1mayzdd2p78emc0tmyancd: the approval went to H after D2 had
  cancelled, and H added D2): D2 decides which one wins (`JoinState`,
  flows.ts). After the passkey or the code, and before the approval
  leaves D1, D1 sends D2 `approving` and waits. D2, still waiting,
  changes its state to `approving` and answers `ready`; its Cancel is
  then refused, and its screen says "The other device is approving."
  with no Cancel. D2 that cancelled first answers nothing more: D1 reads
  `error` (or a closed pairing) where it waits for `ready`, sends no
  approval, and shows "<name> gave up the join.". When H refuses the approval
  (a wrong code, a change that waited too long), D1 sends `waiting`, D2 goes back to waiting and its Cancel works again.
  Any other failure (the tunnel broke: H may have added it) closes the
  pairing; D2 shows the failure. D2 says it answers `approving` in its
  hello (`commit: true`); a D2 that does not (an older desk) gets no
  `approving`, and the race stays for it. A host that joins has no Cancel:
  no `approving`.
  The key is its id's first 16 hex (`keyPrint`: the mailbox id, `HostID`
  in Go); since increment d, the join number replaces it once D1 sends
  `number` ("Either side shows the code", the forward diff). D2 does not know the system's name before D1 approves (the
  name comes in `join`), so the heading is "Join this system".
- 4: D1 shows the arrival's key the same way under its name; to a hello
  with `number: true` (increment d) it asks for the number instead.
- 5: the challenge is the change's hash then 16 random bytes. D1 checks
  the hash H gave is SHA-256 of what D1 signed, and that the challenge
  begins with it, before it asks for the passkey. A host before this
  gives 32 random bytes: taken, the binding at the host only, as before.
- 6: unchanged. One tap where D1 has a passkey; the code where it has
  none, and as the fallback.

| | After |
| --- | --- |
| P1, P2, P3, P5 | unchanged |
| P4 | kept, and the person can match the key on both screens |
| P6 | kept; the passkey's signed client data now names the change, so the approval in the log is evidence by itself |
| P7 | kept for every path a scanner reads (the copied link); the QR goes from D1's screen to the person's own camera |
| P8 (new) | D2's Cancel stops an approval D2 has not answered `ready` to; after `ready`, D2 refuses its Cancel, so no cancel shown as done is undone by H adding D2 |

One consequence, accepted: a page can send a browser to an address with
`scan=1` and so have it join with no press. Only a system whose code the
page has: its own. That system is another origin, so nothing of the
person's systems is there or reachable, and it joins only when that
system's owner approves. The press guarded nothing of the person's.

**The lock.** States (`app.ts HostlessState.lock.state`): `fresh` (made or
joined in this tab: open until a reload), `locked`, `unlocking`, `open`,
`none` (the hosts predate the unlock: as before). A locked page shows the
system's name and Unlock (`relay/ui.tsx Locked`): the passkey when this
device has one (and the browser can use it), "Use the code instead";
nothing else, and no tunnel opens before the unlock (the unlock's own
short tunnel to one host at a time, closed after). The unlock's ticket is
kept in sessionStorage (`dun.unlock.ticket`; in localStorage when the
system's `lock.close` is `0`), so a reload of the tab unlocks again with
the ticket, and a closed browser does not. It locks again after
`lock.idle` minutes with no input (default 30, `0` never), on Lock (each
host it reaches is told, `/_sys/lock`; the ticket is forgotten), or when
a host says 423. **The vault**: the wrap keys AES-GCM (HKDF-SHA256, info
`dun-desk-vault-v1\n`), and while open the desk seals with it the system
record (IndexedDB `system`: only its id, name, relay, hosts' keys and the
passkey's credential id stay clear, enough to unlock), the desk layouts
and the favorites (`sealed:v1:` values); a clear record from before is
sealed at the first unlock. The device key stays a non-extractable
WebCrypto key: unlocking does not unwrap it (the design above said it
would); a stolen profile can use it only where `lock.enforce` is off. The
Devices window offers **Enforce the lock** (the change `set lock.enforce
1`, approved) while it is off.

**Every change goes through Approve** (`relay/Approve.tsx`; the contract
in docs/dun-acp.md "Approving a change"): `app.startChange(ask, avoid)`
drafts at a host that is on (another than `avoid` first, so a host being
removed is not asked to approve its own removal), checks the draft
(`log.ts draftSays`: the signed bytes are the change shown, this system,
this device, the op and fields asked for and nothing more, parents, a
clock within a day), signs, proposes; the person approves with the
passkey (where `needs` has it and the device has one) or the code. Built
on it: adding a host (a later host: `Approved.totp_secret` and the log
go to it in `Join`; the first host: the code, checked here, then the host
approves its own addition from the log the desk made), adding a device,
revoke and leave, rename (the system, a member), passkeys (register:
`set passkey.<id>`; remove: the same with an empty value), the lock's
settings, Apply again. After a host's addition the desk carries the new
log to the other hosts (`/_sys/gossip`).

**Devices** (`tiles/Devices.tsx`, a window: the switcher, Ctrl+K, System
settings): the system's name with Rename and its address; the lock line
(Lock, Change: `lock.idle`, `lock.close`; Enforce the lock); Devices and
hosts (name, kind, added when and by whom from the log copy, last seen or
connected, "this device"; Rename, Revoke or Leave); this device's passkey
(Add a passkey: WebAuthn here, rpId this origin's hostname; Remove); the
way in, at the list's end: **Add a device** (a code for another browser
or phone) and **Add a host** (New host: a line to run on the machine),
the same two as the system menu's (Carl 2026-12-28: "when I click on
devices, there's no route to add them or instructions"). On a gateway's
own desk (no system) the window says so and offers New host, which says
how another machine joins (`hosts.json`);
History (every change, by which device, approved how, when; superseded
ones struck through with "superseded by …" and the reason, and **Apply
again** while the entry is in the log copy: a compacted one has only its
summary); **Prove isolation** (Plant a canary at a host, Copy; Look for
it: every host of this system that is on, and this origin's storage:
localStorage, sessionStorage, every IndexedDB store, Cache Storage and
cookies, each value as it is, base64 and hex; the other systems' labels
are searched for too, except in `dun.systems`).

**The compile-time checks.** `desk/tsconfig.json` is a solution of two
projects: `tsconfig.shell.json` (composite: `src/shell`, the landing page,
the switcher's list, `switchTo`) and `tsconfig.app.json` (the rest, which
references the shell). An import from the shell of anything outside it is
TS6307. Inside a system, `relay/sysscope.ts`: `withSystem(label, <S>(sys:
Sys<S>) => …)` opens a system with a fresh type S; a host link, a
proposal and the like are `Scoped<S, T>`, made by `scope(sys, v)`; S is
invariant, so one system's value given to another's call is TS2345, and
`withSystem` cannot return a `Scoped` value (its type names S). At run
time `scope` tags objects with the label and `own` refuses another's.
`pnpm typecheck` runs `tsc -b` and then `scripts/must-fail.mjs`: each
`typecheck-fail/<case>/bad.ts` line marked `must fail: TSnnnn` must fail
with that error (`shell-import`: TS6307; `mixing`: a host and a proposal
of system A used in B, TS2345).

**The browser's half of the canary test** (`tools/e2e-systems.mjs`, `make
e2e-systems`: its own hostless relay on `127.0.0.1:27800`, a host per
system, one headless Chrome over raw CDP, never the live desk). The
landing page at `localhost:27800` makes Alpha; Alpha's switcher makes
Beta; each pairs its host. Each origin gets a browser canary in its
storage and a host canary planted through Devices. Prove isolation runs
both ways (and finds the system's own canary, so it can fail). Then, from
outside the pages, every stored item of each origin, every
BroadcastChannel message, every request (URL, headers, body) and every
WebSocket frame is searched for the other system's canaries, id, label
and TOTP secret (as they are, base64, hex): none; the apex holds no
system's, its labels only in `dun.systems`. Ctrl+K in Alpha says "Switch
to Beta" and nothing else of Beta. Lock, a reload: the name and the
unlock only, no tunnel; a wrong code refused, the right one unlocks.
Then the join ("Joining a device: who sends what"): Add a device's QR is
its link with `&scan=1`. A second Chrome opens the copied link: the form
filled, nothing claimed until Join; it joins by Join one I have, and
Alpha approves with the code. Alpha's browser gets a passkey (a CDP
virtual authenticator). A third Chrome opens the QR's link: it joins
with no press; both screens show the same key; Alpha approves with the
passkey, its challenge 48 bytes. Neither code is in any request, frame,
storage or address of the joining browsers. Not in CI; run it when the
desk's system flows change.

### Either side shows the code (Carl 2026-12-31)

Proposed; increments a (the relay), b (the desk), c (a host shows the code) and d (the forward number) built 2026-12-31. Flow F18; tenet 2 (the typed number and the
approval are the only steps that need the person). The graph:
`docs/graphs/join-either-side.yaml`. Revised the same day after the
architecture review: one pairing mechanism (`/relay/pair`), the scanner
inside the desk, no offer key.

Carl: joining works like 1Password's: a scannable QR on either side, a
confirm step, then the grantor's approval. A new desktop usually cannot
scan, so when the phone is the device already in, the new device shows
the code.

**Scope.** Adding a device or a host to a system. Making a system is not
in it and stays as it is. A system made a minute ago is in it: its maker
is its only device, and that device is the grantor. Either side may show
the code:

- Made on the desktop, then the phone: the desktop shows its link and QR,
  the phone opens it (forward, as today).
- Made on the phone, then the desktop: the desktop shows a QR, the phone
  scans it in Add a device (reverse, below).

The grantor's approval drafts the change at a host of the system, as
today. A just-made system adds a device only once a host is on: with
none, Add a device says so (`NoHostError`) and offers Add a host. The
first host is added as today (D1 checks the code, the host approves its
own addition from the log D1 made).

D1 is a device in the system (the grantor), D2 the device or host being
added, H a host of the system, R the relay, S the reverse code's secret.

**Reverse: D2 shows the code.** Two legs on `/relay/pair`: the first
carries a sealed join link from D1 to D2; the second is today's join.

1. D2 reads `/relay/info`. Without `"pair_for": true` (a relay before
   this) it shows no QR and says "This relay can't take a code from this
   device. Type the code from the device already in." Else it makes S (16
   random bytes) and shows a QR of `https://<relay's host>/#pair=<S>`
   (base64url, no padding). The link names its relay; the fragment never reaches a
   server. A browser: Show a code to scan, on the landing page's Join one
   I have (built, `shell/ShowCode.tsx`), and on a system origin's Welcome
   (not yet). A host: `dun-acp pair --relay URL
   [--name NAME]` with no code prints "Adding <name> to a system on
   <relay>. On the device already in, open Add a host, choose Scan its
   code, and scan this:", the QR and the link under it. The QR is half
   blocks in explicit ANSI colors, black modules on white with a 2-module
   white quiet zone, so it scans on a light or a dark terminal
   (`skip2/go-qrcode` makes the modules). With `--qr plain`, `NO_COLOR`
   set, or stdout not a terminal it prints the link only, and the line
   ends "open this link there:" (built,
   `cmd/dun-acp/pairshow.go`, `internal/pairing/reverse.go`). It needs a
   terminal to ask in: with no TTY on stdin it refuses before it reads
   `/relay/info`, "dun-acp pair with no code asks you to confirm the join:
   run it in a terminal, or run dun-acp pair CODE --relay URL with the code
   the device already in shows". Without `pair_for` it says "This relay
   can't take a code from this host. On the device already in, choose Add
   a host, then run dun-acp pair CODE --relay URL with the code it shows".
2. D2 opens `/relay/pair` and sends `{"t":"wait","slot":<hex(SHA-256(
   "dun-pair-slot-v1\n" ‖ S)[:16])>}`. It must wait before it shows the
   QR. R answers `waiting` with the expiry. The slot dies or expires
   unopened: while the page is visible D2 waits on a new slot and draws
   its QR at once; on a hidden page it shows "This code expired." with New
   code, so an unattended screen gets no fresh code. A host's terminal
   prints "This code expired. A new one:" and the new QR and link at once,
   until Ctrl-C; the relay's 8 slot records per address end a loop that
   fails at once.
3. D1, at its system's origin: Add a device or Add a host, **Scan its
   code** (Add a host's for a host's terminal, its first host included): an
   in-page camera scan (`BarcodeDetector` where the browser has it, jsQR
   only where it has not, loaded only for a scan: `relay/scan.ts`). It refuses
   a link for another relay: "This code is for the relay at <host>. This
   system is on <its relay's host>, so it can't add that device." Same
   relay means the same scheme and host, a system origin's host counted as
   its apex (`sameRelay`); when only the scheme differs, both are named
   with it. A relay at an IP address has no system origin to send: it says
   so and the camera keeps reading. A link
   that is no `#pair=` code: "That is not a code a new device shows."; the
   camera keeps reading. Add a device's own code stays live beside it: N
   is the code Add a device already shows. A phone
   camera opening the link is the fallback only: it lands in the default
   browser at the apex, not in the installed app, and the apex lists only
   the systems kept in that browser. There the landing page says "Open
   your system on this phone, then Add a device, Scan its code." and
   hands nothing on.
4. D1 opens today's nameplate N (`allocate`, the member-signed nonce),
   then a second connection: its own `challenge`, then `allocate` with
   `for: <slot>` and its signature over that nonce. R checks the signature and, on an invite-only relay,
   that the key is a member of an admitted system (the check codes use;
   nothing loosened), then joins it to the slot's waiter and pumps, with
   today's keepAlive. D1 sends one sealed frame (AES-256-GCM, key
   HKDF-SHA256(S, no salt, info `dun-pair-slot-key-v1\n`), the frame a
   random 12-byte nonce then the ciphertext, the additional data
   `dun-slot-v1\n` ‖ the slot id's 32 hex digits, at most 1 KiB): JSON
   `{"name":<the system's name>,"origin":<its origin>,"link":"#join=N-w-w-w"}`.
   Both ends close after it. On an open relay D1 sends `allocate for`
   unsigned, as it opens a code there (`memberKey`). A relay error (the slot
   used or expired) shows in R's words, and the camera scans again.
5. D2 opens the frame. It shows "Join <system>?", Cancel left, Join
   right; a host's terminal asks `Join <system> at <origin>? [y/N]` on
   stdin: `y` or `yes` joins; anything else, or the end of input, says
   "not joined: nothing changed. The other device's code expires unused".
   D2 first checks the origin is `<label>.<its relay's host>` (`systemAt`;
   the host's `pairing.CheckDrop`) and the link a code; else "The other
   device sent a link that is not its system's address on this relay.
   Nothing was joined." On Join a browser
   keeps the name and origin in the landing page's list and navigates to
   `<origin>/#join=N-w-w-w&scan=1&number=1`: it joins at once (the person
   pressed Join already), and `number=1` sets the hello's `number`. Cancel
   keeps nothing; D1's code expires unused. A host claims N as
   `dun-acp pair CODE` does, its hello with `number: true`. D1's Add a
   host says "Sent. On the host, answer y." meanwhile.
6. Today's join from its step 3: CPace keyed by the code, the hello. The
   hello is today's, with `number: true`. A reverse join requires the
   number: once D1 has sent the frame, a hello without `number: true`, of
   any kind (a device's, or a host's once increment c adds hosts), is
   refused before anything is offered: D2 hears "This join needs the
   number shown on this device; start again from Show a code."; D1 says
   "<name> didn't show a number; refused. Nothing was added." Else whoever
   reads the frame (a planted QR, a racer) claims N with a plain hello and
   skips O3.
7. The number, as in the forward flow below: D2 shows "Type this number
   on the other device: 42" in place of its key (a host's terminal prints
   that line), D1 asks "This device
   showed you its code. Type the number shown on <name>.", Refuse left,
   Next right. One try: a wrong number sends `refuse` with "The number did
   not match." and closes the pairing; D1 says "The number did not match.
   Start again on the other device."; D2 says "The number did not match."
8. The grantor's approval, today's steps 5 to 7, its words naming the
   leg: "Add <name> to <system>? This device showed you its code." The
   passkey, else the authenticator's code. Nothing is added before it.

**The slot.** A nameplate named by a hash of S instead of a number, on
`/relay/pair`; no endpoint of its own.

| | |
| --- | --- |
| Messages | `{"t":"wait","slot"}` from D2, no auth: D2 is in no system yet. `{"t":"allocate","for":<slot>,"auth"}` from D1, after `challenge`, as today's `allocate`. Then the pump, binary frames, as between an issuer and a claimer |
| One lifetime | a record: the slot id, its waiter, its expiry (the plate TTL, 5 minutes, from the wait). The waiter's connection keeps it alive, pinged by keepAlive as a pair end is. It ends at the first of: the waiter leaves, the pump ends, the expiry. R stores no frame: the drop goes to the waiter live, never kept for a later read |
| The slot id | 32 lowercase hex digits; else "a slot is 32 lowercase hex digits" |
| A dead slot | its id stays in the record, refused, until the expiry: a second `wait` on it, or on a live one, is refused ("this code was used: show a new one on the other device"); so is an `allocate for` a slot already opened; `allocate for` a slot with no record or no live waiter is refused ("this code expired: show a new one on the other device"). An unopened slot's waiter hears `{"t":"expired"}` at the expiry, as an issuer does |
| Limits | 8 slot records per address, a dead one included until its expiry ("this address has too many codes shown; close one first"); 64 per IPv6 /48, dead ones included ("this network has too many codes shown; close one first"); 1000 live slots (with a waiter) on the relay, beside its 1000 open codes: a dead slot counts against its address only ("the relay has too many codes open; try again soon"); 16 open per system counts D1's `allocate for` as a code while its pump runs |
| The address | the peer's IP. From a peer `--trust-proxy` names, the last `X-Forwarded-For` entry; an entry that does not parse counts as the peer. An IPv6 address counts as its /64 |
| Metrics | today's nameplate families: a wait counts in `dun_relay_nameplates_total`, an `allocate for` joined in `_claimed_total`, one refused as expired in `_unknown_total`, an unopened slot's expiry in `_expired_total`; `dun_relay_nameplates_open` counts unopened slots with a waiter |
| Support | `/relay/info` carries `"pair_for": true` |
| What R sees | the slot id (a hash of S), D1's key, its system's relay id, a frame's size, the times. Not S, the system's name, its origin or the code |

**What each step gives, and against what** (P1 to P8 above hold for the
join from step 6 on):

| | Property | Against |
| --- | --- | --- |
| O1 (2, 4) | The frame is sealed with a key from S, which only the QR carries; only a member's signed `allocate for` reaches a waiter | the relay: it sees a hash of S, never S, the name, the origin or the code; invite-only stays as strict as for codes |
| O2 (2, 4) | One waiter per slot, D2 first (it waits before it shows the QR); a dead slot stays dead to its expiry; the frame goes only to that waiter | a shoulder scan: a photo of the QR gives S, and S reads nothing: the racer cannot wait on the slot, and the join code reaches only D2. If D2 loses its waiter, it shows a new code. Not stopped: a racer who can open slots (anyone on an open relay, a member of any system on an invite-only one) opens it before D1; D2 shows "Join <the racer's system>?", the wrong name is the person's cue to Cancel, and D1 is refused ("used") |
| O3 (7) | The person types on D1 the number D2 shows | a planted QR (a sticker, a swapped screen): the number on the device in front of the person is not the joining device's, or there is none. Not stopped: a screen the attacker controls that shows its own number, when the person takes it for theirs |
| O4 (7) | Two digits, one try, from this pairing's CPace key | a blind guess: right 1 in 100. Enough because O1, O2 and CPace already stop a relay in the middle and a racer: the number only proves which screen is in front of the person. Rejected: picking the number from 3 choices (Microsoft's), since a blind tap is right 1 in 3, and tenet 2 says no multiple choice |
| O5 (2, 4, 6) | A slot is used once and dead after; the code is single use; the number comes from this pairing's key | a replay: a second wait or `allocate for` on the slot is refused; a number from another pairing does not match |
| O6 (3, 8) | A `#pair=` link opened outside the desk hands nothing on; D2 joins nothing until its person presses Join; the approval says "This device showed you its code." | a forwarded link: a scanner that runs pages holds no member key. The "scan this to add your laptop" phish, where the sender then reads the number out to the member: not stopped by the number; the approval's words tell a person who asked no device of theirs to show a code. Not stopped: a person who believes the sender |
| O7 (1, 3) | The link names its relay; D1 refuses another relay's code, in words that say so | a code shown on one relay scanned by a system on another |
| O8 (8) | Nothing is added before the passkey or the authenticator's code on D1 | P5, P6, unchanged |

**Forward: D1 shows the code (the diff).** Carl may veto: adds a typed
step to the forward flow. Built 2026-12-31 (increment d): every desk's and
host's hello sets `number: true`.

- The number, one in both directions: HKDF-SHA256(the CPace key, no
  salt, info `dun-join-number-v1\n` ‖ D1's Ed25519 key ‖ D2's Ed25519 key
  ‖ N in decimal digits), its first 4 bytes big-endian, mod 100, two
  digits, `07` (`relay/pair.ts joinNumber`; the vector: key 00..1f, D1
  32×01, D2 32×02, N 7 gives `77`). D2 does not have D1's key from
  today's join, so D1 answers a hello with `number: true` by
  `{"t":"number","sign":<D1's Ed25519 key, base64>}` under CPace, before
  anything else; D2 shows the number from then. S never reaches the
  system's origin.
- 3: D2's waiting screen shows the number in place of the key
  (`keyPrint`) once D1's `number` arrives; until then, and to a D1 before
  this that sends none, it shows the key. D2 cannot wait for a sign
  instead: a D1 before this sends nothing between the hello and the
  approval, the time the person compares the key, so no message tells
  D2 it is old. A current D1 sends `number` at once: the key shows for
  one round trip. `dun-acp pair CODE` prints
  "Type this number on the other device: NN"; install.sh's `--pair` runs
  it, so its output carries the line.
- 4: D1's arrival dialog asks "Type the number shown on <name>." before
  Add the device; one try, as reverse step 7. A host's the same, the
  first host's before the authenticator's code; the New host window
  (`tiles/NewHost.tsx` ApproveStep) asks it before the name and code, and
  a wrong one says "The number did not match. Get a new code and run the
  new line."
- Old peers: D1 asks for the number only when the hello sets `number:
  true`, as `commit: true` gates `approving`. A D2 before this (an older
  desk or host) joins as today, with the key to compare: in the forward
  join only; a reverse join refuses it (step 6).
- P4: the person ties the arrival to the screen in front of them by
  typing, not by comparing a key they can click past.

**Increments**, each new beside the old, each shipped working:

- a. The relay: `wait`, `allocate for`, the slot record and its limits,
  `pair_for` in `/relay/info`. Nothing uses it yet.
- b. The desk: Scan its code in Add a device, Show a code on D2, the
  reverse join, the number for a hello with `number: true`.
- c. `dun-acp pair --relay URL` with no code shows the QR (built
  2026-12-31). The host answers D1's `number` as the desk's D2 does: a
  32-byte key shows the number, anything else is passed over. Add a host
  gets Scan its code; a first host's number goes before the
  authenticator's code.
- d. The forward number, gated by the hello's `number: true` (Carl may
  veto). Built 2026-12-31: `joinAsDevice` and `PairHost` always set it.

**Open questions.**

- A host's Cancel. Today a joining host has none (no `approving`).
  Reverse: `[y/N]` before the join; after `y`, Ctrl-C. Recommendation: the
  host answers `approving` with `ready` as a desk does (P8), and a Ctrl-C
  before `ready` sends `error`.
- Offline phones. D1 needs R to scan into and a host on to approve; with
  no network nothing happens. Recommendation: D1 says "Can't reach the
  relay" and scans again when R answers, within the 5 minutes; no local
  path for now.
- A stale QR. Decided (increment b): a new code at once while the page is
  visible; "This code expired." with New code on a hidden page (reverse
  step 2). D1 scanning a dead one is refused in R's words ("this code
  expired: show a new one on the other device").

## Many users on one relay

- **Accounts**: an account is a gateway key (or a person's key that
  vouches for several gateways); an email only if they want billing or
  notices. Registering is claiming a mailbox.
- **Isolation**: per-account limits on connections, frames per second and
  bytes per day; fair queuing so one account's video cannot starve
  another's prompts; a frame size cap. Over the limit, frames are
  delayed, then refused with a reason the desk shows ("relay limit: …
  self-host or upgrade").
- **What is kept**: accounts, their limits and counters. No frame content
  (it is ciphertext anyway), no per-connection IP logs past what abuse
  handling needs (a short window).
- **Limits, simple to state** (Carl 2026-12-11: "reasonable limits like
  daily total and burst max kbps … This also goes for uploads/file
  transfers"): two numbers per account, counted on relayed bytes in both
  directions (prompts, replies, terminals, file reads and writes,
  uploads, downloads, browser frames alike; the relay cannot tell them
  apart and does not try):
  - **daily total**: bytes per UTC day;
  - **burst max**: a token bucket, a sustained kbps with a short burst on
    top, so a prompt or a small file goes at once and a large transfer is
    paced.
  Local and direct paths count nothing: they never touch the relay.
  Starting values for the free tier, to tune from use: 100 MB a day,
  256 kbps sustained with a 2 MB burst. Paid: higher numbers; self-hosted:
  whatever its owner sets (unlimited by default).
- **The desk says so** (Carl: "include a banner / account which relays
  this constraint"):
  - **An account view** (from the sidenav): the tier, today's use against
    the daily total, the burst rate, when the day resets, and the paths
    each host is on; how to raise it (self-host, upgrade).
  - **A banner** when a relayed host nears or reaches a limit: "Relay:
    80 MB of 100 MB today" at 80%, and at the limit "Relay limit reached
    until 00:00 UTC; local and direct connections still work", with the
    account link. A paced transfer shows its rate in its own progress
    ("uploading at 256 kbps on the free relay").
  - **Before a big transfer** on the relay (an upload or download larger
    than what is left today), the desk says so first and offers to wait
    for a local path.
  The relay reports the counters to the account's devices inside its own
  control messages (not the tunnel: they are the relay's numbers, signed
  by it).
- **Tiers** (the pay angle): free (the limits above; browser windows as
  a screencast paced to fit them, video on a local or direct path), paid (higher
  limits, video), self-hosted (its owner's limits). Billing is later and
  outside the relay's data path.
- **Carl's own account**: unlimited, the same protocol as everyone's.

## Running it in public: standing, registration, metrics

Carl 2026-12-11: "Yes, deploy publicly, but we need metrics on it to
ensure we are not being abused. And have three layers of [users]:
permitted, provisional, and banned. And I'd like to work out some human
gate for registration to prevent automated abuse."

**Standing**, per account (a system), set by the operator or by rule:

| standing | what it gets |
|---|---|
| provisional | every new account: a lower daily total and burst (a fraction of the free tier's), one host, no new pairings past a small number a day; promoted to permitted after a quiet period (e.g. 7 days in use without tripping an abuse rule) or by the operator |
| permitted | its tier's limits (free, paid) |
| banned | refused at connect, its mailboxes closed; the account's devices see "this relay refused your account" and how to self-host |

An invite from a permitted account (a single-use code it makes in its
account view) skips provisional, a few invites a month each. An operator
can move any account by hand (`dun-acp relay account set <id> permitted|banned`).

**The human gate at registration** (Carl 2026-12-11: "target some
abstract layer of validation and go for compute early and a checkbox w/
user/mouse events … We don't have outbound mail, and I don't want that
to get abused either. But the idea of an invite code is also good.")

- **An abstract layer**: registration runs a chain of gates, each a
  small interface on the relay (`Gate`: issue a challenge, verify an
  answer, a score and a reason) with its client half in the app. The
  operator's config picks the chain and the score to pass; a self-hosted
  relay may run none. New gates (a third-party CAPTCHA, a payment
  check, an identity provider) slot in later without touching the
  protocol.
- **First gates**:
  - **compute**: a proof-of-work the relay issues (a fresh, single-use
    nonce, a memory-hard hash such as Argon2id, a difficulty the relay
    sets and raises when registrations spike); a few seconds for a
    person's device, a real cost per account for a bot farm.
  - **the checkbox**: an "I'm a person" checkbox whose interaction is
    scored from the events around it: pointer or touch movement toward
    it, timing, the press and release, focus changes. The app sends
    summary features, never a raw trace, and the relay scores them.
    Keyboard and assistive-technology use (Tab, Space, no pointer at
    all) must pass too; it is scored on its own pattern, not failed for
    lacking a mouse.
  - **an invite**: a single-use code from a permitted account skips the
    other gates and provisional standing.
- **No email**: the relay sends no mail and asks for no address, so
  there is nothing to abuse there and nothing personal kept.
- **Honest limits**: synthesized events and paid solvers can pass a
  checkbox, so it only raises the cost. Provisional standing, the
  compute cost and the metrics are what contain an account that gets
  through.

**Metrics**, so abuse shows (Prometheus on the relay, scraped over the
VPN only, with a dashboard and alerts on hz):

- per standing and tier: accounts, connected gateways and devices,
  bytes relayed in and out, refusals by reason (limit, banned, bad
  handshake), registrations and their gate outcome, promotions, bans;
- the top accounts by bytes today (ids only), and accounts at their
  limits;
- relay health: connections, frame queue depth, dropped frames, CPU,
  memory, bandwidth against the box's capacity;
- registration and connection rates per source network (/24, /48),
  kept a short window, to see a flood.

Never in metrics or logs: content (there is none to see), LAN addresses
(readdress notices are encrypted), or which accounts talk to which.
Alerts: registration spikes, one account near the box's bandwidth, a
rise in failed handshakes or limit refusals, and the box itself near
its capacity.

**Deploy**: Carl approved a public deploy on hz (2026-12-11), once built
and tested, with the metrics in place first. The relay and the app run on
the hz box (192.168.1.160, user services as nthalk), not on Carl's desktop (Carl 2026-12-11: "app and relay
should be on .160 to get off of desktop"); hz fronts them.
Once the desktop is registered as a host of Carl's system on the app,
the VPN-only `dun.office.iodesystems.com` (the desktop gateway behind hz,
with OIDC) is retired: its hz service removed and the gateway reached
through the app instead (Carl 2026-12-11: "dun.office goes away when we
get desktop registration for app.dun"). The gateway keeps serving its own
desk on the VPN address for direct use and recovery.

## Self-hosting

The hostless mode runs at any address; nothing in dun-acp, the desk or
install.sh names a fixed domain (Carl 2026-12-11). Carl's own instance
is one deployment of it, not a default the code knows.

```
dun-acp serve --hostless \
  --addr 127.0.0.1:7600 \
  --public-url https://dun.example.org \
  --metrics-token-file ~/.config/dun-acp/metrics.token
```

- `--public-url URL`: the address people use (scheme and host, no
  path). The relay reports it at `/relay/info`, and the desk uses it for
  the relay and in the install line it shows. A pairing code is useless
  without its relay, so the line always carries `--relay URL`. Without
  this flag the URL comes from each request: its Host, or
  `X-Forwarded-Proto` with `X-Forwarded-Host`, or RFC 7239 `Forwarded`
  when behind a proxy. That is the same rule the gateway's `viaHTTPS`
  uses. The desk falls back to its own origin.
- `--addr`: where it listens. Behind a proxy, use a loopback or LAN
  address.
- `--metrics-token-file FILE`: turns on `/metrics` (Prometheus text). It
  requires `Authorization: Bearer <token>` with the token held in FILE,
  at least 16 characters, compared in constant time. Without the flag,
  `/metrics` answers 404. The metrics are counters and gauges only:
  hosts and device channels connected, claims good and bad, devices
  refused, bytes each way, and nameplates allocated, claimed, unknown and
  expired. They name no mailbox and no address.
- `--trust-proxy ADDR|CIDR` (repeatable): a proxy in front whose
  `X-Forwarded-For` names a pairing wait's address ("The slot"). None:
  the peer's address, the header never read.
- `--origin URL` (repeatable): other page origins allowed to open the
  relay's WebSockets. The public URL's origin and the request's own are
  always allowed.
- `--apex NAME` (repeatable): a name systems' origins hang off, each
  system exactly `<id>.<apex>` ("The wiring, as built", Origins: apexes);
  `--public-url`'s host is one already. Route the apex and `*.<apex>` here
  with one wildcard certificate.
- `/healthz` answers `ok` with no auth, for the proxy's health check, on the
  apex and on any one-label name under an apex too.
- The desk is the one built into the binary. A release serves only that
  one, which its signed manifest's sha256 covers, and refuses `--desk`.
  A development build (`make dun-acp`, or any build `make dist` did not
  stamp) may serve `--desk DIR` from disk, and the app says
  "development build" in its side bar and System dialog ("Updating").

**A host** joins any relay: run
`dun-acp pair CODE --relay https://dun.example.org`, then
`dun-acp serve --relay https://dun.example.org`. `install.sh` (served by
the relay at `/install.sh`) does both, from a verified release (below),
and installs the service with its update timer. Its download base is
`--release-url URL` (default: the project's latest GitHub release;
`file://` works; the signature, not the URL, is what is trusted). For a
local build, `--binary PATH` skips the download and the check.
`--no-service` pairs without installing a service; `--no-update` installs
the service without the update timer.

**Behind a proxy** (for example HAProxy on hz, which terminates TLS):

- Pass WebSocket upgrades through on `/relay/host`, `/relay/dev/…` and
  `/relay/pair`.
- These connections last for hours. Set the tunnel or idle timeout well
  above the relay's ping interval of 25 s. The relay drops a peer silent
  for 60 s. In HAProxy, `timeout tunnel 1h` or more, and `timeout client`
  and `timeout server` of at least 75 s.
- Send `X-Forwarded-Proto https` and `X-Forwarded-Host` (or
  `Forwarded`), or set `--public-url`. Then the desk uses `wss://` and
  the install line names the public address.
- Append the client's address to `X-Forwarded-For` (HAProxy: `option
  forwardfor`), and pass the proxy's address as the relay sees it to
  `--trust-proxy`. The relay reads the header's last entry from those
  peers only, for the shown codes per address ("The slot"); without both,
  every client behind the proxy shares the proxy's 8.
- Do not buffer WebSocket frames, and do not compress them; the frames
  are ciphertext anyway.
- Do not expose `/metrics` publicly; scrape it over the VPN with the
  token.

For example:

```
backend dun_app
  timeout tunnel 2h
  timeout server 90s
  option forwardfor
  http-request set-header X-Forwarded-Proto https
  http-request set-header X-Forwarded-Host %[req.hdr(host)]
  server app 192.168.1.160:7490 check inter 10s
  option httpchk GET /healthz
```

As a user service that keeps itself on the newest signed release:

```
dun-acp service install --update-timer -- serve --hostless \
  --addr 127.0.0.1:7600 --public-url https://dun.example.org \
  --metrics-token-file ~/.config/dun-acp/metrics.token
```

It writes `dun-acp.service` (`ExecStart=` that command,
`Restart=on-failure`), `dun-acp-update.service` and `dun-acp-update.timer`
in `~/.config/systemd/user`, enables them, and turns on linger ("Updating").
The hostless mode keeps no state on disk beyond what the flags name and
the update's `update.json`, `update.log` and `running.json` in `$DUN_ACP_HOME`, and, when
it is invite-only, its admissions (`--state`, below). Mailboxes and codes
are memory only: after a restart, hosts redial and devices resume.

## Invite-only relays

Carl 2026-12-11: "limit registration to invite codes that you can
generate for me, and put it on public". Built the same day. This is the
"invite" gate of "Running it in public", on its own for now: no
standing, compute or checkbox gates, and no limits. Rate limits per
address and per account come next (Carl: "per-IP / per-user rate limits
come after going public — the invite gate is enough for now").

**Open or invite-only.** Without an invite key the relay is open, as
before (a self-hoster's default): anyone who reaches it may register
host mailboxes and open pairing codes. With one it serves only
**admitted systems**; everyone else gets the app page, which says "This
relay is invite-only … ask its operator for an invite, or run your own
relay". The startup log says which, and `/relay/info` carries
`"invite": true|false`.

**The operator's flow**, on the operator's own machine (no access to the
server needed, and no secret on it):

```
dun-acp relay keygen                 # once: writes the private key, prints the public key
dun-acp relay invite --note "office" # an invite: 1 system, 7 days
dun-acp relay invite --uses 3 --expires 30d --note "team"
dun-acp relay revoke --system <relay id> --relay https://dun.example.org
dun-acp relay revoke --invite <invite id> --relay https://dun.example.org
dun-acp relay invite --user carl --email carl@example.com --name Carl   # an invite for a user
dun-acp relay systems --relay https://dun.example.org                   # who is admitted
dun-acp relay user set --system <relay id> --user carl --email carl@example.com --relay https://dun.example.org
dun-acp relay revoke --user carl --relay https://dun.example.org        # all of carl's systems
```

- `relay keygen [--key FILE]` writes an Ed25519 key, mode 0600, to
  `relay-operator.key` in dun-acp's home (`$DUN_ACP_HOME`, else
  `~/.config/dun-acp`) and prints its public key (base64). Run again, it
  keeps the key and prints the public key again.
- `relay invite [--uses N] [--expires D] [--note TEXT] [--user ID]
  [--email ADDR] [--name NAME]` prints an invite. `--uses` (default 1) is
  how many systems it may admit; `--expires` takes `12h`, `7d` (the
  default), `30d` or `never`. The note goes only to `invites.log` beside
  the key (time, the invite's id, uses, expiry, note, and the user); it
  is not in the invite. `--user`/`--email`/`--name` sign a user into the
  invite ("Users" below).
- `relay revoke (--system ID | --invite ID | --user ID)` prints a signed
  revocation and, with `--relay URL`, delivers it (`POST /relay/revoke`).
  A system's relay id is shown in its System dialog (and by `relay
  systems`); an invite's id is in `invites.log`; `--user` revokes every
  system bound to the user, and any later invite naming it.

The relay is started with the public key:

```
dun-acp serve --hostless --addr 127.0.0.1:7600 \
  --public-url https://dun.example.org \
  --metrics-token-file ~/.config/dun-acp/metrics.token \
  --invite-key <public key>            # repeatable; or --invite-keys-file FILE
  [--state DIR]                        # default: relay/ in dun-acp's home
```

`--invite-keys-file` holds one key a line (`#` comments), for a second
operator or a key rotation. The relay keeps its admissions in
`DIR/admissions.json` (0600): each admitted system's member ids, the
invite that admitted it and when; each invite's count of systems
admitted; and the revocations. They outlast a restart.

**Why this design.** The hz service runs as a user whose files Carl's
account cannot read, so an admin endpoint guarded by a token in the
server's state would need server access to use. A signature checked
against a public key needs none: the operator mints anywhere, and
nothing on the server can mint (a server compromise reveals no way to
make invites). Revocations are the same: signed offline, delivered by
anyone over HTTP, applied only if they verify.

**The invite.** Version 1, an invite with no user, is 79 bytes, written
as lowercase base32 (127 characters; case, spaces and dashes are
ignored, so a phone that capitalises it or a chat that wraps it does no
harm). Version 2 carries a user ("Users" below):

| bytes | field |
| --- | --- |
| 1 | version (1) |
| 8 | id, random: what the relay counts uses by, and what `invites.log` and the relay's log name |
| 4 | expiry, unix seconds (0: never) |
| 2 | uses |
| 1+n | version 2 only: the user's id (1-64 of `[A-Za-z0-9._-]`, no `@`) |
| 1+n | version 2 only: the user's email (0-254 bytes) |
| 1+n | version 2 only: the user's display name (0-64 bytes, UTF-8) |
| 64 | Ed25519 signature over `dun-relay-invite-v1\n` and every byte before it, the version included |

An invite minted with no user is still version 1, so a relay from before
users reads it; a version 2 invite is longer (about 135 to 745
characters) and only a relay with users reads it. Every user field is
under the signature: changing a byte of the email breaks it.

Base32 rather than words: 79 bytes is about 60 words, and an Ed25519
signature cannot be shortened. It is pasted, not typed. A revocation is
`version, kind ('s', 'i' or 'u'), id (16 or 8 bytes; for a user its
length and its bytes), time, signature` under its own label
(`dun-relay-revoke-v1\n`), so neither passes for the other.

**What an invite admits: a system.** The relay never holds a system's
list (it would learn names), so it cannot check membership against it.
Instead it keeps, per admitted system, the **member ids** it has been
told of, each `MailboxID(key)` of a member's Ed25519 key (for a host,
its mailbox id). The system is known by its **relay id**,
`hex(sha256("dun-relay-system-v1\n" + system id)[:16])` (the system id is
the first entry's random 16 bytes; `acpsys.RelaySystemID`,
`relaySystemID` in system.ts): no name and nothing from the list.

- **Redeeming** (`POST /relay/redeem`): a device signs, with its own
  Ed25519 key, the invite, the relay id, its key, the time and any other
  member keys it names (`RedeemBytes`). The relay checks the invite
  (signature, expiry, revocation, uses left), the device's signature,
  and the time (within 10 min), then admits the relay id with the device
  and the named keys as members and counts one use. Redeeming again for
  an admitted system (a retry) spends nothing; a key that is not a
  member of it is refused ("admitted already, but not with this device").
  `{"check": true}` checks an invite without spending it.
- **Vouching** (`POST /relay/vouch`): a member admits new members of its
  system by signing their keys (`VouchBytes`). The app does it when it
  adds a host or a device, after the person confirms and before the
  pairing tells the newcomer it joined (and before any host applies the
  change, so a refusal leaves nothing half done). So a system's new
  hosts and devices need no invite.
- **Hosts** claim a mailbox only if their key is a member of an admitted,
  unrevoked system; else the relay closes with 4403 and the host logs
  "this relay is invite-only and this system is not admitted; redeem an
  invite for it in the app's System dialog" and keeps retrying (every
  30 s at most), so it gets on by itself once its system is admitted.
- **Devices** reach only an admitted system's mailbox: 4403 otherwise,
  which the app shows as "this relay is invite-only and this system is
  not admitted: redeem an invite in the System dialog". An admitted
  host that is offline is still 4404.
- **Pairing codes**: on an invite-only relay a client first asks for a
  nonce (`{"t":"challenge"}`), then sends `allocate` with its key and its
  signature over the nonce (`PairAuthBytes`); only a member of an
  admitted system gets a code, and each system may have 16 open at once
  (beside the relay's 1000). A claim needs nothing: the code's issuer is
  a member, and the claimer is who it is adding. A client that sends
  `allocate` or `claim` first (an older one) works on an open relay as
  before.

**Membership is proven by a signature, so no one rides another's
admission.** Mailbox ids and relay ids are not secrets, and the relay
never takes one as proof: claiming a mailbox needs the host's key
(signing the relay's nonce), opening a code needs a member's key
(signing a fresh nonce), vouching needs a member's signature, and
redeeming into an admitted system needs a member's key. A non-member
who dials an admitted host's mailbox reaches the host's Noise
handshake, which refuses any key not on the system's list.

**Where the invite is entered.** In the app's first visit: "Create a
system" shows an "Invite code" field when the relay is invite-only. It
is checked (not spent) on Next, and redeemed when the system is made,
after the authenticator code, so going back to change a name spends
nothing. When the invite names no user, Next then asks for the person's
email and name, which the check validates too ("Users"). Joining a system that is already admitted needs only the
pairing code. `dun-acp pair` and install.sh need nothing new: a host
only ever claims a code a member opened, and the member vouches for it.

**An existing system (grandfathering).** A system made while the relay
was open is not admitted when it becomes invite-only: its hosts are
refused and its devices see "not admitted". Its side bar says "Not
admitted: redeem an invite", and the System dialog has **Redeem an
invite**: the device redeems it naming every member key on its list
(hosts and devices), so the whole system is admitted at once and its
hosts get back on within half a minute. No server access is needed. For
Carl's "Personal" system: make an invite (`dun-acp relay invite --note
Personal`), switch the relay to invite-only, open the app in the
browser that is in "Personal", and redeem it from the System dialog.

**Threat model.**

- A leaked invite admits whoever redeems it first, up to its uses (one
  system each), until it expires. `relay revoke --invite ID` stops the
  rest; a system it admitted is revoked by its relay id.
- A revoked system's hosts are dropped at once and refused after; its
  devices cannot open codes or reach its mailboxes; its relay id cannot
  be admitted again. Its desk still loads (the app is served for any id)
  and says "Removed from this relay"; the System dialog's **Forget**
  deletes the system and this device's keys from this origin and goes
  to the app's page (the apex), where a new system can be made.
- The relay learns, for each admitted system, which keys belong to it:
  it can now tell that two mailboxes are one person's (the price of
  admitting systems rather than mailboxes). It also sees device keys
  when they sign (redeem, vouch, a code). It learns no names, no list
  and no content.
- A compromised member device can vouch for keys of its choosing into
  its own system: what it could already do on the system's hosts, with
  the authenticator, it can now do on the relay without one. The relay's
  admission is about who may use the relay, not who is in the system;
  the hosts still refuse any key not on their list.
- The operator's private key is the root: whoever holds it mints invites
  and revocations. Keep it off the server (that is the point); a second
  key in `--invite-keys-file` allows a rotation.

**Metrics** (beside "Self-hosting"'s): `dun_relay_invite_only`,
`dun_relay_systems_admitted`, `dun_relay_systems_revoked` (gauges);
`dun_relay_invites_redeemed_total`,
`dun_relay_invites_refused_total{reason}` (bad_code, expired, used_up,
revoked, system_revoked, not_member, stale, bad_signature, bad_request),
`dun_relay_vouches_total`, `dun_relay_vouches_refused_total{reason}`,
`dun_relay_not_admitted_total{at}` (host, device, pair, vouch) and
`dun_relay_revocations_total{kind}`. They name no system, key or invite.
The log names an invite by its id and a system by the first 8 hex of its
relay id, never an invite's code.

**Next** (not built): rate limits per address and per account (on
`/relay/` connections, pairing attempts and redemptions), and the
standing and gates of "Running it in public". Listing admissions is
built: `dun-acp relay systems`, a signed request ("Users").

## Users

Carl 2026-12-11: "Let's get app.dun user IDs, an invite should carry a
user id. (Patch mine to have my email)"; then "when we have new users,
they get their own id, supply email (we should validate email), and a
name"; "we assume a sendgrid token"; and "but an invite is already
approved". Built the same day.

**A user** is who a system belongs to: an **id** (opaque and stable:
the operator's choice, or `u_` and 16 random base32 characters), an
**email** and a **display name**, and **emailVerified**. One user may
have several systems (a phone's and a laptop's, or two invites for the
same `--user`). The relay keeps it in the system's admission record.
Accounts stay keys: the user is the relay's record of whose system it
is, not a login.

**Where the user comes from**, and whether its email counts as verified:

- **The invite** (`relay invite --user ID [--email ADDR] [--name NAME]`;
  `--email` alone makes a new id): signed into it, so it cannot be
  forged or changed. Redeeming binds the system to it.
  `emailVerified` is true when it has an email: the operator's signature
  stands for it.
- **An operator's statement** (`relay user set`, below) binds or rebinds
  an admitted system to a user, likewise verified. This is how a system
  admitted before users gets one (Carl's own).
- **The person redeeming an invite that names no user** gives their
  email and name. The relay checks the email's syntax (a bare address,
  a domain with a dot) and that its domain takes mail (an MX record, not
  the null MX, else an address record), at the invite's check (before
  the authenticator step) and again at the redemption, so a typo is
  refused at entry; trims the name (1-64 bytes, no control characters);
  makes the id; and, when it can mail, mails a confirmation code.

**The invite is the approval.** An unconfirmed email gates nothing: the
system is admitted, with full use of the relay, the moment the invite is
redeemed. Confirming the code only sets `emailVerified`, which is what a
bug report (and any later mail to the person) relies on. (A first cut
held unconfirmed systems back after an hour's grace; Carl: "but an
invite is already approved".)

**Confirming an email** (`POST /relay/verify`, signed by a member of the
system: `VerifyBytes`, label `dun-relay-verify-v1\n`):

- `op: "send"` mails a 6-digit code: to a new `email` (changing it), or
  with none to the email waiting or unconfirmed. A confirmed user keeps
  their email until the new one is confirmed; changing it re-verifies.
  A system with no user (admitted before users) makes one this way,
  with a `name`.
- `op: "confirm"` with the `code`. A code lasts 10 minutes and allows 5
  wrong tries, then a new one is needed. At most one code a minute and
  5 an hour per system, and 5 an hour per address (across systems; in
  memory).
- The System dialog does both: "Signed in as Pat (pat@example.com) ·
  email not confirmed", **Send a code**, the code's field, **Send
  another**, and **Change email** once confirmed. With no mailer it says
  the relay can't send email yet; the email stays unconfirmed until it
  can.

**Mail** goes through a `Mailer` (internal/relay/mail.go). Production is
SendGrid's v3 Mail Send API (`POST https://api.sendgrid.com/v3/mail/send`,
`Authorization: Bearer <key>`, one text/plain message; 202 is sent; a 429
or 5xx is tried again up to 4 times, backing off 1 s, 2 s, 4 s or the
429's `Retry-After` up to 30 s; any other status fails at once). The
settings are a private file, `mail.json` in the relay's state directory
(beside `admissions.json`; `serve --mail-config FILE` names another):

```json
{"provider": "sendgrid", "token_file": "sendgrid.token",
 "from": "noreply@example.com", "from_name": "dun"}
```

`token_file` (relative: beside `mail.json`) holds a SendGrid API key with
the **Mail Send** permission only; `from` must be a SendGrid verified
sender (a single sender, or an address on an authenticated domain). The
key is read at start, sent only to SendGrid in a header, never logged
and never reaches a browser. `{"provider": "log"}` writes the code (not
the address) to the server log, for development: the server refuses it
unless started with `--dev-mail-log`. No `mail.json`: no mailer;
redemption still works and emails stay unconfirmed.

**The operator's commands** (each a statement signed with the operator
key, delivered to `--relay`):

```
dun-acp relay systems --relay URL [--user ID] [--json]
dun-acp relay user show --system ID --relay URL [--json]
dun-acp relay user set --system ID (--user ID | --email ADDR) [--email ADDR] [--name NAME] --relay URL
dun-acp relay revoke --user ID [--relay URL]
```

`relay systems` lists every admitted system (relay id, when, members,
admitted or revoked, user id, email, name; an unconfirmed email is
marked, and an email waiting for its code shown). `user show` is one
system. `user set` binds a system to a user (`--email` alone makes a new
id). Their statements (`POST /relay/systems`, `POST /relay/user`) are
`OperatorBytes`: label `dun-relay-operator-v1\n`, then the op
(`systems` or `user-set`), the system (or "" for all), the user's id,
email and name, the time (ms) and a random 16-byte nonce, each
length-prefixed as the members' requests are, signed with an operator
key and checked against the relay's invite keys exactly as a revocation
is. **Replays** are refused three ways: the time must be within 10
minutes of the relay's; a nonce is refused a second time while it could
be fresh; and a `user-set` older than (or as old as) the one that set the
system's user last is refused (that check is on disk, so it outlasts a
restart).

**A system learns its user** from its relay over the request admission
already uses, signed: the app POSTs `/relay/admitted` with a member's
key and signature (`AdmittedBytes`, label `dun-relay-admitted-v1\n`,
the time); a member of that system is told `user`, `pending` (an email
waiting for its code) and `mail` (the relay can mail one). The unsigned
GET is as before (admitted, revoked) and never names a user; a relay
from before users answers only it, and the app falls back to it.
`/relay/info` is unchanged. Redeeming signs the email and name too
(`RedeemUserBytes`, label `dun-relay-redeem-user-v1\n`) when the
person gives them; the vectors are pinned in Go and the app.

**Reports.** The app server (the same process as the relay) has
`relay.Server.UserOf(relay system id) (User, bool)`: the bound user,
`{"id", "email", "name", "emailVerified"}` in JSON, for the error
reporter to send as `reporter.user` beside `reporter.system`. For aw4:
**key a reporter on `(source "dun", user.id)` when there is a user**,
and on the system only when there is none: the user survives a person's
second system and a reinstalled browser (a new system), the system does
not. Show `email` as unconfirmed when `emailVerified` is false. A
revoked system's user is still returned.

**Privacy.** The email is stored only in the relay's `admissions.json`
(0600, in its 0700 state directory) and the operator's `invites.log`
(0600, beside the key). The relay logs and counts the user id, never
the email (ids may not contain `@`); the dev log mailer logs the code,
not the address. Metrics have no user labels:
`dun_relay_users_bound_total{how}` (invite, self, operator, verified),
`dun_relay_operator_refused_total{reason}`,
`dun_relay_email_codes_total{result}` (sent, failed),
`dun_relay_email_refused_total{reason}`. Only a signing member of the
system, or the operator, is told a system's user; another system never
is.

**Carl's own system** (on app.dun, once a release with users is live
there): find its relay id in the System dialog ("Its id on the relay"),
or list them with `dun-acp relay systems --relay
https://app.dun.iodesystems.com` from the machine with the operator key;
then `dun-acp relay user set --system <relay id> --user carl --email
<his email> --name Carl --relay https://app.dun.iodesystems.com`, once
per system. An invite not yet redeemed has no user; mint a fresh one
with `--user carl --email <his email>` instead.

## Updating

Carl 2026-12-11: "the steady state is a signed release that hz pulls
itself; his websign signature is the deploy approval." So dun-acp has no
deploy script: it is part of dun's release, and every dun-acp (the hz
box, and each host install.sh set up) installs a new release by itself.

**What a release ships.** `make dist` builds, per platform (linux amd64
and arm64, darwin amd64 and arm64), `dun_<os>_<arch>.tar.gz` and
`dun-acp_<os>_<arch>.tar.gz`. The second holds `dun-acp`, built with
`-tags release` (the desk embedded, from `make desk`) and stamped
`main.version=vX.Y.Z main.channel=release`, with LICENSE and
THIRD_PARTY_NOTICES.md (now over both binaries and both web bundles).
`tools/mkmanifest` lists both in the one `dun-manifest.json`:

```
"artifacts": {
  "dun":     {"version": "v0.20.0", "files": {"linux_amd64": {"url", "sha256", "size"}, …}},
  "dun-acp": {"version": "v0.20.0", "files": {"linux_amd64": {"url", "sha256", "size"}, …}},
  "raglit": …}
```

The manifest's schema is unchanged (1): a new binary is a new key in
`artifacts`. Every dun since v0.1.1 parses every entry the same way and
looks up only the names it knows, so an older dun reads the new manifest
and updates itself as before (`TestManifest_OldClients`; checked by hand
against v0.19.0's code on 2026-12-11). `tools/checkrelease` checks both
binaries' archives against the draft before signing, and
`make release` downloads both. One signature, Carl's through websign,
covers every archive.

**Two names** (docs/notes/build-once-promote.md). The top `version` is the
release; an artifact's `version` is the tag its binary was built as, and
its `commit` (since 2026-12-29) the commit. Every install writes
`<binary>.release.json` beside the binary (release, build, commit, the
archive's sha256); `.prev` keeps its own, and a rollback swaps both.
`--version` prints the build tag first and the release name after it when
they differ: `dun v0.27.0-rc.2 (release v0.27.0, built from g1a2b3c4)`.

**`dun-acp update`** (a release build only; a development build refuses
and says so) is dun's own update (`internal/update`), for the entry
`dun-acp`:

1. fetch the newest release's `dun-manifest.json` and `.minisig`
   (release/key.go's `ManifestURL`, the same as dun's);
2. verify the signature with the key compiled in (`release/minisign.pub`,
   the key dun pins), or a `key_next` a trusted key endorsed before; the
   trusted comment must be `dun <version> manifest`;
3. refuse a manifest older than one seen before or than this build (a
   replay), and a `dun-acp` entry older than this build (a downgrade);
4. download this platform's archive, check its size and sha256 against the
   manifest, copy the `dun-acp` out of it, and rename it over the running
   binary (on one filesystem: atomic). The old binary is kept as
   `dun-acp.prev` beside it (a hard link made before the rename);
5. restart the gateway onto it (`--restart`, default `auto`): `systemd`
   runs `systemctl --user try-restart dun-acp.service` (`--unit`; a
   stopped gateway stays down, the new build running at its next start;
   with no `--unit`, the unit `service install` recorded in the home's
   `service.json`, so a second gateway's update by hand restarts its own
   and not `dun-acp`, 2026-12-15), `launchd`
   runs `launchctl kickstart -k gui/<uid>/com.iodesystems.dun-acp`, `exit`
   exits 75 for a supervisor that restarts on failure, `none` leaves it to
   the next start. `auto` picks the installed unit or agent, else `exit`
   when it runs under systemd itself (`INVOCATION_ID`: `update --watch`
   as its own unit), else `none`.
6. check the new gateway serves a desk ("Checking an update", below):
   observe and record only.

It needs no root: the binary is the user's (`~/.local/bin`). What it did
goes to stderr (the journal) and `$DUN_ACP_HOME/update.log`; its state
(`checked`, the newest manifest seen, endorsed next keys, the proved
build and the last check) is `$DUN_ACP_HOME/update.json`; the gateway
writes `running.json` beside it. `--check` prints this version and the newest
release's, installing nothing. `--watch [DURATION]` repeats every DURATION
(1h) for a host with no timer. `--rollback` swaps `dun-acp` and
`dun-acp.prev` and restarts; the timer will install the newest release
again on its next run, so stop it first
(`systemctl --user disable --now dun-acp-update.timer`) to stay back.
`--prove` checks the build installed and records it, installing
nothing; `--home DIR` names the gateway's home (`DUN_ACP_HOME`).

**The managed dun.** If dun-acp installed a dun for its own use
(`dun-acp agents install dun`; docs/dun-acp.md "Agents on a host (as
built)"), `dun-acp update` updates it first, with the same checks, also
in a development build: the new version goes beside the old, which is
kept as the previous for the sessions running on it, and `dun-acp agents
rollback dun` goes back to it. A dun on PATH is never touched.

**The sessions' bridges follow.** A dun updated by any of these, or by
its own `dun update` in a terminal, is seen by the gateway (its
detection, and a look every 30 s while a dun session's process runs):
each session whose `dun acp` is the older build is moved to a new one
from the install, at once when idle, at its turn's end when in one (one
asking the person too). `dun update` does not tell the gateway; the
watcher sees the file change. docs/dun-acp.md "Bridges follow a dun
update".

**The timer.** `dun-acp service install --update-timer` (install.sh does
it) adds `dun-acp-update.timer`: 5 min after boot, then every
`--update-every` (1h), with up to 5 min of random delay. It runs
`dun-acp update --restart systemd --unit dun-acp`. A published release
reaches every host within about an hour, with no one logged in to it. On
a Mac the same is a launchd agent with `StartInterval`.

**install.sh's check.** install.sh carries dun's release keys: the relay
serving it fills them in from the keys its own binary pins
(`relay.InstallScript`). It downloads `dun-manifest.json` and its
`.minisig` and verifies them **before anything downloaded runs**:

- with `minisign` when it is on PATH;
- else with `openssl` (1.1.1 or later): the same checks as minisign's, in
  the script (key id, Ed25519 over the manifest's BLAKE2b-512, and the
  global signature over the trusted comment). The script first proves its
  openssl can do it on minisign's own test vector;
- else it stops and says how to get minisign.

It then requires the trusted comment to be `dun <version> manifest` for
the manifest's version, checks the archive's size and sha256 against the
signed manifest, and only then extracts, installs, writes
`dun-acp.release.json` beside it (the install record: the manifest's
`version`, the dun-acp artifact's `version` and `commit`, the archive's
sha256; a temp file, then a rename; none for `--binary`), runs `dun-acp
pair`, and `dun-acp service install --update-timer`. With `--user` it
writes none: dun-acp's first update check, as the user, does (docs/dun-acp.md
"Trust: the one elevation"). The downloaded dun-acp is
never asked to verify itself (a binary that is not yet verified proves
nothing), and a sha256 from an unsigned manifest proves only that the
manifest and the archive came from the same place. What a person running
`curl … /install.sh | sh` still trusts is the relay for the script
itself, the same trust as for the app's page ("Where the desk's code comes
from"); from the script on, only dun's key.

dun's own installer, `site/install.sh` (dun.iodesystems.com/install.sh,
which installs `dun`), makes the same check with the same shell functions
(minisign, else openssl) before the dun archive's size and sha256; its key
is release/minisign.pub's, pinned in the script, as the site is static.
With dun in place it writes `dun.release.json` beside it, the same way
(the two scripts' `write_record` is one text, kept so by a test).
`internal/relay`'s TestSiteInstallScript* tests keep the pinned key equal
to release/minisign.pub and the two scripts' checks identical, and run the
site script's refusals (another key, tampered, unsigned, another product's
comment, a swapped archive) and compare its record's bytes with
`update.WriteInstalled`'s. Before 2026-12-18 it checked only the sha256
from an unsigned manifest (salvaged from aw4-clone-unlanded f11d6df4).

**The desk shows its release.** `/agents` and `/hosts` carry each host's
`version` and `release`; the hosts window shows `dun-acp v0.20.0` beside
the transport, or `… · development build`. The hostless app reads its
own from `/relay/info` and shows it in the System dialog, and a
development build says "development build" in the side bar too.

### Checking an update (stage 1: observe only)

Incident, 2026-12-28: Carl updated dun-acp on a remote work Mac (from
v0.26.0-rc.2.dev.682) from the desk. The gateway never came back to a
usable state; dun was the only way in. The new gateway reached the relay
and answered HTTP, but sat in setup mode, `/sessions`, `/term/` and
`/updates` answering 503 (f711ca47 now serves `/updates` and `/term/` in
setup mode). Carl: "we shouldn't have a connection, upgrade, and then lose
the connection, that's the lesson here." Code: `cmd/dun-acp/gateway.go`
(which gateway), `cmd/dun-acp/proof.go` (the check).

Two designs with automatic rollback were built and reviewed (not landed:
docs/decisions.md "An update's check observes first"). Each guessed the
gateway's identity or authority somewhere: the home (`systemd-run` drops
`DUN_ACP_HOME`), the unit (`serve` ignored `service.json`), split homes
(hz's updater and gateway are two users). Stage 1 fixes identity and
observes; it puts nothing back by itself.

**This gateway** is one resolver, `resolveGateway`, used by `serve`,
`update` and the check: its home (`--home`, else `DUN_ACP_HOME`, else
`~/.config/dun-acp`), its unit (`--unit` given; else, for `serve`, the
unit its own process runs in: `/proc/self/cgroup` on Linux,
`XPC_SERVICE_NAME` on macOS; else the home's `service.json`; else
`dun-acp`), its scope (`user` under `user@UID.service`, `system` under
`system.slice`, `launchd`, or none), and its binary.

| Layout | Home | Unit | Scope |
|---|---|---|---|
| a desktop's beta gateway | `Environment=DUN_ACP_HOME=…` | its cgroup, `service.json` | user |
| hz-beta host, beta app | `staging/*.env` | its cgroup; the update units' `--unit` | user |
| app.dun (prod) gateway | `/var/lib/dun-app/state` | `dun-app` (cgroup) | system |
| app.dun's updater (`dun-app-upd`) | its own, no gateway in it | | system |
| one `~/.local/bin/dun-acp`, two homes | each its own | each its own | user |

**The check.** A gateway writes `running.json` in its home: pid, start
time, version, its binary's file id, URL, relay, and whether its link is
up; at listen and at each link change. The check is a run of `dun-acp
update --prove --home H --unit U`. It is started:

- by the update, after it installs and restarts the gateway, when the
  home holds a `running.json` (a gateway lives in it); else it says
  "can't check here" and does nothing (app.dun's updater);
- by a gateway's start whose binary is not the home's `proved` build, as
  `systemd-run --user --collect -E DUN_ACP_HOME=H` (user scope), else in
  its own session with `DUN_ACP_HOME=H`.

One check per home at a time (`check.lock`). It asks the gateway on
loopback with the home's token: `/agents`, `/setup`, and `/sessions?dund=0&agents=0`
(the cheapest: no dund rows, no listing agents); the hostless app
`/healthz`. The floor is `/agents` and `/setup` (a desk needs them, in
setup mode too), never less than the proved build's routes; and the
relay link up when the proved build's was.

```
look, every 2 s, until a pass held 60 s, or 10 min (--check-within):
  running.json names a gateway of exe's file id, alive    else: not yet
  each floor route answers 2xx                             no answer: not yet
                                                           5xx, 401, 403: reset
  the pid is the one the hold started with                 else: reset
  the link, when needed, up, or down less than 60 s        else: reset
passed: update.json proved = {file, version, routes, link}; check "proved"
bound:  check "failed: <the last reason>"
```

A slow answer is not a reset: on a loaded box a `/sessions` that takes
10 s is no answer. Nothing is put back, no timer is touched, no version
refused.

**The desk** shows the check on dun-acp's line in the host's Updates
(`/updates`' `self.check`): "Checking dun-acp X…", "dun-acp X checked:
works" for 10 minutes, "dun-acp X failed its check: <reason>" with
**Roll back** on the right. Roll back is `POST /updates/rollback` (the
mutation `rollbackSelf`): the gateway starts `dun-acp update --rollback
--home H --unit U` out of its own unit (as the check starts), which puts
`dun-acp.prev` back and restarts it; served in setup mode, as `/updates`
is. Offered only where the gateway's user can write the binary's folder
(app.dun's cannot: `tools/hz/run.sh rollback`).

**Stage 2** (not built): the check puts the previous build back by
itself. Its preconditions, from the two reviews:

- every host runs a build with the resolver and the check, so the
  updater and the gateway agree on home, unit and scope; a first hop
  from an older build has no proved baseline and its updater ignores any
  refusal;
- homes: each check runs in the gateway's own home, passed explicitly;
  a home the prover cannot read is "can't check here", never a guess;
- shared binaries: one `~/.local/bin/dun-acp` serves several homes; a
  rollback in one replaces it for all, so it must be per home or refused;
- system units: a rollback there needs root, or the updater's user;
- split updater and gateway homes (app.dun): the updater sees no
  `running.json`; the gateway cannot replace its binary;
- the hold must not flap under load (no answer is not a failure).

Not a precondition, and done: a release whose build cannot start on a
platform does not ship. release.yml starts each platform's archives on a
runner of that platform before the draft (`tools/smoke-release.sh`:
linux amd64 and arm64, darwin arm64 and amd64): `--version`, `dun dund
wake --help` naming `--start`, and `dun-acp serve --hostless` on loopback
in a temp home answering `/healthz` and the desk, stopped by SIGTERM. It
starts no host gateway (no relay link, no agents, no dund), so a build
that starts but fails as a host still reaches the check above.

### What the desk is told

Carl 2026-12-11: "I'd like for dun-acp upgrade to inform my service of
dun upgrade opportunity." Code: `internal/update/check.go` (the check),
`internal/acpgw/updates.go` (per host), `cmd/dun-acp/updates.go` (the
timer), `cmd/dun/updatecmd.go` (`dun update`), and the desk's
`src/updates.ts` and `src/tiles/Updates.tsx`.

**One check, cached.** The gateway reads the newest release's signed
manifest (`update.Checker`: `update.Latest`'s signature checks with the
keys compiled in and any endorsed `key_next`, and the replay refusal
against the manifest the timer saw in `update.json`, which it only reads).
It checks when asked and a check is due: every 6 h after one that worked;
after one that failed, 15 min, doubled each failure up to 6 h. A desk's
poll never waits on the network (`Kick` checks in the background), and a
gateway no one looks at fetches nothing. Check now forces one, at most once
a minute. A manifest that does not verify (another key, another product, a
replay) drops what the gateway knew: no update info rather than wrong info.
The network failing keeps the last verified manifest, with the error.

**Per host** (`GET /updates`, a host-scoped route: direct, through another
gateway, and through the relay alike): dun-acp's own version against the
release's `dun-acp`, whether the update timer is installed (and its
interval), the last line of `update.log` and the last error in
`update.json`; and each dun detection found (docs/dun-acp.md "Agents on a
host"), its origin read from the file's Go build info without running it
(`update.OfFile`), and its version against the release's `dun` (one whose
probe did not answer in time: its last known version, the note says so;
after dun-acp's own install, the installed build):

| Origin | How it is told | State | What the desk offers |
|---|---|---|---|
| managed | `source: managed` | current, available | Update now: dun-acp's own install of the managed dun (the timer does it too) |
| release | `-tags release` in its build info | current, available, newer | Update: runs its own `dun update` as the user (since v0.20.0); before v0.20.0, dun-acp installs the release over it (below); Update automatically |
| go install | a module version, no VCS stamp | current, available, newer | `go install github.com/iodesystems/dun/cmd/dun@vX.Y.Z` with Copy; nothing runs |
| source | `main.srcDir` or a VCS stamp | can't tell | "Built from source (<commit>[, modified]): pull and rebuild"; never touched |
| launcher | tools/dun.sh's marker | can't tell | rebuilds itself from its checkout |
| homebrew | under `/opt/homebrew`, a `Cellar`, linuxbrew | current, available | `brew upgrade dun` (likely) |
| unknown | anything else | by version | "Update it the way you installed it" |

`/agents` (and so `/hosts`, and the hostless app's hosts) carries
`updates: {available, release}`: how many have an update the desk can do
or name a command for. The side bar's host row shows a dot when it is above
0; the hosts window has the Updates section. `POST /updates/check`,
`/updates/run {"id"}` (managed: the install; release: `dun update`, or
before v0.20.0 the release installed over it; others:
refused with the command), `/updates/auto {"id", "on"}` and `/updates/self`
(dun-acp's update timer's unit, now: `systemctl --user start --no-block
dun-acp-update.service` or `launchctl kickstart`; there only when the timer
is installed, else the desk shows `dun-acp update`) answer with the new
state. `serve --unit` names the gateway's service when it is not dun-acp.
`dun-acp update --check` prints the same per install.

**Each install against its own channel** (Carl 2026-12-17: on a beta
dun-acp the desk offered a beta dun v0.25.0, the newest release, and Update
did nothing visible: the install looked at the beta, found itself the
newest, and the row went on offering the release; "beta" then named the
dev builds, now the unstable channel). Each row's `channel` says which of
release, beta and unstable ("Channels") it follows, and its state is
against that channel's newest dun: the managed dun follows the gateway's
channel (`update.json`, else its build's); any other dun what its `dun
update` follows (dun's own `update.json` in `DUN_HOME` or `~/.dun`, read
and never rewritten, else its build's); dun-acp's own row follows its
channel. On release it is the signed release, as above; on beta the
signed rc manifest (`update.Checker` with Channel beta: verified as a
release's, the rc the timer saw as its replay floor), fetched only once
something follows beta (with the same caching as the others); on unstable
the unsigned manifest (Channel unstable), looked at whenever `/updates`
is, to say whether unstable may be chosen here. `/updates`' `beta` and
`unstable` name their newest. A newer release never makes an rc or a dev
build "available", and no row is moved off its channel but by a switch. A
press's result stays on its row for 10 minutes after it ends: "Already the
newest beta" (or release, or unstable build), the version it updated to,
or why it failed; a press that found nothing newer is not offered again
until a check says otherwise.

**Switching channels** (Carl 2026-12-17: "There's no easy way to change the
update channel of acp/dun"). The hosts window shows Release · Beta ·
Unstable on dun-acp's line and on each release dun's row, the one followed
marked; a switch says once what it means (Release: the newest signed
release; Beta: signed release candidates; Unstable: unsigned builds of dev
that passed CI; to a more stable channel the newest there installs even if
its version is lower), Cancel left, Switch right. `POST /updates/channel
{"id": "self" | <install id>, "channel"}`: for dun-acp, its `update.json`
records it (as `dun-acp update --channel` does) and its update timer runs,
when installed; for a release dun, its own `dun update --channel X --json`
(a dun older than `--channel` says to update it first; one from before
three channels gets its own words, "Channels"). The managed dun follows
dun-acp's and says so; it is not switched alone. Beta is built wherever a
release is; unstable for `UNSTABLE_TARGETS` only (linux/amd64,
darwin/arm64): where the unstable manifest has no build for the host's
platform, `/updates`' `noUnstable` says so ("no unstable build for
windows/amd64"), the desk shows Unstable disabled with it, and the route,
`dun update --channel unstable` and `dun-acp update --channel unstable`
refuse, recording nothing (`noBeta` likewise, should an rc lack one).

**No press waits for ever** (Carl 2026-12-17, on his Mac: dun-acp's own
switch restarted the gateway, and the dun's switch a few seconds later
"HUNG"). A press may restart the gateway (dun-acp's switch or update), so
an answer may never come, and the new process remembers no run it did not
end. The desk stops waiting for any `/updates` call after 45 s ("no answer
from the host: check again", the controls usable again); for 2 minutes
after a press it asks `/updates` every 1.5 s, so what the row shows is the
new gateway's; and a run that says running for longer than any run lasts
(the gateway gives one 15 minutes) is shown as "No answer from the host
about this update" with Check again, never as Updating… for ever.

**A dun installed again is seen at its new version** (Carl, 2026-12-11:
his v0.19.0 at `~/.local/bin`, reinstalled with install.sh, said v0.20.3
to `dun --version` while the desk still showed v0.19.0 with "update
available", until a Refresh). The rows come from the last detection,
cached by file; now each `/agents` and `/updates` stats each install's
file, and one whose size, modification time or inode differ from what was
probed (or whose symlink leads elsewhere, or that is gone) is probed again
once it is the same on two looks a second apart: its version, origin,
build and state follow. A stat per install per look, a probe only on a
change. One that is gone is no longer listed, not listed at its old
version. The hosts window's 15 s `/hosts` poll is such a look, and a new
detection moves `detected`, which asks `/updates` again. After the
gateway's own actions (the managed install, a `dun update` run, a release
install) it detects again at once; the update timer's Update automatically
runs in its own process and records its result in
`updates-settings.json`, whose change does the same.

**`dun update`** is dun's own updater, non-interactive: on a release build
it is the daily check's code without the day's wait (the manifest verified
with the key compiled in, replay and downgrade refused, the archive's
sha256 and size checked, renamed over its own file), then a running dund is
asked to move to it at its next quiet moment, as the TUI asks; `--json`
answers `{origin, current, latest, available, updated, to, path, dund, how,
note, error}`; any other build installs nothing and exits 3 with how it
updates. An explicit run: `/upgrade off` stops the daily check, not this.
dun-acp runs `<path> update --json`. A dun before v0.20.0 refuses the
word ("unknown command"), so for it dun-acp does what its daily check
would:

**A release dun from before `dun update`** (Carl, 2026-12-11), when the
gateway has a release to install from: its row says "Update"
(`action: "release-install"`), and the press, which is the consent (no
dialog), has dun-acp put the newest release's `dun` for this OS and arch
over it with the managed install's verified path (`update.Updater.
InstallNew`: the signed manifest checked with minisign, a replay or a
downgrade refused, the archive's sha256 and size): written beside the
file, synced, given the file's mode, the old one kept as `<name>.prev`
beside it (a hard link), renamed over it, the folder synced. Then a running
dund is asked to move to it at its next quiet moment, as `dun update` asks
(`internal/dundask`, which the TUI's check uses too), so running sessions
keep their build and new ones start on the new one. Refused, with the
reason as the press's answer: a path that is not a release build any more
(the file's build info is read again at the press), the managed dun's own
path, a folder the gateway's user cannot write ("dun-acp can't write
<path>"), a file another user owns. A symlink is followed and its target
replaced only when that is a regular file the user owns; the link stays.
Source builds, go installs and Homebrew's keep their instructions, never
touched. One install at a time (the managed dun's lock, which the timer
takes too). While it runs the row says "Updating…" (with the download's
percent); after, "Updated to v0.20.3 (the old one kept as dun.prev)." The
run goes to `update.log` and the install's last run, and detection runs
again.


**Update automatically** (Carl, 2026-12-11): a release dun only, off by
default, kept in `updates-settings.json` in the gateway's home by the
install's id (with its path, and its last run). The update timer (`dun-acp
update`, and `--watch`), after the managed dun, runs `dun update` for each
one that is on, still a release build at that path, whose `--version` is
older than the release's dun; for one from before `dun update`, the
release install above (only with the toggle on and `/upgrade off` not
set, as for the rest). Each run goes to `update.log`, and its result
to the setting, which the desk shows. With none on, the step fetches
nothing. dun's own `/upgrade off` (its config's `no_updates`) stops it too:
the toggle is an automatic update, which that setting refuses; the
Update button is a request and still runs.

**Running sessions.** No update stops one. A process keeps the file it
started; the managed dun keeps the previous version beside the new one; a
release dun's file is renamed over. A session pinned to the old version is
not started on the new one without asking (docs/dun-acp.md "Sessions
pinned to their install"): the desk says "This session started on dun
v0.20.0 · …, which was updated to v0.20.1. Continue it on v0.20.1?" with
Not now on the left and Continue on v0.20.1 on the right.

**A new desk.** When dun-acp itself updated and restarted, the desk it
serves changed: a desk connected to it notices the version in `/hosts`
change and its entry script with it, and says "dun-acp updated to v0.20.1
— reload to get the new desk." with Later and, on the right, Reload. The
hostless app's System dialog shows its own version against the newest
release (`/relay/info`'s `latest`, from the same check): "update available:
v0.20.1 (the operator's update timer installs it)".

**Testing.** The build tag `updatetest` (never set by `make dist`) takes
the release key and manifest URL from `DUN_ACP_TEST_RELEASE_KEY` and
`DUN_ACP_TEST_MANIFEST_URL` (plain http to 127.0.0.1 only), so a fake
release signed with a throwaway minisign key can be installed and updated
from; dun's `dun update` reads `DUN_TEST_RELEASE_KEY` and
`DUN_TEST_MANIFEST_URL` with the same tag (`internal/relswitch`).
`internal/update/updatetest` makes such releases for Go tests.
`internal/relay/install_test.go` runs install.sh against such a release
with minisign and with openssl alone.

**The hz box**, once (Carl's go; it replaces the hand-built binary):

1. install the published release's `dun-acp` for linux_amd64 into
   `~/.local/bin` by hand (install.sh pairs a host; the hostless box is
   none): download `dun-manifest.json`, its `.minisig` and
   `dun-acp_linux_amd64.tar.gz`, `minisign -Vm dun-manifest.json -p
   release/minisign.pub`, compare `sha256sum` with the manifest's
   `dun-acp` entry, extract `dun-acp`;
2. `dun-acp service install --update-timer -- serve --hostless --addr
   192.168.1.160:7490 --public-url https://<its address>
   --metrics-token-file …` (the flags it runs with now; `--unit` if its
   unit has another name), which replaces the unit's `ExecStart`;
3. from then on, each published release is on hz within the hour:
   `systemctl --user list-timers dun-acp-update.timer`,
   `journalctl --user -u dun-acp-update`, and the app's System dialog say
   which.

### app.dun on hz (as built, 2026-12-11)

app.dun.iodesystems.com is the hostless app and relay on the hz box
(192.168.1.160:7490), running the signed release and updating itself:

- `dun-app.service` runs `/opt/dun-app/dun-acp serve --hostless …` as the
  system user `dun-app` (no groups; hardened: ProtectSystem=strict,
  ProtectHome, its state in /var/lib/dun-app/state, 700).
- `/opt/dun-app` and the binary belong to `dun-app-upd`, a system user that
  only the updater runs as: the relay can run its binary but not replace it.
- `dun-app-update.timer` (hourly, randomized 5 min) runs `dun-acp update
  --restart none` as `dun-app-upd`: the manifest's minisign signature
  checked with the key compiled into the running release, replays and older
  versions refused, the archive's sha256 and size checked, renamed over the
  binary with the old one kept as `dun-acp.prev`.
- `dun-app-restart.path` restarts `dun-app` when the binary changes.

**Operator step (pending, the slot's per-address limit):** add `option
forwardfor` to hz's HAProxy backend and `--trust-proxy 127.0.0.1` to
`dun-app.service`'s `serve` line (the proxy's address as the relay sees
it: 127.0.0.1 only if HAProxy dials it over loopback; it dials
192.168.1.160 above, so confirm the address it connects from). Until then
every waiter on app.dun counts as the proxy's one address.

So a published release reaches app.dun within the hour, with no deploy; a
hand-deployed development build would be replaced by the next release, so a
fix that cannot wait goes through `hotfix`, which pauses the timer.

`tools/hz/run.sh` runs the box-side steps (`tools/hz/app-dun.sh`) from a dev
machine: `status` (no sudo), and `pause`, `resume`, `rollback` (swap
`dun-acp.prev` back in and pause updates), `hotfix FILE` (pause updates, put
FILE in). Each of those asks for Carl's sysadmin TOTP code for sudo on the
box and clears sudo after. hz's own configuration (its service entry, DNS,
public exposure) is the hz CLI's, with an hz-admin TOTP code; the hz admin
token is never handed to a session.

### Channels

Three update channels (Carl 2026-12-17, docs/decisions.md "Three
channels: unstable, beta, release"), one per step of the branch model
(dev → vX.Y.x rc tags → final tags):

| channel | what | signed | platforms | manifest |
| --- | --- | --- | --- | --- |
| release | the newest final tag (releases/latest) | yes | every release platform | `releases/latest/download/dun-manifest.json` (`release.ManifestURL`) |
| beta | the newest rc tag, or the newest final when it is newer than every rc | yes, as a release | every release platform | `releases/download/beta-channel/dun-manifest.json` (`release.RCManifestURL`) |
| unstable | every dev that passes its smoke and changes a shipped file (ci.yml, tools/unstable-changed.sh) | no | `UNSTABLE_TARGETS` (linux/amd64, darwin/arm64) | `releases/download/unstable/dun-unstable-manifest.json` (`release.UnstableManifestURL`) |

(all under https://github.com/IodeSystems/dun/). A dev build is the newest
tag plus a dev suffix, so it sorts above the tag it was built after and
below the next (semver: `v0.27.0-rc.1 < v0.27.0-rc.1.dev.9.g… <
v0.27.0-rc.2 < v0.27.0 < v0.27.1-dev.10.g… < v0.27.1-rc.1`). Until
2026-12-17 "beta" named the dev builds; they are the unstable channel
now, and beta is the rcs.

The client is `internal/update/channels.go`. The channel followed is
`update.json`'s `"channel"` when set, else the build's own
(`update.BuildChannel`) by its release name (docs/notes/build-once-promote.md):
a dev build (`-dev.N`, `-rc.N.dev.M`) follows unstable, an rc build
(`-rc.N` alone) beta, anything else release; a final that ships an rc's
bytes is a final. `dun-acp update --channel
release|beta|unstable` and `dun update --channel …` record it and update
now; the timer's plain `dun-acp update` and `--watch` follow it from then
on (`--watch` reads it again each round). With `--check` they only look.
A switch is refused, and nothing recorded, when the channel's newest has
no build for this platform ("no unstable build for linux/arm64") or
does not verify.

**No downgrade within a channel.** Versions here are release names; a
manifest whose artifact is this very build renames it (the install
record) and downloads nothing, and an artifact that is neither the
release nor an rc of it is refused. A build the channel does not publish
is replaced by the channel's newest whatever its version
(`update.Publishes`): an rc or a dev build on release installs the newest
final, a dev build on beta the newest rc or final, an rc or a release on
unstable the newest dev build. That is what a switch asks for; beta →
release installs the newest final even when it is older than the rc, as
unstable → release did before. Each channel keeps its own replay record in
`update.json` (`version`/`published` for release, `rc_version`/
`rc_published` for beta, `unstable_version`/`unstable_published`), so no
channel raises another's floor.

**release** is unchanged ("Updating" above). Its client also refuses a
manifest at its URL whose version is an rc's or a dev build's, signed or
not (releases/latest never names one).

**beta.** `make release VERSION=vX.Y.Z-rc.N` (tools/sign-release.sh)
publishes the rc as a prerelease, never latest, as before; and when the
release it publishes is the newest of every rc and final tag (an rc newer
than every release, or a final newer than every rc), it also uploads the
signed `dun-manifest.json` and its `.minisig` to the rolling prerelease
tagged `beta-channel` (made the first time, never latest). The archives
stay in that release's own folder; the manifest names them by URL, sha256
and size. So the beta never lags the release and never goes back: an rc
of an older line (v0.25.2-rc.1 after v0.26.0-rc.2) leaves it where it is.
The tag is `beta-channel`, not `beta`: `beta` is the old dev builds'
rolling tag, which v0.26 clients still read (below). A beta client
verifies the manifest exactly as a release's: minisign with the key
compiled in (and a key_next endorsed before), the trusted comment `dun
<version> manifest`, the product, sha256 and size. tools/sign-release-test.sh
checks the upload rule with a fake gh.

**A promoted final** (docs/notes/build-once-promote.md "Promotion"): a
final tagged on an rc built since increment 1 ships that rc's bytes. Its
manifest names the final at the top and the rc's build tag and commit in
each artifact; its archives are copies in the final's own folder.
`make release` of the final is the one step that publishes it on release
(latest) and on beta (beta-channel, the same signed manifest, the final
being newer than every rc); no other job writes beta-channel. On either
channel the rc's own build takes it as a rename (the install record),
nothing downloaded; any older build installs the rc's bytes. Between the
publish and the beta-channel upload, a host renamed the final still meets
beta-channel's rc manifest: the replay floor for a manifest whose artifact
is this very build is the build tag, not the release name, so it is not
refused as a replay.

**unstable.** ci.yml's `unstable` job runs after `test` (on a push to dev,
the smoke: docs/decisions.md "Three test tiers: smoke, CI, nightly") on a push to dev
only (the self-hosted runner; its guard admits only a push of
IodeSystems/dun, and the job's `if` says refs/heads/dev, so no pull
request's code reaches it). It:

1. names the build `tools/unstable-version.sh RUN SHA`: the newest tag
   plus a dev suffix (Carl 2026-12-17), the newest tag being the highest
   by semver among origin's `vX.Y.Z` and `vX.Y.Z-rc.N` tags (`beta`,
   `unstable`, `beta-channel` and other names are not versions):
   - after an rc, the rc plus `.dev.RUN.g<sha7>`: `v0.26.0-rc.2.dev.512.g1a2b3c4`
     (rc.2 < rc.2.dev.512 < rc.3 < v0.26.0: more identifiers sort above
     their prefix, numbers compare as numbers);
   - after a final, the next patch's `-dev.RUN.g<sha7>`:
     `v0.26.1-dev.512.g1a2b3c4` after v0.26.0 (a final takes no suffix:
     `v0.26.0-dev…` sorts below it);
   - on a release branch just cut above every tag (vX.Y.x with no rc
     yet), `vX.Y.0-dev.RUN.g<sha7>`: above every tag, below its own rc.1.
   RUN comes before `g<sha>`, so between two builds after the same tag the
   run number decides (dev.9 < dev.10); it only grows. Then
   `tools/unstable-version-check.sh` fails the job unless the version
   sorts above every release tag (tools/unstable-version-test.sh tests
   both). Moving to unstable from beta or release is a channel move (it
   installs whatever the version); a dev build is never below the tag it
   was built after, so beta → unstable is never a step back in version;
2. builds `make dist-unstable UNSTABLE_VERSION=… UNSTABLE_COMMIT=…`: the
   release builds' recipe for `UNSTABLE_TARGETS`, the desk and the web app
   embedded, `-tags release`, stamped `main.version=<version>
   main.channel=unstable`, and `tools/mkmanifest -channel unstable -commit
   SHA`'s `dun-unstable-manifest.json`: the same schema as
   `dun-manifest.json` plus `"channel": "unstable"` and `"commit"`, and no
   `key_next`;
3. adds GitHub build provenance to each archive (`actions/attest`:
   Sigstore through the job's OIDC token), which `gh attestation verify
   <archive> -R IodeSystems/dun` checks;
4. publishes them (`tools/publish-unstable.sh`): the tag `unstable` is
   moved to the commit, the prerelease "dun unstable (rolling: dev)" stays
   a prerelease and never latest, the archives are replaced and the
   manifest goes last; assets the run did not make are deleted.

The job's permissions: `contents: write`, `id-token: write`,
`attestations: write`. No key is in CI; nothing is signed. Why unsigned is
acceptable: docs/decisions.md, "Green main goes to staging, unsigned". The
client fetches only the compiled-in URL (TLS to GitHub; the updatetest
build reads `DUN_ACP_TEST_UNSTABLE_MANIFEST_URL`, and
`DUN_ACP_TEST_RC_MANIFEST_URL` for beta), with no signature, and takes the
manifest only if it says `"channel": "unstable"`, is dun's, carries dev
versions and a publication time, and names its dun and dun-acp archives
beside itself. A manifest at the release URL that says a channel other
than release is refused even if signed.

**From two channels to three (one release).** The v0.26 builds know
"beta" as the dev builds: `dun-beta-manifest.json` on the tag `beta`,
`vX.Y.Z-beta.N` versions, `"channel": "beta"`. So that none of them is
stranded, CI publishes each dev build there too (tools/publish-unstable.sh,
checked by tools/publish-unstable-test.sh): the same archives, uploaded
to the tag `beta`, and `dun-beta-manifest.json` naming them there (same
sha256 and size), with the run's version said `vX.Y.Z-beta.N.g<sha>`,
since an old client takes only a beta manifest with beta versions (a
pre-release that begins `beta`): `vX.Y.Z-dev.N.g…` and
`vX.Y.Z-rc.M.dev.N.g…` both become `vX.Y.Z-beta.N.g…` of the same X.Y.Z.
An old install updates to it; the binary it gets is the new one
(`-dev.N` or `-rc.M.dev.N`, above every `-beta.N` of its X.Y.Z), which
follows the unstable tag from then on. v0.26.0-rc.1, the one rc from
before three channels, follows release by its build (it reads the old
tag only if switched to its "beta"); on that "beta" it cannot take these:
every `-beta.N` of v0.26.0 is below rc.1 and its update refuses a
downgrade, and one of v0.26.1 would be recorded as its `beta_version`,
which the new code takes as its unstable replay floor and which would
then refuse every v0.26.0-rc.N.dev build until v0.26.1. An rc.1 install
moves on by its release channel (to v0.26.0) and switches from there, or
by a fresh install of an unstable build. TODO: drop the old tag's publishing, the
`from_old_beta` reading below and the old tag itself after v0.27.0 has
been out a while. For that while:

- an `update.json` "channel": "beta" without `"channels": 3` beside it
  was written before three channels and means unstable; its owner's first
  read (`update.ChannelOf`) rewrites it "unstable" (and `beta_version`
  becomes `unstable_version`). dun-acp reads a release dun's update.json
  without rewriting it (`update.ReadChannel`): that dun may be older;
- such a home is marked `"from_old_beta": true` until a channel is chosen
  (`update.SetChannel`), and `dun-acp update --channel beta` run by a unit
  on it (no terminal; the staging units' old `--channel beta --restart
  systemd`) follows unstable, not the release candidates: units written
  then keep working as they are. Typed in a terminal it is the rcs;
- a `-beta.N` version is an unstable build's (below every `-dev.N` and
  `-rc.M.dev.N` of the same X.Y.Z: "beta" < "dev" < "rc");
- when the unstable manifest is not there (404), the old one is read
  instead, as an unstable manifest only;
- dun-acp switching a dun from before three channels (a release before
  `ThreeChannelsSince`, v0.27.0, or a `-beta.N` build) says unstable as
  that dun's `--channel beta`, refuses beta ("predates the beta channel of
  release candidates: update it, then switch"), and reads its rc builds
  as following release.

A v0.26 gateway driving a dun built after three channels says beta for
the dev builds; it updates itself to the new build first, which says
unstable.

**The managed dun follows the gateway's channel** (`update.json` in its
home, else `update.BuildChannel` of the gateway's version): `agents
install dun` and the timer install that channel's dun. Release duns the
person installed (Update automatically, release-install) are compared
with the release for Update automatically; their own `dun update` follows
their channel.

**What the desk shows.** An unstable build's version reads as such and
its commit ("dun-acp unstable v0.20.4-dev.512 · 1a2b3c4", "dun-acp
unstable v0.26.0-rc.2.dev.512 · 1a2b3c4") in the hosts
window, the System dialog and the path dialog, and `/updates`' self line
adds its channel. The release check (update.Checker, `/relay/info`'s
`latest`) stays on signed releases; each row compares with its channel's
newest ("What the desk is told").

**Staging.** tools/hz/staging/README.md: beta.dun (the box keeps its
name) follows the unstable channel: the `dun-beta` user, its user units
(`dun-beta-app` on 192.168.1.160:7491 with its own state and operator key;
`dun-beta-host` paired to the beta relay only, its projects in
`/home/dun-beta/projects`), the update timers on channel unstable every 10
min, the first install from the unstable manifest, and the route for
beta.dun. Nothing there touches app.dun's user, port, state or key. The
beta relay's `/install.sh` installs the newest release.

## When a host is down (Carl 2026-12-11)

Carl: "my host exists but is disabled, and I cannot get to the invite",
"not being able to remove a host, or a dead host", "Or fix a dead host".
The desk says why a host is down and how to fix it, wherever the host is
shown: its row in the side bar, the Hosts window, its Details (from the
row, the Hosts window, the System dialog's member list, or the palette:
"Host <name>: details"). One derivation (desk/src/relay/status.ts) is
used everywhere, from what the app, the relay and the host know:

| Cause | What it says | Fixes |
|---|---|---|
| not admitted (the relay's admission, or the tunnel's 4403) | Not admitted (a host reached directly, on this machine, still works: a note) | Redeem an invite (on the row) |
| the admission check failed, invite-only relay | the error | Redeem an invite, Try again |
| revoked by the operator | Removed from this relay | Forget (the System dialog; the side bar's "Removed from this relay: forget it" opens it) |
| removed (4410, or /relay/seen) | Removed from the system | Try again (sync), Remove |
| offline (4404) | Offline: last seen N ago | the restart line, Try again, Pair it again, Remove |
| refused (the handshake closed before it finished) | Refuses this device: its list differs | Pair it again, Try again, Remove |
| too old (its version is below this app's floor) | Its dun-acp is too old for this app | the update line |
| the relay unreachable | The relay does not answer | Try again |
| on, but the direct path failed or the host is old | connected, with a note | the update line |

Gateway mode (hosts.json): unreachable (the restart line, Try again
past the probe cache with `/hosts?fresh=1`, Remove from hosts.json), and
its token refused (how to fix the token).

- **The way in is never hidden.** A failed admission check is kept
  (`admissionError`) and shown: the System dialog says the relay did not
  answer, with Ask again and Redeem an invite; the side bar shows "Relay
  check failed: redeem an invite?"; the palette has "Redeem an invite"
  and "System…"; a not-admitted host's row says "Not admitted — Redeem
  an invite". Redeeming says itself whether an invite was needed.
- **Last seen** comes from the relay (`POST /relay/seen`: per mailbox,
  online, since, last seen, removed; signed and scoped to the system's
  members on an invite-only relay, open otherwise; in memory, so a relay
  restart says "not seen since the relay started") and from this browser
  (the last time it reached the host, in localStorage).
- **The lines to run** carry Copy: `systemctl --user restart dun-acp` or
  `launchctl kickstart -k gui/$(id -u)/com.iodesystems.dun-acp`, by the
  host's OS (from `/_paths` or `/hosts`; both when unknown); `dun-acp
  update`; and to pair again, `dun-acp pair <code> --relay <url>` or the
  install line with `--pair`. A re-paired host joins as a new member; the
  dialog then offers removing the old entry.
- **Try again** bypasses the tunnel's backoff (`retryNow`) and, in gateway
  mode, the probe cache.

## Removing a host or a device (Carl 2026-12-11)

A removal is an entry in the system's list: `op: remove` with the
member's kind, key, dh and name, signed by this device (`nextEntry`),
sent with the authenticator's code to one host that is on, which checks
the code (TOTP, each code once), applies the entry and attests it, as for
an add. The app then syncs the new list to the system's other hosts that
are on (`/_sys/sync`); each closes the removed member's sessions
(`tunnel.Server.Allow` is the list).

- **A dead host can be removed**: the host asked is another than the one
  removed (the removed one only when it is the only one on). If no host
  is on, nothing can check the code: the app says so (bring one back, or
  restart the host and then remove it).
- **The relay is told**: `POST /relay/drop` (a signed statement by a
  device of the system: `dun-relay-drop-v1\n`, system, by, at, the
  members' mailbox ids). An invite-only relay removes them from the
  system's members, remembers them as removed, closes the host's link
  with 4410, and refuses its claims and the devices' dials with 4410 from
  then on; a later vouch (pairing it again) clears it. An open relay
  keeps no systems: it answers `{open: true}`, and the app gives the
  removed host the new list when the relay next says it is on.
- **The host leaves**: its list says it was removed (or the relay said
  4410), so it stops dialing, logs why once, and asks again hourly, not
  every 30 s. `dun-acp system` shows the removal (by whom, when) and the
  line to pair again. A host that removes itself answers first, then
  closes its sessions and link. When a host's link ends, the relay first
  writes each device the frames the host sent before it (the answer, the
  session's close), then drops the device's connection.
- **Leave this system** (this device removes itself): the hosts refuse
  it from then on and the app forgets the system. A system keeps at
  least one device.
- The confirmation is Cancel on the left, Remove on the right, with the
  code; in the System dialog's member list, a host's Details and row.

## As built (phase 1)

Built 2026-12-11 on the branch `worktree-agent-a087ef496845460e0`. Its
scope is the hostless mode, the system, the tunnel, pairing, adding a
host or a device, and the app's first visit. Not built: the local-first
paths (the same machine came next: "As built (direct: loopback)"),
readdressing, limits, standing, gates, several systems per app,
OPAQUE, approve-on-another-device, host-provided MCP, and removing the
old host system. `hosts.json`, `/h/<host>/` between gateways, the token
and OIDC all still work as before.

### Where it is

| Part | Go | Browser |
| --- | --- | --- |
| System list, TOTP | `internal/acpsys` | `desk/src/relay/system.ts`, `flows.ts` |
| Noise tunnel, session, streams | `internal/tunnel` | `noise.ts`, `session.ts`, `tunnel.ts` |
| Relay (mailboxes, pairing rendezvous, `/install.sh`, `/healthz`, `/metrics`; invites, admission: "Invite-only relays") | `internal/relay` | `admit.ts` |
| Pairing (codes, CPace, channel) | `internal/pairing` | `cpace.ts`, `pair.ts` |
| Host side: link to the relay, proxy to the gateway, `/_sys/*` | `internal/hostlink` | — |
| The app (keys in IndexedDB, a tunnel per host, `/h/<host>/` through it) | — | `app.ts`, `ui.tsx`, `desk/src/net.ts` |
| Commands | `dun-acp serve --hostless`, `serve --relay`, `pair`, `system` | |

Libraries:

| Library | Version | Used for |
| --- | --- | --- |
| github.com/iodesystems/agentkit/securelink | (agentkit) | Go: Noise_IK_25519_AESGCM_SHA256, the session and its resume, on the standard library |
| github.com/flynn/noise | v1.1.0 | Go tests only: made `vectors.json`; the cross-test against securelink |
| filippo.io/cpace | v0.0.0-20210101143347-24d601e2e469 | Go: CPace |
| github.com/gtank/ristretto255 | v0.1.2 | Go: the group under CPace |
| github.com/gorilla/websocket | v1.5.3 | Go: WebSockets |
| Go standard library | — | Ed25519, X25519, AES-GCM, HKDF, HMAC-SHA1 for TOTP |
| WebCrypto | — | the browser's Ed25519, X25519, AES-GCM, HKDF, HMAC, SHA-256 |
| @noble/curves | 2.5.0 | the browser's ristretto255 hash-to-group for CPace, and the Ed25519/X25519 fallback |
| uqr | 0.1.3 | the TOTP QR |

The browser's Noise initiator is written in this repo
(`desk/src/relay/noise.ts`) over WebCrypto, following the Noise
specification rev 34. It was not taken from a library.

### The wire

- **Relay.**
  - A host opens `/relay/host`. It gets a 32-byte nonce, then signs
    `"dun-relay-claim-v1\n" + nonce` with its Ed25519 key.
  - Its mailbox is `hex(sha256("dun-mailbox-v1\n" + pub)[:16])`.
  - Frames between host and relay are `[op u8][chan u32][payload]`, with
    ops open, data and close.
  - A device opens `/relay/dev/<mailbox>`. Code 4404 means the host is
    offline.
  - Frames are at most 65535 bytes. The relay forwards them unread and
    logs only connections and byte counts.
- **Tunnel.**
  - The handshake is `Noise_IK_25519_AESGCM_SHA256` with the prologue
    `dun-tunnel-v1`. The device's static key is its X25519 key from the
    system list, and the host's comes from the list too.
  - The handshake payloads carry `{v, session, recv}` so a session can
    resume.
  - Both sides rekey every 65536 messages.
- **Session.**
  - Frames are `[type u8][seq u64][ack u64][payload]`.
  - The receiver acks after 16 frames or 50 ms.
  - The sender keeps unacked frames, up to 16 MiB, and resends them on
    the next connection. A gap or duplicate is a protocol error.
  - A host keeps a detached session for 15 min (`tunnel.DefaultLinger`;
    2 min until 2026-12-15, shorter than a phone's installed app is
    usually put away, so its every return reconnected and reloaded each
    open session). Only the same device static key may resume it,
    compared in constant time.
  - **The page coming back** (the desk's `visibilitychange`, after 15 s
    hidden): a frozen page's transport may be dead though it says open,
    found out only by a timeout. The desk lets go of it at once and
    redials on the relay (the direct address may be another network's
    now), the session resuming there with its streams; once open, the
    shorter paths are tried at once rather than at the next 30 s probe.
- **Streams.**
  - Inside a session, `[op u8][stream u32][flags u8][body]`, with ops
    open, head, data, end and close.
  - Each stream is an HTTP request or a WebSocket to the host's own
    gateway: the device's `/h/<host>/route` becomes the host's `/route`.
  - A WebSocket message may be split into fragments and is reassembled
    up to 32 MiB.
  - A session carries at most 512 streams.
- **System entries.**
  - Each entry is signed by a device of the system. The signature covers
    `"dun-system-entry-v1\n"` followed by length-prefixed fields.
  - The fields are: system, seq, prev, op, kind, key, dh, name, sysname,
    at, by.
  - Each entry after the first is also attested by a host that applied
    it, with a signature over `"dun-system-attest-v1\n" + hash`.
- **TOTP.**
  - RFC 6238 with SHA-1, 6 digits and a 30 s step, allowing ±1 step.
  - A host refuses a step at or below the last one it accepted.
  - The secret is 20 bytes. Hosts keep it in `system.json`, mode 0600.
- **Pairing.**
  - A code is `N-word-word-word`, with words from a 256-word list.
  - The relay's nameplates (`/relay/pair`) are single use and expire in
    5 min.
  - The two sides run CPace over ristretto255 with the normalized code
    as the password and `dun-pair-v1 nameplate N` in the context.
  - Two AES-256-GCM keys come from the CPace key by HKDF, one per
    direction. Nonces are counters.
  - A first message that fails to decrypt means a wrong code, and both
    sides stop. The relay is told nothing, and the code is already spent.

Shared vectors (`desk/src/relay/vectors.json`, made by
`go test ./internal/pairing -update`) check the browser's code against
Go. They cover entry signing, TOTP, mailbox ids, the CPace mirror and a
full Noise handshake with fixed ephemerals.
`desk/src/relay/interop.test.ts` runs live: the browser code pairs with
a Go host through a Go relay, opens a tunnel, makes HTTP and WebSocket
calls, and resumes after a drop.

### Threat model

**The relay operator can:**

- See which mailboxes talk, from which IP addresses, when, and how much.
  Mailbox ids are stable per host. Nameplate numbers show when a pairing
  happens.
- Drop, delay or cut connections, which is denial of service. A
  reordered, replayed, altered or injected frame fails AEAD or the
  sequence check, and the tunnel closes.
- Make one online guess per pairing code by joining as the other side.
  A wrong guess kills the code, and the issuing desk says "someone tried
  a wrong code". A guess succeeds 1 in 16.7 million times.
- **Serve a different desk.** The hostless mode serves the desk's
  JavaScript, so an operator who changes it gets whatever the page can
  reach: tunnel plaintext, and signing with the device key (not
  exporting it, since the key is non-extractable). This is the trust the
  design names ("Where the desk's code comes from"). The self-check
  against a signed manifest is not built. Mitigations: self-host, or use
  a host's own desk.
- Hand a host's claim challenge to another relay. The claim does not
  name the relay, so that relay could route the host's mailbox. What
  passes is still ciphertext.

**The relay operator cannot:**

- Read or change tunnel content: Noise IK, with the host's static key
  pinned from the signed system list.
- Pose as a host to a device: it lacks the host's X25519 key.
- Pose as a device to a host: the host accepts only static keys on its
  verified list.
- Add or remove a member. A change needs a device's Ed25519 signature,
  and every host checks a fresh TOTP code before applying it.
- Replay a TOTP code: the used step is remembered on each host.
- Learn the TOTP secret. It crosses the relay only inside the CPace
  channel or a tunnel.
- Learn a pairing code by watching: CPace leaks nothing to test offline.

**Other parties:**

- **A stolen, unlocked device** holds a device key. It can reach every
  host. It cannot change the list without the authenticator. Removing a
  device is in the Go code and closes its open sessions, but the app has
  no button for it yet (phase 2).
- **A compromised host** has the TOTP secret and the list. It can serve
  its own sessions as it likes. It cannot add members without a device
  signature.

**Hardening in place:**

- Constant-time comparison for keys, session resume, TOTP codes and the
  metrics token.
- Noise nonces are counters and are rekeyed before they wrap. Pairing
  nonces are per-direction counters.
- Frame and message size caps: relay frames 65535, session data
  just under 64 KiB, unacked 16 MiB, WebSocket messages 32 MiB, 512 streams.
- Handshake and claim deadlines.
- Every protocol error closes the tunnel, the pairing channel or the
  relay link.
- Relay logs name no content. The end-to-end run checks this, and the
  hostlink test also checks raw frames for plaintext.
- The direct paths carry the same tunnel: loopback ("As built (direct:
  loopback)") and WebRTC, where DTLS is only the carrier, the data
  channel is bound to the device that asked for it, and the signalling
  travels inside the tunnel ("As built (direct: WebRTC)", its "Threat
  model").

**Not achieved in phase 1:**

- Key zeroing is best effort. Go zeroes the keys and secrets it holds
  where it can, but securelink keeps its cipher state internally. The
  browser relies on non-extractable CryptoKeys. Where WebCrypto lacks
  Ed25519 or X25519 it falls back to @noble/curves with raw keys, and
  the app says so.
- There is no traffic padding, so sizes and timing are visible.
- The device holds the TOTP secret for a while. From creating a system
  until its first host joins, it keeps the secret in IndexedDB
  (`totpPending`). When a later host joins, the secret passes from an
  existing host through the device to the new host, over the pairing
  channel. It is zeroed after use.
- (Done 2026-12-11, "Updating": `install.sh` checks the manifest's
  minisign signature, with minisign or openssl, before the archive's
  sha256 and size against it.)
- Phase 2 items: TOTP reset, device removal in the app, and the desk's
  self-check against the signed manifest.

### Deviations from the design above

1. **install.sh's home and the release**:
   - `install.sh` is embedded in the binary (`internal/relay/install.sh`)
     and served by the relay at `/install.sh`, so it always matches the
     relay serving it. It does not live in `site/`.
   - Since 2026-12-11 releases ship `dun-acp_<os>_<arch>.tar.gz` and
     list it in `dun-manifest.json` ("Updating"); before, only `--binary`
     installed.
2. **The CPace variant** is filippo.io/cpace, which is "loosely based on
   draft-haase-cpace-01" and is not the current CFRG draft. The browser
   mirrors it byte for byte, which the shared vectors check.
3. **Adding a device needs a host first.** Hosts are what check the TOTP
   code, so a system with no host cannot add a device. The app says so.
4. **The TOTP secret's path** to a later host goes through the device
   (above). The design kept it "by hosts" only.
5. **The relay claim** does not bind the relay's URL (above).
6. **The hostless desk's layouts** are kept in the browser
   (localStorage), not on a host. The design leaves this open.
7. **Host to host** through the relay (`/h/<host>/` between hosts of a
   system) is not built. The app reaches each host itself.

### Phase 2

- (Done 2026-12-11, "Removing a host or a device", "When a host is
  down": removal in the app, the member list, last seen per host.)
- TOTP reset (`dun-acp system totp reset`, and the two-device reset).
- (Done 2026-12-11, "Updating": release archives for dun-acp in the
  manifest, `dun-acp update` and its timer, and a minisign check in
  install.sh.)
- The desk's self-check against the signed release manifest.
- Bind the relay URL into the host's claim.
- Hand the TOTP secret from host to host directly, sealed to the new
  host's key, so the device never holds it.
- Host to host over the relay. Local-first paths: the same machine is
  built ("As built (direct: loopback)"); the same network (WebRTC) and
  readdress notices are not.
- Relay limits, standing and the other gates (the invite gate is built: "Invite-only relays"). Fuller metrics per the design.
- Several systems per app.
- Approve on another device. OPAQUE.
- Removing the old host system.
- The hz deployment, per "Self-hosting" and "Updating" (its one-time
  setup; then each release reaches it by itself).

## As built (direct: loopback)

Built 2026-12-11, after Carl's report that Chrome on his Mac showed the
Mac's own host as "relayed": every frame went to hz and back. This is
the first of "The shortest path"'s three paths, the same machine. The
second, WebRTC, came next ("As built (direct: WebRTC)"); readdress
notices are not built (a device renegotiates on a network change
instead).

### The host

- `serve`, when it dials a relay, also listens on loopback: 127.0.0.1
  and ::1 on one port. `--direct-port N` picks the port: 0 (the
  default) takes any free one, and -1 turns the direct path off. If the
  port is taken, the host logs it and runs relay-only. The log line is
  "the direct path for this machine's browsers on 127.0.0.1 and ::1,
  port N".
- It serves one path, `/tunnel/<nonce>`. The nonce is 16 random bytes
  (base64url), new for each run of the host. A WebSocket there carries
  the same binary Noise messages as through the relay: the same
  `Noise_IK` handshake and the same hello and welcome. It goes into the
  same `tunnel.Server`, so a session resumes on either path.
- **Members only.** Coming from loopback earns nothing. Only a device
  key on the system's list gets past the handshake, and another process
  on 127.0.0.1 cannot pose as the host because it lacks the host's
  static key.
- Before the handshake it checks:
  - The Host header must be a loopback address or `localhost`, which
    stops a page that rebinds its own name to 127.0.0.1 (403).
  - The Origin, when present, must be one of the app's origins (403
    otherwise):
    - the origin of the relay URL the host dials;
    - the public URL that relay reports at `/relay/info`, which the host
      asks for each time it connects (for when it dials a LAN address or
      a proxy);
    - any `--origin`.

    A client with no Origin is not a page (a tool, a test), and goes on
    to the handshake.
  - A wrong nonce, such as an address from an earlier run, gets 404.
  - A request that is not a WebSocket upgrade gets 426.
  - At most 32 handshakes run at once (503).
- **Preflight.** An `OPTIONS` request from an allowed origin gets 204,
  with:
  - `Access-Control-Allow-Origin: <origin>`;
  - `Access-Control-Allow-Methods: GET`;
  - the requested headers echoed;
  - `Access-Control-Allow-Private-Network: true` when it is asked for;
  - `Access-Control-Max-Age: 600`;
  - `Vary: Origin, Access-Control-Request-Private-Network`.

  Any other origin gets 403. Chrome 159 sends no such preflight for a
  WebSocket (below). Answering costs nothing and serves an older Chrome.
- **The announcement** is `/_sys/paths` inside the tunnel:
  `{"v":1,"loopback":{"port":N,"nonce":"…","hosts":["127.0.0.1","::1"]},"version":"…","release":true|false}`.
  The relay never sees the port or the nonce in plaintext.
  `TestDirectAnnouncedInsideTheTunnel` checks the raw relayed frames and
  the relay's log for them.

### The app

- **Learning the address.** Each time a host's tunnel opens, the app
  asks `/_sys/paths` and keeps the address in localStorage
  (`dun-acp.hostless.direct.<mailbox>`). A host that restarts gets a new
  port and nonce, and the app learns them the next time it connects
  through the relay. A host's version and release in the connection
  dialog come from the same answer.
- **When it tries.** Only when the browser allows it without asking the
  person (below):
  - On connecting, it tries direct first, with a 2.5 s bound, and the
    relay after.
  - While relayed, it probes after learning an address and every 30 s.
    For a host that never answers, such as one on another machine, it
    backs off from 15 s, doubling up to 10 min.
  - It also probes when the page is shown again, on `online`, when the
    permission turns to granted, and on "Try direct again".
- **A move** is a new WebSocket and a handshake that resumes the session
  (phase 1's machinery). The host attaches the new transport and closes
  the old one, each side resends what the other has not acknowledged,
  and nothing inside ends: agents' ACP connections, terminals and
  requests carry on. If the attempt fails, the relay path stays. If the
  host had already let go of the relay transport for it, the app redials
  the relay at once.
- **Falling back.** When the direct WebSocket drops, the tunnel
  reconnects: direct first (refused at once when the listener is gone),
  then the relay. The relay's WebSocket is not kept open beside the
  direct one, because redialing it is one round trip and keeping it
  would cost the relay a channel per device.
- **The same machine is proven only by the handshake.** The address
  comes from the host inside the tunnel, and whatever answers on it must
  complete `Noise_IK` with the host's static key from the signed list.
- **"Always use the relay"** for a host is kept in
  `dun-acp.hostless.prefer.<mailbox>`. It moves a direct session to the
  relay at once, and back when unticked.
- **What the person sees**:
  - **The label.** Beside each host, in the side bar (and so the
    phone's drawer), the Hosts window and the System dialog, a small
    button says **local** (loopback; it said "direct" until WebRTC came,
    which took that word), **direct** (WebRTC) or **relayed**. On a relayed host its tooltip
    says why it is not direct: "you chose the relay", "the browser
    blocked local network access for this app", "the browser needs your
    permission to reach this machine", "the host did not answer on this
    machine", or "the host offers no direct path".
  - **The connection dialog** opens from a click on the label. It says,
    in plain words, what the current path means:
    - relayed: "End-to-end encrypted through <relay>; the relay sees
      only sizes and timing";
    - direct: "Straight to this host on this machine, no relay".
  - The dialog lists each path with its state:
    - **This machine**: the loopback address, and connected (with the
      handshake time), trying, not tried yet, failed and why, blocked
      (with how to allow it), the browser asks first, off (relay
      preferred) or none;
    - **Relay**: the URL, and connected (with the handshake time),
      standing by, or why not;
    - **Direct (WebRTC)**: "As built (direct: WebRTC)".
  - Below them are the host's release and "Always use the relay for
    this host". Close is on the left and "Try direct again" on the right.

### What Chrome does (Chrome 159, checked 2026-12-11)

Chrome's Local Network Access replaced Private Network Access
preflights. A page in the public address space (app.dun…) that opens a
connection to loopback needs the site's **loopback-network** permission;
a LAN address needs "local-network". WebSockets are covered.

| `navigator.permissions.query({name: "loopback-network"})` | What happens to `ws://127.0.0.1:…` |
| --- | --- |
| `prompt` (a new site) | The attempt shows Chrome's permission prompt for the site to reach apps and services on this device. Headless Chrome cannot show it and denies. |
| `granted` (Allow, remembered per site) | It connects and sends the page's Origin. |
| `denied` (Block) | It fails within milliseconds: the page sees close code 1006, the console `net::ERR_BLOCKED_BY_LOCAL_NETWORK_ACCESS_CHECKS`, and nothing reaches the port. |

- No preflight is sent.
- `ws://` to a loopback literal from an https page is not mixed content.
- A plain-http top-level page in the public space is denied outright, so
  the app must be https (app.dun is).
- A page that is itself on loopback (a host's own desk, a test on
  `http://127.0.0.1`) is not gated, though the query still says
  `prompt`, so the app treats it as not gated.
- The older permission name `local-network-access` is not queried: it
  can crash an older Chrome's renderer (Chrome's guidance).

**The app makes no loopback request while the permission is `prompt`
unless the person clicks.** It cannot know a host is on this machine
until it tries, and a prompt on a phone for a laptop's host would only
puzzle. So on Carl's Mac the first visit shows the Mac as **relayed**,
with the tooltip "the browser needs your permission to reach this
machine". Then:

1. The dialog's "Try direct again" brings up Chrome's prompt.
2. Allow makes it **direct**.
3. From then on every page load goes direct first, by itself.

Block, or "Local network access" / "Loopback network" set to Block in
the site's settings, shows **blocked** in the dialog with how to allow
it. A permission changed in the site settings is followed live: allowing
it moves the host to direct with no click. Firefox and Safari have no
such permission (the query throws), so the app simply tries. Neither has
been checked by hand.

### Privacy and the relay's numbers

The relay learns nothing new. The address travels only inside the
tunnel, and the relay sees fewer bytes and a device channel that closes
once the device moves. That closing is a hint: a device whose channel
ends soon after opening while its host stays connected has probably
found a shorter path, likely the same machine. Direct traffic counts
toward no relay limit ("Many users on one relay": local and direct
count nothing). The e2e below checks the relay's
`dun_relay_bytes_to_host_total` and `dun_relay_bytes_to_device_total`.
They stay unchanged across a prompt round trip and terminal use while
the host is direct, and grow when it is relayed.

### Tests

- **Go** (`internal/hostlink/direct_test.go`, `-race`):
  - members only on both loopback addresses: a key not on the list is
    refused, and garbage or text instead of a handshake is closed;
  - a stale nonce gets 404, and plain HTTP gets 426;
  - the origin allow-list: the relay, its public URL, `--origin`, case;
    refused are another site, `null`, a lookalike, another scheme or
    port, and a rebound Host;
  - the preflight's headers;
  - the announcement only inside the tunnel;
  - a session moved relay → direct → relay with a WebSocket stream
    carrying on, and no bytes at the relay while direct.
- **vitest** (`desk/src/relay/interop.test.ts`, live against the Go host
  and relay): a tunnel moves to direct, refuses a stale address while
  keeping the relay, and falls back when the direct WebSocket drops with
  its listener gone (frames sent meanwhile arrive). It then moves back,
  and to the relay by choice. The WebSocket inside never closes.
- **End to end**: a relay, a host and headless Chrome on one box.
  - **On `http://127.0.0.1`:**
    - the host goes direct;
    - a prompt round trip and a terminal work, with the relay's byte
      counters and device channels unchanged;
    - a drop on the direct path resumes direct;
    - "Always use the relay" moves the live session to the relay, and
      the terminal carries on; the choice outlasts a reload;
    - the label shows in the Hosts window and the phone's drawer;
    - after a host restart on a new port the app falls back, learns the
      new address through the relay, and goes direct again.
  - **On https under a name Chrome treats as public** (a self-signed
    front, `--ip-address-space-overrides`), Local Network Access
    applies:
    - prompt: relayed, and the dialog says the browser asks first;
    - granted: direct by itself, with the relay's counters unchanged;
    - denied, then a drop: relayed, with the session and terminal
      intact and the dialog saying blocked and how to allow it;
    - granted again: direct, with no click.

## As built (direct: WebRTC)

Built 2026-12-11, the second of "The shortest path"'s paths. Carl: "I'm
on the same wifi as my host, why must I go through relay?", then "why
not any network accessible machine?". Before, a host on another machine
was always relayed, and a browser view through the relay dropped to JPEG
quality 35 whenever the desk fell behind.

### The host

- `serve` (with a relay) answers WebRTC offers unless `--webrtc=false`.
  It uses pion/webrtc (MIT; `internal/rtcpath`). Only a data channel is
  used: no media, no TURN.
- **Signalling** is `POST /_sys/rtc` inside the device's tunnel:
  - the device sends `{"v":1,"sdp":…}`, an offer that already carries all
    of its candidates;
  - the host answers `{"v":1,"sdp":…,"nets":{"<address>":"lan|vpn|loopback|internet"}}`,
    with its own candidates and what kind of network each of its
    addresses is on.

  There is no trickle: both sides gather first (bounded at 2 to 3 s), so
  it takes one round trip through the tunnel. The relay forwards it as
  ciphertext like any other stream.
- **Candidates.** The host offers every up interface's address over UDP
  (IPv4 and IPv6): the LAN, VPN interfaces (WireGuard such as
  10.100.0.x, Tailscale), and public addresses. With a STUN server it
  also offers its server-reflexive address. It does no mDNS: the
  browser's candidates are `.local` names, which the host does not
  resolve; it learns the browser's real address from the browser's
  connectivity checks (a peer-reflexive candidate). Loopback candidates
  are only offered in tests.
- **A network's kind** comes from the interface:
  - loopback;
  - **vpn**: point-to-point, or no hardware address (WireGuard, tun), a
    `wg*`/`tun*`/`utun*`/`tailscale*`/`zt*`/`ppp*` name, or the
    100.64/10 range;
  - **lan**: private or link-local;
  - **internet**: anything else.
- **The data channel** is `dun-tunnel-v1`, ordered and reliable. Each
  message is one Noise message, as on a WebSocket. When the channel
  opens, the host hands it to the same `tunnel.Server` with `ServeAs`:
  only the device whose tunnel carried the offer may complete the
  handshake on it, and `Allow` (the system's list) still applies. The
  session moves onto it by resuming, exactly as onto the loopback
  listener.
- **Bounds:**
  - 16 peer connections still connecting, 256 in all (503 beyond);
  - a channel that does not open within 20 s is closed;
  - ICE gives up after 4 s without answers ("disconnected") and 10 s
    ("failed");
  - a write waits while more than 4 MiB is buffered (30 s at most).
- **STUN servers**: `--stun stun:host:port` (repeatable); with none, the
  relay's (`/relay/info`'s `stun`, asked each time the host connects);
  with neither, host candidates only. Nothing defaults to a public STUN
  server such as Google's: its operator would see every attempt and both
  sides' public addresses.
- `/_sys/paths` announces `"webrtc":{"v":1}`.
- The log says `a device is on the direct path over WebRTC (lan)` (the
  kind only, no address).

### The relay's STUN responder

`serve --hostless --stun-addr :3478` answers STUN binding requests on
that UDP address (`rtcpath.ServeSTUN`, about 50 lines over pion/stun).
It only answers Binding, with the source address as XOR-MAPPED-ADDRESS
and a fingerprint, and ignores everything else. Answers are capped at
2000 a second. `/relay/info` then says `"stun":["stun:<public URL's
host>:<port>"]`, and `--stun-url` (repeatable) overrides that. The
operator already sees every device's and host's address, so this tells
no new party anything.

**On app.dun this is not on yet.** It needs UDP 3478 open to hz and
`--stun-addr :3478` in its unit, both hz configuration (an hz-admin
code from Carl). Until then devices and hosts gather host candidates
only. That covers a LAN, a VPN, and a host with a public address. Two
NATed networks also need STUN, and some pairs (symmetric NAT on both
sides) never connect without TURN, which is not planned: they stay on
the relay.

### The app

- **When it tries.** Each time a host's tunnel opens, the app asks
  `/_sys/paths`. It tries loopback first (when the browser may reach
  this machine, "As built (direct: loopback)"). When that is not to be
  had, it tries WebRTC: a new `RTCPeerConnection`, the offer through the
  tunnel, the answer back, and the channel open, with 15 s for the
  whole. The app's STUN servers are the relay's (`/relay/info`), or this
  browser's own list in localStorage `dun-acp.hostless.stun` (a JSON
  array).
- **The path order** is loopback, then WebRTC, then the relay. The
  tunnel starts on whichever connects first, usually the relay. On
  WebRTC it still tries loopback when that becomes possible (the
  permission granted) and moves there.
- **Migration: the whole session moves.** The decision: frames are
  numbered and resent by the session, below every stream, so nothing in
  it knows the transport. Terminals, agents' ACP connections, browser
  video and pending requests all carry on through a move, with no
  per-stream migration and nothing left on the longer path. New streams
  simply go where the session is. The old transport (the relay's
  channel) closes once the new one has resumed. This is the loopback
  path's behaviour, and the same code (`HostTunnel.move`): a WebRTC
  channel is one more `MsgSocket`.
- **Falling back.** The channel can close, ICE can fail, or ICE can stay
  "disconnected" for 3 s with no message received on the channel in
  those 3 s (a Wi-Fi switch, a sleeping laptop; a channel still
  delivering is kept, whatever ICE says). The
  tunnel then reconnects at once: loopback if it may, else the relay.
  The session resumes there with whatever was sent meanwhile, so nothing
  ends. The relay channel is not kept open beside the direct one. It is
  one WebSocket and a handshake away (5 ms locally; one round trip to
  the relay otherwise), and keeping it would cost the relay a channel
  per device.
- **Trying again.** After a failed attempt or a drop, WebRTC is tried
  again after 5 s, doubling up to 5 min. A connection counts as a
  success only once it has stayed up 60 s: a channel that drops sooner
  adds a failure, so a path that forms and drops backs off (5, 10,
  20 s, …) rather than re-forming every few seconds. It is also tried
  on the 30 s probe (within the backoff), on "Try direct again" (past
  the backoff), and when "Always use the relay" is unticked.
- **A network change** is the `online` event, or a change of
  `navigator.connection.type` (an interface change; Chrome reports it
  on Android and ChromeOS). It clears the backoff. On WebRTC it
  renegotiates: a new peer connection and offer, which replaces the old
  channel once it is up (`tryRTC(…, again)`). On the relay it tries
  again at once. `navigator.connection`'s other changes (its `rtt` and
  `downlink` estimates, which Chrome rounds and reports whenever they
  move) are not a network change: until 2026-12-28 each one renegotiated
  a working channel, a new one every 15 to 70 s (a host's log said "a
  device is on the direct path over WebRTC" 104 times in 3 h). This is an ICE restart in effect, done as a fresh
  negotiation rather than `restartIce()` on the old connection, so there
  is one code path. If the old channel dies first, the tunnel falls back
  and the new attempt moves it up again.
- **Why it is not up.** The app shows one of these reasons:
  - unsupported (no `RTCPeerConnection`);
  - none (the host offers none: older, or `--webrtc=false`);
  - off (the person prefers the relay);
  - standby (on loopback, which is shorter);
  - failed, with what failed:
    - "no candidates: this browser offered no address" (or the host);
    - "ICE failed: no pair of addresses answered (no network in common,
      or a firewall)";
    - "the host did not answer the offer: …";
    - "the direct connection (WebRTC) stopped answering".
- **What the person sees:**
  - **The label** beside the host (side bar, Hosts window, System
    dialog) says **local** (loopback), **direct · LAN**, **direct · VPN**
    or **direct · internet** (WebRTC), or **relayed**. Its tooltip on a
    relayed host includes why WebRTC is not up.
  - **The connection dialog** lists the paths shortest first:
    - This machine;
    - Direct (WebRTC: LAN, VPN, and internet with STUN), with its state:
      connected over which network and the time it took to set up,
      trying, failed and why, standby, off, none;
    - Relay.

    Below them are the STUN servers in use (or "none") and "Always use
    the relay for this host". That is the per-host relay toggle; it
    moves a WebRTC session to the relay at once, and back when unticked.
  - **The host's Details** say the path, e.g. "direct over WebRTC
    (LAN)", and any WebRTC failure.
  - **The debug panel's Network tab** shows each tunnel's path, a
    Loopback column and a WebRTC column ("connected (LAN, 169 ms)",
    "failed: ICE failed …"). The socket events record each change.
- **The network a connection runs over** comes from the browser's
  selected candidate pair (`getStats`). The remote candidate's address
  is looked up in the host's `nets`. Failing that, a server-reflexive or
  relay candidate counts as the internet, and a literal address is
  classified by its range.

### What counts as lost (Carl 2026-12-28)

Carl: "delayed messages and slowness when reloading sessions". A slow
host is not a lost one. The desk replaces a transport, or redials a
stream, only on its end, never on a late reply to one call.

- **Lost** is one of these, and nothing else:
  - the transport closes (WebSocket close, the data channel's close or
    error, ICE "failed");
  - ICE "disconnected" for 3 s with no message received on the channel
    meanwhile (above);
  - the page comes back after 15 s hidden (`RESUME_REDIAL_MS`: a frozen
    page's socket may be dead though it says open);
  - a dial or handshake not done in its bound (loopback 2.5 s, WebRTC
    15 s, the relay 20 s). On a move the current path stays.
- **Not lost:** a stream inside the tunnel that waits for its answer.
  An ACP connection or a subscription socket (`gql/ws.ts`) over the
  tunnel has no dial bound of its own (`dialBound`: 8 s is for a
  WebSocket of its own) and is not closed for a late pong: the tunnel
  delivers the answer, however late, or closes the stream when its
  session ends (the host restarted, or it did not come back within
  15 min). Until 2026-12-28 a host that took more than 8 s to answer an
  ACP WebSocket (a big session replay ahead of it in the tunnel) never
  connected: each try was dropped at 8 s and dialed again, each one
  more work for the host, and each connection that opened reloaded its
  sessions.
- **A move is not a reconnect.** A path switch resumes the session, so
  its streams carry on (no session reloads). The tunnel reports "open"
  once, when it opens; a move within open reports only the path
  (`onPath`), so it does not unlock, sync and ask `/_sys/paths` again.
- **Slow** is measured on the tunnel: what the desk sent and the host
  has not acknowledged, with nothing heard from the host since. The
  host acknowledges within 50 ms of a frame, before any answer, so a
  slow gateway (a long replay) is not slow here; a stalled host or path
  is. Past 5 s (`SLOW_MS`) the host's row says "slow to answer (12 s)",
  counting each second, and the link is kept.
- **The words** on the host's row: "slow to answer (N s)" while open;
  "Lost: redialing" (and why) once a tunnel that was open is redialing;
  "Connecting…" before it first opened.
- **Not fixed here:** the session is one ordered stream of frames, and
  the host may have up to 16 MiB unacknowledged in flight
  (securelink's `MaxUnacked`), every stream's frames in one queue. A
  replay of many MB on a slow path (a rate-limited relay) puts every
  other stream's frames behind it, the answer to a new ACP connection
  included. Per-stream flow control in the mux is the fix: a change of
  the tunnel's wire, proposed, not built.

### Per-stream flow control in the mux (design, not built)

Decided in the spike for p_1mb95hrtx19v1sfye6s4dk, before any dev
subtask. The build follows in order: Go mux, desk mux, version/compat
tests, then this section becomes as-built.

**The mechanism: receiver-driven credit, one op.** The mux gains
`OpCredit = 6`: op(1) + id(4) + flags(1) + body(8, big-endian
cumulative credit granted for that stream and direction). The receiver
grants credit as it accepts `OpData` into the stream's bounded queue;
the sender deducts each fragment's body bytes and waits, per stream,
when credit runs out. Window: 256 KiB (262144) body bytes per stream,
per direction, initial grant included.

What counts against the window: `OpData` body bytes accepted by the
receiver's mux and not yet credited. Not session-unacked bytes (see
below) and not bytes the handler has drained from the stream's queue:
draining stays bounded by the existing `streamQueue` (1024 frames)
reset, a backstop credit normally keeps unreachable. `Open`, `Head`,
`End`, `Close` and `Credit` never count and never wait.

**Why not a sender-side cap on unacked bytes.** A cap above
`Session.Send` counting unacked bytes needs to know when the peer
acknowledged each frame. securelink's `Session` (agentkit v0.55.1,
external, unchanged) exposes only `OnData`, `OnDetach` and `OnClose`:
no ack callback, and the mux sees payloads, not session headers.
Credit is the only per-stream signal visible above `Send`. Piggybacking
a grant on the peer's next `OpData`/`Head` is rejected too: the peer
may send nothing while it waits for credit (a host replaying a session
to a desk that has sent no data), which deadlocks after one window.

**Exhaustion blocks one sender, nothing else.** Go: `Stream.Data`
blocks only that stream's sender goroutine on a per-stream condition;
a fragment is cut to the credit left, so a non-multiple credit still
moves. Desk: `Mux.data` keeps its synchronous API by queueing chunks
and pumping on credit; the caller never blocks. `Head`, `End`,
`Close`, `Open` and other streams' sends never wait on a stream's
credit. `onData` never waits on `Send`: credit frames go from a new
goroutine (Go), as sends from `onData` do today. Reset, close and
session close wake every waiter with an error. A stream holds at most
window + one frame of the session's 16 MiB queue, so one stalled
replay leaves at least 15.75 MiB for other streams. Residual: many
stalled streams together can still fill the session queue; no global
mux cap is added, since a global gate would reintroduce the
head-of-line blocking this removes.

**No prologue bump.** The prologue stays `dun-tunnel-v1` and
`TUNNEL_VERSION` stays 1. securelink takes one prologue per handshake
and the handshake gives no version signal to fall back on: a
v2-then-v1 retry cannot tell a version refusal from a lost transport,
and a dual-prologue server is not in dun's control. Capability rides
in JSON old peers ignore: `OpenMsg.mux` (2 = credit) from the opener,
`HeadMsg.mux` from the responder. A side sends `OpCredit` only after
the peer advertised `mux: 2` in the direction it is crediting, and
throttles a stream only after it receives its first `OpCredit`; up to
one window may go before that. An old peer therefore sees no new op
and no new field it acts on: new desk to old gateway and old desk to
new gateway both run the v1 behaviour. The unknown-op close in both
muxes stays, and still ends the session for any other op.

**Resume.** Credit state (`granted`, `sent`, per stream, per
direction) lives on the session-scoped `Mux`, which survives a
transport move: a resume resets nothing. Unacked `OpData` resent by
the session is acknowledged, not re-delivered, so it earns no second
credit; resent `OpCredit` frames carry cumulative values, so a
duplicate is a no-op (take the maximum). A new session (host restart,
linger expiry) discards the mux and its streams with the session, and
the peer re-opens: credit resets with it.

**Call sites and wire pins.** Go: `internal/tunnel/mux.go`
(`send`, `OpenStream`, `Head`, `Data`, `End`, `Reset`), `server.go`
and `client.go` (`NewMux`), `internal/hostlink/hostlink.go`
(`proxyHTTP`, `proxyWS`, `answer`), `gossip.go` (`call`), `sys.go`.
Desk: `desk/src/relay/session.ts` (`Mux`), `tunnel.ts` (`HostTunnel`,
`TunnelSocket`, `tunnelFetch`). Wire tests: `internal/tunnel/
vectors_test.go`, `internal/pairing/vectors_test.go`,
`internal/tunnel/flynn_test.go` and `tunnel_test.go` (including
`TestUnackedBound` and the unknown-op test), `internal/hostlink/*_test`,
`desk/src/relay/session.test.ts` and `interop.test.ts`. Ops 1-5 and
the prologue do not change; vectors gain one `OpCredit` frame.

**Architecture review (2026, spike).** Alternatives rejected: sender
unacked cap (no ack signal above `Send`, needs an agentkit change);
piggybacked grant (deadlock when the peer is silent); prologue
`dun-tunnel-v2` with fallback (single-prologue handshake, ambiguous
failure); a global mux cap (reintroduces head-of-line blocking). The
design adds one op and per-stream state to the two muxes only: no
change to securelink, agentkit, the relay, or a live machine's
definition. RL specs for isolation, per-stream-only blocking, old/new
compat and resume (RFX x_1mb95jz5q4f2r02kz4pa0x, decided: add them)
are the acceptance criteria for the dev subtasks.

### What the relay sees

- The tunnel's frames for the offer and answer: a few KB of ciphertext,
  sized and timed like any request.
- Then the device's channel closes, and nothing more while the session
  is on WebRTC. The e2e counts `dun_relay_bytes_to_host_total +
  dun_relay_bytes_to_device_total` and `dun_relay_devices_connected`.
  Neither moves across a prompt round trip, a terminal, and 15 echoes
  while direct: 5971 → 5971 bytes, 0 channels.
- No address: candidates, ICE credentials and DTLS fingerprints are
  inside the tunnel. The relay's log has no `a=candidate`, ufrag or
  LAN/VPN address. Both the Go test and the e2e check this.
- It can still guess, as for loopback: a device channel that closes
  soon after opening while its host stays on has probably found a
  direct path.
- With `--stun-addr`, it also sees binding requests from the devices'
  and hosts' public addresses. These are addresses it sees anyway.

### Threat model

- **DTLS is only the carrier.** What runs on the data channel is the
  same `Noise_IK` tunnel as through the relay:
  - the host's static key is pinned from the signed system list;
  - the host accepts only static keys on its list;
  - membership checks are unchanged (`Allow`, `CloseWhere` on removal).

  An attacker who could break or terminate DTLS would see Noise
  ciphertext, exactly as the relay does.
- **The channel is bound to the asking device.** `ServeAs` refuses a
  handshake by any other key, even another member's. A stranger's key
  is refused like anywhere else; `TestRTCMembersOnly` and
  `TestServeAsBindsTheDevice` cover both.
- **The SDP is authenticated too.** The offer and answer travel inside
  the tunnel, so the DTLS fingerprints in them come from the two Noise
  peers. Nobody can splice in their own DTLS endpoint, the relay
  included. Even if someone could, the Noise layer would refuse them.
- **The relay learns no address** (above).
- **New exposure on the host:**
  - for each attempt, an ephemeral UDP port per interface that answers
    ICE checks. It answers only with the ufrag and password from the
    authenticated signalling, for at most 20 s unless the channel opens;
  - pion's STUN, DTLS and SCTP parsing runs before the Noise handshake.
    Members only can start an attempt, and only through their own
    tunnel;
  - bounds: 16 connecting, 256 in all.
- **What a device learns.** A member learns the host's interface
  addresses and their kinds. A member could reach the host's gateway
  anyway, so this exposes nothing new.
- **What a STUN server learns.** It learns the addresses of whoever asks
  it. That is why none is configured by default, and why the relay's
  own responder is the planned one.

### What Chrome does (Chrome 159, checked 2026-12-11)

- **WebRTC is not gated by Local Network Access.** An https page that
  Chrome treats as public (the e2e's self-signed front with
  `--ip-address-space-overrides`) reached a host's LAN address over
  WebRTC with no prompt and no permission. The `loopback-network` and
  `local-network` permissions both said `prompt`, and Chrome showed and
  logged nothing. So on app.dun the same-Wi-Fi case works without the
  person granting anything, unlike loopback. A host on the same machine
  is reached this way too, over its LAN address, when loopback is not
  allowed.
- Chrome's own candidates are mDNS names (`<uuid>.local`); the host
  learns the real address from Chrome's checks. Chrome gathers no
  loopback candidate.
- Neither Firefox nor Safari has been checked by hand.

### The browser view's quality

The screencast's quality has nothing to do with the path
(internal/acpgw/browsercast.go):

- frames in motion are `castQuality` (60);
- the still frame is `sharpQuality` (85);
- `castLowQuality` (35) is used only while a desk falls behind, which
  means 3 frames dropped for it within a second.

On a direct path the desk keeps up with the screencast, so it stays at
60 and 85. The 35 came from the relay's bandwidth, not from a rule about
relays. This was checked in the code, not measured in the e2e.

### Cost

- pion/webrtc v4.2.29 and its modules: datachannel, dtls, ice,
  interceptor, logging, mdns, randutil, rtcp, rtp, sctp, sdp, srtp,
  stun/v4, transport, turn, and wlynxg/anet. All are MIT except anet
  (BSD-3-Clause). `tools/notices` passes and lists them.
- Only `dun-acp` links them (`go list -deps ./cmd/dun` has none). Its
  development build grew from 17.9 MB to 24.2 MB.

### Tests

- **Go:**
  - `internal/rtcpath` (pion against pion in one process):
    - the channel carries messages up to the Noise limit both ways and
      closes;
    - bad offers are refused and leave no count behind;
    - the network kinds;
    - the STUN responder answers a binding request with the mapped
      address and a fingerprint, ignores non-STUN, and pion gathers
      from it.
  - `internal/hostlink/rtc_test.go`:
    - a session moves relay → WebRTC (signalled through the tunnel) →
      relay → WebRTC, a WebSocket stream carrying on, with 300 KB and an
      HTTP call over the channel and no bytes at the relay while on it;
    - no SDP, candidate, ufrag or address crosses the relay in
      plaintext or reaches its log;
    - a stranger's key is refused on the channel, which the host then
      closes;
    - `--webrtc=false` announces nothing and refuses offers.
  - `internal/tunnel`: `ServeAs` refuses another member.
  - `internal/relay`: `/relay/info`'s `stun`.
- **vitest:**
  - `pathplan.test.ts`: when to try, the backoff, a drop, a network
    change, what is shown, the labels, the network kinds;
  - `rtc.test.ts` (a stand-in `RTCPeerConnection`): each failure's
    cause, the STUN list, the pair's kind, the send queue under a full
    buffer, a text message as a protocol error, a silent path given up
    after 3 s of "disconnected" but not before;
  - `interop.test.ts` (live, the Go host): the signalling call inside
    the tunnel, an ICE failure keeping the relay, a transport that
    arrives open taking the session, and its drop falling back with what
    was sent meanwhile.
- **End to end** (`tools/e2e-webrtc.mjs`): its own hostless relay with
  `--stun-addr`, a host with `--direct-port -1`, and headless Chrome
  159, on one box (LAN 192.168.1.x, WireGuard 10.100.0.x).
  - The app on `http://127.0.0.1` moves from the relay to **direct ·
    LAN** by itself, set up in 136 to 202 ms (offer, ICE, DTLS, Noise).
  - A prompt and a terminal work over it with the relay's counters
    unchanged.
  - "Always use the relay" moves the live terminal to the relay and
    back.
  - Closing the data channel under the session falls back to the relay
    in about 0.5 s, the terminal intact. WebRTC comes back by itself
    4.5 s later (the 5 s backoff).
  - The Network tab shows `webrtc` and `connected (LAN, 169 ms)`.
  - On https, made public to Chrome: direct · LAN with no prompt.
- **Measured** (terminal echo: Enter to the shell's output on screen,
  15 each, the median over two runs):
  - via WebRTC: 25.8 and 28 ms (18 to 38);
  - via the relay: 26.6 and 28.9 ms (21 to 35).

  On one box the relay is itself on loopback, so this shows only that
  WebRTC adds nothing. The time is xterm and the shell. The gain is the
  round trip to the relay that WebRTC removes, which is the RTT to hz
  for app.dun, twice over (device → hz → host).

## Open questions

1. ~~The desk origin~~: `app.dun.iodesystems.com`, hostless (Carl, "Sure").
2. ~~Free-tier limits~~: daily total and burst kbps, starting at 100 MB/day, 256 kbps + 2 MB burst; uploads and transfers count the same. ~~Video~~: browser video is not carried by the free relay; it works on the local and direct paths, and relayed on paid and self-hosted relays (Carl 2026-12-11). On the free relay a browser window shows the screencast, frame-rate limited to fit the thresholds (Carl 2026-12-11): the gateway paces frames to a share of the burst rate left after the session's other traffic and to what remains of the daily total, lowering quality first, then frames per second (down to a frame on change, then one every few seconds); the window shows its current rate and why ("free relay: 2 fps"). A local or direct path lifts the limit at once.
3. ~~Pairing~~: short codes, wormhole style, with the QR as the same code.
4. ~~Accounts~~: a system (signed list of a person's devices and hosts); the relay account is the system's.
5. ~~Deploy~~: approved for hz, public, with metrics (above).
6. ~~The human gate~~: a pluggable chain; compute (proof-of-work) and an event-scored checkbox first, invites skip both; no email.
