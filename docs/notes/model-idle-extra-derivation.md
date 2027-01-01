# TestModelIdleDoesNoWork: the extra derivation on CI

CI run 51665428855 (dev 4e937969) failed once:

    2 derivations in the window, want the second change's one

700 local runs (-race, GOMAXPROCS=2, under load) on 4e937969 and
15d35ac8 did not reproduce it. The window is the code between the
baseline taken after the first plan change (`blocked`) and the second
plan change (`done`) in `TestModelIdleDoesNoWork`
(`internal/dund/modelmut_test.go`).

## What ce79d186 did, and why it is not the cause

`ce79d186` made two changes to `internal/dund/model.go`: `modelInput`
reads the rows first (`s.list`), then the plans (`s.planList`), and
`summaries()` now calls `dirty(r, r.plans, ses.id)` for each row it
re-reads, so `planList` reads the plan as it is after the row.

Intent: a turn's end is never drawn with a plan read before it. The
line only marks a plan dirty inside a derivation already running.
`summaries` is called by `list` with the principal's member sessions
only, and `planList` reads every member session's plan in that same
derivation, so the mark is consumed there. It can add a plan read to
a derivation; it cannot add a derivation. A mark left dirty after a
derivation needs a mark landing during the plan read itself (`get`
keeps an entry dirty when its gen moves during the read); in this
test the only such mark is a file timer, covered below. A stale row
deriving with an unchanged plan is ruled out for the same reason:
nothing in the window dirties a row (the 50 `Token` events are type
`token`, not in `modelEvents`; the hook runs synchronously on
`Log.Append`).

## The hypothesis: a duplicate WRITE event for the plan file

Unproven as the cause of the CI failure. The synthetic test below
proves only the guard: a duplicate event for unchanged content
derives nothing. It does not show that a duplicate fsnotify WRITE
reached the run, and no instrumentation of the run path recorded
one. The probe and the guard are consistent with the CI failure;
they do not attribute it.

Measured with a raw fsnotify probe on this machine: one
`os.WriteFile` of an existing `.plan.json` produced two WRITE events
in one run and one in the next; a new transcript produced CREATE
then WRITE; 20 appends to a transcript produced one WRITE.
`os.WriteFile` therefore does not guarantee one event per write.

`modelFiles.run` processes fsnotify events in FIFO order and
`modelFiles.event` resets a file's `modelFileSettle` timer on each
event. Two events processed before the timer fires coalesce into one
look. Two events processed more than `modelFileSettle` apart do not:
the second sets a fresh timer, dirties the plan again, and pokes
again, so the hub derives a second time for a file whose contents
have not changed since the first look. On a loaded CI box, `f.run`
can stall between the two channel receives by that much.

A single pre-baseline event cannot do this: the busy transcript's
CREATE and the first plan edit's WRITE are queued before the
first-plan timer can fire, and a timer set earlier fires earlier, so
both fire before `st.until("the first change")` returns and before
the baseline. The busy transcript's WRITE is early-returned (a
Write-only event for a session `byID` finds), and the in-window
appends, `notes.txt` and `ids[1]+".timings.jsonl"` (its stem
contains a dot) set no timer. If the extra derivation was a file
event, it was a duplicate WRITE for a plan file — the first
change's, landing after the baseline, or the second change's,
landing after its first look — not a late single settle of the
busy transcript. Other paths were ruled out above; a duplicate
WRITE was not observed in the failing run.

## What the earlier diagnostic did and did not show

The earlier 10-run diagnostic logged `pendingTimers=[]` and
`stale()=false` at every checkpoint and in-window diffs of 1/1/1.
That proves nothing about unprocessed events: an event delivered to
the watcher channel but not yet processed by `f.run` leaves no timer
and no stale mark. The 30% of runs with 3 derivations at the
baseline showed the busy and first-plan timers splitting into
separate derivations before the baseline, not a settle after it.
The mechanism above is shown, as a possibility, by the fsnotify
probe (two WRITE events for one WriteFile) and, as a guard, by
`TestModelFilesDuplicateEventForUnchangedPlanDerivesNothing`, not
by that diagnostic. Neither shows it happened on CI.

## Fix

Production, in `modelFiles.event`'s timer callback: record the
file's content hash (SHA-256) at the last look that dirtied it, and
skip the dirty and poke when a later look hashes the same bytes.
This covers a duplicate event for the first change and for the
second change alike, which a pre-baseline drain in the test would
not: a duplicate for the second change landing after its first
derivation would still count as a second derivation in the window.
Size and modification time do not discriminate: a rewrite can keep
both and change the bytes, and a size+mtime mark suppressed such a
rewrite forever. The hash dirties any byte change, same size and
same mtime included. A file that cannot be read (removed, renamed)
has no hash and looks as before. No timer, `summaries()`, or test
change was needed.

`TestModelFilesDuplicateEventForUnchangedPlanDerivesNothing` feeds
the same WRITE event twice, with the first timer fired between
them, and asserts one derivation; it fails with the mark check
removed (2 derivations) and passes with it, and asserts a later
changed plan still derives. Its negative wait uses `testwait`
until the duplicate's timer has fired and the hub has had past
its settle: a negative assertion has no event to wait on, so it
must outwait both settles, and a fixed sleep would not scale
with them. `TestModelFilesSameSizeSameMtimeRewriteDerives`
rewrites a plan changing one byte, restoring size and
modification time exactly, and asserts a derivation: it fails
against a size+mtime mark and passes against the hash.
`TestModelIdleDoesNoWork` and
`TestModelPokeAfterItsMarkWasReadDerivesNothing` pass with it.

On the replayed tip (main b1932467b) the same four tests passed
`-race -count=20` with `GOMAXPROCS=2` (1m38s, after the final
settle drain). The repetition first exposed the tests' own
quiescence flaw, not the guard: `!stale` alone settles before a
pending file timer (or an unprocessed watcher event) marks
anything, and that look then derived inside the counted window.
`settleModel` now outwaits 10x `modelFileSettle` with no pending
timer and no stale mark, and the timer callback hashes the file
before dropping its timer entry, so an in-flight look still
lists as pending.

That proves the guard under the load conditions named in the
plan; it does not prove the CI failure's cause, which remains
unproven above. The idle-no-work spec row under HM1 (RFX
x_1mb7xc1jk2twxqqz5a9e0g and x_1mb7qy7wg8442tf75ns6zk, both
decided option 1) is filed as issue i_1mb82pb7v4a4mjz67z6c0m
with the proposed wording; it is not in the feature tree yet,
because no feature-tree write is held in this session. The
row is owned by that issue, not claimed as done here.
