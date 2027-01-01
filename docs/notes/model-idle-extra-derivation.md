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

## The source: a duplicate WRITE event for the plan file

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
contains a dot) set no timer. The extra derivation is a duplicate
WRITE for a plan file — the first change's, landing after the
baseline, or the second change's, landing after its first look —
not a late single settle of the busy transcript.

## What the earlier diagnostic did and did not show

The earlier 10-run diagnostic logged `pendingTimers=[]` and
`stale()=false` at every checkpoint and in-window diffs of 1/1/1.
That proves nothing about unprocessed events: an event delivered to
the watcher channel but not yet processed by `f.run` leaves no timer
and no stale mark. The 30% of runs with 3 derivations at the
baseline showed the busy and first-plan timers splitting into
separate derivations before the baseline, not a settle after it.
The mechanism above is shown by the fsnotify probe (two WRITE
events for one WriteFile) and by
`TestModelFilesDuplicateEventForUnchangedPlanDerivesNothing`, not
by that diagnostic.

## Fix

Production, in `modelFiles.event`'s timer callback: record the
file's size and modification time at the last look that dirtied it,
and skip the dirty and poke when a later look finds the same mark.
This covers a duplicate event for the first change and for the
second change alike, which a pre-baseline drain in the test would
not: a duplicate for the second change landing after its first
derivation would still count as a second derivation in the window.
A real change has a different size or modification time and still
dirties. No timer, `summaries()`, or test change was needed.

`TestModelFilesDuplicateEventForUnchangedPlanDerivesNothing` feeds
the same WRITE event twice, with the first timer fired between
them, and asserts one derivation; it fails with the mark check
removed (2 derivations) and passes with it, and asserts a later
changed plan still derives. `TestModelIdleDoesNoWork` and
`TestModelPokeAfterItsMarkWasReadDerivesNothing` pass with it.

Proof still owed on the repetition run the plan names
(`-race`, `GOMAXPROCS=2`, `-count=N`) and, per RFX
x_1mb7xc1jk2twxqqz5a9e0g (decided: option 1), an idle-no-work spec
row under HM1 or the model feature before a dev subtask is created
against it. This research node ships the guard and its test, which
are the fix the research named; the spec row and repetition run are
the remaining steps, not re-assertions of what was just measured.
