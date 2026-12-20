# Research: re-checking a prose-named base surface at cut/pick

Research subtask `st_1maa0rjbb3x4rbq7zftg00` of plan
`p_1ma9xe8dy5kz6e8pz0v7pa`. Question: where a prose-named base surface
is (or is not) re-checked at cut/pick in aw4, and the D10 device
spec-row fate under the decided deferral.

Bases read. dun facts below are read directly in this checkout
(main@b8908c023, 0 behind). aw4 facts are researcher reads at
aw4 main@d6e7dcf6bfd63700f5e33f80ce4e097fdb61fc7d, from two
`research.ask` runs, both returned `PARTIAL:` (soft-deadline cuts);
every still-open item from those runs is listed in §8, not smoothed
over. Event citations name their kind and quote the payload; a
statement the quoted text does not support is marked as this
research's inference, not as an event.

## 1. The measured incident, on dun

- Removal. `docs/decisions.md:7569` heading: "The web client, dund's
  remote access and the native app are removed (Carl 2026-12-12)".
  `:7580` (Removed list) names "`tools/release-android`". A
  `release-android` grep on base matches only `docs/decisions.md`
  and `docs/notes/hand-test-tooling.md` — there is no
  `tools/release-android` file on base.
- False narrator claims in the note, both present tense. 
  `docs/notes/hand-test-tooling.md:26-27` (narrator prose after the
  verbatim `plan.created` quote at `:20-27`): "the APK (built by
  `tools/release-android`, on base — it requires `ANDROID_HOME`)".
  `:204-205` (in §7, re-pointed title 1): "install the
  `tools/release-android` APK, run the device checklist". The
  verbatim quotes at `:20-27` stay as quotes; only the narrator
  claims are false.
- The cut row declared files that exist. The row
  `st_1ma5kd0py0qwdv42bfn9rz` declared `internal/handtest/` files;
  `internal/handtest/handtest.go` exists on base and there is no
  `device.go` in `internal/handtest/` (grep `Device`/`device.go`:
  no matches). Its premise, `tools/release-android`, lived only in
  title/because.

## 2. Cut entry points (aw4)

All creation paths funnel to `Commands.CreateNode`
(`internal/command/command.go:1031`).

- `plan.tasks` → `planTasks`, `internal/tool/plantasks.go:256`;
  validates the batch, then creates via `c.Cmds.CreateNode` per task.
- `plan.decompose` → `planDecompose`, `internal/tool/planning.go:154`
  (registered `internal/tool/tool.go:648`). It sets **no `Files`
  field at all**: the `CreateNode` struct literal at
  `planning.go:371-415` sets Kind/Subkind/Parent/Title/Projects/
  ExpectedTurns/TestTurns/Packages/EstimateBasis/By/Optional/
  Priority/PriorityBecause/Satisfies/Tests/Delta/Issue/Replaces/
  ProjectExplicit — no `Files`. Its other guards are sizing/estimate,
  settled/cross-plan claimants, `TestsRefusal`. So decompose has no
  base-existence check of its own; any check is indirect via
  `CreateNode`.
- `plan.restate` → `RestatePlan`, `internal/command/restate.go:336`.
  Besides the spec-premise guard at `:850` (§4), it has no direct
  `baseTreeCheck`/`FileOnBase`/`OnCommit`/`ShowAt` call; new steps go
  through `CreateNode` at `restate.go:1071-1075` with `Files: s.Files`.
