# A complete ask (F22) and a step's critic (F21)

source: Carl 2026-12-29, docs/product.md F21, F22. Graph: docs/graphs/complete-ask-and-critic.yaml.

## F22: the completeness check

- **One side call, the rephrase call's.** `rewriteOnce` (harness rephrase.go) is the one bounded,
  tool-less, best-effort rewrite: /rephrase uses it with its instruction, the check with
  `completeInstruction`. Kind `complete`; the session's side runner (`side_calls.complete`, tier
  medium by default; a tier with no model is the session's). Any failure passes the words through.
- **Its reply:** `COMPLETE`, or `MISSING: <parts>` and the rewrite under fixed headings
  (Goal, Flow, Constraints, Done when, Out of scope, Ruled out, Open questions). Flow is an
  F-number from the workspace's `docs/product.md` table, quoted into the call when it has one.
- **The person's first ask.** A root session (dund's row has no SpawnedBy), interactive, with
  dund (an ask needs it), its first person message, more than 2 words, no slash. COMPLETE: the
  turn runs on their words, no prompt. MISSING: no model turn. dun writes the rewrite and their
  words to `<plan dir>/ask-rewrite.md`, and asks with the main agent's own ask node
  (`askNode`): "Start work on this brief?", options accept, edit, use my words; `why:` the
  missing parts, `see:` the file. The ask card is the one the desk shows already: no new kind.
- **The answer.** dund's `plan-answer` closes the node (a call node) and wakes the session with
  `[dun] step N … answered by you`. PlanAnswered records the brief: accept → the rewrite; use my
  words → their words; edit (or their own words) → the text they wrote; edit with no text → the
  rewrite, and the model asks what to change. The next turn runs on the brief in place of the
  wake's words. The state is `<plan dir>/ask-rewrite.json` (asked, accepted, started): a
  restarted engine reads it.
- **A message while the ask waits** drops the ask step; the turn runs on both messages.
- **A brief to a child.** `agent run --brief` runs the same call on the brief before the spawn.
  MISSING refuses the spawn with the parts ("missing: done-when, files"), to the parent, never
  the person. The same brief sent again spawns (the parent saw the gaps): a hash of the last
  refused brief. A step's brief is built from a validated step (title and done when are
  required by plan-format.md's validation): its check is the parse, no side call.
- **Off:** nudge `complete-ask` (`DUN_COMPLETE_ASK=0`, config.json `nudges`).
- **Latency** (2026-12-29, a canned runner, no network, load 25): `CompleteAsk` takes 11 ms for
  COMPLETE (dund's row list, the transcript read, the record), 92 ms for MISSING (two plan edits,
  ask-rewrite.md, the ask to dund), 20 runs each. Add the side model's one round-trip. The ux stub
  (tools/ux stub.go) answers the check COMPLETE, so a walk's first message runs as written.

## F21: a step's critic

- **The field:** `review: critic` on a step (plan-format.md), the only value. **When:** its
  child reports, the done-when check passed (or has none), before the report reaches the
  parent or the join runs. Under conduct and without.
- **The critic** is a spawned session through the one spawn request (`PlanSpawnRequest`, no
  Step: SpawnedBy the plan's session). It counts in `kidsRunning`, so against agents.max; dund's
  queue bounds it again. Its brief: the step's title, done when, files, the diff of the files
  the run changed (`git diff` in the workspace, an untracked file whole, 48 KiB at most), and
  the checklist. Never the child's report or account.
- **Checklist:** correct against done when; hang or deadlock; work escaping a stop, cap or
  grant; data lost or duplicated; what the person sees changed; the tests that prove it.
- **Its answer** ends `VERDICT: pass` or `VERDICT: findings`, one `- <location> | <failing
  sequence> | <fix>` each; its `<critic> finished: …` is taken in PeerMessageAs, not the model's.
- **pass:** the held report goes on (join under conduct, the notice), with `critic: pass`.
- **findings:** the step's child gets them as its next brief (the one message verb) and works
  again; its next report is checked and reviewed again. 2 reopens at most: the third findings
  go to the parent with the report, the findings and "Decide: close the step, send it back
  ([ ] with reason:), or drop it".
- **No verdict**, or no critic started: the report goes to the parent with the words or why.
- **The row:** dun writes `critic: <verdict line>` on the step (a dun field, plansvc listing
  `critic`); the desk's step row shows it under its title, as a retarget's note.
