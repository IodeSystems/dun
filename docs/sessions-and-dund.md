# Sessions and dund

Why the session service is built the way it is. Wire format: `event-protocol.md`.
Short rules about supervision: "Sessions, supervision and diagnosis" in
`decisions.md`. Code: `proto/`, `internal/dund/`, `internal/dundcli/`,
`cmd/dun/attach.go`.

## Shape and owner choices

- The engine is its own process (`dun --engine`), JSON lines over stdio. dund
  (`dun dund`, same binary) runs one engine per session as a child, numbers its
  events, and lets any number of clients attach. The TUI always attaches; it has
  no direct-spawn mode. Quitting the TUI leaves the session and its background
  jobs running.
- **One engine writes a transcript.** Each engine holds a flock on
  `<id>.lock` beside the session file for its life: shared for `dun
  --engine` (dund's; two overlap in a restart's handoff), exclusive for a
  standalone `dun -p` (harness.LockSession). `dun --continue -p` or
  `--resume` on a session an engine runs on exits 1, naming the session;
  an engine refuses a session a `-p` runs on the same way. The kernel
  drops the lock with the process. An engine older than the lock takes
  none, and is not seen.
- A session is visible only to its owner (the principal that created it).
  A session has a member list (owner only for now). Sharing is not built.
- **UI state is per (session, principal)**: read position, draft, sent-input
  history, focus, collapsed blocks. It is shared by that
  user's devices and never by other users. **Session toggles are one value per
  session** (rephrase, suggest mode, docker, model, servers); their events say
  who changed them. Stored today: draft and sent history. Scroll position
  and collapsed blocks are not.
- Local transport is a unix socket, 0600; the owner is `unix:<uid>` from
  SO_PEERCRED. A non-member gets "no such session", not "forbidden".
  Engine flags from clients pass an allowlist (`allowedFlags`, no `--key`, no
  `--resume`); the engine reads the saved key itself.
- dund has no browser or phone surface since 2026-12-12 (decisions.md,
  "The web client, dund's remote access and the native app are removed"):
  its HTTP API (huma and GraphQL), the web client it served, `/tui`,
  sign-in, OIDC and phone pairing went. dun-acp (`dun-acp.md`) is the way to
  a session from a browser or a phone, reaching dund through `dun acp`.

## Which TUI state belongs to whom

The test for moving the TUI onto dund was: can this state be rebuilt from
events?

- **Session** (every client the same, must come from events): conversation,
  streaming text, pending tool, branch, busy, the open ask, agents, jobs,
  skills and prompts, retry banner, queued count, context stats, model and
  provider, suggest mode.
- **Per user** (dund, per principal): draft, sent history, focus, selection,
  activity selection, search, read position, ask selection in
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
  is reported, not hidden. A stop on request does not restart. Given up,
  nothing restarts it for its queued work (the plan queue owes a given-up
  owner nothing): the session's log says once "The engine gave up after N
  restarts; M items wait. Send a message or restart to retry.", and a
  parent waits on, as before. The person's message, answer or restart
  clears it (personRetry), and dund's own sends do not.
- **A start that fails** is `engine{start_failed}` with its reason, not
  `gave_up` (docs/notes/work-queue-pull.md "One start owner", increment
  2). What waits stays queued; the send of it did not fail. dund.log has
  a line for each. The session is not tried again until new work, a
  restart or the person's send. dund closing is no failure: nothing is
  said. dun-acp fails no prompt for it and tells the client
  (`_dun/start_failed`, docs/dun-acp.md "A failed start"); the desk and
  the TUI say "The engine did not start: <reason>. Your message waits."
  When a later start delivers it, the reply lands as any. The event
  says whether the person's item waits first (`person`). A `dun -p` run
  ends with it, exit 1: "the engine did not start: <reason>. The message
  is saved; `dun --resume <id>` resumes it."
