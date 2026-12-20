# raglit v0.11.1: drop-index daemon behaviour — no-daemon flag or safe probe?

Research for the dun prune.go fix (drop a worktree's raglit index through the
pinned binary, without starting a daemon). Source of record: the pinned
module `github.com/iodesystems/raglit v0.11.1` in the Go module cache
(dun's `go.mod:30`, `release.Supported` Recommended v0.11.1). Evidence
blocks: `testplans/st_1ma9vv6sb1v89ez6fnjd86.md`.

## Answer

**No no-daemon mechanism exists in v0.11.1.** There is no `--no-daemon`
flag and no env var that suppresses auto-start (grep for
`no-daemon|no_daemon|NO_DAEMON|disable.*daemon|daemon.*disable` over
`cmd/raglit`: no matches). The only daemon selector is a URL:
`--daemon` (default `$RAGLIT_DAEMON`), else the home config's
`daemon_url` (`addDaemonFlag`, `daemon.go:163-166`;
`resolveDaemon`, `main.go:76-86`).

**`drop-index` always auto-starts.** `runDropIndex` (`dropindex.go:21-50`)
calls `addClientFlags` (`daemon.go:388-402`), whose resolver calls
`ensureDaemon` unconditionally, then `daemonDelete` on `/indexes`.
`ensureDaemon` → `findDaemon` (`daemon.go:178-215`): if the resolved
target (or, with no explicit target, a daemon discovered via the state
file at `raglit.DefaultRoot()` with a live pid) does not answer
`probeDaemon`, a loopback target is spawned detached via
`startDaemonDetached` and polled for up to 8s. A remote, unreachable
target is an error instead. So running `drop-index` with no daemon
answering is exactly what starts one.

## Candidate probes — all but one auto-start

| Command | Path | Auto-starts? |
|---|---|---|
| `status` | `runStatus` (`queuecmd.go:203`) → `addClientFlags` → `ensureDaemon` | **Yes** |
| `index --list` | `runIndexList` (`indexcmd.go:317`) → `addClientFlags` → `ensureDaemon` | **Yes** |
| `health` | `runHealth` (`problemscmd.go:19`) → `addTargetFlags` → `ensureDaemon` | **Yes** |
| `about` | `runAbout` (`aboutcmd.go:19`) → `addTargetFlags` → `ensureDaemon` | **Yes** |
| any `addTargetFlags`/`addClientFlags` command (index, ingest, search, …) | `target.go:37-68`, `daemon.go:388` | **Yes** |
| `doctor --json` | `runDoctor` (`doctor.go:21-57`) → `resolveDaemon` only (no `ensureDaemon`); best-effort `GET /api/setup`, falls back to local config | **No — but not a liveness probe** |

`doctor --json` is safe to run, but it exits successfully and reports
locally when no daemon answers, so a zero exit / JSON output does not
prove a daemon is up. Do not use it as the gate.

## Safe probe (dun-side, no raglit subcommand)

Replicate `probeDaemon` (`daemon.go:228-259`) directly: an HTTP
`GET {base}/api/health` with a 1s context timeout; answering `200`
means a daemon is up. The probe must not use any raglit subcommand.

Base resolution, mirroring `findDaemon`/`resolveDaemon` minus the
spawn:

1. `$RAGLIT_DAEMON` if set (what `addDaemonFlag` defaults `--daemon` to).
2. The home config's `daemon_url` if dun can read it — raglit-side this
   is `raglit.LoadConfig(homeOf())`; dun should only consult it if it
   already resolves the raglit home, otherwise skip to the default.
3. Default `http://127.0.0.1:7420` (`defaultDaemonAddr`, `daemon.go:41`;
   `defaultDaemonURL`, `daemon.go:169`).

Note: `findDaemon` also discovers a daemon on a non-default port via
`readDaemonState(raglit.DefaultRoot())` (pid-alive + `/api/health`).
Confirm the state-file name/fields in raglit source before dun
replicates that discovery; steps 1–3 cover the default-port case that
dun's own daemon uses. If in doubt, probe only steps 1–3 and skip the
drop when none answers — a stale index costs disk, not correctness.

## Design for the fix

Probe-and-skip, as the plan's shape section already concluded: resolve
the pinned binary with `mcpserver.ResolveTool("raglit")`, probe
`/api/health` as above, run `drop-index --project … --index …` only
when the probe answers, and skip silently (debug at most) otherwise.
Do not pass `--daemon` expecting it to suppress anything — it only
selects the URL. Do not raise the raglit pin to chase a flag.
