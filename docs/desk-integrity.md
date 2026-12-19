# The desk's integrity: what a hostile desk server can do, and what stops it

aw4 i_1ma57daqz2kys50s4x4ez4 (p1). Carl, 2026-12-18: "What do we think of
security here? Would someone, if they owned beta.dun server be able to do
anything bad to the dun users?" Then "Yes" to working on it. The entry
in docs/decisions.md ("The desk's integrity", 2026-12-18) has the short
version of what was decided. This file has the reasoning, the browser
facts and the spike.

Names used here (Carl 2026-12-18). The channels are **dev**, **rc** and
**release** (today unstable, beta and release in `internal/update`). The
desks are **dev.desk.dun** (today's beta.dun), **rc.desk.dun** (new) and
**desk.dun** (today's app.dun). Each has its own origin, and none is on
the relay's origin. Each system is still `<id>.<desk apex>` ("One origin
per system" in docs/relay.md). The person's own desk on a machine is
`<id>.localhost:<port>`, served by dun-acp, or by dun-desk local after the
re-arch (aw4 i_1ma5esa4d3f59xnfb71nz0).

## The problem in one paragraph

The desk is JavaScript. A browser runs whatever the desk's origin serves.
That page holds the tunnels' plaintext, and it can sign with the device
key. The key is non-extractable but usable by any code on its origin. A
hostile operator of the desk origin can therefore send prompts (prompts
become agents, and agents run commands), click Approve on asks, sign trust
runs (root on a host, within the shipped scripts), and propose system
changes. With a TOTP code phished through its own page, it can also add a
device of its own. relay.md promised a self-check against a signed
manifest. That check would be worthless: it would be served by the same
origin, and the hostile server would change the check too. **The anchor
has to be something the server cannot replace.**

## Threat model

| Who | Today | After increment 1–2 (origin-attested approvals) | After 3 (local desk the default where there is a machine) |
|---|---|---|---|
| **Desk-origin operator** (whoever runs or breaks into the box that serves desk.dun, its deploy path, or its DNS: a DNS-01 wildcard cert is issued to whoever controls DNS) | Everything a device can do, on every host, while a desk tab is open. **Beyond that**: its page can register its own service worker, subscribe to push with its own VAPID key, and wake that worker by push whenever it likes (Chrome makes each push show a notification). The worker can reach IndexedDB's non-extractable device key and dial the relay. With a phished TOTP code, a device of its own (persistence that outlives the person's visits). Trust runs signed by a device. | Still prompts, asks and reads, on the hosts this device reaches, while the system is unlocked for it. **Cannot** add a member, reset TOTP, register a passkey, change the trust pins or approve a trust run or split-key ceremony: each of these needs an approval the browser attributes to the code-trusted origin, or a confirm at a host's shell. Its own device stays what it was. | The same, for devices that still use the hosted desk (phones). Machines with a host or dun-desk never load the hosted desk. |
| **Relay operator** (now apart from the desk) | Metadata, DoS, one online guess per pairing code (relay.md "Threat model"). Today, in hostless mode, it is also the desk operator. | unchanged | unchanged |
| **Network** | TLS and HSTS to the desk; Noise inside. Nothing beyond metadata. | unchanged | unchanged |
| **CI / GitHub** (a workflow change, a compromised action or dependency, a stolen runner) | Builds every artifact. A release's signature is Carl's approval of bytes CI made, not a check of them. Dev builds are unsigned: TLS from the repo's prerelease, plus provenance (actions/attest). | unchanged. CI is above every option here, because the host's binary is CI's too. The mitigation is a second, independent reproducible build checked before a release is signed (relay.md "reproducible from the tag"; not built). | unchanged |
| **Stolen unlocked device** | The device key. Changes need TOTP. | A hosted-desk device can no longer approve membership changes at all, so a stolen phone plus the authenticator does not add a device. | unchanged |
| **Local process as the person** (on a machine with a host) | It can already read the person's files, so it is out of scope for the desk. One new edge: it can bind the gateway's loopback port while the gateway is down and serve a page at the exact code-trusted origin. | Bounded by device-bound passkeys and by the host's confirm (below, "What it does not cover"). | |

## The options, ruled in or out

### A pinning service worker: ruled out as an anchor

The idea: on the first visit, install a worker that pins the release
public key and serves only assets listed in a signed manifest. The spike
built the strongest version of this (Part A below) and ran it in Chrome
159. Where a fact below was measured, it says so; the rest is the spec.

- **It does stop a changed asset.** Measured: with the server serving
  changed `index.html` and `app.js` and a manifest signed with another
  key, the browser ran the signed desk, and the worker logged the
  refused manifest.
- **It cannot refuse its own replacement.** The browser fetches the
  worker's script itself, outside every worker's fetch handler, with a
  `Service-Worker: script` header. If the bytes differ, the new script
  installs. With `skipWaiting` and `clients.claim` it takes over.
  Measured: with `updateViaCache: 'none'`, Chrome re-fetched the script
  about 1.8 s after a plain navigation, with no `update()` call from any
  page. The hostile worker installed and became active, and the next
  load ran the server's page. The old worker did see `updatefound`: it
  warned its page and unregistered itself. That is a tripwire, not a
  lock. The page that got the warning is the one about to be replaced,
  and anything it stores, the next page from the same origin can read
  and delete.
- **The HTTP cache can hold a swap back for at most 24 hours.** With
  `updateViaCache: 'all'` and a year's `max-age`, the update check is
  answered from the HTTP cache. Measured: no fetch reached the server.
  The spec bypasses the cache once the last check is over 86400 s old,
  and push or sync events also trigger a check when the last one is
  stale. So the most a pin buys is 24 hours, and only on that one path.
  (The 24 h cap is the spec's; the spike could not advance Chrome's
  clock.)
- **A hard reload skips the worker.** Measured: `Page.reload
  {ignoreCache: true}`, which is what Shift+Reload and Ctrl+F5 do, loaded
  the server's page past the active worker. That page unregistered the
  pin (`getRegistrations().unregister()`), and every later load was the
  server's. Any one hostile document on the origin ends the pin. That can
  be a hard reload, a first visit, the 24 h lapse, a navigation the
  worker passes through, or `register()` with another script URL. A
  response with `Clear-Site-Data: "storage"` also unregisters workers
  (spec; not measured), although it wipes the device key with them.
- **The first visit is TOFU, and it repeats.** It repeats for every new
  browser, every cleared profile, and every system: each system is its
  own origin and so its own pin. In Safari it also repeats after seven
  days without interaction: ITP deletes script-writable storage,
  including worker registrations, for sites that are not Home Screen
  apps (WebKit's documented policy; not measured).
- **Firefox and Safari** follow the same specification: script-fetched
  updates, no veto, and force-reload bypass. None was run here.
- **The history.** The way to make a worker un-updatable was HPKP
  "suicide" (pin a key, then destroy it, so the origin can never again
  serve the worker's URL). Cyph's WebSign used it. Chrome removed HPKP in
  version 72, and no replacement exists.
- **It also reverses a decision.** "The desk installs as an app, with no
  service worker" (decisions, 2026-12-11) kept every request of the
  desk's out of a worker's hands. A root-scope fetch worker would sit in
  front of `/relay/`, `/h/` and the preview URLs.

Verdict: a ≤24 h tripwire that anyone can bypass with Shift+Reload. Not an
anchor. Not recommended, even as a tripwire: the cost is a root-scope
fetch worker, and the gain is the detection of an attacker who does not
know about Shift+Reload.

### The installed PWA: the same as a tab

An installed app is the same origin, with the same worker registration
and the same update rules. Chrome's app window still takes Ctrl+Shift+R.
Installing signs nothing, and the web app manifest updates like any
resource. On iOS a Home Screen app has its own storage container and is
exempt from ITP's seven-day deletion. That makes it a longer-lived TOFU,
not an anchor. Ruled out as an anchor, for the same reasons as the
worker.

### Subresource Integrity on a static index from another origin: moves the trust, does not anchor it

SRI pins the scripts that `index.html` names. But `index.html` comes from
its origin, so the anchor is whoever serves the index. A separate static
origin, which Carl's split of desk.dun from the relay now makes, is a real
gain: a relay compromise no longer reaches the code. It is not an anchor
against the desk origin's own operator, or against its DNS. SRI on the
desk's own `/assets/*` adds nothing, because the same server serves the
index and the assets. Ruled out as an anchor. The split is kept, for what
it is.

### A signed web bundle (Chrome's Isolated Web Apps): not yet

An Isolated Web App is a signed web bundle whose origin
(`isolated-app://<key hash>`) is derived from its signing key. That is
exactly the property wanted: the origin is the key. Where we could check,
it is Chrome-only, and installed by enterprise policy on ChromeOS or
behind a flag elsewhere. It has no Firefox or Safari counterpart. Not
verified on Chrome 159 here. **Later**, for desktop Chrome, once it
installs without policy.

### A browser extension: an anchor on desktop only

There are two shapes. The first is a checker, like Meta's Code Verify: an
extension holds the hash list and warns when a page loads something
else. Under MV3 it cannot block by hash before a script runs, so it
detects and does not prevent. The second shape is the desk itself as an
extension: pages at `chrome-extension://<id>/`, code from a CRX the store
signs, the id derived from the extension's key. That is a real anchor in
desktop Chrome, Edge and Firefox. It has these costs:

- The anchor becomes the store's update channel, so a compromise of the
  developer account is the new single point.
- It does not exist on Android Chrome.
- On iOS Safari an extension ships inside an App Store app.
- WebAuthn from extension origins is limited, so approvals from it would
  need their own design (not checked).

**Later**, as one of the phone and desktop shells.

### A host-served desk, and dun-desk local: the anchor, where there is a machine

On a machine with a host, the desk at `<id>.localhost:<port>` is served by
dun-acp itself. The bytes are embedded in a binary that `install.sh` and
the updater checked against the signed manifest ("A release serves only
its own desk", decisions). The hostile desk server serves none of it.
dun-desk local (the re-arch) extends this to a machine with no host: a
small signed binary that serves the desk on loopback and reaches the
system's hosts over the same tunnel. **This is the end state for every
device that is a computer.** It leaves phones. A phone cannot run it, so
a phone uses desk.dun, an app shell later, or a host over the person's
VPN.

### The anchor that exists today: the browser's origin attribution in WebAuthn

This is the piece that makes a code-trusted origin useful even to a
person who also uses the hosted desk. In a WebAuthn assertion the
browser, not the page, writes `clientDataJSON.origin`. The authenticator
signs over its hash. The `rpId` must be the page's domain or a
registrable suffix of it. A page cannot forge either. Measured in Chrome
159 (spike Part B):

- A passkey made at the host's own desk (`<label>.localhost:PT`, rpId
  `<label>.localhost`) approves a change, and the host accepts it.
- The hosted desk (`<label>.desk.localhost`, the server's code) names
  that rpId. The result is `SecurityError`: "The relying party ID is not a
  registrable domain suffix of, nor equal to the current domain." Chrome
  also tried the Related Origin Requests file
  (`/.well-known/webauthn` on the claimed rpId) first. **A host must never
  serve one that lists another origin.**
- The hosted desk asks for that credential under its own rpId: no such
  credential (`NotAllowedError`).
- The hosted desk makes its own passkey and signs the same change. The
  signature is valid, and the browser wrote the hosted origin into it.
  The host refuses it, because that origin is not code-trusted.
- The hosted desk frames the host's desk to borrow its origin. The frame
  is not scriptable across origins. The host's desk sends
  `frame-ancestors 'none'`, and hosts already refuse a `crossOrigin`
  ceremony (`internal/webauthn`).
- **A finding:** another local process on the same hostname but another
  port gets the passkey to answer, because rpIds carry no port. Only the
  port in `clientDataJSON.origin` tells the two apart, so **the host's
  code-trusted check must compare the full origin, port included**.
  `sysorigin.WebOrigin` today accepts any port on `<label>.localhost`.

Firefox and Safari apply the same rpId and origin rules (the
specification). Their support for Related Origin Requests differs. None
was run here.

So hosts can tell an approval made on a page whose code came from a
signed binary on the person's machine from one made on the hosted desk.
The hostile server cannot change which is which. That is the anchor this
design builds on. It does not make the hosted desk's code trustworthy.
It takes from that code the powers that persist or escalate.

## The TOTP-phishing persistence, cut

Today a change carries a TOTP code or a passkey assertion, checked by one
host ("Every change is approved", relay.md). The host cannot tell which
page the six digits were typed into. The cut:

- **Membership and authority changes need a code-trusted approval.**
  These are: add a device or host, register a passkey, a TOTP reset,
  invites, a trust link, a trust run, and the split-key ceremony
  (`trustkp` RP.Check). The approval is a passkey assertion whose origin
  is on the host's code-trusted list (exact origin, port included), or
  `dun-acp system confirm <change hash>` at a host's shell. The shell
  confirm shows the change's name, kind and key fingerprint.
- **From the hosted desk, TOTP proposes, and does not apply.** The change
  waits in the log as proposed. Every host's own desk and `dun-acp
  system pending` show it, and nothing it adds is admitted to a tunnel
  until it is confirmed.
- **Device-bound passkeys only, for code-trusted approvals.** The host
  requires the authenticator data's BE flag (backup eligible) to be 0. A
  passkey synced to the person's phone could otherwise answer a page at
  the same `<label>.localhost:<port>` served by anything that binds that
  port there.
- **The setting is itself protected.** `approve.code_trusted` is in the
  log. Turning it on or off is one of the changes above. So the hosted
  desk cannot turn it off.
- **What it costs.** A person with only a phone confirms new devices and
  hosts at a host's shell. They were at that shell to install it.
  "TOTP first" (Carl 2026-12-11) stays for unlocking and for changes
  outside this list. **This narrows a decision of Carl's, and it is his
  call.**

## Signing (Carl 2026-12-18)

Carl: "It would be preferable if we had an external auto-sign of dev
builds -- perhaps a github secret, so we can say that this was built by
github and not manipulated by an attacker. Then for RC and main, we use
trust."

**What exists.**

- Releases and rcs: `dun-manifest.json` is minisign-signed by Carl
  (websign, the key in 1Password, never on a server). Clients check it in
  `internal/update` (minisign.go, manifest.go): the pinned key, the
  trusted comment `dun <version> manifest`, replay and downgrade refusals,
  sha256 and size. `key_next` is the next key, endorsed by the current
  one.
- Dev builds (today's "unstable"): unsigned. Clients trust TLS from the
  repo's prerelease. Each archive has GitHub provenance (`actions/attest`
  in ci.yml's unstable job).

**The dev key.**

- **Its own key.** An Ed25519 key in minisign's format, so clients use the
  same verifier, byte for byte.
- **Never accepted for rc or release.** A build on rc or release pins only
  the release key. A build on dev pins only the dev key. The dev
  manifest's trusted comment is `dun <version> dev manifest`, and it
  carries `"channel": "dev"`, which a release check already refuses.
- **Pins stored per channel.** A client keeps one pin slot per channel,
  so a dev manifest's `key_next` can only rotate the dev pin. With one
  shared slot, a dev-key endorsement could replace the release pin: that
  is the attack to test against.
- **Switching channels.** A switch from dev back to release uses the
  release pin, which never changed.
- **Rotation** is `key_next` in each channel's own manifest.

**What the dev key proves, and what it does not.**

- It proves this repository's CI workflow made the signed manifest,
  for a commit on dev.
- It does not stop these from getting a signature: anyone who can push to
  dev, anyone who can change the workflow, and a compromised action or
  dependency.
- **"Built by GitHub" is only true if the bytes are built on GitHub's
  runners.** The unstable job builds on the self-hosted runner on Carl's
  desktop today. Signed as it is, the claim would be "built by the dun
  runner under this workflow". And the secret must never reach that
  runner. Either the dev build moves to `ubuntu-24.04` (slower), or the
  claim is stated as it is.

**Hardening.**

- Keep the secret in a GitHub Environment (`dev-sign`) whose deployment
  branch policy is `dev` only. A job that does not name the environment
  never sees the secret. A pull request's ref (`refs/pull/N/merge`) cannot
  name it.
- Sign in a separate job, `needs: [test, build]`, on a GitHub-hosted
  runner. It downloads the archives, recomputes their sha256 itself,
  writes the manifest and signs it, then publishes. The build job holds no
  secret.
- Pin every action by SHA (ci.yml already does).
- Put signing in a workflow with no `pull_request` trigger, or guard the
  job with `github.event_name == 'push'` plus the environment. ci.yml has
  a `pull_request` trigger for tests; the signing job must not run in it.

**ed25519 secret versus keyless Sigstore attestations.**

| | Long-lived Ed25519 (minisign) | Sigstore / GitHub artifact attestations |
|---|---|---|
| A key to leak | yes (environment secret; rotation by `key_next`) | none (OIDC, a short-lived Fulcio cert) |
| What it binds | "held the secret" | the workflow's identity: repo, workflow path, ref, commit |
| Same trust as the dev key? | yes: whoever can push to dev or edit the workflow | yes, the same; finer-grained for audit |
| Verify in Go | ~60 lines already in `internal/update` | sigstore-go: TUF trust root, Fulcio chain, Rekor inclusion, an identity policy; a large dependency, and a trust root that updates |
| Verify in a browser or worker | WebCrypto Ed25519 (minisign's prehash needs BLAKE2b in JS) | not practical |
| Offline | yes | needs a current trust root |

**Recommendation:** use both. The Ed25519 dev key is what clients check.
The attestation (already made) is for audit: `gh attestation verify`
shows which workflow run made an archive.

None of this was created. Test keys only: the spike makes its own and
never writes them. Before a real dev key exists, or a GitHub secret or
environment is set, ask Carl.

**How the desk's bytes are covered.** The recommended path needs no
browser-side check. A host's desk is inside the binary that the channel's
key covers. The hosted desks (desk.dun, rc.desk.dun, dev.desk.dun) list
their assets' sha256 in the same channel manifest, which the checker in
increment 4 compares against.

## Recommendation, in increments (each a working system)

0. **Say it.** Fold this threat model into relay.md's (replace "the
   self-check … is not built"). Have the desk show which origin served
   it, and say what that means for the hosted desk. (This branch: this
   file and the decisions entry. The relay.md fold and the desk line are
   the next commit.)
1. **Record the origin class, enforce nothing.** The host's
   `webauthn.OriginCheck` returns the origin's class: code-trusted, which
   is the host's own exact `<label>.localhost:<port>`; hosted; or other.
   It also returns the BE and BS flags. The host keeps them with each
   approval. The assertion is already kept with the entry, so old entries
   can be classified later, and nothing in the log's format changes. The
   desk's History shows the class. This is new beside old: old hosts
   ignore the record. To roll back, drop the field.
2. **Enforce, behind `approve.code_trusted`.** The list and the confirm
   are as in "The TOTP-phishing persistence, cut". Add `dun-acp system
   pending|confirm`. trustkp's RP.Check accepts only code-trusted
   origins. The trust link pins only devices enrolled with a code-trusted
   approval.
   - New systems: on.
   - Existing systems: offered on each host's own desk.
   - Upgrade: a host that does not know the setting would still apply a
     TOTP-only add. So the setting is effective only when every host's
     version knows it. The desk says which hosts lag. Proven by a mixed
     old/new host test with the pinned old release (internal/testfixture).
   - Rollback: turn it off from a code-trusted desk.
3. **The local desk is the default on every computer.** dun-desk local
   (the re-arch). install.sh prints the loopback URL. desk.dun's landing
   page tells a visitor on a machine with a host to use that, and lets a
   machine without one install dun-desk.
4. **A watcher for the hosted desks.**
   - `dun-acp desk check <origin>` fetches what desk.dun, rc.desk.dun or
     dev.desk.dun serves and compares it with the channel manifest's
     hashes. Hosts run it on a timer; results go in the host's log, and
     the desk shows a mismatch.
   - It catches a swap that is not targeted: a breach that serves
     everyone. It does not catch a server that serves changed code to one
     person's cookie or IP.
   - Separately, CAA records with `accounturi` on the desk domains, so
     only dun's ACME account can get the wildcard.
5. **Later: shells for phones.** An app with the desk inside it (the
   design's "Later, an app"), an extension on the desktop, or an Isolated
   Web App when Chrome ships it without policy. Each gives the phone a
   code-trusted origin of its own, which the host's list can then name.

Not recommended: the pinning service worker, as an anchor or as a
tripwire (above).

## What it does not cover

- **A hosted-desk device stays the operator's while it is unlocked.**
  This holds on every host it reaches: prompts, asks, reads and the
  tunnel's plaintext. Increments 1–2 take away its persistence and its
  escalation, not its use. For a phone, the cover is a shell (increment
  5), or the person's own hostless or VPN desk. Hosts could offer a
  per-device "hosted-desk devices may not approve asks" setting.
  Recommended off by default, because it would make a phone a viewer.
- **CI.** The host's binary is CI's. A reproducible second build, checked
  before a release is signed, is the cover. It is not designed here.
- **A local process on the person's machine** that binds the gateway's
  port while the gateway is down gets the exact code-trusted origin. A
  passkey made device-bound on that machine would answer it. The host
  confirm at the shell, and the person reading the change on screen, are
  what remain. The same process can already read the person's files.

## The spike (`tools/spike-desk-integrity.mjs`)

```
CHROME=google-chrome node tools/spike-desk-integrity.mjs <work dir>
```

The spike uses one headless Chrome over raw CDP (the pattern of
tools/e2e-systems.mjs), killed by its PID. Its servers are Node http on
127.0.0.1:27900, :27910 and :27911, and CDP is on :27990. Its keys are
made in the run and never written. It exits 1 if an expectation fails.
On Chrome 159.0.8154.58, 19 of 19 expectations held:

- **Part A, the worker pin** (the rule-out above). The pin holds against
  changed assets and a forged manifest, and falls to:
  - the browser's own fetch of a changed worker script, about 1.8 s
    after a navigation with `updateViaCache: 'none'`. The old worker saw
    `updatefound`, warned its page and unregistered, and the hostile
    worker still took over;
  - a hard reload, with `updateViaCache: 'all'` and a year's max-age,
    where the swap itself was held back by the cache.
- **Part B, origin-attested approval** (the anchor above). The host's own
  desk approves, and the hosted desk cannot borrow its rpId, its
  credential or its frame. The hosted desk's own passkey verifies and is
  refused by origin. A same-host, other-port page is told apart only by
  the port.

**What the spike did not prove:**

- The 24 h cap.
- Firefox and Safari.
- `Clear-Site-Data`.
- The BE-flag rule. The virtual authenticator was not set to
  backup-eligible.
- The host side in Go. The verifier is the host's rule written in Node,
  not `internal/webauthn` with a class check.
- Anything of increments 2–5.
