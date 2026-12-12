# Sessions and dund

Why the session service is built the way it is. Wire format: `event-protocol.md`.
Short rules about supervision: "Sessions, supervision and diagnosis" in
`decisions.md`. Code: `proto/`, `internal/dund/`, `internal/dundapi/`,
`cmd/dun/attach.go`.

## Shape and owner choices

- The engine is its own process (`dun --engine`), JSON lines over stdio. dund
  (`dun dund`, same binary) runs one engine per session as a child, numbers its
  events, and lets any number of clients attach. The TUI always attaches; it has
  no direct-spawn mode. Quitting the TUI leaves the session and its background
  jobs running.
- A session is visible only to its owner (the principal that created it).
  A session has a member list (owner only for now). Sharing is not built.
- **UI state is per (session, principal)**: read position, draft, sent-input
  history, open agent view, focus, collapsed blocks. It is shared by that
  user's devices and never by other users. **Session toggles are one value per
  session** (rephrase, suggest mode, docker, model, servers); their events say
  who changed them. Stored today: draft and sent history. Scroll position,
  agent scope and collapsed blocks are not.
- Local transport is a unix socket, 0600; the owner is `unix:<uid>` from
  SO_PEERCRED. A non-member gets "no such session", not "forbidden".
  Engine flags from clients pass an allowlist (`allowedFlags`, no `--key`, no
  `--resume`); the engine reads the saved key itself.
- Canon followed for the browser surface: one handler serves REST and GraphQL
  (huma + gat, `/api/v1`, `/api/graphql`), live events by graphql-transport-ws
  with an HMAC-gated subscribe, behind hz over HTTP only. Divergences, both
  recorded in `~/doc/patterns/caveats.md`: React Native + react-native-web
  instead of a plain web client (one codebase for web and phone), and OIDC
  validated in the daemon.

## Which TUI state belongs to whom

The test for moving the TUI onto dund was: can this state be rebuilt from
events?

- **Session** (every client the same, must come from events): conversation,
  streaming text, pending tool, branch, busy, the open ask, agents, jobs,
  skills and prompts, retry banner, queued count, context stats, model and
  provider, suggest mode.
- **Per user** (dund, per principal): draft, sent history, focus, selection,
  activity selection, agent scope, search, read position, ask selection in
  progress, suggestion list.
- **Local only**: viewport, caches, size, spinner, overlays and forms while
  open, mouse mode, idle clock, trace, replay.
- **Supervision** (dund's, not the TUI's): restart counters, whether the
  engine was ever up, reload.

A second client needed events the engine did not send: `user` (an echo of every
message taken, `queued` when mid-turn), `turn` (kind user or continue; a turn
started by a background wake has no message), `answered`, and `settings`
(model, provider, url, rephrase, suggest; a state type). Clients render from
these, never from what they themselves sent.

## seq, snapshot, restart

- **dund's `proto.Log` numbers events, not the engine**, so seq survives an
  engine restart. The Log keeps 20 000 events and the latest event of each
  state type.
- A subscriber asking after a seq the Log no longer holds (`ErrGap`), or from
  another **epoch** (every Log stamps one on its events; a dund restart makes a
  new Log, so old seqs mean nothing), gets a **snapshot** built from the
  session file instead. `history` therefore means "replace the scrollback",
  and clients must treat it so.
- **A backlog over 256 events (`maxReplay`) is also sent as a snapshot.** Root
  cause of the old "lost the session service" report: replaying a long
  session overflowed the connection's queue and `send` closed the connection
  silently. Now a slow subscriber is dropped with `ErrSlow` and resubscribes
  after its last seq, and `send` waits up to 10 s (logged) instead of closing.
- **Restart policy**: a crashed engine restarts with `--resume <id>`, at most 3
  per 2 minutes, then `engine{gave_up}`; the next command retries. A crash loop
  is reported, not hidden. A stop on request does not restart.
