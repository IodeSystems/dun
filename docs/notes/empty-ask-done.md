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

## Not settled

No producer traced so far defeats `notAsked` for a never-written
session, in dund-only or two-source derivation. Two producers were not
observed at runtime and remain open:

1. A `session_info_update` title the agent sends at `session/new`
   (or on the reload's `session/load` replay). `scanLog` would carry it
   into the gateway row; any title other than the folder name defeats
   `notAsked` via `titled`, and `stateOf` then returns `done` for the
   idle root. Check the log of a session/new-then-reload run.
2. A plan sidecar the dun engine writes at session start, picked up by
   dund's `planList` into `Listing`. A plan defeats `notAsked`
   (derive.go:939); a closed/finished one then draws `done`.

The desk-side `Logged.activity` path (gateway `sideRows`,
`sidebar.go:520-555`) can draw a non-ask row, but its idle value is
`your-turn`, not `done`, on the code as read; it is not the named
defeat unless a held session's `sideTrack` holds a `plan` entry, which
needs a turn.

## Spec coverage

No spec row covers "no ask until its first message" / an empty new ask
must not read `done`. `docs/product.md:776` states the definition
("an ask | a top-level dund session, from its first message"), and
`TestNoAskBeforeItsFirstMessageAndWorkingAfterItsPlan` encodes it for
dund-only input, but no feature spec states it. Owning feature for a
product RFX amending it: F1 First run (`f_1majctmrrfwxb0frnmvygq`,
spec `sp_1majctne1176j165fzpdd6` covers making an ask in a context);
the amendment should state the empty-session case explicitly, since
the fix must hold for the two-source (dund + gateway) derivation.

## Next dev subtask

Reproduce at runtime first: start a New ask, write nothing, reload,
then read the gateway log for the session (title updates) and dund's
`Listing` (plan sidecars). Fix at the producer the log names: drop a
title that arrives before the first message from the gateway row, or
exclude unasked sessions from `planList`, or, if the defeat is a field
in `Derive`'s merge, tighten `notAsked` against it. Add the
reproduction as a two-source `Derive` test beside
`TestNoAskForEmptySessionTwoSources`.
