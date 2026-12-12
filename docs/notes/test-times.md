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
- Share a session id: it names TMPDIR/dun-<id> (and ctl.sock),
  dun-jobs/<id> and dun-plans/<id>; testSessionFile makes it unique.

## No builds in tests (2026-12-11)

Carl: "We should NOT build binaries in test. Running a binary for artifact
conformance seems normal." No `_test.go` runs the go command now. What the
tests built, tools/testfixtures builds into `$DUN_TEST_FIXTURES` (default
tmp/testfixtures), with the same flags: the static dun (cmd/dun's testDun,
harness's dunctl), the adoption test's v9.9.1/v9.9.2, the cross-build pair
(old, and a copy of the tree with proto.Version+1), internal/update's six
tiny-module builds, internal/acpgw's fake duns and source build, cmd/dun's
go-installed fake tool. A test waits for the one it runs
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
