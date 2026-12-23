---
question: How are phase 0's budgets measured, and what are today's numbers?
source: phase 0 step 6 (docs/product.md "Phase 0, step by step"), 2026-12-23
---
Three checks a trial asserts (`ux check`, tools/ux/budget.go), over what
the trial's browser records and what dun writes, all on the sandbox
container's one clock:

- **open-to-screen** (budget 100 ms): each click that opened a screen,
  from the page's click event to the frame where the new screen's
  composer takes input (shown, enabled, writable); a screen with no
  composer (a context's), to the frame it came in. A click "opened a
  screen" when what the person can tell the screen by changed (the list's
  title, the open ask's title, the current row, the crumb: the desk keeps
  its route in its store, not the address) or a new composer element came.
  `-click TEXT` names a click that must be one.
- **change-to-screen** (budget 500 ms): each change dun made, from its
  entry in the session's transcript (`CreatedAt`, written by dun as it
  happens) to the first frame that shows it: a plan imported (all its
  steps listed), a plan step written (the step with the mark its box
  means), a question asked (`dunctl propose`/`ask`: the needs bar or a
  row under Needs you), a turn's last words (the last 60 characters of
  its last line; a turn shorter than 24 is not judged), and, when the
  session then says nothing for 3 s, its ask's row no longer working. A
  change the screen already showed (a reply streamed in before its entry
  was written) is 0; one never shown fails.
- **flaps** (budget none): over the run, an ask's row (its group and
  state), a plan step's mark, the title or the needs bar that changed and
  changed back within 3 s with nothing the person did in between (a click
  the page got, a key, typing); a row shown Done that then was not; a
  reorder of the Asks list with no row's state changed.

The recorder (tools/uxdesk/budget.mjs) is put in every page the trial's
browser opens (browse.mjs serve, CDP's addScriptToEvaluateOnNewDocument)
and only reads it: after each batch of mutations, at the next animation
frame, the fields that changed (address, screen, composer, title, the
Asks list's rows, the plan's steps, the needs bar, the text lines that
came and went) go to budget.jsonl in the trial's steps/. The desk is not
changed for it. commands.jsonl has each command's start and end (t0, t1).

The goal is ux/goals/budgets.md on the empty fixture: a new ask in drafts
plans two steps, marks the first, proposes welcome.md and stops; the
person approves; it writes the note, marks the second and says it is
finished; then a second new ask, back to the first one's chat, and
recipes added as a context. It is phase 0's target (`target: phase 0` in
the goal): it fails today and nothing gates on it. CI runs no trial at
all; tools/ux's tests only parse every goal.

## Running it

    bin/ux-desk render-build DIR            # once: the builds (about 200 s)
    UX_PREBUILT=DIR bin/ux-desk trial ux/goals/budgets.md empty --view asks --script

about 30 s a run on the dev box; the verdict and each check's line are in
the run's report.md and checks.tsv. A change to tools/ux after
render-build needs its ux rebuilt into DIR/prod/ux
(`CGO_ENABLED=0 go build -trimpath -o DIR/prod/ux ./tools/ux`); the
browser's scripts are copied fresh each run. The checks run on any
trial's run, the goal's own or another's, by naming them in its Checks.

## Baseline, 2026-12-23 (dev at de2bf1a4)

Five script runs in a row (`--script`, the Asks view, 1440x900), about
30 s each; ms, the open's click to its composer taking input:

| run | New ask (first) | New ask (second) | open the ask's chat | add recipes | change-to-screen worst | flaps |
|---|---:|---:|---:|---:|---:|---:|
| 08:40:50 | 234 | 119 | 12 | 32 | 54 | 1 |
| 08:41:19 | 378 | 181 | 17 | 22 | 67 | 1 |
| 08:41:53 | 368 | 201 | 10 | 33 | 62 | 1 |
| 08:42:25 | 195 | 153 | 14 | 24 | 34 | 0 |
| 08:42:55 | 302 | 125 | 7 | 22 | 344 | 3 |

- **open-to-screen fails, on New ask only**: 195-378 ms the first time,
  119-201 ms the second, against 100. Nothing on screen changes until
  then: the fresh chat and its composer come in one frame, which reads as
  the new session's id awaited before the screen (phase 0 step 5). Once,
  in an earlier run, the composer had no focus when the click's screen
  went quiet and the typing went nowhere; the script now clicks it first.
  Opening an existing ask's chat (4-17 ms) and adding a context (18-33
  ms, the mark's round trip included) are within.
