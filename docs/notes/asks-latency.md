---
question: Does the Asks list still change state when nothing happened, on the lists path and on the host's model?
source: phase 0 step 4 (docs/product.md "Phase 0, step by step"; docs/model.md), 2026-12-23
---
(2026-12-26: the Asks view, its trace, model/trace.ts, and `--view asks` /
`UX_ASKS_DATA` are gone with that view, docs/notes/desk-asks.md phase g;
what follows is the record.)

Measured in the sandbox with p0-budgets' checks (docs/notes/budgets.md):
ux/goals/budgets.md on the `empty` fixture, `--view asks --script`,
1440x900. That is a new ask in drafts that plans two steps and proposes a
note, the person approves, the steps run and it finishes, then a second
new ask, the first one's chat, and recipes added. `UX_ASKS_DATA=lists|model`
picks the Asks view's data path (bin/ux-desk; the desk's switch
`dun-acp.asksModel`). It also turns on the desk's trace of the list's
states (desk/src/model/trace.ts), which goes into the run's
steps/asks-trace.json. One render-build of p0-model after the merge of
dev (7c4dd979 + e07b8a96), ten runs alternating lists and model, about 30 s
each.

    bin/ux-desk render-build DIR
    UX_PREBUILT=DIR UX_ASKS_DATA=model bin/ux-desk trial ux/goals/budgets.md empty --view asks --script

## Flaps (`ux check flaps`)

| path | runs | runs with flaps | flaps per failing run |
|---|---:|---:|---|
| lists (useListAsks: the desk derives from sessions, plans, asks) | 10 | 6 | 1, 1, 2, 2, 2, 3 |
| model (useModelAsks: the host's records, pushed) | 10 | 0 | none |

The lists path's flaps are the ones budgets.md records as today's
baseline. When the step's turn ends, the row reads Done, then Working ·
planning, then Done again, 100-2000 ms apart. The desk's lists come in
one by one (the session's state, then the plan's write, then the
finished listing). Each one it gets before the others reads as another
state. On the model path, dund derives the state once from all three,
after they have settled (25 ms), and the desk only draws it.

The desk's trace shows the same thing for one ask. Lists:
`done → working → needs → working → done → planning → done`. Model:
`planning → working → needs → working → done`. The model's one
needs → working is the person's approval, not a flap.

## Two rules the measurement found in the model (fixed in c2cc8a19)

The first model runs, on a smaller flow (one proposal, approve, done),
drew `done → planning → needs → planning → done`:

- **A session nothing was asked in yet is no ask.** The desk starts a
  new ask's session before its first message. Its row was drawn Done
  (an idle root) until the first message came. Now a root with no words,
  no title other than its folder's, no plan, no turn and nothing under
  it is left out (hostmodel.notAsked). The desk's own pending row shows
  it until then, as on the lists path.
- **A turn after its plan finished is working, not planning.** After the
  approval the step's last turn ran on a finished plan, and the desk's
  rule said planning ("a turn with no open plan"). Now a busy root with
  a plan is working.

## change-to-screen (budget 500 ms), the same ten runs

The worst change in each run was the turn's last words in the chat
(after the person approves):

| path | worst per run, ms |
|---|---|
| lists | 3811, 3956, 1411, 67, 314 |
| model | 678, 944, 34, 895, 897 |

The model path shows the turn's end sooner and more evenly. It still
goes over 500 ms in 4 of 5 runs. The chat's own transcript feed is not
the model. That is for the budgets work, not this step.

## A fix to the check the runs needed

`ux check change-to-screen` found no changes at all after the merge
("no change by dun during the run"). It read only transcripts named
by the host's ids (`YYYYMMDD-HHMMSS.jsonl`), and p0-instant's new asks
are named by ids made on the device (`YYYYMMDD-HHMMSS-xxxxxxxx`).
tools/ux/budget.go's mainTranscript now takes both. The first five
pairs above (flaps only) ran before that fix. The change-to-screen
numbers come from the second five.

## Not measured

The phone's Asks view; a host through the relay; the desk view's
session list (still on the lists path).