- **The plans loop starts every engine dund starts for work**, roots
  too (increment 2): an offer, an engine's exit after a stop, a crash's
  restart timer and dund's notes after a restart only kick it. One rule,
  mayStart, decides: not forgotten, not a client's engine that ended,
  not given up, its last start not failed, not paused unless the
  person's own item is at the head. A root has no cap and no slot; the
  person's item at an owner's head takes a slot past the cap and a
  pause. A viewer (Poll, Stream, subscribe) starts no session mayStart
  refuses. Direct starts left, each named: Restart, a config switch and
  moveEngine (person verbs and an engine move: adopt.go); a viewer
  (through mayStart); planGate's start for a control (its failure its
  sender's); sendNow for an engine on push and a client's engine (Remove
  after v0.27.x for push). A crashed owner keeps its slot for its
  restart; barred since (mayStart: a budget's pause in the restart
  delay), it gives the slot back (OwnerNow.Barred). Under an upgrade's
  hold a root whose items are all automatic starts nothing (owedNow,
  upgradeHeld).
- Idle engines stop after 30 minutes with no subscriber, turn, ask, job or
  agent, and restart on the next command or subscribe. The same conversation
  resumes, so nothing is lost.
- Socket path limit is 107 bytes (per OS). A long `$DUN_HOME` puts the socket in
  `$XDG_RUNTIME_DIR/dund-<hash>.sock`, else `<temp>/dun-<uid>/dund-<hash>.sock`
  (private, 0700; `ctl.HomeSocket`). Before v0.27 the second was in the
  shared temp dir; clients try it after, until v0.27.x is past
  (`ctl.HomeSocketPaths`). `--socket` overrides; a path still too long fails
  with a clear error.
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

## Client-run sessions (Carl 2026-12-29, `dun -p` shape A')

dund's half of `dun -p` as a dund client (docs/notes/coordinators-and-asks.md,
"`dun -p` and dund", increment 2). Code: `internal/dund/clientrun.go`. Its
client: `dun -p`, by default (increment 4; `cmd/dun/headless_dund.go`).

- **dun -p goes through a running dund; it never starts one.** It dials
  the dund of its DUN_HOME (`dundcli.DialRunning`). With none answering it
  runs standalone and says nothing: a dund a script, CI, cron or a
  systemd scope started would outlive it, and one started in the
  person's `~/.dun` would resume and adopt their sessions. The TUI's
  `dundcli.Dial` still starts one.
- **Standalone, said nothing:** no dund answers; inside a session
  (`DUN_SESSION` or `DUN_CTL` set: an agent's bash, whose `-p` through
  dund would be its session's spawn, which the folder lock or a spent
  budget withholds while the parent's turn waits on it; a desk terminal,
  whose `DUN_CTL` is the gateway's, always runs standalone); a process in
  a session's tree whose environment says nothing (a hook, an MCP
  server, `env -i`: dund finds the session by `callerSession` and
  refuses a client-owned Create with `proto.ErrClientRunNested`); an
  older dund (no `client_run` or `quiet_jobs`); an upgrade pending
  (Hello's `upgrade`, or dund refuses the Create with
  `proto.ErrClientRunUpgrade`: the upgrade waits for every client run, so
  a stream of them would hold it off without bound); dund closing the
  connection at the Create (an upgrade's drain), or acking it
  `proto.ErrServiceClosing` (shutting down); `DUN_P_DUND=0`, the way
  back for one release (remove after v0.28.x). With `DUN_P_DUND=1` each
  says why. A failed hello says why; so does one unanswered in
  `dundcli.HelloWait` (15s: a wedged dund), and a Create unanswered in
  `createWait` (1 min: dund acks after the engine's start slot, unbounded
  on a busy box, and its handshake; past a minute a standalone run starts
  sooner than the queue), then the run is standalone. A session dund
  makes after the run gave up ends with its connection (`conn.own`). Its
  engine's start beside the standalone run's in a `--worktree` run is two
  dun starts in one repo, as sub-agents started together are: each adds
  its own worktree (a unique dir and branch), and housekeeping removes no
  tree touched in the last hour (`liveGrace`), so the run does not wait
  for it.
- **A root `-p` lives in the person's dund.** The desk shows its session;
  a desk Stop all, or a dund stop or restart, ends it as it ends any of
  that dund's sessions (the run exits 1 at the dropped connection).
- **The client's run.** Hello; Create with its Env, its own binary as Exe, the
  TUI's engine flags (`tui.EngineArgs`) and `client_owned`; the task as a
  user message; the session's events read by dun mcp's follower and fed
  to the standalone run's printer. It ends at the first `tree_settled`
  after its first turn. The engine gets the run's key through Create's
  Env, as standalone.
- **Its end.** The run's leave (`Leave` from the owning connection) ends
  the session and its tree; dund acks it after, and the run exits after
  the ack, so a resume right after finds the session closed. ctrl-c sends
  the leave (`keep_jobs`, below) and exits 1; a second ctrl-c closes the
  connection. The run
  waits for the ack at most `proto.TreeStopWait` (dund's bound on the
  engine's stop-all answer) and 30s, then closes the connection. The
  engine's exit before the first turn ends (a crash: `restarting`;
  `stopped`, `stopping`) or a start given up is exit 1, "the engine
  exited: <reason>", as a standalone engine's exit is. A move to a new
  engine (`EngineState.Move` on its stopping, until the next `started`)
  is no exit. A failure says
  `resume with: dun --workspace <ws> --resume <id> -p ...`, with
  `--worktree` after a `--worktree` run: the transcript is the
  workspace's either way, and the resume reuses the worktree its edits
  are in (harness.ReuseWorktree).
- **--timeout, as standalone.** The run passes `--timeout` and
  `--timeout-grace` to the engine. A client run's engine (`DUN_P_CLIENT=1`)
  runs them as the run's clock (`runClock`, turnclock.go), as a standalone
  one-shot does: every turn spends from it, an ask pauses it, the model is
  told at the budget, the grace follows, then the turn is cut; 0 is none.
  Another engine takes `--timeout` as one turn's bound. The clock is the
  engine's: the engine is the client's own build, and both marks (tell
  the model, cut the turn) act in it. It starts at the first turn, as
  standalone's: the client's dial and create are not on it (ctrl-c cuts
  them; the dial has its own waits), so a slow start on a busy box spends
  none of the budget. A restart of the session's engine (a
  model or sandbox switch, `/reconnect`) starts a new engine, and its
  clock starts again at the full `--timeout`.