- Idle engines stop after 30 minutes with no subscriber, turn, ask, job or
  agent, and restart on the next command or subscribe. The same conversation
  resumes, so nothing is lost.
- Socket path limit is 107 bytes (per OS). A long `$DUN_HOME` puts the socket in
  `$XDG_RUNTIME_DIR/dund-<hash>.sock`; `--socket` overrides; a path still too
  long fails with a clear error.
- dund re-execs into a new build; running engines are adopted by the next
  dund and keep working through it (`engine-adoption.md`). Engines that
  cannot be adopted (an older build's stdio engines) are waited for as below.

## Reuse of idle sessions

Plain `dun` attaches to the workspace's newest session that has no client
attached and has the same engine args. dund decides, atomically
(`Create{ReuseIdle}`, a 30 s hold, `reuseHold`), so two `dun` starts cannot
take the same session. `/new` and `--new` ask for a fresh one. Consequences:
after `/model` (different engine args) plain `dun` makes a new session, and a
served web terminal also takes idle sessions. Suggestions are not generated
before the first user message and do not carry across /clear, /new and /resume.

## Coordinated upgrade

Goal (USER, 2026-10-24): "Why make the user do that themselves?" A new dund
build must not cut work short, and no one should have to coordinate it.

- dund broadcasts `upgrade {state, version, waiting, deadline}` to every
  connection. The TUI status row and the web banner name each wait and the key
  that ends it (ctrl+c, `/jobs kill`).
- Restart happens when idle, on `/upgrade now` or "Restart now", or after
  `upgradeGrace` (10 min).
- A restart that cuts work (also SIGTERM and a service restart) first
  writes each working session's `resume` to the registry, then interrupts
  turns with a reason (`Interrupt(reason)`); the next dund wakes only those
  sessions with a user message starting `[automatic] ` (`resumePrefix`),
  and the turn runs: it names the tool call in flight and the killed jobs
  with their commands. The marker is that text prefix, not a transcript
  tag. If the registry write fails, nothing is interrupted and the upgrade
  is `pending` again with the error (USER 2026-11-17).
- One continue per cut turn: a continued turn cut again (by a stop or a
  crash) gets a quiet `[dun]` note on the next start, not another wake.
- A sub-agent running at the stop is told to continue its task after the
  restart (restarted from its transcript first if it came back stopped);
  the parent's message says so.
- An open question does not hold the upgrade (Carl 2026-11-10). An
  engine that keeps it (Carl 2026-11-24, harness `replay.go`: the session
  has `<session>.pending.json` and the call has no result) is not
  interrupted, since an interrupt is the person cancelling the question:
  the engine's stop suspends it. Nothing is saved for dund to show; the
  next dund starts that engine (`reask`), which asks the question again
  with the same ids, and its answer is the call's result. No crash
  resume message for such a session; what else the stop cut goes as
  before, as a message that rides the answer. A model switch
  (`Restart`) and an engine crash take the same path. For an older
  engine, as before: the stop interrupts its turn and saves the question (the whole `Ask`) in
  the registry record (`ask`). The next dund shows it again as an open
  question in a turn — appended to the session's log, and in the snapshot
  a reconnecting client gets — and does not wake the agent. The answer
  wakes it with `[automatic] Answer to your question "<q>": <answer>` (a new
  message, not the ask_user result); an interrupt ends the shown turn and
  leaves the agent a quiet `[dun]` note. Anything else the stop cut (killed
  jobs, stopped sub-agents) rides with the answer or the note. Jobs and
  sub-agents beside the question still hold the upgrade; a mount question
  still holds it too.
- A transcript that ends mid-turn and is under 30 minutes old at start is a
  crash and is woken the same way (`crashWindow`).
- While an upgrade is pending, dund starts no turn (Carl 2026-11-10). The
  wrap-up notice to a running turn is quiet (`ServiceNotice{quiet}`); an
  idle session with jobs or sub-agents the upgrade waits for is woken by it,
  once per pending upgrade, to wrap them up; the "did not happen" notice is
  quiet; a session with nothing running is not told.
  Scheduled messages and loops are held: an entry keeps its time in
  `schedule.json` and fires once when the hold ends — at the next dund's
  start, or at once when the upgrade fails — however many runs it missed.
- Automatic launches wait for the new build (USER 2026-11-17). A message no
  person typed (`User.Auto`: dun mcp's `dun_start`/`dun_send`) is kept in the
  registry and sent after the restart (at least once);
  the sender gets `ack {queued}` and dun mcp returns `queued: …`. A message a
  person types starts its turn at once. Each engine is held
  (`upgrade_hold`): its own wakes — a finished job, a peer's `dun_msg`, a
  server's wake, an escalated aside — start no turn; the news goes into the
  conversation and `wake_held` tells dund, which wakes the session after the
  restart. A failed upgrade lifts the hold and sends what was kept.
- The TUI re-execs into its own binary when that is dund's new build; the web
  app reloads on a new build.

## Release and source channels

How a binary was built is its channel; there is no config key. A release
build (`make release`, install.sh) checks the signed manifest daily and
installs newer releases over its own file; `/upgrade off|on` stops and
restarts that check. A source build (`make install`, `make
install-launcher`) rebuilds itself from its checkout and never updates from
releases on its own.

- `/upgrade --channel=release` on a source build installs the newest
  release now: verified with the release key, refused if the manifest is
  older than one seen before (replay), but not refused when the release is
  older than this build (`v0.4.1-30-g…` → `v0.4.1`). Both versions are
  shown. It goes over this binary's file; the launcher's binary
  (`~/.cache/dun/dun`, `$DUN_BIN`) is left alone and the release goes to
  install.sh's path (`~/.local/bin/dun`, `$DUN_INSTALL_DIR`). A `dun` earlier
  on PATH that would run instead (the launcher script, usually) is named in
  a warning and never removed. Afterwards plain `/upgrade` follows releases.
- `/upgrade --channel=source` on a release build downloads and builds
  nothing; it says to run `make install` in the dun checkout.
- `--channel=` the channel this dun is already on is plain `/upgrade`; any
  other value is refused.

## Client state

dund's session list (`sessions`, `GET /api/v1/sessions`) says what each
session's engine does and who follows it, so a client can see an editor
waiting on a turn dun does not run: `state` (busy, asking, idle; from
`turn_state`), `last_event` and `last_event_at` (the engine's last event,
from `track`), and `clients`.

- **Channel: a `client_state` command on the client's own dund connection**
  (proto.ClientState: kind tui|acp, the ACP editor's clientInfo, pending
  prompts and the oldest's time). The TUI sends it once after it subscribes;
  the ACP bridge after it subscribes, on each new link, and at each change of
  its pending prompts, from one goroutine (internal/acp/watch.go), so states
  arrive in order and never hold up the event reader. dund keeps the last one
  per connection and session and drops it when that connection detaches,
  leaves or closes: no stale entry outlives its client. An attached client
  that sent none shows as `headless`.
- Not chosen: fields on `subscribe` (one-shot; pending changes after it), the
  engine-bound control `editor` (the engine holds the offer, but dund lists
  sessions without asking engines, and a stopped engine would lose it), and
  dund inferring pending prompts (only the bridge knows which editor prompts
  wait: dun queues messages, it does not hold a prompt open).
- `SessionSummary.Spinning`: pending > 0, state not busy or asking, and no
  event for 30s (proto.SpinAfter). `/sessions` and `dun sessions` show it.
- Compatibility: an older dund does not know `client_state`, forwards it to
  the engine as any other command, and the engine's input loop ignores an
  unknown type (cmd/dun/inputstream.go): no error, no state shown.
- **Builds** (Carl 2026-12-09): each client's `version` is the build its
  connection's `hello` named, filled by dund when it lists (a hello before
  or after the `client_state` counts; none, ""). The summary's `engine` is
  the running engine's build: its link hello's at attach or adoption, then
  its `ready`'s. `dun dund version` prints the installed build beside
  dund's (hello), each live session's engine's and each client's, marks
  the ones that differ STALE with the one-line fix (bridge: restart the
  agent in the editor; engine: `/upgrade now` or a new session; dund: its
  pending upgrade, else what starts one), and says so when dund does not
  answer. `--json` prints the same report. Headless clients and stopped
  sessions with no client are left out; a bridge shows only once it has a
  session.

## Remote API

- **Named API tokens**: `dund token create <name>` prints a `dun_n_...` bearer
  once (list: `dund token list`, end it: `dund token revoke <name>`; also
  `dun dund token ...`). Each acts as the owner, like the admin token (plain
  `dund token`, unchanged); no scopes. Only SHA-256 is kept in
  `dund/api-tokens.json` (0600, atomic write). dund re-reads the file on each
  request, so revocation is immediate. Last-used is not tracked (a write per
  request).
- **gat calls operations in-process, so huma per-operation middleware does not
  run for GraphQL** (found by a test, then confirmed in gwag). gwag v2.1.3
  fixed this for later releases; dund keeps its own defence regardless: one
  HTTP middleware in front of all of `/api` checks the token, and handlers
  refuse an empty principal (`internal/dundapi/api.go`).
- `sessionEvents` is one handler on three surfaces (`gat.RegisterSSE`): SSE at
  `/api/v1/session-events`, `Subscription.dund_sessionEvents` over
  graphql-transport-ws, and gRPC (not served). gwag checks the token before
  the handler on every surface (401 / error frame 401 / Unauthenticated), so no
  handler runs unauthenticated. REST SSE needs the bearer and the HMAC from
  `subscribeToken` (principal|session|ts, in-memory secret, +/-5 min). The
  WS upgrade skips the bearer check but queries over the socket still find no
  principal. Replay-after-seq comes from dund's Log, because gat's pubsub keeps
  no history. A long-poll (`pollSessionEvents`) stays for simple clients.
- **Loopback needs a token too.** Loopback TCP is reachable by every local
  user. The local token (`dun dund token`) is generated into `$DUN_HOME`, only
  its SHA-256 is stored, and it is compared in constant time. The 0600 unix
  socket keeps peer-uid auth.
- The server URL in the app defaults to the hz name and can be overridden in
  Settings; this is how a standalone install is reached.
- **The listener is turned on at runtime**: `dun dund enable web [--addr]`,
  `disable web`, `enable tui`, `disable tui`, saved in `dund/web.json`. One
  listener serves the chooser at `/`, the web app at `/web`, the TUI at
  `/tui` and the API at root; pages need the session cookie from
  `/auth/signin` (decisions.md, "dund's HTTP listener"). `/peer` is other
  dunds' WebSocket, open, authenticated by its own handshake
  (multi-host.md).
  Without `--web-root`, a source build serves the client `make web` (and
  `make install`, when stale) put in `$XDG_DATA_HOME/dun/web`.

## Reaching the web listener: LAN, VPN, hz, cloudflared

A cookie is scoped to a host name, not a port, so dund's sign-in cookie
goes to every server on the name the browser used. dund never sets a
Domain: the cookie is host-only, for the name the browser is looking at, and
each session is bound to that name (with its port). A cookie that arrives
under another name is refused (401). Over https the cookie is `Secure`
and named `__Host-dun_session`.

- **Loopback** (`http://127.0.0.1:20003`, `localhost`, `::1`): pages are
  sent to `http://dun.localhost:20003` before sign-in. Browsers resolve
  `*.localhost` to loopback, and no other local server answers to
  `dun.localhost`. The API (`/api/*`, `/healthz`, releases) is not
  redirected; bearer clients go on using `127.0.0.1`.
- **LAN or a VPN's LAN by IP** (`http://192.168.1.76:20003`): allowed, with
  a warning on the sign-in page, the chooser and `enable tui`: every other
  server on that IP gets the cookie. Use a host name (a DNS or
  `/etc/hosts` name only dund serves), or https through a proxy.
- **hz or any reverse proxy on the box**: it connects from loopback, so
  dund believes its `X-Forwarded-Proto` (https). It does NOT believe
  `X-Forwarded-Host` from loopback: cloudflared also connects from
  loopback and passes a client's own `X-Forwarded-Host` through. A proxy
  that keeps the browser's `Host` needs nothing; one that rewrites `Host`
  and names the real one in `X-Forwarded-Host` (or `Forwarded: host=`)
  needs `--trust-proxy 127.0.0.1`. With several values, the last (the
  closest proxy's) is taken. A loopback request that names a client
  (`X-Forwarded-For`, `CF-Connecting-IP`, `Forwarded`) is not sent to
  `dun.localhost`: that browser is on another machine.
- **A proxy on another machine**: `dun dund enable web --trust-proxy
  10.0.0.5` (or a CIDR; repeatable; it replaces the saved list, and
  `--trust-proxy=` clears it). Saved in `web.json` as `trusted_proxies`.
  From any other peer, `X-Forwarded-*` is ignored: a client cannot claim
  https or another host.
- **Origin checks compare scheme and host**: a page on `http://H` is not
  `https://H`, although some browsers treat the two as one site.
- **The limit of `dun.localhost`**: it keeps the cookie from ordinary
  local servers on `localhost`/`127.0.0.1`. It does not protect against a
  hostile local process: that process can send the browser to itself on
  `dun.localhost` as well, or replay a cookie with a forged `Host`. Real
  isolation from other local processes needs https and the `__Host-`
  cookie.
- **cloudflared** (on the box, so from loopback): by default it passes the
  public hostname as `Host` and sends no `X-Forwarded-Host`; Cloudflare
  sets `X-Forwarded-Proto` and `CF-Visitor`, which dund reads as https.
  Leave `originRequest.httpHostHeader` unset. If it names another host
  (`localhost:20003`), `Host` is no longer what the browser used: the
  Origin checks then refuse `/tui`'s WebSocket and the sign-in form (the
  403 names both hosts). Set it to the public hostname, or unset it.
  A quick tunnel (`cloudflared tunnel --url http://127.0.0.1:20003`) needs
  no `--trust-proxy`. Pair a phone through it with `dun dund enable web
  --url https://<name>.trycloudflare.com --token` (decisions.md, "Pair a
  phone by QR").

## Sign-in (OIDC)

Decided by the USER 2026-10-21, modelled on corrallm (`internal/dundapi/oidc.go`):

- dund runs `/auth/login` to the provider (Zitadel) with PKCE and **auth method
  None**. A client with no secret is refused Basic auth, so `client_id` goes in
  the body (`oauth2.AuthStyleInParams`).
- The callback verifies the ID token (audience = client id, nonce,
  `email_verified`) and checks an email allow-list. **Every allowed person maps
  to the unix owner**, so the phone sees the TUI's sessions. dund then mints its
  own sign-in token (hashed), returned in the URL **fragment**, never a query,
  because servers and proxies log queries.
- The issuer must byte-match the provider's (go-oidc compares exactly; no
  trailing slash). The phone app goes through dund's `https` callback too, so
  the provider needs one redirect URI only.
- No Zitadel admin credential exists anywhere; the provider app is created by
  hand in the console.
- corrallm probes the authorize endpoint (302 good; 400 app-not-found or
  redirect-uri-missing bad) as a preflight. dund does not.

## Scheduled messages and loops

dund keeps `/schedule` and `/loop` entries (`<dund dir>/schedule.json`) and
fires them as user messages through `session.send`, so they arrive with no
client attached, wake a reaped engine and survive a dund restart. Reasoning:
`scheduling.md`.

## Slash commands are data

The engine publishes its commands in a `commands` event (name, usage,
description, choices, group, route, current toggle state) and routes typed
lines itself (control `slash` to `routeSlash`). The TUI, web palette and phone
all use that router, so a command added to the engine reaches every client.
The TUI keeps only commands that need the terminal (help, config, model,
context, reload, mouse, resume, trace, reconnect, skill,
exit, and the `/mcp add` form); a test pins that none of them shadows an engine
command. Provider management follows the same split: `applyProviderOp` is the
one implementation, called directly by the TUI (it must work when no engine
starts) and through control `provider` for web and phone.

dund has commands of its own for what is its state, not an engine's
(`/sessions`, `/persist`, `/who`, `/ps`, `/dund`, `/reconnect`,
`/upgrade`, `/new`, `/resume`): listed in its `hello` reply, run with
`dund_command`, answered with text (`internal/dund/commands.go`;
`docs/acp.md` "dund's commands"). The ACP bridge offers them beside the
engine's; the TUI keeps its own screens for them. `/new` and `/resume
<id>` make or find a session and name it in `dund_reply`'s `open`, for a
client that can switch to open; an ACP editor cannot be switched by its
agent, so it is told the id and stays on its session.

`ask_user` needs at least two options and a `recommended` one (not for
multi-select), else the call fails back to the model (USER). The TUI marks and
preselects it; the web stars it.

## When dund stops answering (2026-12-11)

On Carl's Mac a dund up two days stopped answering its socket while
alive: every client hung, `dun acp` showed the desk only "the connection
closed", and nothing in the log said why. What now holds:

- **dund watches itself** (`internal/dund/watchdog.go`, armed by `serve`).
  Every 10 s it dials its own socket's path and says hello, as a client
  does; the reply must name this pid (`HelloReply.PID`). Unanswered (or
  failing) for 60 s, counted from the first unanswered probe so a
  suspended machine is not a hang, it writes every goroutine's stack to
  its log, removes its socket and pidfile when they are still its own, and
  exits 70. systemd's `Restart=on-failure` and launchd's
  `KeepAlive.SuccessfulExit=false` restart it; without a service the next
  `dun` starts one. Engines on the link run on and are adopted
  (`engine-adoption.md`). `DUND_WATCHDOG=off` disarms it.
- **One session cannot hold everyone.** A list (ListSessions, the
  workspace list) takes its sessions' summaries together within 250 ms; a
  session whose locks are held shows its last summary, and its summary
  goes on in the background, one at a time. Hello's busy flag is bounded
  the same way (past the wait it says busy). A lock held 60 s writes every
  goroutine's stack to the log, naming the session, at most once in ten
  minutes. A transcript is read once to know whether anything was asked
  in it (`harness.fileAsked`'s cache), not on every list.
- **At most 4 engine starts at once** (`maxEngineStarts`): ~60 resumes in
  one second had started 60 engines together. The rest wait their turn,
  said in the log, outside the session's lock.
- **The pidfile is locked** (flock) by its dund for its life
  (`internal/dundcli/pidlock.go`). A zombie or a process that reused the
  pid no longer counts as running; an unlocked pidfile counts only when it
  names a live, non-zombie `dund serve` (an older build takes no lock). The
  lock is handed across an in-place re-exec. A second start that is
  refused says whether the running one answers. The TUI starts dund
  through `sh … &`, so dund is never its child (a re-exec'd TUI never
  reaped it).
- **Clients say it in 15 s** (`dundcli.HelloWait`): an unanswered hello is
  "dund isn't answering at <sock> (since <t>); …; run `dun doctor`" — in
  `dun acp` the JSON-RPC error of session/new or session/load. `dun
  doctor` adds whether the pidfile's process exists, its age, and when
  dund.log last moved, with its last line.
- **Overdue schedule entries are staggered**: 4 a look, the rest 15 s
  apart; a loop's missed runs are not caught up. A firing whose session is
  not in the registry is held 10 minutes, not dropped (a forget drops it).
- **A reopened rag set is worked on its open Store**: raglit's Runner
  keeps a Worker per index name, so ragd names a reopened index
  `<name>#<n>` to the runners (`storeSubset`); before, every job queued
  in it failed at once with "sql: database is closed".
