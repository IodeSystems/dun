# beta.dun on hz: the staging environment

Carl 2026-12-12: "think of it like the beta channel where you can publish a
beta and I can try it out before we release". Every dev that passes CI is
published, unsigned, to the **unstable** channel (docs/relay.md
"Channels"; it was called beta until beta became the signed release
candidates, Carl 2026-12-17); this folder is the staging box that runs
it: `beta.dun.iodesystems.com`, public (no VPN), on hz (192.168.1.160).
The box keeps its name (beta.dun, the `dun-beta` user and units); what it
follows is the unstable channel.

**From the old beta builds.** Nothing to do. Builds from before three
channels (`vX.Y.Z-beta.N`) read the old prerelease tagged beta, and CI
publishes each dev build there too for the transition (docs/relay.md
"Channels"), so they update to the new builds on their own; the new build
reads the old update.json's "beta" as unstable, and the units installed
then (`--channel beta`) keep working: run by a unit, `--channel beta` on
a home that came from the old beta still means unstable. The units here
name no channel (each home's update.json keeps it); copy them in at the
next convenient moment.

It is app.dun's layout again, with nothing shared:

| | app.dun (prod) | beta.dun (staging) |
|---|---|---|
| OS user | `dun-app` (+ `dun-app-upd`), system units | `dun-beta`, user units (linger) |
| relay + app | `dun-app.service`, 192.168.1.160:7490 | `dun-beta-app.service`, 192.168.1.160:7491 |
| its state | /var/lib/dun-app/state | /home/dun-beta/app/home (relay/ in it) |
| operator (invite) key | Carl's prod key, off hz | a beta key of its own, off hz |
| gateway host | Carl's own hosts | `dun-beta-host.service` (hz-beta), loopback 127.0.0.1:7497, projects in /home/dun-beta/projects |
| updates | signed releases, hourly | channel unstable, every 10 min |

The two relays never share a port, a user, a file or a key, and a host
paired to one is never a host of the other. The beta system made at
beta.dun is a new system: the browser keeps beta.dun's devices apart from
app.dun's (another origin).

Files here: `systemd/` (the user units), `app.env` and `host.env` (their
environment), `first-install.sh` (step 3). The commands below are the
exact ones; each says where it runs.

## One-time setup

**1. The user** (hz, sudo):

```sh
sudo useradd --create-home --shell /bin/bash --user-group dun-beta
sudo loginctl enable-linger dun-beta
```

No groups, no sudo. Its home is the sandbox: the agents run as it, in
`/home/dun-beta/projects`.

**2. The folders and files** (hz, as dun-beta: `sudo -iu dun-beta`, then
`export XDG_RUNTIME_DIR=/run/user/$(id -u)` so `systemctl --user` reaches
its manager under sudo). From
a checkout of this repo copied to `/home/dun-beta/src` (or `scp` the
folder `tools/hz/staging` alone):

```sh
mkdir -p ~/app/bin ~/app/home/relay ~/host/bin ~/host/home ~/host/dun ~/projects ~/staging ~/.config/systemd/user
chmod 700 ~/app ~/host
cp ~/src/tools/hz/staging/app.env ~/src/tools/hz/staging/host.env ~/staging/
cp ~/src/tools/hz/staging/systemd/* ~/.config/systemd/user/
head -c 32 /dev/urandom | base64 > ~/app/metrics.token && chmod 600 ~/app/metrics.token
```

**3. The first install from the unstable manifest.** On a dev machine
first, check that the archive is what CI built from dev (GitHub's build
provenance; nothing signs an unstable build):

```sh
curl -fsSLO https://github.com/IodeSystems/dun/releases/download/unstable/dun-acp_linux_amd64.tar.gz
gh attestation verify dun-acp_linux_amd64.tar.gz -R IodeSystems/dun
```

Then on hz, as dun-beta, one binary per instance (each has its own update
timer and its own `dun-acp.prev`):

```sh
sh ~/src/tools/hz/staging/first-install.sh ~/app
sh ~/src/tools/hz/staging/first-install.sh ~/host
```

Each prints `dun-acp <version> (unstable: built by CI from dev,
unsigned)`, the version being the newest tag plus a dev suffix
(`vX.Y.Z-rc.N.dev.M.g<sha>` after an rc, `vX.Y.Z-dev.M.g<sha>` after a
final; docs/relay.md "Channels").

**4. The beta operator key** (on Carl's machine, never on hz). A key of
its own, in a home of its own, so an invite for beta.dun never admits
anyone to app.dun and the other way round:

```sh
DUN_ACP_HOME=~/.config/dun-acp-beta-operator dun-acp relay keygen
```

It prints the public key. On hz, as dun-beta, put that one line in the
relay's keys file:

```sh
echo '<the public key>' > ~/app/invite-keys
```

**5. Sign-in (mail).** beta.dun's users sign in as app.dun's do (an
invite, the system's passphrase and TOTP; docs/relay.md "Signing in on
another device", "Users"). Confirming an email needs a mailer; without
`~/app/home/relay/mail.json` the relay mails nothing and emails stay
unconfirmed, which gates nothing (the invite is the approval). Leave it
out to start. If staging should mail, give it a SendGrid key of its own
(not prod's) in `mail.json` beside `admissions.json`, as docs/relay.md
"Users" describes.

**6. The relay and app**, then the route (below) from the homelab-horizon
owner:

```sh
systemctl --user daemon-reload
systemctl --user enable --now dun-beta-app.service dun-beta-app-update.timer
curl -fsS http://192.168.1.160:7491/healthz            # ok
curl -fsS https://beta.dun.iodesystems.com/relay/info  # once the route is up: "invite": true
```

**7. The beta system and its host.** On Carl's machine, an invite for
himself:

```sh
DUN_ACP_HOME=~/.config/dun-acp-beta-operator dun-acp relay invite --user carl --email <carl's email> --name Carl --note beta.dun
```

Open https://beta.dun.iodesystems.com, **Create a system** with that
invite (its own name, passphrase and authenticator entry: label it "beta"
in the authenticator). Then **Add host** in the app: it shows a pairing
code. On hz, as dun-beta, within the code's lifetime:

```sh
set -a; . ~/staging/host.env; set +a
~/host/bin/dun-acp pair <CODE> --relay https://beta.dun.iodesystems.com --name hz-beta
systemctl --user enable --now dun-beta-host.service dun-beta-host-update.timer
~/host/bin/dun-acp agents install dun     # the managed dun, from the unstable channel
```

The app vouches for the host when it pairs, so the host needs no invite.

**8. The engine's settings.** The managed dun reads `DUN_HOME`
(`~/host/dun`). Give it staging's own provider keys there (its
`config.json`, as on any dun), not the ones Carl's own hosts use, and put
throwaway repositories in `~/projects`. A session's files are reachable
only inside its working folder.

From then on each green dev is on beta.dun within about 10 minutes of CI
publishing it: the relay and app, the host's dun-acp and its managed dun.

## Day to day

As dun-beta on hz. Each instance's commands need its home: `app` is
`DUN_ACP_HOME=~/app/home ~/app/bin/dun-acp`, `host` is `set -a; .
~/staging/host.env; set +a` then `~/host/bin/dun-acp`.

```sh
systemctl --user list-timers 'dun-beta-*'
journalctl --user -u dun-beta-app-update -u dun-beta-host-update -n 50
tail ~/app/home/update.log ~/host/home/update.log
DUN_ACP_HOME=~/app/home ~/app/bin/dun-acp update --check    # this build and the newest
```

- **Hold a build**: `systemctl --user disable --now dun-beta-app-update.timer`
  (or `-host-`); `enable --now` to follow again.
- **Roll back** one instance: `DUN_ACP_HOME=~/app/home ~/app/bin/dun-acp
  update --rollback --restart systemd --unit dun-beta-app` (disable its
  timer first to stay back). The managed dun, with host.env loaded:
  `~/host/bin/dun-acp agents rollback dun`.
- **Leave unstable** on an instance (try the rc or the release there),
  with host.env loaded: `~/host/bin/dun-acp update --channel beta
  --restart systemd --unit dun-beta-host` installs the newest signed
  release candidate (`--channel release`: the newest signed release),
  though its version is lower than the unstable build's, and the managed
  dun's too; the timer then follows that channel. `--channel unstable`
  goes back. (Typed in a terminal, `--channel beta` is the release
  candidates even on a home from the old beta. The units here name no
  channel, so the timer keeps what was chosen; an old unit's `--channel
  beta` would set the release candidates at its next run: copy the units
  first.)

## Routes for the homelab-horizon owner

beta.dun.iodesystems.com, the same shape as app.dun's route:

1. DNS: `beta.dun.iodesystems.com` to the public front door, as
   `app.dun.iodesystems.com` is; a TLS certificate for it.
2. HTTPS `beta.dun.iodesystems.com` → HTTP `192.168.1.160:7491`, public
   (no VPN).
3. WebSocket upgrades passed through on `/relay/host`, `/relay/dev/…` and
   `/relay/pair`; not buffered, not compressed; tunnel/idle timeout 1 h or
   more, client and server timeouts at least 75 s.
4. `X-Forwarded-Proto: https` and `X-Forwarded-Host` set.
5. Health check `GET /healthz` (answers `ok`).
6. `/metrics` not exposed publicly (the VPN only, with its token).
7. Not now: STUN for WebRTC (UDP to a port of its own, e.g. 3479, with
   `--stun-addr :3479` in the unit), as app.dun's is not on yet either.

## What staging is (and is not)

Whatever lands on dev runs here, on a public box, within minutes and
unsigned (docs/decisions.md, 2026-12-12). What keeps that acceptable: the
`dun-beta` user holds no prod state and no prod key, the relay's invite
key is staging's own and stays off hz, the commit is one CI passed, and
releases stay signed by Carl. Do not pair a host with real work to
beta.dun, and do not give its dun keys that matter.

The beta relay's `/install.sh` installs the newest **release**, not the
unstable build: hosts set up with it follow releases. The beta host is set up by
hand (step 7).
