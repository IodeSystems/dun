# inSession by engine cgroup scope: research

Source: research subtask st_1mb91mjdy6esnh4c6n6reb, plan
p_1mb91kv98aqwhf0r6abwrg. Base main@6f8df11c4 at dispatch.

Evidence classes: **measured** = run on this host in
`testplans/st_1mb91mjdy6esnh4c6n6reb.md` (blocks 1-3).
**Accepted** = read from code or the installed man page.
**Inference** = follows from measured/accepted facts, not run.
No aw4 log event is cited, so no event-kind provenance is claimed.

## What was asked

1. Does `systemd-run --user --scope --unit=dun-engine-*.scope` exec
   in place and preserve stdio and env, on current and older systemd,
   and what is the cgroup v2 path shape?
2. Can an adopted engine's scope be derived from
   `/proc/<engine pid>/cgroup` by the `dun-engine-*.scope` pattern,
   or must the unit name be persisted?
3. Does wrapping a stdio engine break `ownGroup`/`killGroup`/`Wait`/
   `WaitDelay`?
4. Is `ctl.OtherMountNS` sufficient for `--docker` callers?

A prior decision record attached to the issue (2026-12-30, fetched as
`cgroup-decline.md`) says the scope design was declined and only the
mount-namespace half was built. This report settles the technical
unknowns; it does not override that decision. The plan still routes
dev subtasks behind the PM's F13 spec RFX (x_1mb91kkbr3htd8sc9h2y7r).

## Measured: this host has no user bus, so no live `--scope` run

- `systemd-run --version` prints `systemd 259 (259.9-0ubuntu0.1)`.
- `ls /run/user/` : `No such file or directory`. `systemctl --user
  is-system-running` prints `offline`.
- Every `systemd-run --user --scope` probe, with and without
  `XDG_RUNTIME_DIR=/run/user/1000` and
  `DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1000/bus`, exits 1:
  `Failed to connect to user scope bus via local transport:
  $DBUS_SESSION_BUS_ADDRESS and $XDG_RUNTIME_DIR not defined` (first
  run) and `... No such file or directory` (with the bus path set).
  Test plan blocks 1 and 2 FAILED on exactly this; block 3 passed.
- This host's own cgroup is
  `0::/user.slice/user-1000.slice/user@1000.service/app.slice/aw4.service/session-s_1mb978q357wb29n7aax985`
  (measured), so the runner sits under a user manager's service, but
  the user runtime dir and bus socket are not present in this
  sandbox. A live `--scope` measurement needs a box with
  `/run/user/<uid>/bus`. Dev must re-run the probe there before
  merging; do not treat this host's failure as "systemd-run does not
  work" in general. It is exactly the failure `scopeArgs` already
  probes for and falls back on (accepted, below).

## 1. `--unit` with `--scope`: accepted from man 259 + the linked path

Accepted (man systemd-run, systemd 259, this host):

- `--scope`: "Create a transient .scope unit instead of the default
  transient .service unit." Added in version 206.
- `--unit=, -u`: "Use this unit name instead of an automatically
  generated one." Added in version 206. With `--scope` the name is
  the scope unit's name, so it must end in `.scope`.
- Scope mode is synchronous: systemd-run "will return only when the
  command finishes" (first probe's man extract).
- `--expand-environment=BOOL`: "With --scope, this expansion is
  performed by systemd-run itself". The default expands `${VAR}` in
  arguments. `scopeArgs` (internal/dund/enginelink.go) therefore
  probes `--expand-environment=no` first and falls back to the bare
  prefix: older systemd refuses the flag, 254+ expands without it
  (comment in that function). `--unit` predates both (206), so the
  only version risk is the `--expand-environment=no` flag, already
  handled by the two-step probe. Inference: a `--unit` flag adds no
  new version risk beyond what `scopeArgs` already probes.

Exec-in-place: **inference, corroborated by accepted code, not
measured live**. `spawnLinked` starts the `systemd-run` prefix,
takes `cmd.Process.Pid`, renames the log to `<pid>.log`, and dials
`<pid>.sock` (internal/dund/enginelink.go, `spawnLinked` /
`linkedCommand`). The engine names its socket after its own pid
(cmd/dun/enginelink.go). That dial succeeds in production for
scoped linked engines, which only holds if `systemd-run --scope`
keeps the pid and execs the command in place. A dev live test
should assert pid equality directly (see "Dev must verify").

Cgroup v2 path shape: **inference** from the `0::` line this host
already shows for a service
(`/user.slice/user-<uid>.slice/user@<uid>.service/app.slice/<unit>`)
and from `userManager`'s accepted expectation for `init.scope`.
A named scope should appear as the last path component:
`0::/user.slice/user-<uid>.slice/user@<uid>.service/app.slice/dun-engine-<pid>-<rand>.scope`
(under `app.slice` when started from a terminal session, or the
caller's slice when started from a service; the last component is
the stable part). Match on the last component and the
`dun-engine-*.scope` pattern, never on a fixed prefix. Dev must
confirm the slice component on a bus-enabled box.

## 2. Adopted engines: derive from the engine pid, do not persist

Accepted: an adopted engine is known by pid only (`pidProc`,
`adoptProc(hello.Pid)`, internal/dund/enginelink.go); nothing
persists a unit name for it today.

