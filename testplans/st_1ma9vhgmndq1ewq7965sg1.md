# Research: does any implemented path correct a closed node's tests map, and what is the exact corrected D1/D9 mapping?

Node: st_1ma9vhgmndq1ewq7965sg1 (research subtask of plan
p_1ma9vftna16q33r2xbc5rj). Target node whose record is to be corrected:
st_1ma4e8wtnf8k32t72z99g0 ("A fresh checkout is ready for the declared
suite: make setup builds the test fixtures too").

This is a research record, not a test plan and not a code change. No file
in this checkout was changed to correct the target node's record; the
finding below is that no implemented path can do so.

## 1. Answer in one line

No implemented path edits a closed plan node's judged-against / tests
map, and the exact correction to record once one exists is:

| Spec | Phantom name in the target node's `plan.created` payload | Corrected entry |
|---|---|---|
| sp_1m88f01tc61be4ajae3v80 (D1, "the full test suite passes") | `TestTheDeclaredSuiteRunsGreenOnAFreshCheckout` | **Suite-run attestation** — the declared suite passing (`go test ./...`); no single witness test name. |
| sp_1m88f03km4s902fm9mpp73 (D9, "the project declares a setup command, and a fresh checkout is made ready by running it once") | `TestMakeSetupBuildsTheTestFixturesTheSuiteRuns` | `TestSetupTargetDeclared` only (cmd/dun/setupoffline_test.go:44). |

## 2. No implemented path exists

### 2.1 What this checkout (dun, main@a59f47bf7) shows

- `dun.base.grep` for `TestTheDeclaredSuiteRunsGreenOnAFreshCheckout`,
  `TestMakeSetupBuildsTheTestFixturesTheSuiteRuns`, and `NodeAmend`
  against main@a59f47bf7f102d0329078550c1c015ddf97ed9af: no match for
  any of them.
- Checkout greps for `NodeAmend` and `plan.restate`: no matches.
  `plan.redefine` appears only in docs/issues context, never as code.
  (This checkout is dun, the target app; the aw4 machine's source is not
  in it, so the negative here covers dun only.)
- The dev toolset dispatched for this node contains no `plan.redefine`,
  `plan.restate`, or `NodeAmend` tool. The available write tools
  (file edits, test runs, `done`, etc.) cannot edit a closed node's
  record.

### 2.2 What the researcher verified in the aw4 source

A researcher session (s_1ma9y5hqk1enk23dg0a1dy, via `research.ask`)
checked the aw4 machine itself. Its findings, attributed to that
session rather than re-derived here:

- `plan.redefine`: unimplemented. It appears only as a capability
  string and in `plan/done.md:8923` as "HELD BUT UNIMPLEMENTED".
  No tool in `internal/tool` and no command implements it.
- `NodeAmend` (`internal/command/nodeamend.go:36-67`, CLI
  `internal/cli/write.go:694`): changes only the subkind via
  `amendedFields(RestateStep{Kind: kind})`; refuses `Closed` /
  `SignedOff` / retired nodes (lines 58-60). It does not touch
  `Tests`, `Satisfies`, or `Projects`.
- `plan.restate` (`internal/tool/planrestate.go:23,163` →
  `internal/command/restate.go:RestatePlan`): refuses a settled
  parent (restate.go:362-363) and skips settled children
  (restate.go:496-500). For live children, `amendedFields`
  (restate.go:1215-1260) can change `Satisfies`/`Projects` but never
  reads `s.Tests` — it carries `old.Tests` at line 1218. `Tests` is
  only used when creating a new node (restate.go:1067-1073), despite
  the tool accepting it (`planrestate.go:86,149`).
- Other writers checked: RFX `reassociate:` changes only `Projects`;
  `CreateNode`/`Replaces` creates a new node without editing the old
  node's `Tests`/`Satisfies`; `Commands.Rehome` is a project-root
  move, not a plan node.

Recorded in issues i_1m8d9be2qd4rqnwc20mdf9 ("Tech_lead has no
implemented path to correct a node's judged-against (satisfies)
criterion"), i_1m71r3bjk4fkkjrvjpcd11, and i_1m71y7zj3an1krrwg1p2aw.

Conclusion: the correction cannot be performed by any current role,
including via `plan.restate` or `NodeAmend` re-homing. The plan must
park on blocker i_1m8d9be2qd4rqnwc20mdf9 and wait for the re-point
operation it asks for. Do not re-invent the correction and do not edit
any live machine definition.

## 3. Corrected mapping, pinned

### 3.1 D1 — suite-run attestation, not a witness test

- Spec text verified via `feature_read`: sp_1m88f01tc61be4ajae3v80,
  "the full test suite passes", under feature f_1m88f01pt1t9b4s5c8jjm1
  (D1, "It builds").
- The phantom name is absent from base (see §2.1).
- A single witness test cannot prove "the full test suite passes" —
  naming one would reproduce the original defect in a subtler form.
  The D1 witness tests named in the plan (all verified present in
  this tree: `TestDevBuildHasNoDownloadPaths` in
  cmd/dun/release_dev_test.go:22, `TestFoldMu_BoundaryFoldAndBuildDoNotInterleave`
  in internal/harness/foldmu_test.go:47, `TestCompareBuilds` in
  internal/tui/buildskew_test.go:58, `TestLenientIgnoresExtraFields`
  in proto/proto_test.go:188, `TestLedgerFixtureReplay` in
  replay/replay_test.go:112, `TestPlan_AutoArchiveWiring` in
  internal/harness/plan_test.go:411) are feature-tree attestations;
  they are not a substitute for the suite run itself.
- **Pinned form:** record D1 as a suite-run attestation (the declared
  suite, `go test ./...`, passing), not as one test name. If the tests
  map schema forces exactly one name per spec, that is a schema
  constraint the re-point operation must resolve — it must not be
  resolved here by picking a witness.

### 3.2 D9 — one real test, not two (correction to the plan's premise)

- Spec text verified via `feature_read`: sp_1m88f03km4s902fm9mpp73,
  "the project declares a setup command, and a fresh checkout is made
  ready by running it once", under feature f_1m88f03ey7rt81qfrxgzq4
  (D9, "A fresh checkout is made ready"). The CR re-point feature
  f_1m8efs26wadxec9h9p2nam also exists in the tree, as the plan states.
- `TestSetupTargetDeclared` is real: cmd/dun/setupoffline_test.go:44,
  self-labelled "The D9 guard" (file header, lines 3-4). It was run
  and passed (`dun.test.run`, package ./cmd/dun/,
  filter TestSetupTargetDeclared: 1 passed). It checks the Makefile
  `setup:` target (Makefile:60) and its `.PHONY` / docs naming.
- **Correction:** the plan's premise that D9 is attested to two real
  tests in cmd/dun/setupoffline_test.go is wrong for the second name.
  `TestSetupTargetRunsOfflineFromCache` does not exist: no match in
  this checkout, no match on base main@a59f47bf7, and
  cmd/dun/setupoffline_test.go contains only `TestSetupTargetDeclared`
  as a test function. The offline behaviour it was meant to name is
  proven by a test-plan / spike run (e.g. testplans/st_1m9mz5nfy6han72fehazqv.md,
  `GOPROXY=off go mod vendor` from the warm cache), not by a Go test
  in the listing.
- **Pinned form:** D9 → `TestSetupTargetDeclared` only. Do not record
  `TestSetupTargetRunsOfflineFromCache`; it would be a second phantom.

### 3.3 The dead phantom

`TestMakeSetupBuildsTheTestFixturesTheSuiteRuns` is unsatisfiable in
principle, as the plan states: docs/decisions.md:10335,
"Tests need no prebuilt fixtures: the test binary is the binary
(Carl 2026-12-18)". It is also absent from base (§2.1), so the
correction is a record replacement, not a rename to an existing test.

## 4. What happens next

1. This plan parks on blocker issue i_1m8d9be2qd4rqnwc20mdf9 until a
   re-point operation that can edit a closed node's tests /
   judged-against map is implemented.
2. Once it exists, the remaining work is a single record action on
   st_1ma4e8wtnf8k32t72z99g0: D1 → suite-run attestation;
   D9 → `TestSetupTargetDeclared` (single entry).
3. Verification after that action: re-read the node's record and
   confirm both entries — for D9, that the name is in `dun.test.list`
   (`go test ./... -list .*`); for D1, that the suite-run attestation
   is recorded as such, not as a test name.

## 5. Not re-verified here

- The `feature.attested` timestamps in the plan (2026-11-24,
  2026-11-29 for D1; 2026-12-12 for D9) were not re-checked: no tool
  in this session reads the feature-attestation event log, and the
  plan's own log-provenance rule requires quoting the event kind and
  payload verbatim, which cannot be done from issue/feature reads.
  The spec texts and the existence of the named witness tests *were*
  re-verified (§3); the attestation dates are taken from the plan
  as given, not asserted as independently checked.
- The exact tests-map schema (one name per spec vs. a list, and how a
  suite-run attestation is represented) is not visible in the dun
  checkout; the re-point operation's author must confirm it before
  writing D1.
