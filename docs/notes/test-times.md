---
question: Where does make test spend its time, and what was cut?
source: test speed-up 2026-11-18; aw4 i_1m7rcycns7p3f1fk52rzq7, i_1m7rcydjs33e96z8aghtwq
---
Measured with `GOWORK=off go test -json ./...` (make test's flags: none) on
the 24-core dev box. The box was shared: load average 81 for "before", 32-45
for "after" (`-count=1`, so nothing came from the test cache). Part of the
drop in internal/tui and internal/harness is the lower load; cmd/dun and the
named tests below changed for the reasons given.

Wall time of the go test step: 219 s before, 108 s after. It is the
slowest package plus the build: packages run side by side (`-p` defaults
to GOMAXPROCS, 24 here), and inside the slow packages tests run one after
another: before, no test in internal/tui, cmd/dun, internal/harness or
internal/ragd called t.Parallel; 26 tui, 18 cmd/dun and 88 harness test
files use t.Setenv, which forbids it in that test.

| package | before (s) | after (s) |
|---|---:|---:|
| internal/tui | 197.6 | 96.2 |
| cmd/dun | 165.1 | 14.6 |
| internal/harness | 139.4 | 104.7 |
| internal/ragd | 35.0 | 30.0 |
| internal/dund | 6.8 | 6.1 |
| internal/dundapi | 3.9 | 2.4 |
| internal/update | 3.1 | 2.2 |
| internal/mcpserver | 2.1 | 1.6 |
| others | < 2 each | < 2 each |

The 20 slowest top-level tests before:

| # | test | package | before (s) | after (s) |
|---:|---|---|---:|---:|
| 1 | TestAdoptAcrossDundReexec | cmd/dun | 86.79 | 8.14 |
| 2 | TestResize_OffsetStaysInRangeAcrossEveryHeightChange | internal/tui | 45.79 | 15.63 |
| 3 | TestCLI_BareWordIsRefused | cmd/dun | 43.41 | 4.37 |
| 4 | TestNoShrink_RandomEventStreams | internal/tui | 41.41 | ~9 (8 parallel subtests, 8.8-9.3 each) |
| 5 | TestMCP_StartSettleOffByDefault | cmd/dun | 20.01 | 0.00 |
| 6 | TestScreen_ScrollingMatchesView | internal/tui | 5.59 | 1.22 |
| 7 | TestNoBounce_LiveSplashRewritesItsRowsInPlace | internal/tui | 5.17 | 1.19 |
| 8 | TestScrollFold_ScrolledUpWhileOutputArrives | internal/tui | 4.87 | 5.29 |
| 9 | TestFlags_RealBinary | cmd/dun | 4.82 | 4.59 |
| 10 | TestStart_AddedServerStartsInTheBackground | internal/harness | 4.29 | 4.28 |
| 11 | TestBox_DescendScrollAndLeave | internal/tui | 3.86 | 2.14 |
| 12 | TestBox_DoneKeepsTheHeight | internal/tui | 3.57 | 1.09 |
| 13 | TestStart_SlowServerJoinsAfterReady | internal/harness | 3.29 | 3.25 |
| 14 | TestBox_SelectionMovesPastBoxes | internal/tui | 3.23 | 1.66 |
| 15 | TestHostShell_DonationFreesTheShellForTheNextCommand | internal/harness | 3.09 | 3.04 |
| 16 | TestOfFile_RealBinaries | internal/update | 2.55 | 1.72 |
| 17 | TestMouse_ClickInBoxBodyDescends | internal/tui | 2.50 | 1.64 |
| 18 | TestServerLog_OffWhileStartingStopsTheStart | internal/harness | 2.42 | 2.36 |
| 19 | TestPrepareImage_Downscales | internal/harness | 2.39 | 1.77 |
| 20 | TestBox_TailFollowResumesOnLeave | internal/tui | 2.38 | 1.42 |

What was slow, and the change:
- cmd/dun: TestMain moved HOME to a temp dir, so each `go build` a test ran
  used an empty GOCACHE and GOMODCACHE (a full recompile and module fetch,
  40-80 s a build; tests 1, 3 and 9 each paid it). TestMain now keeps the go
  command's own caches. The adoption test's two builds run side by side, and
  the built-binary tests are t.Parallel.
- TestMCP_StartSettleOffByDefault: the fake dund never answered the send, so
  each start waited out sendAckWait (10 s). It acks now.
- TestNoShrink_RandomEventStreams: event-only subtests, now t.Parallel.
- TestResize_*: the fixture typed 25 questions key by key; it pastes them.
- TestScreen_ScrollingMatchesView: a frameless message waited the 5 s settle
  deadline; 500 ms of silence is quiet now.

Left as they are, and why:
- internal/tui in general: tuiModel is 136 KB and copied by value per
  Update; about a third of CPU is GC (i_1m7rcycns7p3f1fk52rzq7, a product
  change). GOGC=400 gave 12-17 % on the package at 3x RSS: not applied.
- internal/harness: no single slow test; the long tail ran serially
  (i_1m7rcydjs33e96z8aghtwq). The 2-4 s tests wait for a real timeout, job
  threshold or SIGKILL grace. Made parallel 2026-12-07, below.
- internal/ragd: 18 tests at about 2 s each, below harness's time; not
  looked into.

## internal/harness in parallel (2026-12-07, i_1m7rcydjs33e96z8aghtwq)

`go test -count=1 ./internal/harness/`, 3 runs each, same box (load 20-30):

| | runs (s) | -race (s) |
|---|---|---:|
| before (4243745d): 1159 tests, none parallel | 155.9, 157.7, 151.9 | 342.9 |
| after: 112 of the slowest parallel | 59.8, 58.0, 54.4 | 117.4 |

The 40 tests of 1 s or more were 92-98 s of the 155. What is left, about
46 s, is the serial remainder: about a thousand short tests, and the ones
that must stay serial.

What a parallel test may not do (parallel_test.go says it too):
- t.Setenv. testHome, testUserHome and testTmp set DUN_HOME, HOME and
  TMPDIR for a serial test and leave a parallel one on TestMain's. A
  harness's own env reads go through Config.Getenv (withEnv).
- Set a package var. Timings a test shortens are Config.Waits (server
  grace, exec grace cap, "still" ticker, idle-open, child job poll,
  list_changed delay); the dunctl binary is Config.Bin (withDun).
- Write the global home: the user server list, global notes and
  strategies, extensions, rag sources. A parallel test reading the shared
  home would see them (an extra "strategies" index sync failed
  TestSessionIndex_StartSyncsExistingFolds).
- Share a session id: it names TMPDIR/dun-<uid>/<id> (TestMain unsets
  XDG_RUNTIME_DIR, so ctl.sock is in it), jobs/<id> and plans/<id> there;
  testSessionFile makes it unique. A test holding two harnesses at once
  uses uniqueSessionFile: ctl.Listen leaves a live socket alone.

## No builds in tests (2026-12-11)

(Since 2026-12-18 there is no fixture build at all: "No fixtures" below.
What follows is the history.)

Carl: "We should NOT build binaries in test. Running a binary for artifact
conformance seems normal." No `_test.go` runs the go command now. What the
tests built, tools/testfixtures built into `$DUN_TEST_FIXTURES` (default
tmp/testfixtures), with the same flags: the static dun (cmd/dun's testDun,
harness's dunctl), the adoption test's v9.9.1/v9.9.2, the cross-build pair
(old, and a copy of the tree with proto.Version+1), internal/update's six
tiny-module builds, internal/acpgw's fake duns and source build, cmd/dun's
go-installed fake tool: 24 binaries. Since 2026-12-12 it is two kinds
(below, "Fixtures: one build and the pinned releases"): the static dun, and
the real releases tools/testfixtures/releases.json pins. A test waits for the one it runs
(internal/testfixture: `Path`, `Copy`, `Fact`), and fails on a build error,
a missing fixture, a dead build, or a fixture older than the module's Go
source or built by another toolchain (its .ok's go= fact against the
test's runtime.Version).

The cache: go test keys a result on the size and mtime of every file the
test opened or stat'ed inside the module. The first cut cleared the dir
and rewrote every fixture each run, so cmd/dun, the harness shards and
acpgw never showed "(cached)". Now the dir is kept; each fixture is still
built every run (the build cache makes that mostly links) but put in place
only if its bytes differ, and its .ok rewritten only if the facts differ or
it is older than the newest Go source. The builds are reproducible for
that: sources at the same path each run, git commits at a fixed date. A
test whose fixture is fresh reads just NAME.ok (and runs or copies NAME),
never .building or .err, and testfixture.NewestSource lists the module
through syscall, not os, so the walk is not recorded (its directories'
entries, .git and tmp/ among them, change all the time); a source change
that matters reaches the test as its rewritten .ok. A source edit rewrites
every .ok, so the fixture packages run once more after one.

Concurrent, not first: make test (and test-pkg, test-changed, test-pinned)
marks the dir `.building` and runs the fixture build as one more parallel
step beside go test. The build is about 25 s under load
40-50 (five dun links, the rest small); the packages that run none of the
fixtures never wait for it, and go test spends that time compiling. The
two-worktree guard went the same way: it runs go test, so it is
tools/two-worktrees.sh, another parallel step
(two-worktree-suite-guard.md); 45 s alone at load 40.

`go test -count=1` of the packages, before (ed72448f, builds in the tests)
and after (fixtures built beforehand), one run each, same box:

| package | load (1 min) | before wall (s) | after wall (s) |
|---|---|---:|---:|
| cmd/dun | 55 / 39 | 68.1 (test 41.7) | 23.0 (test 16.8) |
| internal/update | 74 / 37 | 2.6 | 1.2 |
| internal/acpgw | 72 / 36 | 48.1 (test 44.0) | 41.8 (test 37.5) |

cmd/dun's "before" also held the two-worktree guard's two inner suites.

## make test side by side, no sleeps, the local gate (2026-12-11)

Carl: "can we perhaps look into improving test time?", then "we want to
drop out all time.Sleep" and "stop running the full suite twice per local
gate". Same 24-core box, shared with other sessions; loads are the 1-minute
average at the start and end of each run.

**make test, by step** (before: 344af01b, the steps one after another;
after: tools/parallel.sh, every step at once, each step's time as printed):

| step | before (s) | after, uncached (s) | after, warm (s) |
|---|---:|---:|---:|
| go build ./... | 5.2 | 17 (beside the rest) | 8 |
| go vet ./... | 3.2 | 38 | 3 |
| GOOS=darwin go vet ./... | 14.2 | 39 | 3 |
| go test (tools/gotest.sh) | 138.6 (load 57-60), 97.6 (load 42) | 63 | 47 |
| test fixtures (tools/testfixtures) | (built inside the tests) | 46 | 9 |
| two-worktree guard | (a test: 31-38) | 73 | 57 |
| ttyrec vet + test | 1.9 | 2 | 1 |
| **make test wall** | **about 122-163** | **73** (load 35-52, one acpgw flake, fixed since) | **57** (load 59) |

The go test step alone, uncached (`tools/gotest.sh -count=1`, fixtures
built): 34 s at load 47-58, against 138.6 s and 97.6 s before. The
two-worktree guard is now the long pole (an aw4 issue).

**make test-pinned**: was the whole make test again under the pins. Now the
24 packages that reach the pinned tools (tools/pinned-pkgs.sh), with
DUN_RAGLIT (and DUN_POLY_LSP_MCP until 2026-12-28) but not PATH: 37-44 s the first time
(load 33-71), 8.5 s the second (every package "(cached)").

**The slowest tests before, and after** (`-count=1`; before at load 57-60
and 42; after at load 47-58):

| test | package | before (s) | after (s) | what changed |
|---|---|---:|---:|---|
| TestGeneratedModulesAgree | mcpx/crosscheck | 49.8 / 35.9 | package 4.1 | the 63 language pairs run in parallel subtests |
| TestTwoWorktreesRunTheSuiteAtOnceAndBothPass | cmd/dun | 38.5 / 31.2 | (a make step) | tools/two-worktrees.sh; no go tool in a test |
| TestTestListDegradesWhenToolchainsMissing | tools/testlist | 33.9 / 5.7 | 8.9 | in-process entry, C compiler kept on the go-only PATH |
| TestCrossBuildHandshake | cmd/dun | 25.6 / 5.4 | 1.0 | binaries from the fixtures |
| TestAdoptAcrossDundReexec | cmd/dun | 15.1 / 8.1 | 3.8 | fixtures; waits on the engine and socket |
| TestCLI_BareWordIsRefused (and the other CLI tests) | cmd/dun | 10.5 / 4.3 | 0.07 | the dun binary from the fixtures |
| TestMode_InstanceSetterByOnScope | harness | 10.1 / 9.3 | 4.5 | server readiness polled from 5 ms, not 200 |
| TestTestListCoversNonGoCorpus | tools/testlist | 7.8 / 6.8 | 6.8 | (the listing itself: go test -list of the module) |
| TestSourceGate | dund | 6.2 / 6.2 | 0.04 | an injected clock, not two 3 s sleeps |
| TestTier_NoTiersUnchanged | harness | 5.6 / 5.8 | 5.8 | not looked into |
| TestInstallScript | relay | 5.8 / 5.1 | 7.3 | not looked into (load) |
| Test_RecapCLI_FoldAtBashResult | harness | 5.5 / 5.7 | 0.17 | the dunctl binary from the fixtures |
| TestAgentExit | acpgw | 5.1 / 5.1 | 0.05 | waits on agent_exited, not a 5 s poll that never held |
| TestBrowserProfiles | acpgw | 5.1 / 3.2 | 5.1 | a real headless Chrome |
| TestManagedDun | acpgw | 0.4 (flaked 3 in 30) | 0.7 (60 of 60) | install status read before the agent list |

**What changed, and why each is safe:**
- Steps side by side: the build, the vets and go test only read the tree and
  share the go build cache, which is safe for concurrent go commands.
- Shards (tools/gotest.sh): internal/harness in 4 processes and acpgw in 3,
  each a `-run` share of the package's tests from `go test -list`. Every
  test still runs once; serial tests stay serial within their process, and
  each process has its own TestMain home.
- No time.Sleep in a test (248 gone, 4 allowed in
  tools/testlint/allow.txt with why): each waits for what it meant. Where
  a test proved nothing happened, it now has a sync point first. The
  product gained only test hooks that do nothing unless a test sets them
  (a clock var, a done channel's accessor, an atomic pass counter).
  Several tests got stronger: TestServerLog_StderrAsItComes had checked
  after the start returned; the turn clock is checked at the exact instant.
- No go tool in a test: the fixtures are built with the flags the tests used;
  a fixture is used only when it is newer than the module's source and
  built by this toolchain, so a stale binary is never run.
- Caching: a fixture rebuilt to the same bytes is left alone, so go test's
  cache holds (it keys a result on the mtime and size of what the test
  read); test-pinned no longer changes PATH.
- Flakes fixed event-driven: TestManagedDun, TestMuxRefusesEvenIDsAndBadFrames,
  TestBrowserVideo, TestInviteOnly (relay counted a refusal after closing),
  TestLoopbackOnly (a fake that answered before the request).

**The local gate** is make test-changed (changed packages and importers,
then the new or changed tests with -count=5) and make test-pinned. The
full suite is CI's, on the tagged commit (make test-pinned-all locally).

**Engine start** (not a test, but measured with the same tools): an engine
against a fake provider started in 0.36-0.50 s, and in 0.97-1.08 s when
the provider adds 50 ms per request; now 0.17-0.24 s and 0.18-0.27 s.
`dun -p` to its first chat request: 0.93-1.05 s → 0.29-0.40 s at 50 ms.
What went: 81 of 93 git runs (project.Roots' cache), and 15 provider probes
made one after another (now in parallel, /props read once a process:
startup-probes.md).

## dund's list_changed wait and ragd's runner poll (2026-12-11)

i_1m9ktqh59cpyntnz7b23v9, i_1m9ktq82733fvqr3s600kw (decisions.md, "Tests
move a virtual clock past waits"). `go test -count=1 -json`, same box,
load average 30-45:

| package | before (s) | after (s) |
|---|---:|---:|
| internal/ragd | 25.8, 26.5 | 3.2, 4.0 |
| internal/dund | 7.3, 7.6 | 5.3, 5.7, 5.9 |

| test | before (s) | after (s) |
|---|---:|---:|
| dund TestMCPSocket_ListChanged | 2.06 | 0.03 |
| ragd: 20 tests at 1.0-1.6 | 1.0-1.6 each | 0.02-0.18 each |
| ragd TestTwoRunners (keeps the runner) | 1.04 | 1.03 |
| ragd TestSearchDoesNotWaitForIngestAdmission (keeps it) | 1.36 | 0.84-1.31 |

Left: the three ragd tests whose subject is the runner, and dund's
TestRagCommandsOverTheSocket (0.56 s), pay raglit's 500 ms idle poll
until raglit wakes on enqueue (i_1m9kwx3e6e9fahb32n1ytt).

## Fixtures: one build and the pinned releases (2026-12-12)

Carl: "why? old source just download an old release? fake version? ...
fake tools? use mocks?" (docs/decisions.md, "Test fixtures are real old
releases"). tools/testfixtures went from 24 builds to one (this tree's
static dun) and four pinned releases (v0.19.0, v0.20.3, v0.21.0, v0.22.0)
fetched into `${XDG_CACHE_HOME:-~/.cache}/dun/releases`, about 115 MB for
linux_amd64, once. Same 24-core box, shared, back to back at load 41-45
(the 1-minute average): main at 3c702eee in a worktree of its own, then
this change; `GOFLAGS=-count=1` so nothing was cached.

| run | before (s) | after (s) |
|---|---:|---:|
| make test-build, fixtures dir empty, go cache warm | 20.8 | 5.7 |
| make test-build again (nothing changed) | 4.6 | 4.5 |
| make test-build, release cache empty too (the downloads, about 115 MB) | (n/a) | 7.4 (load 67) |
| make test-go | 52.9 (go test step 44) | 51.9 (go test step 35) |

make test-go's wall is the two-worktree guard's (52-53 s either way); the
fixture build was beside go test, so what it saved shows in make
test-build and in a make test that starts from nothing.

The packages that run the fixtures, from those make test-go runs:

| package | before (s) | after (s) |
|---|---:|---:|
| cmd/dun | 25.2 | 22.3 (the adoption test now runs from two releases) |
| internal/acpgw (3 shards) | 9.9 / 12.2 / 16.5 | 14.2 / 17.4 / 18.5 |

acpgw is slower: the release-install tests copy, probe and serve the real
74 MB binaries and 29 MB archive where the fake old dun was a few MB
(TestReleaseInstallOverAnOldDun 2.3 s, TestAutoUpdatesInstallOverAnOldDun
1.2 s, idle). TestCrossBuildHandshake 2.7 s; TestAdoptAcrossDundReexec 4.1 s
a release, both at once; TestAdoptAcrossLaunchdHandover 13.5 s a release.

## No fixtures (2026-12-18)

docs/decisions.md "Tests need no prebuilt fixtures: the test binary is the
binary". Same 24-core box, shared, load 50-58; GOCACHE warm,
`-count=1`, under `systemd-run --user --scope -p MemoryMax=16G`. Before:
dev at 6b3b04c6 in a clone of its own, `make test-fixtures` first. After:
a fresh clone of the change, no tmp/, DUN_TEST_FIXTURES unset, plain go
test.

| run | before (s) | after (s) |
|---|---:|---:|
| fixture build (make test-fixtures, releases cached) | 18.8 | (none) |
| go test cmd/dun, harness, acpgw, update, handtest | 92.2 | 91.3 (release cache empty: the four downloads inside it) |
| go test ./... | 110.6 | 89.1 |

Per package, the five (before / after): cmd/dun 24.4 / 24.8, harness 67.1 /
64.9, acpgw 62.6 / 66.0, update 1.9 / 3.2 (the v0.22.0 download in it),
handtest 11.8 / 0.1 (its tmux check is cmd/dun's now; it skips without
the pinned poly-lsp-mcp, and runs in 10.5 s with it).
TestEngine_NamesItsSessionBeforeTheSlowPhases is 12.2 s either way.

## internal/harness: most of it in parallel, and a time budget (2026-12-22)

Carl: slow development "should be seen as a sickness to be cured". The
suite's long pole was still internal/harness, and in it the serial tests:
of 1413 top-level tests, 1284 ran one after another (106 of the package's
114 s); the 129 parallel ones finished in the last 8 s. Same 24-core box,
shared, `go test -json -count=1`; before is dev at 4a6a4b6d in a worktree
of its own, after is this change; loads are the 1-minute average.

**internal/harness alone** (`go test -count=1 ./internal/harness/`, the
package's own time):

| run | load | serial tests | serial part (s) | package (s) |
|---|---|---:|---:|---:|
| before | 16-20 | 1284 | 106.3 | 114.0 |
| before | 23-18 | 1284 | 116.4 | 125.6 |
| after | 65-44 | 405 | 41.7 | 57.1 |
| after | 44-27 | 405 | 40.1 | 60.3 |

After is about half, at two to three times the load. Three more runs
after, beside cmd/dun in the same go test (load 46-72): 109.2, 59.3 and
73.4 s, all passing: on this box the load moves it as much as the change.

**The whole suite** (`tools/gotest.sh -json -count=1`, harness in its 4
shards; a package's time is its slowest shard), before at load 18-53,
after at 53-74:

| | before (s) | after (s) |
|---|---:|---:|
| tools/gotest.sh wall | 117.0 | 107.2 |
| internal/harness | 104.0 | 83.4 |
| internal/ragd | 60.5 | 58.8 |
| cmd/dun | 59.8 | 62.8 |
| internal/acpgw | 48.3 | 50.8 |
| internal/dund | 41.7 | 44.6 |
| tools/graphview | 32.1 | 33.2 |
| internal/tui | 31.8 | 30.7 |

The 10 slowest tests of the whole suite, before:

| test | package | before (s) |
|---|---|---:|
| TestTestListDegradesWhenToolchainsMissing | tools/testlist | 18.3 |
| TestInstallScript | internal/relay | 15.5 |
| TestBuild_WritesOnePage | tools/graphview | 14.8 |
| TestNamedBrowsers | internal/acpgw | 12.6 |
| TestEngine_NamesItsSessionBeforeTheSlowPhases | cmd/dun | 12.3 |
| TestListingNameFormsSurviveAttestationParsing | tools/testlist | 11.9 |
| TestTestListCoversNonGoCorpus | tools/testlist | 11.9 |
| TestNamedBrowserAsk | internal/acpgw | 10.8 |
| TestContract | internal/rag/delegate | 9.2 |
| TestAreas_EveryEdgeHasCodeBehindIt | tools/graphview | 9.1 |

After, the slowest are harness's serial tests that wait on real servers
(TestMode_InstanceSetterByOnScope 18.8 s, TestModelGate_CostlierModelAsked
17.7, Test_PlanCheckNoLostSave 17.1, Test_ConductReopenLimit 15.7,
TestRestart_ChildCall 14.6; 2-4 s each alone): at load 74, with four
shards each running some 220 parallel harness tests at once, every test is
slower. The others are as before (testlist 14-16, graphview 13-15). The
whole suite is now bound by the box's CPU as much as by any one package:
harness, ragd, cmd/dun, acpgw and dund all end within 40 s of each other.

**What changed:**
- 879 harness tests call parallel(t). They were serial only because none
  had been marked: a test was marked when neither it nor any helper it
  calls (followed through the package's functions) sets env, writes a
  package var, writes the shared home (the user server list, rules,
  effort, capabilities, skills, raglit, anything named global, DUN_HOME),
  or names its session file itself; then each run's failures put their
  files back to serial (childhost, editorfs, memoryctl, memwhere,
  notekinds, until: they share the home's notes, the until file or a
  session id).
- 84 places named a session `s.jsonl` themselves (filepath.Join(dir,
  "s.jsonl")); testSessionFile gives the same name to a serial test and a
  unique one to a parallel test, so they can be marked.
- writeExec (fakebin_test.go): a script a test runs is written holding
  syscall.ForkLock, so a parallel test's fork cannot hold its write
  descriptor open when it is exec'd. With more tests in parallel,
  TestIndexProtocol_ReadsHelpAll failed with "text file busy" (ETXTBSY,
  golang/go#22315).
- Two waits on an event, not a clock: TestTier_NoTiersUnchanged waited out
  askedOnce's 5 s for a model ask that never comes with no tiers; it waits
  for the child's report now (1.0-1.6 s at load 45-70, was 5.3-5.5).
  Test_StepRecordedWithoutConduct read the queue right after the child
  ended, and its report could still be on its way (failed once in
  parallel); it waits for the report.

**The budget** (tools/testbudget, run by tools/gotest.sh, so make test-go,
make test and make test-pinned): each go test part runs with -json, its
log printed as go test's usual text (a test's output only when it fails or
never ends). At the end it lists the 10 slowest packages and tests, and
fails the run when a top-level test took more than GOTEST_BUDGET: 30 s,
90 s with -race. 30 s because the slowest test of the loaded run above was
19 s, and a budget that fails on a busy runner gets ignored. A test that
cannot be faster yet goes in tools/testbudget/allow.txt with a reason
(`pkg Test  # why`); the report says when a listed test kept to the
budget, so the line can go. The list is empty. GOTEST_BUDGET= turns it
off; a caller's own -json does too.

Left: 405 serial harness tests (about 40 s): 78 set env (DUN_CONTEXT_TOKENS,
DUN_THINK_BUDGET and others read with os.Getenv, not Config.Getenv), about
140 write a session file of their own name (s1.jsonl, root.jsonl, the
sub-agent files), the ones that write the shared home, and the families
put back. TestStart_AddedServerStartsInTheBackground (7.3 s) waits out its
fake server's 5 s timeout by design.

## Busy boxes are allowed to be sluggish (2026-12-26)

CI failed on a different test each run at load averages of 40-130, each
a 10 s wait running out (agentlimits_test.go:379 "the queued starts to
settle", conduct_test.go:221 "the reopened run's join", TestManagedDun,
TestBridgesWatcher, TestConfigEditCarriesTheDesksQuestion/in_the_gap).
Carl: "We should be acceptable of that - I don't like test timers, but
busy systems are allowed to be sluggish." And: "We want fast tests and
fast build/gen steps, but we need to be reasonable about loaded systems."

The rule: a test fails on a wrong state or a hang, never on a slow state;
the hang is bounded by go test -timeout (tools/gotest.sh: 5m). The
balance: speed is still the goal and still measured, but by
tools/testbudget's report (the slowest tests beside the load average at
the start and the end of the run), not by a pass/fail on a busy box; and
no wait is longer than the state takes (events return at once, a poll
starts at 1 ms and doubles to 50 ms). A failure is slower to report (it
waits to the deadline); a pass is as fast as before.

What changed:
- internal/testwait: Until, Recv and the new Eventually, After, Ctx and
  Deadline end at `t.Deadline()` less 20 s (less a quarter of what is left
  when that is under 80 s), or 4 min with no deadline. Until's and Recv's
  `limit` is ignored. Never and Within keep their windows.
- The tests: explicit limits went to 0; a `case <-time.After(N): t.Fatal`
  is `case <-testwait.After(t)`; a failing `if !testwait.Within(N, ok)` is
  `testwait.Eventually(t, ok)`; a context deadline for a call is
  `testwait.Deadline(t)`; a conn's read deadline `testwait.Deadline(t)`.
  Upper bounds on elapsed time that prove a long wait was skipped (sleep
  30, a gated start) were widened to well under that wait.
- tools/testlint: the rules "timer" and "within" (its package doc).

Where it lives now (2026-12-26, the same day): testwait and the testlint
rules moved to the house stdlib, `github.com/iodesystems/std` (v0.1.0):
tests import `github.com/iodesystems/std/testwait`, and tools/testlint is
one test calling `std/testlint.Check` with dun's allow.txt. internal/testwait
is gone; its API, the deprecated `limit` arguments included, is unchanged.

Product timers a loaded box can exceed in a test (a const the test cannot
widen): internal/harness agentCloseGrace (a var since eaf1cc42, 2 min in
the harness TestMain). Others a test reaches, left as they are because no
test has failed on them: internal/procps StatusTimeout and RaglitTimeout
(2 s), internal/proc KillTermGrace (2 s), internal/acpgw probeTimeout (3
s), internal/harness guardScanTimeout (3 s), propsTimeout,
indexProbeTimeout, startsCloseWait and sessionSyncGrace (5 s), streamGrace
(5 s), internal/oauth logoutLockWait (5 s), internal/dundpeer drainWait (5
s). Make one a var set wide in a TestMain when a test fails on it.

## Three tiers (2026-12-28)

Carl: "I prefer a bit of smoke tests for commits, ci tests for releases,
and periodic sim tests for ideas, coverage, perf and confirming."
(docs/decisions.md "Three test tiers: smoke, CI, nightly".)

| tier | when | what | where |
|---|---|---|---|
| smoke | each commit; each push to dev | `bin/pre-commit.sh`: gofmt; build, vet of the changed packages and `SMOKE=1 tools/test-changed.sh` side by side; the desk's tsc and `vitest related` | local; ci.yml on dev |
| CI | a push to vX.Y.x or main, an rc tag, a PR, by hand | make test's three parts against the pins | ci.yml; `make tag` and release.yml need its pass |
| nightly | 03:23 Pacific; by hand for one sim or walk | the suite `-count=1` with coverage, perf, two sims, e2e-systems | nightly.yml, `tools/nightly.sh` |

**The smoke, before and after**, on one comment changed in
internal/harness (`BASE=HEAD`, so the diff is that line alone, a new line
each run so no test result is cached), same 24-core box, shared, under
`bin/oom-pick-me`; loads are the 1-minute average at the start and end.
Before: the gate at dev (bf3fd386, then 36556b28): build, vet ./..., make
test-changed (22 packages: harness and every importer). After: this
change.

| run | load | wall (s) | what took it |
|---|---|---:|---|
| before | 194 -> 60 | 241 | acpgw 122.8, harness 113.9, cmd/dun 53.0, ragd 34.7, dund 32.9 (composition failed on that dev) |
| before | 130 -> 130 | 339 | harness 147.9, acpgw 145.3, cmd/dun 52.8 |
| after, build and vet one after another | 66 -> 166 | 148 | build 34, vet ./... 39, tests 74 |
| after | 130 -> 123 | 139 | build 21, vet of harness 36, beside the tests: 139 (harness's test binary 20 s, its 4 shards 36-54 s) |

The smoke of a harness change is harness's own test binary and its 1486
tests: about 2 min at load 120, under a minute on a quiet box. Other
changes, same box, load 92-112:

| change | wall (s) | steps |
|---|---:|---|
| a comment in desk/src/address.ts | 60 | build, graphview and tools/ux -short: 27; tsc and vitest related (1155 tests in 122 files: address.ts is imported widely): 33 |
| a docs line | 8 | build (cached) |

**The desk step's tests read by path** (2026-12-30). `vitest related`
follows imports, so a test that reads files by path was not run: a
phone read added in plans/askcall.ts passed the gate while csslint's
ratchet failed, and a .css change ran no test. Now the tree's readers
(a `readdirSync`: csslint, net, gql/gen) always run, and a changed .css,
.svg or public/ file runs the tests that name it. desk_check alone, the
same box, load 90-160:

| change | before (s) | after (s) |
|---|---:|---:|
| a line in plans/askcall.ts (71 files; after, 74) | 26-31 | 26-27 |
| a line in phone/phone.css | 7-10 (tsc only, no test) | 36-39 (8 files) |

**What -short skips**, and each package alone through tools/gotest.sh,
`-count=1`, without and with -short (load 82-122; at this load the
difference under 10 s is noise):

| package | test skipped | why | full (s) | -short (s) |
|---|---|---|---:|---:|
| tools/graphview | TestBuild_WritesOnePage, TestAreas_EveryEdgeHasCodeBehindIt | the whole page's build; the code behind every edge (20-25 s each). Since 2026-12-30 not skipped: 2.3 s and 0.7 s ("The nightly's slowest") | 50.9 | 8.3 |
| tools/testlist | TestTestListDegradesWhenToolchainsMissing, TestTestListCoversNonGoCorpus, TestListingNameFormsSurviveAttestationParsing | `go test -list` of the module (12-50 s). Since 2026-12-30 not skipped: the listing reads the source, 1 s | 64.4 | 2.1 |
| cmd/dun | TestEngine_NamesItsSessionBeforeTheSlowPhases | waits out the start's slow phases (12 s) | 138.6 | 45.5 |
| internal/harness | TestMode_InstanceSetterByOnScope, TestStart_AddedServerStartsInTheBackground | 27 server starts in series (9 s); a server's 5 s timeout | 56.9 | 78.1 |
| internal/dund | TestDeleteEmpty_RacingPromptNeverDeletesAUsedSession | 40 rounds of a race (6.5 s) | 28.0 | 32.6 |
| internal/acpgw | TestReleaseInstallOverAnOldDun | installs real 74 MB releases (3-8 s) | 60.0 | 64.0 |
| internal/relay | TestInstallScript, TestSiteInstallScript | the install script end to end (3 s each) | 8.9 | 3.8 |

Already skipped under -short before this: every real-browser test
(acpgw's needBrowser), the dund adoption and cross-build tests (cmd/dun),
the dunctl CLI tests (harness), internal/update's release file. cmd/dun's
93 s difference is most of all the load and its test binary's link, not
the one test. harness's is load: its time is its serial remainder (338
serial tests, 81 s over 3 shards, of which 14 tests of 1 s or more make
34 s); the marks take 9 s from it.

**CI on dev** was the full make test-go, about 2 min on the runner's warm
cache when most packages were cached (run 52451513144, 2026-12-29, load
39-56; testbudget there listed 17 tests over 30 s at that load). It is
now the smoke.

**The nightly's perf numbers**: testbudget's report over the night's
logs (`slowest.txt`, the 25 slowest), packages.tsv and tests.tsv for the
next night's comparison, and startup.tsv: an engine against the ux stub
(`dun -p --no-exec --no-rag --no-lsp`), its `<id>.timings.jsonl` read for
the startup ledger's total and the first turn's (the message to its first
model request). Three runs at load about 100: start 305-348 ms, the first
request 79-87 ms after the message.

**Found on the way:** uutils tee 0.10.0 (Ubuntu's coreutils) aborted in
a gotest.sh shard ("2nd pipe should have enough spare"), which killed its
go test with SIGPIPE (exit 141). testbudget copies the JSON now
(`text -copy`), no tee. desk's src/plans/queue.test.tsx "reads the host
again when the owner's turn moves or the person sends" failed once under
load (6 reads, not 5) in the 1155-test vitest related run, and passed 3
of 3 alone.

## The smoke's time (2026-12-29)

CI's smoke (`bin/pre-commit.sh` on a push to dev) ran 190-435 s against
its 120 s budget. The suspected cause, importers pulling in the tree, was
not it: the smoke has run the changed packages only since "Three tiers".
Same 24-core box, shared, `bin/oom-pick-me`, `-count=1`, loads are the
1-minute average.

**Before**, `SMOKE=1 BASE=<parent> tools/test-changed.sh` at each commit:

| commit | shape | local (s), load | CI smoke (s), load |
|---|---|---:|---:|
| 0b2492da | dund, a test | 49, 160-174 | 22, 17-18 |
| 9d246e5d | update, acpgw | 76, 127-174 | 188 (its push, 390ca237..071eca68), 89-110 |
| 390ca237 | harness, acpgw, dund, plansvc, desk | 107, 127-154 | 327 (desk 132 of it), 110-164 |
| af3984bd | ctl, harness, dund, acpgw, cmd/dun, tui | 134, 115-154 | 387, 94-136 |

**Where it goes**, af3984bd's 143 s at load 120: go list and set-up 2 s;
gotest.sh 122 s; the reruns of the changed tests 20 s, one package after
another. Inside gotest.sh:
- compile and link before any test: 45-75 s at load 150-210 (224 s once).
  After a comment in harness, acpgw, dund, plansvc and proto at load 210,
  one `go test -list` was 108 s: links of plansvc.test 59 s, dund.test 30
  s, harness.test 24 s; the acpgw test package's compile 42 s; go test's
  own vet of harness 8.6 s.
- gotest.sh listed each sharded package's tests with its own `go test
  -list`, one after another: acpgw's shards started 21-31 s after
  harness's.
- the tests: no single test dominates. acpgw: 389 serial tests, 93 s in
  one process, 57 s of CPU (wait-bound; the slowest 4.8 s, 13 tests of 1
  s or more make 25 s). harness: 404 serial tests (76 s) and 953 parallel;
  142 s of CPU in one process. cmd/dun and dund, unsharded, were the
  rest's long pole at 50-65 s.
- the reruns (af3984bd, 5 packages): 12 s one after another, 3.4-4.4 s
  side by side.

**Changes**, each measured (a fresh comment in C's 8 packages at
937c1930, so each run compiles):
1. gotest.sh lists every sharded package in one `go test -list`: its
   shards start within 1 s of each other. C's run, tests end: 99 s (the
   base without its hang) -> 70, 90.
2. Shards: harness 4 -> 6, acpgw 3 -> 6, cmd/dun 3 and dund 2 (new).
   70, 90 -> 62, 65. The full suite passes sharded this way (harness and
   acpgw 59 s, cmd/dun and dund 40 s, load 60-80).
3. The smoke's go test runs `-vet=off`: the `go vet` beside it vets the
   same packages. 62, 65 -> 52 (one run without a hang).
4. The reruns run side by side, after the main run (no test in two
   processes at once): 12 s -> 4 s.

**After**, the same four commits, before and after back to back (warm
compile; after includes the tree checks and the path picker below):

| commit | before (s), load | after (s), load |
|---|---:|---:|
| 0b2492da | 38, 70-86 | 21, 72-84 |
| 9d246e5d | 77, 72-80 | 65, 73-91 (+cmd/dun, tui: their tests name the Makefile) |
| 390ca237 | 126, 73-91 | 77, 59-116 |
| af3984bd | 88, 87-116 | 67, 110-152 |

Nothing moved from the smoke to the full suite: no test was gated, every
test runs as before in the full suite (more shards are the same tests,
split).

**Tests that read the tree.** A test that reads a file by its path
depends on it, and no import says so. 8cbddd8d (a tools/mkmanifest
comment) landed red for the full suite: cmd/dun's
TestDevBuildHasNoDownloadPaths walked every .go file, and the smoke ran
no cmd/dun. Now:
- **The tree checks**, run on any Go change: tools/statelint,
  tools/fmtcheck, tools/testlint, internal/composition, tools/srclint
  (the download-path walk, moved from cmd/dun; cmd/dun keeps
  TestDevBuildHasNoReleaseData), tools/graphview (the graphs cite files
  and symbols). A few seconds each. A new whole-tree test goes in one of
  these, never in a large package.
- **The path picker**: a package is picked when a file its tests name
  changed, or a file under a directory they name: a `../`-relative
  literal or `filepath.Join("..", ...)` (docs/nudges.md for harness,
  site/install.sh for relay, desk/src/relay/vectors.json for pairing and
  tunnel, release/deps.json for checkrelease and mkmanifest), or a
  root-relative literal naming that file (docs/dun-acp.md for cmd/dun). A
  name used as data (tui's "Makefile") picks a package for nothing; that
  costs time, not a miss.
- Left to the full suite: tools/mkregistry's manifest files (named inside
  site/registry, not in its test).

**The guard**: test-changed ends with the smoke's 5 slowest packages and
tests, the reruns included, with the load (`testbudget report -budget
0`). testbudget leaves out a cached package's tests: go test replays
their old times, and CI's smoke had listed a cached 78 s test as its
slowest.

**CI is 3-5x slower than this box at the same load**, the same commit,
with a warm build: harness's shards 141-146 s on CI (52605291420, load
110-164) against 30-50 s here; acpgw's TestHostTrust 66 s on CI, 0.13 s
alone. Ruled out: the runner's limits (gh-runner-dun.service: MemoryHigh
12G, never hit; no CPU quota, nr_throttled 0; reproduced in a user scope
with its limits: 100 s, as without), its HOME and TMPDIR, the pinned
raglit on PATH (acpgw 84 s with, 103 s without). The smoke's numbers
above are this box's. The cause, found 2026-12-30: the disk (below,
"The runner's disk").

**Found on the way** (dev at 937c1930, not this change's): acpgw
TestSetupAutoStartsDund waited 254 s for the second "up" push
(setup_test.go:517, a missed push); harness
TestMCP_BackgroundFailureIsAnAside waited to its deadline for the change
notice (mcpctl_test.go:843); acpgw TestAPIModelIsGETModel and
TestModelServedPushedAndTheGatewaySource failed once each on "connection
reset by peer". Each hang made its smoke 320-340 s. A hang is the
largest single cost of a smoke when it happens.

**The slowest now**: the compile and link before the first test (30-75 s
at load 60-210), then harness's shards (40-45 s), acpgw's (40 s), dund
(32 s), cmd/dun (27 s).

## The nightly's slowest (2026-12-30)

Before, the nightly's slowest packages here: tools/graphview 140 s,
tools/testlist 91 s, cmd/dun 81 s, internal/dund 80 s, internal/acpgw
57 s, internal/harness 54 s.

**tools/graphview**: `facts` asked `uses` (two regexps compiled, then run
on every line of a file) for every pair of nodes, the same (file, name)
pairs again and again: 48 of the package's 55 s of CPU. Each (file, name)
and (file, route) is worked out once now, and a file without the name is
passed over before any regexp. The page and the `-code` listing are byte
for byte the same. TestAreas_EveryEdgeHasCodeBehindIt 26.1 -> 0.7 s,
TestBuild_WritesOnePage 27.7 -> 2.3 s, the package 58.9 -> 7.5 s (load
48-74). Both run under -short again.

**tools/testlist** (aw4 i_1mahw3tby2cbfrxawqyfwt): the Go section ran
`go test ./... -list .*`, which links every test binary of the module,
twice a test run (once with PATH cut to the go command): 30-36 s and
about 150 s of CPU each. It reads the `_test.go` files now (gosrc.go:
go/build for the files, go/parser for the names, the go command's rules
from cmd/go/internal/load/test.go) and needs no toolchain on PATH. The
module's listing is the same 5107 lines, in order; a synthetic module of
the rules' edge cases matched `go test -vet=off ./... -list .*` too, and
TestGoSourceNames_TheGoCommandsRules pins it. The package 65.3 -> 1.8 s
(314 -> 2 s of CPU, load 54-70). Its three listing tests run under
-short again.

**internal/dund in 4 shards, not 2** (tools/gotest.sh): its tests are
serial, and one shard ran 185 s on CI beside the other's 114 s
(52751886298, load 72-87). Here, tools/gotest.sh alone, 2 runs each
(load 66-92): -short 29.1, 29.3 -> 22.3, 18.1 s; the full package
50.3 -> 29.1, 27.0 s; about 4 s more CPU.

**The runner's disk** (2026-12-30): gh-runner-dun.service bind-mounts
/mnt/ssd/gh-runner/_work over its _work and /mnt/ssd/gh-runner/tmp over
/tmp, and sets GOCACHE and GOMODCACHE under /mnt/ssd: the SATA SSD (sda)
that docker's data is on too. Over 20 s at load 60, from
/proc/diskstats: sda 84% busy at 4.4 MB/s, a read 81 ms and a write
25 ms on average; the nvme the builders use, 4% busy, 0.1 ms and 0.6 ms.
Since boot sda was busy 38% of the time, the nvme 6%. The runner's
cgroup had 24420 s of io "full" stall against 6369 s of cpu "some".
The tests that write files pay it: TestListen_FullBoxDropsTheOldest
(205 mailbox rewrites) 0.03 s here, 26-47 s on CI; the dund package
30 s here in one process, its two shards 114 and 185 s on CI; harness
15 s a shard here, 67-150 s on CI. The unit's IOWeight=20 does
nothing: sda's scheduler (mq-deadline) and the nvme's (none) read no io
weight. Its CPUWeight=50 is against system.slice's other units only;
system.slice and user.slice are 100 each. The move off sda is Carl's
(the runner's unit).

## dund's rag tests and fsync (2026-12-30)

CI, the same day: TestRagCommandsOverTheSocket 53-82 s,
TestProcs_CarriesRag 62 s (testbudget's 30 s). Here, alone: 0.95 s and
0.36 s (load 37-55).

**Where it goes**: fsync. Opening a new raglit index runs its schema and
migrations, about 50 sqlite commits, and each commit fsyncs the index's
WAL (strace -c: 130 fsyncs in TestRagCommandsOverTheSocket, 59 in
TestProcs_CarriesRag; nothing else in them touches the disk). On CI the
temp dir is on the starved SATA SSD ("The runner's disk" above). Each
fsync delayed 300 ms (strace inject) reproduces it here: 42.4 s and
19.4 s.

**Change**: dund's tests open their rag hosts on /dev/shm (ragRoot in
internal/dund/ragroot_test.go; t.TempDir() where there is none), a tmpfs,
where an fsync writes nothing. The four rag tests' fsyncs to a disk:
189 -> 0. Here, 3 runs each (load 54-61): TestRagCommandsOverTheSocket
0.93-1.04 -> 0.57-0.58 s (the rest is raglit's runner, which looks at an
idle queue every 500 ms), TestProcs_CarriesRag 0.35-0.38 -> 0.02-0.03 s.

Left as they were: rag hosts on t.TempDir() in internal/ragd,
internal/harness and internal/acpsys tests. ragRoot is the way when one
of them is slow on CI.

## The unstable build skips a change that ships nothing (2026-12-30)

ci.yml's unstable job builds and publishes the beta on every dev push
that passes its smoke: about 5 min on the one self-hosted runner, and the
next run waits for it. A push of docs or tests only built the same
binaries again.

Now unstable-changed (GitHub's runner, beside the test job) runs
tools/unstable-changed.sh: `git diff --name-only` from the commit of the
published dun-unstable-manifest.json to this run's commit. The unstable
job and unstable-reproduced are skipped when every file is docs/**,
ux/walks/**, *.md, *_test.go or desk/**/*.test.ts(x), and no //go:embed
names it (clients/js/README.md and internal/acpgw/review_harness.md
ship).
- The base is the manifest's commit, not the push's before sha: runs
  batch (the concurrency group waits, never cancels), and
  tools/publish-unstable.sh uploads the manifest last, so it names the
  last build that finished.
- Fail open: no manifest, no commit in it, the same commit (a rerun), a
  commit that cannot be fetched, a failed diff, a failed job, or a
  published version below a newer tag: the build runs.
- The badge and make tag read the test job: unchanged.
- tools/unstable-changed-test.sh checks it on fixture file lists and a
  throwaway repo (1.6 s); make test and test-changed run it.

## acpgw in parallel (2026-12-31)

internal/acpgw alone: `go test -json -count=1 ./internal/acpgw/`, same
box, load the 1-minute average at start and end. Before: dev at
1f7bf6d0, 410 top-level tests, none t.Parallel.

| run | before (s) | after (s) |
|---|---:|---:|
| wall, run 1 | 214 (load 55-73) | 34.6 (load 59-64) |
| wall, run 2 | 157 (load 55-34) | 34.1 (load 64-67) |
| -race wall | 717 reported (load 40) | 222 (load 55-59) |

After: 340 tests parallel, 70 serial. Serial phase 15 s, parallel phase
16 s. Under -race the serial phase is still the larger: 118 of 197 s
(load 64-95). -race found one product race once tests ran side by side:
/agents read an agent's config outside its lock (fixed).

What changed:
- t.Parallel on every test that, with the package funcs it calls, writes
  no package var, stores no package atomic, and calls no
  Setenv/Unsetenv/Chdir (found by an ast walk). Go runs the serial tests
  first, so their knobs never reach a parallel one.
- Knobs moved off package vars: Detector.WatchEvery (bridgeWatchEvery),
  modelHub.putDelay (modelPutDelay), dundSessions.noReuse (dundTTL),
  nudgeOn per agent (renameNudgeAfter). TestMain sets GIT_CONFIG_GLOBAL
  and _SYSTEM to /dev/null, so the git tests need no t.Setenv.
- The real-release install tests (74 MB binaries, fsynced) write on
  /dev/shm (testfixture.ShmDir; dund's ragRoot uses it too).
  TestAutoUpdatesInstallOverAnOldDun 49.8 s and
  TestReleaseInstallOverAnOldDun 33.9 s in one run, 1.7 s and 2.7 s in
  the next: a single fsync waited 4.3 s on the SATA disk.
- TestBrowserVideo fails when the capture falls back to the screencast
  (vid.failed), with its reason, not at the test's deadline
  (i_1mb5kqr8w7v3h78gapfkgv: 1054 s).
- Two tests bound every probe by 1 s, the first too; in parallel under
  -race the first did not answer. They wait for the row, probing again.

- Parallel tests run the box out of inotify instances (128 per user;
  each gateway makes several). The plan watcher then failed and the
  gateway ran with none: no save applied
  (TestNotices_CloseReachesDependents waited 1,150 s,
  i_1mb6anan95am0gw41ydswz). It looks on a timer now until a watch can
  be made, as the logs' and the socket's watches do.
- The same, nightly 2027-01-01 (i_1mb8jqjd3f8h365x88t05r): dund's config
  watch failed at start ("couldn't initialize inotify: too many open
  files"), 9 TestConfig* in 0 s. It reads the files on a timer now, the
  plan watcher's way (`internal/fswatch`); each TestConfig* runs both
  ways, the read one at a 5 ms interval.

Slowest after (run 1): TestNamedBrowsers 10.5, TestReleaseInstallOverAnOldDun
10.5, TestNamedBrowserAsk 8.9, TestBrowserVideo 6.7, TestBrowserEngines
6.3 s: real Chrome, and the release install, side by side.

Left serial: 70 tests. 40 call t.Setenv (projectsServer's HOME: projects
read os.UserHomeDir; newFakeDundHost's env for the fake dund; DUN_HOME),
the rest set a package knob (sharpAfter, idleTick/idleIn/probeIdle,
maxLogEntries, gateTimeout, listedTTL, killGrace, bgCallMin, and smaller
ones). The way to move one: a field on its owner, as above.

**Browser slots (2026-12-31).** With every browser test in parallel,
TestBrowserVideo's tab capture failed ("Error starting tab capture") in 2
of 4 full -race runs. Now the tests that start a browser share 3 slots
(browserSlot in browser_test.go, taken by needBrowser), and a capture
test takes all 3 (browserAlone: TestBrowserVideo,
TestBrowserTransportMeasure). Every taker queues on one mutex, so a
capture test is not overtaken by later ones: a first cut without that
ran it last, after every other browser test, and the package took 94-139 s.
After: 4 runs 30.6, 27.8, 56.7, 31.1 s (load 39-51); -race 184 and 174 s
(load 37-49); TestBrowserVideo passed all 6 (2.9-32 s). Before, 34.6 and
34.1 s at load 59-67, -race 222-304 s: no cost seen at these loads.

**Two waits that missed a passing state (2026-12-31).** Both hung to the
deadline in parallel runs at load 31-40; neither shared a package var. 40
copies of the pair at load 40-65 failed both.
- TestColdLoadWaiterWindowed polled for the restore under way. A fast
  restore started and ended between two looks. Now the restore's process
  waits on a FIFO (fakeGateEnv) until the second load has queued.
- TestLiving_GatewayRoutes wanted exactly 2 watch runs. The plan
  change's sync, when late, fires the watch once more, before or after
  the write to green. Now: one poke by you, the rest dun's start or plan
  change runs, and exactly one run saw the change.
After: 120 copies of each, 0 failures.

**Fixed bounds that load 73-84 broke (2026-12-31).** The proof runs
after the fix above failed 3 other tests at load 73-84:
- TestBridgesWrapperMovesOnce: testDetector's 3 s probe bound failed a
  good probe, so the look moved nothing and the desk read waited 1103 s.
  testDetector's bound is now the test's deadline. Tests whose probe
  never answers set their own bound.
- TestMsgToBusySession/steering: its "slow 2" turn ended before the
  message came. It now runs "slow steered", which ends only once it takes
  the message.
- TestBrowserVideo: Chrome's tab capture failed ("Error starting tab
  capture") while the test held all 3 slots. Not fixed: Chrome's own
  failure under load, beside Chromes outside the test.
- TestNamedBrowsers lost its cookie at load 80-260 (2 of 6 full runs):
  shutdown killed a named browser 8 s after Browser.close, before
  Chrome's network service saved the cookies. A product bug: the
  gateway now waits for the exit (TestBrowserShutdownWaitsForTheExit:
  a fake browser that exits only when the test opens its gate). The
  real-Chrome repro stopped the network service: for 15 s the old kill
  signed the profile out, for 3 s it kept the login. It is not a test:
  Chrome itself ends a stopped network service about 10.6 s after
  Browser.close, and under load the window between that and the gateway's
  8 s was too narrow to hit.