- **`DUN_P_CLIENT=1`** (proto.ClientRunEnv) makes the engine ask the main
  agent's questions in the turn (harness `AsksInTurn`), as a standalone
  `-p` does, not as plan nodes: the printer reads the answer on stdin.
  dund sets it from `client_owned`, and drops a client's own; never a
  flag: the engine is the client's build, whatever dund's is.
- **The flags.** A run with a flag the table does not carry runs
  standalone, and says so only when `DUN_P_DUND=1` asked for dund. A
  script or test that starts a dund for its `-p` runs stops it by its
  pidfile's PID; one that wants no dund sets `DUN_P_DUND=0`, with why.

  | Flags | Through dund |
  |---|---|
  | `--model`, `--url`, `--rag`/`--no-rag`, `--no-dir`, `--no-tools`, `--profile`, `--outbox`, `--sandbox`, `--plan`, `--conduct`, `--rephrase`, `--suggest`/`--no-suggest` | the TUI's engine flags (`tui.EngineArgs`) |
  | `--worktree` | the TUI's engine flag; the run says the worktree's changes at a good end, as standalone (`harness.WorktreeDiff`) |
  | `--docker`, `--docker-network` | the TUI's engine flags: the engine's tools run in the container. Not tested here (no docker on the test box) |
  | `--media` | the task's images (`User.Images`) |
  | `--key` | the engine's `DUN_LLM_KEY` in Create's Env: never in argv, and dund logs no Env. Its children: as standalone. Only the main role reads the key from a flag or the env (dunconfig `envPick`), so an in-process child resolves its own the same way in both; dund's spawns (a brief's child, a plan owner) exist only through dund and resolve their key from dund's environment, as every dund spawn does |
  | `--timeout`, `--timeout-grace` | the engine's run clock (below) |
  | `--no-exec`, `--data`, `proto.ClientRunFlags` (`--effort`, `--child-*`, `--tier-*`, `--default-tier`, `--skill`, `--workspace-rules`, `--mcp-servers`, `--no-spawn`, `--tool-call-turn-limit`, `--non-interactive`, `--aside-escalate-ms`) | raw, `--name=value`. dund takes ClientRunFlags only for an engine the client runs as its own exe (same uid): its knobs are the client's, at its create and at each restart. `/new` and `/resume` from it start no client run: they drop them, and `--timeout` and `--timeout-grace` |
  | `--lsp`, `--no-lsp` | ignored, as standalone |
  | `--continue`, `--resume` | standalone: a client run is a new session (dund refuses its resume). The conversation resumed may be a session dund holds for the person, which a client-owned session would end with the run |
  | `--persist` | standalone: a client-owned session does not persist |
  | `--worker`, `--step-of`, `--step-files`, `--subject`, `--brief-file`, `--deadline`, `--settle-delay`, `--listen` | standalone: dund sets them on its own spawns; a `-p` run given one is a spawn's |
  | `--engine`, `--tui`, `--web-tui`, `--addr`, `--pick`, `--sessions`, `--new`, `--disable-exit`, `--replay`, `--replay-speed`, `--input-delay`, `--max-gap`, `--setup`, `--timings`, `--exp-iterm-tabcontrol` | standalone: another mode, or a TUI's knob |
