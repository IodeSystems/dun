# The relay: reaching your gateways from anywhere, end to end encrypted

Design draft (Carl 2026-12-11), not built. Carl: "public relay endpoint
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
- **Gateway** (`dun-acp serve --relay wss://relay.dun.iodesystems.com`):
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
2. **The same network** (a LAN, the VPN): a WebRTC data channel between
   the browser and the gateway, the relay carrying only the signalling
   (offers, answers, candidates, all inside the tunnel). ICE finds the
   direct route; an https page cannot open `ws://` to a LAN address, and
   a data channel is the browser's way to reach one. No TURN server: a
   pair that cannot connect directly stays on the relay.
3. **Anywhere else**: the relay.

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
  `curl -fsSL https://dun.iodesystems.com/install.sh | sh -s -- --pair 7-guitar-orbit-velvet`,
  with a "download and check it first" alternative beside it (the
  release archive, its sha256, and the signed manifest it is listed in;
  the script verifies the same before installing). The script installs
  `dun-acp` (and `dun` if wanted) for the user, starts it as a user
  service (systemd user unit with linger, launchd on a Mac), which dials
  the relay and completes the pairing with the waiting app. No root, no
  open port. The code in the shell's history is spent once used.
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
  The relay account itself (standing, tier, deleting it) is changed by a
  device of the system signing the request; the same TOTP is asked there
  too, checked by the relay against a copy the system gives it for that
  purpose only (a separate secret, so the relay's copy opens nothing in
  the system).
- **Several systems in one app** (Carl 2026-12-11: "two accounts on
  app.dun, my work and my personal"). The app holds any number of
  systems side by side, each with its own device key, TOTP, hosts,
  relay (work may use a self-hosted relay, personal the hosted one) and
  desk state (layout, recent folders, session list). Nothing is shared
  between them: separate keys and separate browser storage per system,
  so a work host never learns of a personal one and a revoked device in
  one system keeps its place in the other.
  - **Switching**: a system switcher at the top of the sidenav (and in
    the phone's drawer), each system with its own name and colour
    ("Work", "Personal"), and the desk takes on that colour so it is
    always clear which one is in front. Ctrl/Cmd+K lists the other
    system's sessions too, marked, and opening one switches.
  - **Both stay live**: the systems not in front keep their tunnels, so
    a chime, a question or a finished turn in the other system still
    shows (a badge on the switcher, the chime); answering it switches.
  - **One host, one system**: a host belongs to one system. To serve
    both from one machine, it runs two gateways, each with its own home
    and its own registration.
  - Adding a system is the first-visit flow again ("Add a system" in the
    switcher): a new device key, its own TOTP, its own hosts.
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

## Open questions

1. ~~The desk origin~~: `app.dun.iodesystems.com`, hostless (Carl, "Sure").
2. ~~Free-tier limits~~: daily total and burst kbps, starting at 100 MB/day, 256 kbps + 2 MB burst; uploads and transfers count the same. ~~Video~~: browser video is not carried by the free relay; it works on the local and direct paths, and relayed on paid and self-hosted relays (Carl 2026-12-11). On the free relay a browser window shows the screencast, frame-rate limited to fit the thresholds (Carl 2026-12-11): the gateway paces frames to a share of the burst rate left after the session's other traffic and to what remains of the daily total, lowering quality first, then frames per second (down to a frame on change, then one every few seconds); the window shows its current rate and why ("free relay: 2 fps"). A local or direct path lifts the limit at once.
3. ~~Pairing~~: short codes, wormhole style, with the QR as the same code.
4. ~~Accounts~~: a system (signed list of a person's devices and hosts); the relay account is the system's.
5. ~~Deploy~~: approved for hz, public, with metrics (above).
6. ~~The human gate~~: a pluggable chain; compute (proof-of-work) and an event-scored checkbox first, invites skip both; no email.
