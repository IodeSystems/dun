# First-done repetition proof: where it would bind

Research for the aw4 done gate decided by RFX `x_1mb8r3m60f1d8xwna82s4e`
(option 1: "Aw4 done gate: refuse first done without replay + recorded
repetition run"). The sibling subtask mints the F28 spec row(s); this note
maps the seam only. It does not mint rows or design gate code.

Scope of evidence: this checkout is dun and holds no aw4 code. Every aw4
`file:line` below is from researcher session `s_1mb8z84p7ee2s3rtp5wjd1`
against aw4 base `main@4d1123d56c868e46d77fbf246ed77b14a80fefad`, cited
here as researcher-reported. Spec texts and the dun proof shape were read
directly (see Sources).

## Short answer

Bind the check in `doneInner` (`internal/agent/done.go:223`), immediately
before `Transition(..., Verdict: "ready", ...)` (`done.go:700`), after the
stage/commit block. That is the only point where the node is still
`active`/`checking`, the final tip exists, and a refusal is non-terminal.
Do not put it in `priorEvidenceFor` (`internal/command/command.go:6865`):
that is the reviewer-close freshness gate, not a done gate.

The check as researched reuses `LastTestPlanRun` plus live `branchTipOf`
for tip equality, and re-reads the plan text from the tree to find
`-race`/`-count`/env/guard-test. It must not re-implement the
declared-set / `NeedsRebase` freshness logic.

## 1. Replay tip: not recorded in a form a gate can read

- `ReplayOntoBase` (`internal/command/replay.go:53-180`) returns
  `BaseReplay{Rebased, Branch, From, To, Behind, Committed}`. On a clean
  replay, `From`/`To` are fork points (`project.ForkPoint`,
  `replay.go:141,157`), not the replayed branch tip.
- On conflict (`!got.Merged`) it returns `out, nil` before setting
  `From`/`To`/`Behind` (`replay.go:154-156`); the only durable trace is
  the tool's printed string (`internal/tool/replay.go:30-38`).
- The only event written is `RecordBranchBase(..., BranchBaseViaReplay)`
  (`replay.go:150-152`), whose payload is `{project, branch, base, via}` —
  a base name, no base SHA, no branch tip, no `From`/`To`
  (`internal/command/branchbase.go:28-36, 74-84`). The file header states
  it appends no plan event and changes no node state; the call is recorded
  by the transcript (`replay.go:13-16`).

So a done gate cannot today read a persisted replayed tip + base SHA. It
can only read the latest `plan.branch_based` name and live git tips.
Closing this needs a recording change first: an event from
`ReplayOntoBase` carrying base SHA and replayed branch tip (and `From`/`To`),
or a gate-side transcript scan. Live tips alone do not prove a replay
happened — a branch cut after the last base move looks the same.

## 2. testplan.run recording: tip recorded, argv/env not

- `testplan.run` and `testplan.append` funnel into `testplanExecute`
  (`internal/tool/testplan.go:363-434`), which runs
  `demo.Runner{Dir, ArtifactDir, ScratchDir, Timeout}.Incremental`
  (`testplan.go:379-380`). `testplan.append` writes the block then calls
  the same execute (`testplan.go:228-233`).
- The durable event `plan.testplan_ran` (`internal/command/testplan.go:16-47`)
  holds `Node`, `Session`, `Path`, `PlanHash`, `Blocks`, `Ran`, `Cached`,
  `Passed`, `Failed`, `Document`, `Artifacts`, `Refs`, and `BranchTip`
  (filled by `RecordTestPlanRun` via `branchTipOf` when empty,
  `command/testplan.go:63-68`). No script text, no argv, no env, no base
  SHA, no per-block exit codes in the event.
- The local cache `record.json` (`testplanRecord`, `testplan.go:98-108`)
  holds `PlanHash` (SHA-256 of plan text only), `At`, `Passed`, per-block
  `demo.Result` (which includes `Block` with `Script`, `Produces`,
  `Inputs`, plus `Stdout`, `Stderr`, `ExitCode`, `Duration`, `RanAt`,
  `Cached`, `Frozen`; `internal/demo/demo.go:80-132`), and file-layer
  `Refs`. `testplanExecute` does not set `Runner.Env`; execution adds only
  `OUT=`/`SCRATCH=` (`demo.go:468-476`).

Consequence: `-race`, `-count`, `GOMAXPROCS=2` and the guard-test name
exist only as substrings of `Block.Script` in the cache or in the plan
file itself. A gate must re-read the plan text from the tree (or via
`Refs`) and parse the script, and require the relevant block `Ran` (not
`Cached`), `Passed`, with `BranchTip` equal to the current committed tip.
The dun proof shape in `testplans/st_1mb7qxkg79td57em11dbn5.md` fits this
reading: one block, `GOMAXPROCS=2 go test -race -count=20 -run '^(...)$'`
over the named tests including
`TestModelFilesSameSizeSameMtimeRewriteDerives`, `produces=idle-repetition.log`.

Ordering gap to design around: `done` commits stage output before
`Transition(ready)`. If that commit moves the tip, a testplan run done
before `done` has `BranchTip` != final tip. The gate must either require
the run after the final commit (refuse and tell the dev to re-run
`testplan.run`, then call `done` again) or record the tip the proof
binds to explicitly. Do not silently accept a pre-commit tip.

The hand-off test run is not a substitute: `handoffTests`
(`done.go:390-391`, definition `done.go:852-870`) checks, and
`StartHandoffRun` (`done.go:836-843`) runs it once, after the node reaches
`in_review`. A repetition proof must be recorded before first `done`,
not after it.

## 3. First done vs re-done after send-back: readable from transitions

Readable at done time from the node's `plan.transitioned` history
(`TransitionedPayload.From`/`To`, `internal/plan/dag.go:633+`).
`handoffTests` only proceeds from `Active` or `Checking`
(`done.go:858-862`), so a prior transition with `To == in_review`
(followed by `in_review -> active`) distinguishes a re-done. The existing
pattern is `sentBackFromReview` (`internal/command/rehand.go:150-221`):
scan `KindCommandRan` + `KindTransitioned`, arm on entry to `in_review`,
clear on a further `in_review` exit. A first hand-off is no prior
`To == in_review` in `log.Aggregate(plan.Aggregate, node)`; a
check-failed-only node that never reached `in_review` is still first
(`checkFailedOnly`, `rehand.go:33-66`).

The spec row must state the later-done rule explicitly: the researched
gate applies to first hand-off only. Whether a re-done after send-back
is exempt entirely, or exempt only if the first hand-off passed the
gate, is a wording decision for the minting subtask, not settled here.

## 4. Overlap with the freshness gate p_1mb7tjr352vmqrmq6qv69k: none to duplicate

Freshness, claimed by `p_1mb7tjr352vmqrmq6qv69k` (status `proposed`):

- `sp_1mb7sysra9ktfjbxxc2272` — passing check survives unrelated base
  commits (none touching its declared files, test plan, or `*_test.go`
  beside a declared file); accepted without replay, naming intervening
  commits.
- `sp_1mb7sysrad4hngsk417cvq` — intervening base commit touching the
  declared set invalidates the passing check; replay onto the new base
  required before hand-off or close.

Current code still does the bare check: `priorEvidenceFor`
(`command.go:6897-6915`) refuses on any `project.NeedsRebase` movement.
That gate sits at reviewer close, not `done`.

The repetition gate is new in three respects the freshness helper does
not check: `-race` with `-count>=20` (and `GOMAXPROCS=2` for the
idle-no-work case), a discriminating guard test (or stated
not-applicable), and binding both to the replayed tip at first `done`.

Closest existing row, unclaimed: `sp_1mb66j1td06653qwnrw1ac` — hand-off
replays the branch onto the current base tip and re-runs the named tests
on the replayed tip. The repetition gate reuses that replay-and-rerun
shape but adds the repetition conditions and the first-done scope. The
gate should ask "is this replay still current?" through the freshness
rule once built, not re-implement declared-set expansion or
`NeedsRebase`.

## Dev subtask shape (for the tech lead, after rows are minted)

One per seam, in dependency order:

1. Recording seam: persist replay evidence (base SHA + replayed branch
   tip) from `ReplayOntoBase`, and make the testplan event (or a gate
   re-read of plan text via `Refs`) sufficient to check `-race`,
   `-count`, env and guard test without trusting a local cache.
   Test: replay then read back the recorded tip/SHA; conflict path
   records no clean replay.
2. Gate seam: in `doneInner` before `Transition(ready)`, refuse first
   `done` (no prior `To == in_review`) without a passed, actually-run
   (not cached) repetition block whose `BranchTip` equals the final tip
   and whose script carries the required flags and guard test.
   Test: first done refused without proof, accepted with proof on the
   final tip, re-done after send-back not re-walled, stale-tip proof
   refused.

Open questions for the minting/tech-lead step, not settled here:

- Applicability: how the gate knows the work is Go / concurrency- or
  idle-sensitive and therefore owes `-race` repetition, vs docs-only or
  non-Go work. The RFX listed an exemption path as required; no
  detection seam was identified.
- Whether `GOMAXPROCS=2` is required for all repetition proofs or only
  the idle-no-work case named in the issue.
- Later-done rule (see §3).

## Sources

- RFX `x_1mb8r3m60f1d8xwna82s4e` (decided, option 1; comment quoted in
  the decision record).
- `feature_read` (aw4): F28 rows `sp_1mb66j1td06653qwnrw1ac`,
  `sp_1mb7sysra9ktfjbxxc2272`, `sp_1mb7sysrad4hngsk417cvq`; claimants
  `p_1mb7tjr352vmqrmq6qv69k` / `st_1mb7tkz58aahyhgs7k92jq` for the
  freshness pair, none for `sp_1mb66j1td06653qwnrw1ac`.
- `testplans/st_1mb7qxkg79td57em11dbn5.md` (proof shape).
- Researcher session `s_1mb8z84p7ee2s3rtp5wjd1`, aw4 base
  `main@4d1123d56c868e46d77fbf246ed77b14a80fefad` (all aw4 file:lines).
  One researcher claim is superseded by direct reading: the content of
  `sp_1mb66j1td06653qwnrw1ac` (see §4 above).