- The only `files[]` base check on cut is in `CreateNode`,
  `command.go:1630-1638`: `if len(in.Files) > 0 && in.Subkind != plan.Dev
  { ... c.baseTreeCheck(ctx, pn, in.Files) }` — **non-dev only**.
  Dev subtasks are exempt ("absence on base is the normal case for
  the first subtask of any feature"). This is why a dev row naming
  `internal/handtest/device.go` (absent, legitimately) plus a
  removed prose surface passed cut untouched.

## 3. Pick entry points (aw4)

- Candidate ranking: `Candidates` calls `w.projectBaseMatchHold`
  (`internal/orchestrator/sprint.go:1632`, next to `branchFileHold`
  at `:1620`). `projectBaseMatchHold` (`sprint.go:1929`) runs, in
  order: the spec-project check (`:1931-1935`); a cited-files check
  over each loadable subtask's `n.Files` via `w.FileOnBase`
  (`:1947-1967`); then an issue-text path check via
  `project.PathTerms(title, body)` (`:1973-1981`), where
  `title, body := i.Current()` is the **issue**, not a subtask.
- Load path: `SprintWorld.plan` calls `w.targetExistenceFilter`
  (`sprint.go:3537`); `targetExistenceFilter` (`sprint.go:2065`)
  loops `for _, f := range n.Files` (`:2075-2085`) through
  `w.FileOnBase` — no title/because access.
- Both pick checks read `files[]` only for subtasks. Neither
  extracts a path from a subtask's title/because (§5).
- The settled pick-time spec `sp_1m74p6ev13b1m11fysm5ed` (aw4
  ledger, verbatim): "at pick time, before a subtask is admitted to
  the sprint's active set, the machine checks that the subtask's
  plan's cited files exist in the sprint's project base (not merely
  the plan's declared base) and that the subtask's spec names the
  same project as the sprint's work; a subtask whose cited files are
  absent from the sprint's project base, or whose spec names a
  different project, is not admitted — it is deferred with a
  recorded reason naming the absent files or the project mismatch,
  and the next-ranked stream is selected, so a mis-homed subtask
  does not consume a sprint window proving its own premise false in
  the checkout". "Cited files" here is the `n.Files` loop above —
  the prose-named surface is not covered. (The spec ids
  `sp_1m74p6ev13b1m11fysm5ed` and `sp_1m74gqdfr0eek3xw69ajb3` do not
  appear as literals on aw4 main; their mapping to these functions
  is via doc comments, not a verified spec-row citation.)

## 4. The restate premise guard (aw4)

`internal/command/specpremise.go:77` `specPremiseCheck`, invoked at
`restate.go:850-857`, guards the restate fold only: "So the fold now
asks, per step that promises to land or amend a spec row: is the
premise still open on base?" It refuses when a promised row is
SupersededBy/Retired on base, or a gating node settled without
landing. What it extracts is `specRowsPremised(k, title, body,
satisfies)`: `satisfies`, plus — for non-dev kinds only — the first
row named by `SpecReferencedBy(title, body)`. It extracts spec ids
and gating node ids, **not file paths**. It does not run on cut
(`plan.tasks`/`plan.decompose`) or on pick.

## 5. Prose-path extraction: none that checks a subtask's premise

No existence-checking extractor of a repo path from a subtask's
title/because was found. The prose→path extractors that exist are
all scoped elsewhere, and one is extension-gated:

- `project.PathTerms(title, body)`, `internal/project/misreg.go:196`:
  keeps only tokens passing `isFilePath` (`:217`) — slash present,
  not URL/glob, **last segment has a file extension**
  (`hasFileExtension`, `:235`). Sole production caller:
  `projectBaseMatchHold` on the issue's title/body
  (`sprint.go:1974`). Even if it were pointed at a subtask, it
  would **miss `tools/release-android`** — no extension.
- `signatureTerms`, `misreg.go:26` (title + first paragraph, slash
  tokens), feeds `MisregistrationCheck` (`misreg.go:162`), a fuzzy
  `GrepRefs` prompt finding, not an existence refusal. Who calls
  `MisregistrationCheck` was not settled (grep aborted; §8).
- `pathTokens`/`pathTokensBody`, `internal/command/rfx.go:368/:389`,
  sole production caller `rfxSubjectPathCheck` (`rfx.go:604`): RFX
  subject plus issue body only.
- Not path extractors: `symbolScopeCheck`/`namedSymbols`
  (`internal/command/symbolscope.go:48`, `:214`) extract symbols via
  backticks/snake_case and explicitly skip file paths;
  `SpecReferencedBy` (`internal/command/amendmentgate.go:65`)
  returns the first `sp_` token.

## 6. Base-existence helpers (aw4) and which fits where

- `(*Commands).baseTreeCheck`, `internal/command/basetree.go:21`:
  base ref = the project's SCM `Base`, default `"main"` (`:49-52`);
  per file `git cat-file -e base+":"+f` with `cmd.Dir = root`
  (`:60-61`). No-op (nil) when no files, unregistered project, no
  SCM, or `root == ""` (`:23-46`); missing files → refusal naming
  them (`:73-78`). Cut-side helper, but `CreateNode` only calls it
  for non-dev nodes, and `plan.decompose` never sets `Files`.
- `SprintWorld.FileOnBase`, `internal/orchestrator/sprint.go:804-811`,
  wired at `internal/command/sprint.go:1041`: resolves
  `baseOf` → `project.BaseCommit(ctx, p)` (`:964-973`) and calls
  `project.OnCommit(ctx, p, base, file)` — the **sprint's project
  base**, not the plan's declared base. Failure: project/BaseCommit
  error → `(false, err)`; comment `:1036-1040`: "A check that cannot
  run (no git checkout, no base commit) returns (false, err): the
  file is not held." This is the pick-side shape a prose-named-path
  check should reuse.
- `existsOnBase(root, dir, token)`, `internal/command/startable.go:800`:
  no git, no base ref — `os.Stat` on the local tree (absolute token
  as-is, else `filepath.Join(root, [dir,], token)`); any stat error
  → false. **Not a base check**; do not reuse for a base premise.
- `project.OnCommit` internals (`internal/project/filesat.go:69`)
  were located by grep only, not read (§8).

## 7. D10 device spec-row fate

The spec row `sp_1m9ccm3hj82f6jqs6zegpw` (dun D10, verbatim):
"Given a feature with a device hand-test checklist / When the suite
runs against an Android emulator or device / Then the checklist is
drivable over adb." It is present on the dun ledger at read time.

The decision on the row is RFX `x_1ma6t5aqd3bpe39j4g20z2` (kind
`answers`, Decided, about `st_1ma5kd0py0qwdv42bfn9rz`). Its
`Answer` field, verbatim: "1. Defer as superseded: drain the device
row now, re-point when the app is rebuilt". The RFX's `Context`
states the premise dead: the node was "dispatched to build
internal/handtest/device.go + device_test.go: install the
tools/release-android APK on an emulator/AVD and run the device
checklist as a check that skips naming adb when absent (spec
sp_1m9ccm3hj82f6jqs6zegpw ...)" and "No dun feature has a device
hand-test checklist on base anymore, so the spec's Given is
false". The RFX decided the **node/aged row**; it did not retire
the spec row.

Settled handling for the spec row itself (plan instruction, not an
event): **keep it open and unclaimed**. The promise (a device
checklist drivable over adb when a device feature exists) is not
void; retiring it would be a project-manager `feature.amend`
decision, which tech_lead/dev do not hold. No dev subtask in this
plan claims it and none delivers a device checklist. There is no
deferred-state convention for spec rows in the dun tree to apply
instead: a `deferred`/`deferral` grep hits 31 places in 22 files,
all generic (scheduling, retry, pidfiles) — none is a spec-row
state. The sibling note-premise row under D10,
`sp_1maa3q6wp6n9v825vywycz`, **is** on the ledger (approved by RFX
`x_1maa0yt209sjnhxt3vme1j`, kind `approval`, Decided; `Answer`:
"1. Approve feature.amend add_specs under D10: 'Given a hand-test
note naming a base surface / When that surface is removed from base
/ Then the note records the removal and the row's deferral, and
does not state the surface as present on base'") — that unblocks
the docs-correction subtask, which claims that row and no device
checklist.

The aw4 admission spec is decided but not yet on the aw4 ledger:
RFX `x_1maa026w79ztq3jma2vjj5` (kind `answers`, Decided) `Answer`,
verbatim: "1. Add a new aw4 spec row: a path named in a subtask's
title/because that is absent from the sprint's project base defers
the row at pick/cut, naming the absent path". A ledger grep found
only the existing `sp_1m74p6ev13b1m11fysm5ed`, no title/because
row. The aw4 dev subtask therefore needs the `feature.amend` first,
as well as `plan.requires` on this research subtask.

## 8. u1/u2 status, and what the aw4 dev subtask needs

u1/u2 are the hand-test unknowns, recorded in
`docs/notes/hand-test-tooling.md:160-179` from their source events:
the labels exist only in the plan body (`plan.written`, seq
4635390, "Unknowns on the issue (they widen the estimate)"); on
the issue they are two `issue.unknown_added` events (seqs 4529690
and 4529693), carrying no u1/u2 id — u1: "Can the aw4 sandbox
dev-toolchain image give an Android emulator access to /dev/kvm
(nested virtualization), or must the device checklist run on a
different execution surface (physical device held by Carl, or a
cloud emulator)?"; u2: "What identity do the signed-in passes run
against: real operator credentials for dun.iodesystems.com, or a
local dund with a seeded test user? Same question for the model
credentials the raglit and delayed-settle checklists need (real
keys vs a stub/fake OpenAI-compatible server)?" The note's §5
conclusion, quoted: "Neither blocks the driver code: the device
driver probes /dev/kvm and adb/emulator presence and skips with the
name absent (§4), so u1 gates only the actual run. u2 gates the
real-hz web pass and the real-model settle pass".

For this plan neither is answered empirically, and neither needs
to be: neither gates the docs correction or the aw4 admission
change. Both stay open until the app rebuild (dun-acp stabilizes),
when u1 (execution surface) and u2 (identity) are re-asked against
the rebuilt surface. Claiming either is settled now would go
beyond the quoted events.

What the following aw4 dev subtask needs, in one place:

1. Pick side: extend `projectBaseMatchHold` (`sprint.go:1929`) /
   `targetExistenceFilter` (`sprint.go:2065`) — the `n.Files` loops
   at `:1947-1967` and `:2075-2085` — with a subtask title/because
   path scan checked through `w.FileOnBase` (sprint project base,
   `sprint.go:1041` wiring), deferring with the absent path named,
   exactly the shape of `sp_1m74p6ev13b1m11fysm5ed`.
2. Cut side: `plan.decompose` sets no `Files` and `CreateNode`'s
   `baseTreeCheck` is non-dev only (`command.go:1630-1638`), so a
   cut-time prose check must be added at `CreateNode` (or in
   `planDecompose`/`planTasks`) — reusing `baseTreeCheck`'s
   `git cat-file -e base+":"+f` shape, not `existsOnBase` (local
   `os.Stat`, not base).
3. Extraction must not reuse `PathTerms` as-is: its
   `hasFileExtension` gate (`misreg.go:235`) misses extensionless
   paths such as `tools/release-android` — the measured incident.
   Precision (illustrative paths in prose deferring a good row)
   is the risk named in the deciding RFX's option 1 cons.
4. Gated on the aw4 `feature.amend` adding the new spec row
   (§7) and on `plan.requires` on this subtask.

Still open from the two `PARTIAL:` research runs (not load-bearing
for the entry points above, named so they are not silently
dropped): who calls `project.MisregistrationCheck`
(`misreg.go:161`); `project.OnCommit` internals
(`internal/project/filesat.go:69`); the `planTasks` body
(`internal/tool/plantasks.go:256`) was not re-read in the second
run — its funnel to `CreateNode` rests on the first run.