Measured (block 3, passed): after `PR_SET_DUMPABLE 0`,
`/proc/self/cgroup` still reads (mode `-r--r--r--`) while
`/proc/self/environ` gives `PermissionError [Errno 13]`. Engines
are non-dumpable (`cmd/dun/nodump_linux.go`, `setNonDumpable`).
So the scope of a live adopted engine can be read from
`/proc/<engine pid>/cgroup` at adoption and again whenever
`inSession` runs: the `0::` line's last component matching
`dun-engine-*.scope`. No persistence is needed, because the check
only needs live engines, and a dead engine's scope is irrelevant.

Two cautions. First, a same-uid tool can write `cgroup.procs` and
move itself into or out of a scope (the limit stated in the plan);
deriving from the engine pid does not change that. Second, the
pattern must be anchored to the last component: a unit named
`dun-engine-x.scope` under another slice, or a name a tool
creates itself with `systemd-run --unit=`, is not proof on its
own. The check is only sound as "at or under the scope of one of
dund's live engines", i.e. the derived scope must belong to a pid
in `s.all()` (the same set `inSession` already collects), not to
any `dun-engine-*.scope` in the caller's own cgroup. If dev
cannot keep that binding, persist the unit name per engine at
spawn and re-derive only to validate it.

## 3. Stdio engines: wrapping should not break group kill or Wait

Accepted from code:

- `ownGroup` sets `Setpgid: true` on the `exec.Cmd` before
  `cmd.Start()` (internal/dund/proc_unix.go); `killGroup` signals
  `-cmd.Process.Pid` (the group) then the process. Both go through
  the same `exec.Cmd` in `spawnStdio` and `spawnLinked`
  (internal/dund/engine.go, internal/dund/enginelink.go).
- `spawnStdio` sets `cmd.WaitDelay = stopGrace` and uses
  `StdinPipe`/`StdoutPipe`; `Kill` closes stdin then `killGroup`.

Inference from exec-in-place (above): the pid, pgid, and the
already-open stdin/stdout/stderr fds survive `systemd-run --scope`
unchanged, because the process image is replaced, not forked.
So `killGroup` still reaches the engine's group and its children,
and `Wait`/`WaitDelay` still bound on the engine's own exit, with
no extra parent holding the pipes. This is the same reasoning the
linked path already relies on, where the pid is used as the socket
name and `cmdProc.kill()` uses `killGroup`.

Not measured live: a double-forked grandchild staying in the
scope after the engine exits (block 1/2 intended this; no user
bus), and a grandchild holding stderr after the engine exits.
Dev must verify both on a bus-enabled box, plus that
`WaitDelay` still fires when a grandchild holds stderr. If
`systemd-run --scope` turns out to fork a waiter on some systemd
version, `cmd.Process.Pid` is the waiter's pid and the linked
dial-by-pid would already have failed there, so the linked path
is the canary.

## 4. `ctl.OtherMountNS` for `--docker`: sufficient, with three gaps

Accepted: `ctl.OtherMountNS(pid)` compares
`/proc/self/ns/mnt` with `/proc/<pid>/ns/mnt` and returns false
when either does not read (internal/ctl/peer.go). It is already
used for exactly this caller class in `harness/mcpctl.go`
(`scopeAllowed`: "never from a peer in another mount namespace
(a container: the socket is mounted into it)").

Inference: for a `--docker` caller the socket is a bind mount, so
the peer pid's mount namespace differs from dund's and the check
fires. It is sufficient as the first test in `Service.inSession`
behind a variable seam (it reads the real /proc; `inSession`
already uses the `procRoot` seam for tests).

Gaps, all in the safe direction except the last:

1. A same-uid tool on the host can `unshare -m` and read as in a
   session. That refuses the person, it does not let a tool in.
   Acceptable for an approval gate, but dev should note it.
2. A non-dumpable caller makes `/proc/<pid>/ns/mnt` unreadable
   (`ns` links are world-readable for the owner in the measured
   block 3, but a different-uid or hidden pid still fails) and
   `OtherMountNS` returns false. The ancestry walk and the
   fail-closed environ check then decide, as today.
3. `ConnPID` is 0 when the peer is not a unix socket or the
   kernel does not say; `inSession(pid)` is only called with a
   pid from a socket peer in the current call sites, but dev
   should keep the `pid > 0` guard the call sites already have.
   `OtherMountNS` must never be the only check for a pid-less
   caller.

## Fallback, unchanged

No user manager, cgroup v1 (no `0::` line), macOS: the walk alone,
as in `inSessionWalk` today. The probe failure measured here is
that fallback working. `docs/security.md` must state the
remaining gap (double fork plus `env -i` reads as the person)
when the dev change lands.

## Dev must verify (live, with a user bus)

1. `systemd-run --user --scope --unit=dun-engine-<pid>-<rand>.scope`
   keeps the pid: inner `$$` equals the `systemd-run` pid, and the
   inner `pgid` equals its own pid under `Setpgid`.
2. Stdin, stdout, stderr and env reach the inner command; exit
   code propagates.
3. `/proc/self/cgroup` inside the scope: the `0::` line's last
   component is the named unit; record the slice prefix seen.
4. A double-forked grandchild keeps the scope after the main
   command exits, under both `--collect` and without.
5. A grandchild holding stderr after exit does not block
   `systemd-run` beyond `WaitDelay` semantics.
6. Reusing a `--unit` name after the previous scope exited with
   `--collect` succeeds; without `--collect` it is refused until
   the unit is stopped (so `--collect`, as in `scopeArgs`, is
   required for reuse).
7. `inSession` against a fake `/proc` with a caller's `0::` line
   under a live engine's derived scope, and against a
   `dun-engine-*.scope` that is not one of dund's live engines
   (must read as the person).
