# TestSchedToAnotherSession loses a due message racing Stop

Research for the fix, not the fix. Base main@28ec7160b.
`TestSchedToAnotherSession` (`internal/dund/schedule_test.go:756`) passes
alone (verified here, 7.1s) and fails ~1 in 25 under `-race` load:
record has s1's peer-request, the reply, "stop s2", no
"user s2: [scheduled ".

## Verdict

Primary loss: (d) + (a) together. The scheduler's timer look deletes the
one-shot before acting, and the test's wait for the firing to end cannot
see a deleted one-shot. The test's recovery `push` + `fireDue` can run
before the firing is filed back, silently no-op, and leave the restored
entry minutes in the future. The filing-back is lost outright when
`dropIfEmpty` forgets the target session mid-firing, because the
in-flight entry is already out of the engine's map.

Secondary, real, not proven to be this flake: (b) a line `put` into an
`engWriter` returns nil at put time, and a later writer failure undoes
only the marks, not the delivery.

(c) is ruled out: a start attaching after Stop set `stopping` cannot
happen in the form feared. `stopEngine` waits in `lockSettled` for
`starting` to clear, and `start` closes `starting` only after `attach`
returns (`internal/dund/session.go:1157-1159`, `1210-1221`).

## Evidence

### The one-shot leaves the map before act

`trigger.Engine.Look` (`internal/trigger/engine.go:883-887`): for a
one-shot (`keep == false`) it sets `f.dropped = true` and
`delete(g.items, d.k)`, then calls `g.act(f)` synchronously
(`engine.go:912-913`). `finish` puts it back only for
`notRun`/`notRunBusy` (`engine.go:987-993`), i.e. only when
`scheduler.act` returns `Retry` (`internal/dund/schedule.go:235-253`,
every error from `deliver` maps to `Retry(schedRetry)` or
`Retry(schedHold)` for `ErrNoSession`).

### InFlight cannot see a deleted one-shot

`Engine.InFlight` (`internal/trigger/engine.go:653-659`) returns
`ok && s.inFlight()` from `g.items[k]` — false once `Look` deleted the
slot, even while `s.acting` is true (`slot.inFlight`, `engine.go:304`).
The test waits on exactly that predicate
(`schedule_test.go:784`):

```go
testwait.Until(t, "the firing under way", 0, func() bool { return !svc.sched.eng.InFlight(id) })
_, _ = svc.sched.push(alice, id, time.Now(), 0)
svc.sched.fireDue()
```

So the wait returns at once, mid-`act`. If `act` then errors, `finish`
restores the entry with `At = now + schedRetry` (1m) or `schedHold`
(10m) (`engine.go:1022-1029`, `schedule.go:55-58`). The `push` in
between found no entry (`push` -> `update` -> `noEntry`,
`schedule.go:429-441`, `409-418`) and its error is discarded
(`_, _`). `fireDue` finds nothing. The 20s `waitRecord` then times
out. This needs only a scheduler-goroutine preemption between the
`delete` and `finish`, which `-race` load supplies. Any transient
`deliver` error triggers it; it does not need Stop at all, but Stop
supplies the error (next).

### Stop forgets the session while the firing is in flight

`Service.Stop` -> `ses.stop()` -> `dropIfEmpty`
(`internal/dund/service.go:1291-1303`). `dropIfEmpty`
(`service.go:1356-1374`) keeps the session only if
`queued > 0 || persists() || hasMessages() || sched.has(id)`.
`has` scans `eng.All()` (`schedule.go:570-576`) — the in-flight
one-shot is not in `All()`. For the test's fresh `b`: no messages,
no queue, no persist. So `dropIfEmpty` deletes the session and its
`ui` dir while `act` is still in `deliverScheduled`
(`schedule.go:827-837`). The next `Get` returns `ErrNoSession`,
`act` returns `Retry(schedHold)` (10m), and even a correctly-timed
`push` + `fireDue` re-fires into a session the registry no longer
has. The test's own `Get` check after `Stop` only proves the
session survived the drop it saw, not a drop racing a firing.

### (b) put-nil-then-undo loses the line without re-enqueue

`session.writeOr` (`internal/dund/session.go:1566-1611`): `ew.put`
succeeds into the channel and `writeOr` returns nil; the writer
goroutine writes later (`internal/dund/enginewriter.go:52-71`).
On write error it calls `undo` (`late`, `session.go:1577-1589`),
which only resets `Wrote` marks — it never re-enqueues. `sendNow`
(`session.go:1450-1482`) does guard the `stopping`/`eng == nil`
case under `mu` and enqueues instead, so this path needs the line
put before the stop line, then the engine to die before the writer
drained it (kill after `stopGrace`, `stopEngine` at
`session.go:1691-1701`). Possible; not needed to explain the flake,
and not the first seam to fix.

### (c) ruled out

`attach` resets `stopping = false` (`session.go:1303`), but
`start` sets `starting` before the spawn and closes its channel
only after `attach` returns (`session.go:1205-1221`).
`lockSettled` (`session.go:1157-1165`) waits for that channel in
both `start` and `stopEngine` (`session.go:1671`). A stop that
starts during a spawn therefore stops the attached engine; a start
cannot attach after a stop set `stopping`.

## Smallest fix seams (command/delivery layer only)

1. **Visibility of in-flight one-shots** — the load-bearing fix.
   Make the firing observable while deleted: either keep the slot
   (mark `acting`, delete in `finish` on `Ran`), or track in-flight
   keys separately from `items` so `InFlight` is true until
   `finish`. Then the test's wait means what it says. This is in
   `internal/trigger` only; no timer or machine-definition change.
2. **dropIfEmpty must not forget a session with a firing in flight.**
   `sched.has` must count in-flight entries (same visibility fix),
   or `dropIfEmpty` must check in-flight state. Without this, a
   filing-back after an `ErrNoSession` retry still fires into a
   forgotten session.
3. **Test recovery must not discard the push error** and must wait
   on the fixed `InFlight`. Keep `push`/`fireDue` as the recovery;
   do not make the test re-add the entry.
4. Only if a deterministic (b) repro lands: make the writer `undo`
   re-enqueue a `mustDeliver` line when its engine is gone, or have
   `writeOr` treat a put-after-stop as enqueue. Do not do this
   speculatively — it changes every delivery path.

A deterministic repro for 1+2: drive `Look` with a blocking `Act`
that returns `Retry`, run `dropIfEmpty`/`Stop` while it blocks, then
release; assert the entry is restored and the session still
resolves, and that `InFlight` was true during the block. Today
`InFlight` is false and `has` is false during the block — both
assertions fail before any fix.

## Spec rows

No feature-tree row names a scheduled one-shot to another session
racing a stop, a wake of a stopped engine, or keep-for-next-engine
on stop. Nearest rows: `sp_1m8rpss6s6nx14nvzqnd6k` (loop stop),
`sp_1m9yzmv020bq4sxz94rbpa` (The model sets its own loop),
`sp_1m9zc3m067958qd2h01thb` (a scheduled session shows its next
firing). The behaviour itself is stated only in the test comment
(`schedule_test.go:756-759`) and `docs/scheduling.md` (firing is a
command through `session.send`, which resumes a stopped engine).
The dev subtask must mint or claim a row for "scheduled delivery to
another session, kept for the next engine on stop" before claiming
delivery of it; do not claim the nearest rows above.

## Not changed

No live machine definition, no timer settings (`schedRetry`,
`schedHold`, `schedMaxWait`, `stopGrace` untouched). No product
change in this research node.
