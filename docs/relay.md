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

- **Relay** (`dun-relay`, in this repo, one Go binary): WebSocket
  mailboxes. A gateway dials out and claims its mailbox by signing a
  challenge with its key; devices dial the mailbox by its id (a hash of
  the gateway's public key). The relay forwards opaque frames between
  them. No keys, no content, no desk code. Self-hosting is the same
  binary with a config file.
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
- **Tiers** (the pay angle): free (rate limited, enough for prompts and
  terminals, video at low rates), paid (higher limits), self-hosted (no
  limits but the box's). Billing is later and outside the relay's data
  path.
- **Carl's own account**: unlimited, the same protocol as everyone's.

## Open questions

1. The desk origin's name: `app.dun.iodesystems.com`?
2. Free-tier limits, and whether video is in the free tier.
3. ~~Pairing~~: short codes, wormhole style, with the QR as the same code.
4. Accounts: per gateway key, or a person key that vouches for gateways?
5. Deploying `dun-relay` to hz (public) needs Carl's go-ahead.
