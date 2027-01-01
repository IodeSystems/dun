# Harness.Close: what can write into a session TempDir after Close

Research for the `TestLimits_SessionSetAndDefault` TempDir cleanup flake
(CI 52014484098). Base: main@28ec7160b. Result: no writer is identified
for this test on current base. The race is bounded below; the one
unwaited writer group in the package is `triggerWg`, which this test
never starts.

## What the failing path is

`harness(t)` (internal/harness/profiles_test.go:21) makes its TempDirs
in this order: testHome (001), testUserHome (002), the workspace (003),
the session file's directory (004). The CI error names `.../004`, so
the writer lands beside the session file, not in the workspace.

`TestLimits_SessionSetAndDefault` (internal/harness/agentlimits_test.go:68)
calls only `LimitsCmd`. That is in-memory state (agentlimits.go:144);
it starts no turn, no sub-agent, no job, no server. `TestAgentsMax_Queues`
does not exist on base.

Cleanup order is LIFO: `t.Cleanup(h.Close)` runs before the TempDir
removals. A `directory not empty` error on the final `Remove` means an
entry appeared in 004 between `RemoveAll` reading the directory and
removing it — a writer delayed until cleanup, not just until Close.

## Enumeration

Every goroutine or process that can write beside the session file,
checked against the test's path (no turn, no spawn, no job, no server):

| Writer | Reaches 004? | Close waits? |
|---|---|---|
| Session store appends (store.go, record.go) | Yes: `<id>.jsonl`, `<id>.record.jsonl`, `blobs/` | Synchronous on the caller's goroutine; no goroutine to wait for. Blobs need a large entry. |
| `writeHarnessInfo` (harnessinfo.go:145) | Yes: `<id>.harness.json` via WriteAtomic | Guarded: Close sets `infoClosed` first. Callers are synchronous. |
| `h.bg` (bgwork.Group, waited by `h.bg.Close`) | Plan files, via `bg.Go` callers | Yes, unbounded wait. None fire without a plan change. |
| `mCPAnnounce` goroutines | No: isolation tmp / mcpx cache | Yes: `h.control.announcing.Wait()` in `h.close()`. |
| Trace hub (trace.go:309) | Round stats under `$DUN_HOME`, not 004 | Yes, bounded: `waitGrace(..., streamGrace)` (5 s), then `pending.Wait()`. No requests here. |
| `sessIdx` sync (sessionindex_dund.go:130) | `<id>.folds/` under 004 | Bounded: `wait(5s)`. Nil here: `cfg.Rag` is nil. |
| Server starts (`startsClose`, servers_runtime.go:326) | Server logs under `$DUN_HOME` | Bounded: `waitGrace(..., 5s)`, starts cancelled first. None autostart (`DefaultServers`: none). |
| `HostShell.Close` / `mgr.Close` | Job logs | Yes, after `startsClose`. No jobs here. |
| `triggerWg` (harness.go:1446) | Yes: `Aside` publishes to the store; `Remember` writes the memory store | **No. Close never calls `WaitTriggers`.** Bounded only by `triggerTimeout` (2 min). Needs a turn that fired a trigger — not this test. |
| `adoptProbes` + probe goroutines (probes.go:335) | No file writes ("It writes no file") | No, and none needed. Guarded by `isClosing`; `TestClose_WindowAfterCloseAdoptsNothing` pins the session dir after Close. |
| `go h.setSystemBreakdown` measurement (tools.go:297) | Memory only | No. |
| `go nodeTakesImport()` (harness.go:1019) | No: `node --version` only | No. |
| `codeReindex` goroutine (codesearch.go:238) | No: dund index, not a file | No, but `codeLink()` is nil here (`cfg.Rag` nil). |
| `ctl.Server` accept/serve goroutines | No: socket under `$XDG_RUNTIME_DIR` | `srv.Close()` stops listening; in-flight `serve` is not waited. No connections here. |

The historical note in docs/decisions.md ("Close waits for a start it
gives up", 2026-12-28) blames a spawn's `onFail` writing the plan's
`.tmp` file after Close. That spawn queue no longer exists on base:
step children go through dund (`stepStart` in stepchild.go is
synchronous; `stepUnstart` is synchronous). Do not cite that entry as
the CI 52014484098 writer; its test body then differed, or the
attribution was loose.

## Reproduction

Not reproduced on current base: `TestLimits_SessionSetAndDefault`
passes 1x and 10x locally (testplan block 1 of this node). Locally
each run takes ~0.04 s; CI took 14.46 s at load ~40-200. The race is
load-only, consistent with a delayed goroutine, but the enumeration
above rules every delayed goroutine out for this test's path.

## Spec

No existing row covers the case:

- `sp_1m9q46pez2hqd80w0x4pce`: Close kills MCP server processes.
- `sp_1ma28cemt52gfj6cn5bqkh`: the trace test waits before *returning*.
  Test-side, not a Close invariant.
- `sp_1ma5h212f6tty506bv9x8q`: not a child-settle row; it is the
  acpgw fs-proxy proof waiting for one change event.

RFX x_1mb7s35473r1g9t6efn5m3 was decided: option 1, a new spec —
"Harness.Close waits for all session writers before returning". That
spec is not in the feature tree yet. The dev subtask waits for the
product amendment.

## Dev direction

Fix at the Close layer, not in the test:

1. Wait for `triggerWg` in `Close`, bounded (the goroutines already
   carry `triggerTimeout`; a bounded wait with the existing
   `waitGrace` pattern, not a sleep). This is the only unbounded,
   unwaited writer group found.
2. Audit the three bounded waits (trace hub, `sessIdx`, `startsClose`)
   for the same invariant; they are bounded, so a writer past the
   bound still outlives Close — the new spec must say whether the
   bound or the wait is the promise.
3. Regression test on the `dirState` pattern from
   closewrites_test.go: hold a trigger, call Close, release, assert
   the session dir is unchanged. It must fail before the fix.
4. Acceptance: `go test ./internal/harness -run 'TestLimits_|TestAgentsMax_' -count=50`
   and `bin/pre-commit.sh` exit 0.
