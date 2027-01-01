# Empty new ask shows as '<folder> done' after a reload

Research for i_1mahwqxa6e2yzp9t92j697. State as read: base main@6f8df11c4
(brief) and the checkout at dispatch.

## What the gate is

`internal/hostmodel/derive.go:679` skips a single-node tree when
`notAsked(root, needs)` holds; `notAsked` at derive.go:938 returns false
when the root has a plan, needs, `busy()` or `waiting()`, a title other
than `folderName(cwd)`, non-empty `Prompt` or `Last`, or an `Archived`
mark. Otherwise `stateOf` (derive.go:359) falls through to
`proto.AskDone` (derive.go:449) for an idle root. The desk draws that
verbatim: desk/src/model/asks.ts maps `AskView.state`, desk/src/nav/askrows.ts
`markOf` maps `done` to row mark `done`, desk/src/nav/rowstate.ts renders
`done`. So a reload-only `done` means some input reaches `Derive` after
the reload that defeats `notAsked`, or the row is drawn from a non-ask
surface. `TestNoAskBeforeItsFirstMessageAndWorkingAfterItsPlan`
(derive_test.go:349) covers only dund-only rows.

## Producers traced, and what they yield for a never-written session

- dund (`internal/dund/model.go:260-275`, `modelInput`): `Prompt` only
  from in-memory `reads.words`; no `Title` or `Last` for root sessions.
  Clean.
- Gateway log rows (`internal/acpgw/sessions.go:246-297`
  `loggedSessions`, `:301-365` `scanLog`): an empty log (no
  `user_message_chunk`, `session/prompt` or steering line) goes to the
  discarded `empty` return when small and not held (`sessions.go:290`).
  `Last` is only read when `!row.empty` (`sessions.go:288`). `Title`
  comes only from a `session_info_update` in the first 256 KiB or from
  `titles.get`. `modelSource` (`internal/acpgw/model.go:588-700`) copies
  those fields and, for a held session, `livePatch` facts
  (`sidebar.go:384-398`); an idle held session's activity is
  `your-turn` (`sidebar.go:232-247`), which is neither `busy()` nor
  `waiting()`. Clean on every field traced, except a
  `session_info_update` title (below).
- Gateway `dundRows` (`internal/acpgw/dundsessions.go:350-439`): builds
  a row for dund sessions the gateway does not hold, with
  `Prompt`/`Last` from `dun sessions --json` `last_request`
  (`dundsessions.go:53`). That is `sesslist`'s `tail.Ask`
  (`internal/sesslist/sesslist.go:343-345`), which
  `harness.ReadSessionTail` (`internal/harness/session.go:473-517`) sets
  only from a `KindUser` transcript entry. Never written means empty.
  Clean.
- Merge (`derive.go:67-138` `mergeSessions`): first source by name wins
  per field; an attached source overwrites `Activity`. With the empty
  fields above, the merged row is still empty. The two-source control
  `TestNoAskForEmptySessionTwoSources` (derive_test.go) passes, so the
  merge does not defeat the gate on traced inputs.

## Runtime capture (TestEmptySessionNewReloadSurfaces, internal/acpgw)

A live gateway with the fake agent: `session/new` in a fresh folder,
nothing written, then the surfaces a reload reads. All clean:

- Log: one header line only. No `session_info_update`,
  `user_message_chunk`, `"plan"` or `session/prompt`.
- `loggedSessions` while held: the row is in `out` (not `empty`), with
  `Live=true`, `Title`/`Prompt`/`Last` empty, and the internal
  `empty=true` flag set. The drop at sessions.go:290 discards only
  small empty rows the gateway does not hold.
- `modelSource`: row `fake:<sid>` with `Title`/`Prompt`/`Last` empty,
  `Attached=true`, `Activity="your-turn"`. `livePatch` and a cold
  `scanSide` of the log both give `your-turn`; `scanSide` finds
  `plan=0`. So the `Logged.activity` / `sideTrack` surface does not
  draw `done`: `activity` (sidebar.go:232-247) returns `actDone`
  only when `plan>0 && planOpen==0`, and no `plan` entry can reach
  `sideTrack` (sidebar.go:254-289 `apply`, `sideSeed`, `scanSide`)
  without a turn sending one.