- **Quiet jobs end the run, as standalone.** A standalone run ends once
  every job left printed nothing for `harness.QuietJobEnd` (30s), none
  busy or with news pending. Through dund the engine says it: `jobs`
  carries `quiet`, said again when it turns: not quiet, a timer at the
  next quiet deadline; quiet, a check every 5s (a job busy again without
  printing) and a quiet job's output. dund's tree check counts a quiet
  session's jobs as nothing left (`quiet_jobs` in Hello's caps; without
  it the run is standalone), and the run says "all jobs quiet" as a
  standalone one does.
- **Jobs outlive the run, as standalone.** A standalone run's exit kills
  no job, on any end: each runs in its own process group, and an
  interrupt leaves the turn's jobs running (harness bgkill.go). So every
  leave the run sends (its good end, a failure, ctrl-c, `--timeout`'s
  cut) says `keep_jobs`: dund stops each engine in the tree with no
  stop-all control, and the jobs run on. Only a dropped connection (the
  client died; dund cannot know its intent) ends with Stop all, which
  kills the tree's jobs.
- **stderr differs, stdout and the exit code do not** (the golden cases
  plain, stdin-task, ask, fatal, interrupted): the engine's own start
  lines (`spawning tool servers`) go to dund's log; the tools and servers
  come from its ready.
- **dund's environment** (dundcli `dundServeEnv`, the one starter for the
  TUI and `-p`): the starter's, less the session markers, `DUN_P_DUND`,
  `DUN_P_CLIENT` and `DUN_CHILD`, plus the key. A drop list, not an
  allowlist: the TUI's engines inherit dund's `DUN_*` knobs
  (`DUN_AGENTS_MAX`, `DUN_PLANS_RUNNING`, ...).

- **Capability.** Hello's reply lists `client_run` in `caps`. A client checks
  it, not the version: an older dund lists none, and ignores the fields below.