- **change-to-screen mostly holds** (34-95 ms in most runs: the plan, the
  marks and the question come with the session's own stream), with a
  tail on the last turn's words: 344 ms here, and 761, 1268 and 3672 ms
  in four earlier runs of the same flow. Those words were not streamed:
  the row's signal had them, the chat showed them all at once later.
- **flaps fail in 4 of 5**: a new ask's row shows Done for 94-267 ms
  before it shows Working (every run but one); and, at the end, Done →
  Working · planning → Done within a second (three runs of nine).

## Step 8, 2026-12-23 (p0-mutations against its base d23c8f48)

Five script runs each, `empty`, the model path (`UX_ASKS_DATA=model`),
the checks of 1e4f2155 (a rename kind; flaps through several states).
Worst change-to-screen per kind, ms, over the five runs (median in
brackets):

| change | before | after |
|---|---:|---:|
| plan of 2 steps | 58 (44) | 84 (39) |
| step done | 115 (67) | 71 (42) |
| question asked | 51 (36) | 28 (6) |
| ask idle | 47 (45) | 47 (43) |
| the last turn's words | 0 (0) | 674 (538) |
| opens (worst, New ask first) | 62 | 36 |
| flaps | 5 of 5 | 0 of 5 |

- **flaps, gone**: every run before drew the title as the person's words,
  then the folder ("drafts"), then the plan's goal, then the words again,
  within about 1.2 s; and once drew a just-asked ask Done before Working.
  dund now has the first words in the model as it passes them on, and a
  message sent reads as its turn starting until the engine says how the
  turn stands.
- **the last turn's words, a tail in 3 of 5**: exactly the runs where the
  gateway's rename nudge (names.go, 2 s after the first turn) is queued
  behind the approved turn. The approval now comes sooner (the Approve
  button shows sooner), inside the nudge's 2 s; the turn's words then
  come in one frame at its end instead of streamed. This is the tail
  the baseline above saw (344-3672 ms); it is not the model's path.
- **rename**: the core flow's dun session has no dun_rename tool, so no
  run times one; acpgw TestModelRenameIsPutAtOnce has the gateway's put.
- **idle**: no work when nothing changes (dund TestModelIdleDoesNoWork).
  Before, every followed model re-read everything each 5 s; on 40
  sessions, a derive with every read dirty is about 300 ms and 120 reads,
  against about 10 ms and 2 reads after one event (a one-off measure).

## The model the only path, 2026-12-23 (model-default against d185e115)

Six script runs of budgets.md each, `empty`, alternating in part; d185e115
on the model path (`UX_ASKS_DATA=model`, then a switch) against
model-default (the lists, the derivation and their timers deleted; the
other views' lists read again on a model change). Worst per run, ms:

| | change-to-screen | opens | flaps | all checks |
|---|---|---|---|---|
| before | 73, 663, 58, 100, 58, 66 | 61, 53, 49, 38, 28, 38 | 0, 0, 0, 1, 1, 1 | 2 of 6 |
| after | 437, 590, 894, 56, 107, 53 | 32, 22, 20, 33, 38, 39 | none | 4 of 6 |

- The change-to-screen fails, both sides, are the last turn's words only
  (the rename nudge's tail above): not the model's path.
- The flaps before were a row drawn Done, then Working, for 124-216 ms;
  none in six runs after. Not traced to a cause: six runs a side is few.
- F16 (instant-open) passed both sides; F1 (fresh-start) failed before:
  the script's click on the first ask landed on the Done heading because
  the second ask had just gone Working · planning (the gateway's rename
  turn, 2 s after its first) and the list moved under the click. It
  passed after; the move is still there.

## The name a side call, 2026-12-23 (rename-nudge against 2db67672)

aw4 i_1majer4nm3rk5bvagrk8p1, i_1majka2dvbhwms3we8gg53. The gateway's
rename nudge was a prompt to the new session 2 s after its first turn, so
a turn (the tail above, and the F1 click). Now a dun session is asked
`_dun/session/name` at that turn's end and answers with one side call
(docs/dun-acp.md "A dun session is named beside its turns"); the sandbox's
model names it by the person's words, capitalized. Six script runs of
budgets.md each, `empty`, then fresh-start once, one container at a time,
before (2db67672) then after; worst per run, ms:

| | change-to-screen | opens | flaps | all checks | fresh-start |
|---|---|---|---|---|---|
| before | 121, 129, 56, 166, 73, 48 | 57, 41, 40, 41, 40, 25 | 0, 0, 0, 0, 2, 0 | 5 of 6 | pass |
| after | 79, 66, 34, 81, 55, 45 | 112, 36, 37, 37, 18, 24 | none | 5 of 6 | pass |

- **The tail did not come back before** in these six runs (the approval
  fell outside the nudge's 2 s each time: the race is a timing one), so
  the 538-894 ms tail is not re-measured here; after, it cannot happen:
  no turn is queued for the name (each before run's llm.log has the
  nudge's request, no after run's has one; acpgw
  TestNameDoesNotHoldThePersonsTurn holds a name over the person's turn
  and its words stream).
- **The flap before** is the nudge's own: the first ask Done, then
  Working · working within 260 ms and back within 417 ms, at the nudge's
  turn. None after.
- **The name arrives**: every after run shows "Plan and write a welcome
  note for drafts" on its row and in the chat's head (fresh-start: "What
  is in the pancakes recipe"), one name call per new ask.
- **The open over** (112 ms, after, run 1) is the first New ask of the
  first run on a fresh build: before the name is asked, so not this
  change; the baseline's New ask (first) had 195-378 ms.
- About 30 s a run, either side; the builds (render-build) 35-57 s with a
  warm cache.



- dun's own changes that are not a tool's result in the transcript: a
  step marked done by dund on an approval, a sub-agent finishing; nor the
  desk's other lists (the rail's counts, Needs you elsewhere) for an ask
  not on screen.
- An ask's identity across a rename: a row is known by its title (the
  sandbox's name keeps the words, so the idle check still finds it; a
  real model's name would not match).
- The old view: its script makes the same ask for the harness's test; the
  budgets are the Asks view's.
- A blind run: only the script's (`--script`) numbers are here.