- Derivation fed the captured gateway row beside a dund idle `Runs`
  row (two-source), and gateway-only: no ask either way. Chat records
  draw; no `Ask` does.
- After the gateway stops and restarts, the same log is dropped:
  `loggedSessions` puts it in `empty`, not `out`, and `modelSource`
  has no row for it.

Disproofs by construction, for the dun agent specifically:

- dun never sends a `session_info_update` with a `Title`. Its two
  senders, `sendPhases` (internal/acp/phases.go:132-135) and the jobs
  sender (internal/acp/jobs.go:132-135), set only `_meta`. The
  gateway's title producers all need a turn first: the agent's own
  title, `dun_rename`, `_dun/session/name` at a turn's end, or the
  rename nudge after the first turn (internal/acpgw/names.go).
  Hypothesis 1 is dead for dun, and for the fake agent at runtime.
- A plan sidecar is written only during turns: `planList`
  (internal/dund/planasks.go:170) takes a plan only when
  `harness.PlanOf` reads a plan file, and every `writePlanFile`
  caller in internal/harness is a turn, intake or step path. No
  session/new write exists. Hypothesis 2 is dead as written.
- dund's own row for a fresh session is idle: `summary`
  (internal/dund/session.go:776-785) defaults to `SessionIdle`
  unless `asking` or `inTurn`; `modelInput` sets `Prompt` only from
  `reads.words`, kept on the first person message. Desk-local
  `plan-finished` (desk/src/session.ts:481) needs a non-empty plan
  of completed entries, also impossible never-written.

`TestEmptySessionDefeatsAreDiscriminating` proves the gate can fire:
a title other than the folder, a `Prompt`, a `Last`, or a finished
plan each draws `done` from the same idle row. The clean capture is
therefore a real negative, not a gate that never fires.

## Not settled

One producer was not observed at runtime: dun's own transcript for
a `session/new`-created session, as `dun sessions --json` reads it
through `sesslist` (`internal/sesslist/sesslist.go:343-345`:
`ReadSessionTail`'s `Ask` from the last `KindUser` entry, kept unless
`SessionAskedIn` (internal/harness/session.go:212) finds no user
entry). `session/new` waits for the engine to hold the session's
instructions (internal/acp/systemprompt_test.go:137); whether that
hold writes a `KindUser` transcript entry is the one question left.
If it does, `dundRows` (internal/acpgw/dundsessions.go:397-402)
gives the gateway row a `Prompt`/`Last` and defeats `notAsked` in
the two-source derivation once the gateway drops the held session
and the reload reads `dundRows` instead of the log row. That is the
named suspect; it needs a real dun engine, not the fake agent.

## Spec coverage

No spec row covers "no ask until its first message" / an empty new ask
must not read `done`. `docs/product.md:776` states the definition
("an ask | a top-level dund session, from its first message"), and
`TestNoAskBeforeItsFirstMessageAndWorkingAfterItsPlan` encodes it for
dund-only input, but no feature spec states it. Owning feature for a
product RFX: SB The desk's side bar (`f_1m9zc3kzv7gqta426tatab`),
spec `sp_1m9zc3m06b3pwpahvcahtt` ("a session row carries ... that
session's state — waiting, working, plan-working, scheduled, done,
your-turn or stopped"): the symptom is a side bar row reading `done`.
F1 First run's `sp_1majctne1176j165fzpdd6` covers making an ask in a
context, not row state, and is not the owner on that one spec. The
amendment should state the empty-session case explicitly, and that it
holds for the two-source (dund + gateway) derivation. No RFX filed
from this research subtask.

## Next dev subtask

Reproduce with a real dun engine: `session/new` under a device-made
id, write nothing, then read the session's transcript file for a
`KindUser` entry, `dun sessions --json` for its `Last`, and the
derived asks after the gateway drops the session. If a `KindUser`
entry is written at `session/new`, fix at that producer (do not
write one until the first person message), or make `sesslist`'s
`SessionAskedIn` / `ReadSessionTail` ignore it, and add the
reproduction as a test beside `TestEmptySessionNewReloadSurfaces`.
Do not change a live machine definition or timer settings: drive
the behaviour from existing derivation/command inputs.