- **The client's engine.** `Create{env, exe}`: dund starts the session's engine
  as `exe` (an absolute, executable, regular file of dund's user or root) in
  `env`, plus `DUN_CHILD=1` and `DUN_DUND=1`, and `DUN_P_CLIENT=1` when
  client-owned. dund drops the client's own session markers from `env`
  (`DUN_SESSION_TOKEN`, `DUN_CTL`, `DUN_SESSION`, `DUN_SESSION_ID`,
  `DUN_P_CLIENT`). Taken only from a local peer of dund's own uid, by the
  socket's peer credentials; from any other the Create is refused, and the
  refusal names no value. `env` and `exe` stay in dund's memory: never in the
  registry, never logged. The engine runs on stdio, not the engine link.
- **Client-owned.** `Create{client_owned}`: the session lives as long as the
  connection that created it. When that connection closes, dund runs Stop all
  on it (StopTree: every session under it, running or queued), sends its own
  engine the stop-all control, stops it, and drops the session. From then on
  nothing starts it: a delivery to it fails, a spawn by it is refused.
  - No persist (`/persist on` is refused), no registry record (so no resume
    after a dund restart), no move to another engine. An upgrade waits for it
    while its client is connected ("client" in the wait list): the restart
    would drop the connection and end it.
  - **In the desk:** a row like any session's while it runs. After its client
    goes it leaves the list; its transcript stays in its workspace, as a
    standalone `dun -p`'s does, and `dun --resume <id>` opens it. Its
    children stay rows, stopped as after Stop all.
- **Tree settled.** dund sends `tree_settled` on a client-owned session when
  one check turns true: its engine runs, and it and every session under it
  has nothing left to do by itself (the queue's idle rule,
  `plansvc.Activity.Idle`: no turn, question or job, a job its engine says
  is quiet (`jobs.quiet`) not counted; no message written and
  unread; nothing queued or being sent; no `/until` run), none waits for a
  slot, and no child's settle report is on its way. The check runs under one
  lock, off the event readers, after each state event of a session in the
  tree and when a report is written; no timer. A waking peer message (a
  settle report) is unread until a turn reads it, and holds the tree
  meanwhile. It is sent once each time the check turns true after work was
  written to the session's engine (a message, a waking report). A session
  paused at its budget or by Stop all waits on the person: what it has
  queued does not hold the tree. A pull engine (docs/sessions.md "The
  queue") has nothing left when it waits in a Next with nothing queued for
  it and no job or sub-agent running.
- **An unread report holds no slot.** Carl 2026-12-29: "The slots are the
  queue processor, not resource locks." The queue's idle rule is as before
  increment 2: a user message unread counts, a waking peer message does
  not. Only the tree check (`settleIdle`) reads an unread report; the queue
  never reads `settleIdle`. An owner idle with a report unread yields its
  slot as any idle owner does; a report its engine had not begun to read
  when the yield stopped it is lost, as before increment 2. The full worker
  queue (a slot is a turn; dund queues the items, exactly once) is proposed
  in docs/notes/coordinators-and-asks.md "The queue as workers" and waits
  for Carl's go.
  It ends a client run where a standalone run's quiet end does: a job
  running holds it until its engine says the jobs are quiet ("Quiet jobs
  end the run, as standalone" above).
- **From inside a session.** A Create from a process that runs for one of this
  dund's sessions is that session's spawn: SpawnedBy it, the grant its Args
  ask clamped to the session's (`grant.Clamp`), an id dund makes, in the one
  queue (agents.max, plans.running). No engine starts at the Create; the
  client's first message waits for a slot. Refused: a spawn the session's
  grant or budget withholds, an id of the client's, a resume of a
  conversation dund does not run. Never a root with the person's grant.
  - Which session: the one whose engine is an ancestor of the peer's pid
    (`/proc`); else the one an ancestor's environment names (`DUN_SESSION`,
    which the engine gives its commands: a double fork keeps it). Best effort,
    as the proposal check: a process that leaves the tree and drops its
    environment reads as the person's.
  - A process of another dund's or dun-acp's session is outside this dund's
    sessions: it has no grant here to widen, and its Create makes a root as
    before.
  - A session's process's message to a spawn in the queue goes through the
    queue (it waits for a slot), not past it as the person's word does.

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
  the sender gets `ack {queued}` and dun mcp returns `queued: …`. Push or
  pull, and before the engine's Ready says which, it is an item in the
  session's queue (`enqueue`: a gone session refuses it); no Next and no
  flush hands it while the upgrade is pending (`owedNow`, `upgradeHeld`).
  A message a person types starts its turn at once: it goes ahead of it. Each engine is held
  (`upgrade_hold`): its own wakes — a finished job, a peer's `dun_msg`, a
  server's wake, an escalated aside — start no turn; the news goes into the
  conversation and `wake_held` tells dund, which wakes the session after the
  restart. A failed upgrade lifts the hold and offers each session what
  was kept (`offer`).
- The TUI re-execs into its own binary when that is dund's new build; the web
  app reloads on a new build.

## Config edits (Carl 2026-12-18)

An engine reads its config at start, but for config.json's live keys
(`nudges`), which it reads in place. Asked "Does dun reload when
its config.json is edited?", Carl chose: dund watches the file and
restarts idle engines when it changes; a busy one restarts once it goes
idle (`internal/dund/configwatch.go`; decisions.md "dund applies
config.json edits").

- **Watched:** `<home>/config.json` and `<home>/global-model.json`, for
  every engine; a workspace's committed `dun.json` and `.dun/dun.json`
  (tiers' use and default_tier, servers, mounts, files, rag), for the
  engines in that workspace only. Not watched: `dun.local.json`, the
  project state directory's files and `mcp.json`, which are dun's own
  writes (`/mcp`, `/rag`) and apply themselves (the engine's
  reloadServers). A workspace is watched from its first engine start in
  this dund.
- **What counts as a change:** fsnotify on each file's directory (a save
  is often a rename); a burst is looked at once, 500 ms after its last
  event (`cfgDebounce`). The look compares each file's parse, its JSON
  re-encoded, with the last: spacing and key order do not count, so a
  touch or a save with nothing changed restarts nothing. config.json's
  live keys (`dunconfig.LiveKeys`: `nudges`) are left out of the
  compare: the engine reads them in place (`dunconfig.Live`;
  docs/nudges.md "Config"), so an edit to them alone restarts nothing. An empty file
  (an editor's truncate before its write) is taken as none.
- **No file-watch slots left:** a box out of inotify instances
  (`fs.inotify.max_user_instances`, 128 by default) gives no fsnotify
  watch; one out of inotify watches (`max_user_watches`: ENOSPC) gives
  no watch of a directory. dund then reads those files every 5 s
  (`internal/fswatch`, the plan watcher's way too): a file whose bytes
  changed is the event, debounced as above. It tries for the watch again
  each time. dund's log says so at start and when the watch is made;
  `dun dund status` prints "config edits: read every 5s, not watched:
  this box has no file-watch slots left (...)" until it is.
- **What restarts when:** each running engine that read a changed file is
  marked. An idle one restarts at once, through restart_engine's path
  (`moveEngine`: its own stop, then `--resume` on the same flags and
  conversation; clients stay attached). One nothing needs running (no
  client follows it, not persisted, no plan, no schedule) is stopped
  instead, as an adopted engine's move is: its next start reads the new
  file. A busy one (a turn, jobs, sub-agents) restarts after the event
  that leaves it idle; a turn is never cut. A mark is met by any new
  engine (a move, a crash restart),
  and an engine that is to move anyway (an adopted one of another build)
  is left to that move. An engine that started after the edit, before
  the look, is not marked: dund keeps the parse it read just before each
  spawn, and marks only the engines whose parse differs from the new one
  (one not known, as an adopted one, is marked). Without this, /login
  (it saves the model, then restarts the engine on it) restarted the
  engine twice, the second time 500 ms later under the person's next
  command.
- **An engine that is asking:** the main agent's own question or
  proposal holds no turn. It is a node of its plan, kept by dund
  (docs/asks.md "The main chat never blocks itself"), so the engine is
  idle and restarts on the edit, and the node outlives the restart. A turn
  that does wait on the person is one whose asker still asks in its turn:
  an ask step's owner, or a session with no dund to keep a node. Its turn
  waits only on the person, and its open question is carried across the
  restart (Carl 2026-12-18:
  "open proposals and toolcalls should be reimported and the model should
  not continue, and continues when the virtual toolcall resume finishes";
  decisions.md "Open asks are carried across a restart"). A question in a
  replayable call (ask_user, a `dunctl ask`, a file tool's file-access
  question: `<session>.pending.json`, `questionPending`) is idle for this:
  the stop suspends it, the new engine asks it again with the same ask id
  and no model request, and the turn goes on with its answer. The desk
  shows the form it has; an answer given while the engine stops is saved
  by dund in the session's queue for the next engine (`enqueue`), and one given before the
  re-ask is not asked again by the bridge (`answeredAsk`): it lands once.
  A proposal is dund's and the gateway's, not the engine's: it holds
  nothing. What cannot be carried waits for its answer, as a turn does: a
  mount question, or a question of an engine that keeps none (an older
  one); its wait says so (`{waiting, asking}`).
- **A file that does not parse** restarts nothing, and drops the marks
  waiting: the sessions keep their config. dund's log says
  "<path> does not parse: <error>; sessions keep their config", and so
  does a `config_reload {error}` in each running session; fixed, a
  `config_reload {}` clears it and the change applies.
- **What the person sees:** dund's `config_reload` state event
  (`{waiting}`, `{restarted}`, `{error}`) reaches the editor as a
  `session_info_update` whose `_meta["dun/config"]` carries it. The desk
  shows a session that waits as a quiet line, "config changed · restarts
  when idle", or "config changed · restarts after your answer" while a
  question that cannot be carried holds it (`{waiting, asking}`), a file
  that does not parse as one too, and after the
  restart a line in the conversation, "Restarted on the config change."
  The engine's `stopping` state names the files ("config changed
  (config.json)").
- **Off:** `DUN_NO_CONFIG_RELOAD=1` in dund's environment (nothing is
  watched), or `"no_config_reload": true` in config.json (looked at on each
  change; the edit that sets it restarts nothing). An engine then takes an
  edit when it next starts, as before.
- Settings dun saves itself into config.json (`/retry`, `/login`, the
  desk's model forms) are edits too: idle engines restart on them, which
  is the point (the other sessions take the new setting).
- config.json holds settings only (decisions.md "config.json holds
  settings, not state"): a state key an older dun wrote there
  (`spend_known`) is moved to `$DUN_HOME/state.json` on load, and the
  watch leaves such keys out of its compare, so the move restarts nothing.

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

## The HTTP listener and tokens

- **The listener is turned on at runtime**: `dun dund enable web [--addr]`
  and `disable web`, saved in `dund/web.json` (`enabled`, `addr`). It
  serves `/peer`, other dunds' WebSocket, open and authenticated by its own
  handshake (multi-host.md), and `/healthz`; nothing else. A `web.json`
  from before 2026-12-12 may still have `tui`, `trusted_proxies` or
  `public_url`: dund says once at start that they are ignored, and the next
  save drops them. `dund serve` still takes `--web-root`, `--oidc-*` and
  `--releases`, hidden, and says each is ignored: an installed unit may pass
  them, and a new build's handover check runs with the unit's flags.
- **Named API tokens**: `dund token create <name>` prints a `dun_n_...` bearer
  once (list: `dund token list`, end it: `dund token revoke <name>`; also
  `dun dund token ...`). Each acts as the owner on the mcp socket
  (mcpx-protocol.md), which keeps its own, `mcp`; no scopes. Only SHA-256 is
  kept in `dund/api-tokens.json` (0600, atomic write), re-read on each
  check, so revocation is immediate. A phone paired before 2026-12-12 left
  a `paired-…` token here; `dund token revoke` ends it. The local token
  (plain `dund token`), the sign-in tokens and the pairing codes were the
  HTTP API's, and went with it.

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

## Starting dund

One starter: `dundcli.Dial` (`internal/dundcli/start.go`). The TUI calls
it; dun msg, dun watch, dun acp and dun mcp call it through
`tui.DialDund`; `dund wake --start` calls it through `dundcli.Start`.
dun-acp starts the host's dund by running that dun's `dund wake --start`:
the binary it starts is the host's dun, not dun-acp's.

- A dial that connects is used. Else the starter takes
  `<home>/dund.start.lock` (flock, blocking) and dials again: two callers
  at once start dund once.
- A dund alive (its pidfile locked) but not answering is waited for: a
  blocking shared flock on `dund.pid` returns at its exit, and is let go at
  once so the next dund's claim is not refused. A socket that answers
  meanwhile (a re-exec keeps the lock) is used, and nothing is started.
  Bound: 30 s.
- The start is the installed service when it serves this home, else
  `dun dund serve` through `sh … &`.
- Ready is the socket answering: fsnotify on the socket's directory and
  the home, set up before the start; a dial at each event naming the
  socket. The pidfile's removal (dund's exit on an error) ends the wait
  with "dund exited before it answered". Bound: 10 s. No poll.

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
- **The spawn runs off the session's lock.** start reads its gate, its
  flags and its refusals under mu, marks the start under way
  (`starting`), spawns with mu free (the process start, a link engine's
  handshake), and attaches under mu. A list, the plans loop's look at
  every session, a send's check and a viewer answer during a slow spawn.
  A second start waits for the first. A stop, the person's Stop, Stop
  all's mark, an upgrade's detach and the sends to a running engine
  only (sendIfRunning, sendLoaded: a budget's "until off", a gateway
  notice, a model ask's answer) wait for the start under way
  (`lockSettled`) and act on the engine it made. A viewer's start and
  planGate's start for a control read mayStart under mu (`startIfMay`).
- **The pidfile is locked** (flock) by its dund for its life
  (`internal/dundcli/pidlock.go`). A zombie or a process that reused the
  pid no longer counts as running; an unlocked pidfile counts only when it
  names a live, non-zombie `dund serve` (an older build takes no lock). The
  lock is handed across an in-place re-exec. A second start that is
  refused says whether the running one answers. The starter starts dund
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
