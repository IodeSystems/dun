---
question: What is the right shape for a Go test in dun that exercises
two-worktree concurrent-suite isolation (D4 spec sp_1m7vxftqq3fvhepg8faz3y),
robust to the flake-under-load that killed the earlier attempt?
source: st_1m85mwea4fmas61gz0jk4n (research), 2026-11-24
---

## The flake's root cause does not apply to dun

The flake under load (aw4 issue i_1m824y53s379s08k80xh3a), `d4/d4_test.go`,
`bin/testpg`, and the Postgres-connection-exhaustion analysis all belong to the
**aw4** codebase. `dun.dir.grep` over dun's tree finds no `d4/` path, no
`testpg`, no `postgres://`, no `pq.` driver. The resource that killed the aw4
test at load avg ~21 — a shared Postgres on 5433 at the default
max_connections 100, fed by unbounded per-test pools from two concurrent
suites — is not a shared surface in dun's suite. That removes the dominant
hazard the original test hit, and simplifies the guard accordingly.

## What the suite already isolates

All five `TestMain`s (cmd/dun, internal/tui, internal/harness, internal/dund,
internal/dundapi) move `HOME` and `DUN_HOME` to per-process temp dirs; the
tool daemons (raglit; poly-lsp-mcp until 2026-12-28) are pointed at per-test temp dirs;
`DUN_REGISTRY=off` keeps it off the network; every HTTP server in the suite is
`httptest.NewServer` (ephemeral ports). There are no fixed listening ports, no
shared pid files, no shared DB, no fixed worktree paths.

The one resource two concurrent runs DO share is `GOCACHE` and `GOMODCACHE`,
which `keepGoCaches()` in cmd/dun/main_test.go deliberately keeps shared (so a
`go build` inside a test does not recompile from an empty cache). That is safe:
the go build cache is content-addressed and lock-protected, so two concurrent
`go test` runs share it cleanly; worst case is a redundant build, never a
corruption.

## The shape of the guard

1. **Run a bounded subset in each worktree, not the full `go test ./...`.**
   The full suite is ~108–219s wall and CPU-heavy (internal/tui,
   internal/harness). Running it twice concurrently reproduces the load
   condition that flaked aw4. The property being guarded — "two independent
   checkouts of the same commit do not interfere" — does not require the full
   suite. Run the same small real subset in both worktrees (e.g. a fast
   package like `./internal/dund/...`, ~6s, that touches worktree/registry
   code). The SAME subset in both is what proves no cross-contamination. Use
   `-count=1` so the test cache cannot mask a real pass.

2. **Create/tear down the second worktree with plain `git worktree add` under
   `t.TempDir()`.** Do not use `harness.NewWorktree`: it couples the test to
   `$DUN_HOME`'s project store and mount symlinks, which the isolation property
   does not need. `git -C <repo> worktree add -b <branch> <tmpdir>/wt2 HEAD`
   into a `t.TempDir()`-parented dir is the cleanest form; t.TempDir
   auto-removes the parent, and a best-effort `git worktree remove` in cleanup
   handles the `.git` entry. The `gitrun` helper in
   internal/harness/isolation_test.go is the model to reuse.

3. **Assert pass/fail, never wall-clock; bound per-worktree parallelism.** The
   flake was resource EXHAUSTION under load, so the guard must not gate on
   timing: assert both suites exit 0, with a generous outer deadline so
   scheduling jitter does not wall-clock-kill a run that would otherwise pass.
   Cap per-worktree `-p` (the aw4 test used `-p=4`) so two concurrent suites
   do not stack 2× the cores.

4. **Place the test in `internal/harness/isolation_test.go`.** It already holds
   the worktree isolation tests (`TestWorktree_IsolatesChanges`,
   `TestWorktree_SymlinksItsMounts`) and the `gitrun` helper, and it tests
   worktrees with bare git and no DUN_HOME coupling — the same shape this test
   needs. `TestTwoWorktreesRunTheSuiteAtOnceAndBothPass` fits there.

## Bottom line

For dun the guard is far simpler and safer than the aw4 original: no DB, no
fixed ports, no shared pid files; the suite is already hermetic per worktree.
Two `git worktree add`'d checkouts of the same commit, each running the same
small subset with `-count=1` and capped `-p`, both must exit 0 — asserted on
pass/fail only.

## Update 2026-12-08: a fixture repository, not the real one

`git worktree add` from the real checkout writes under the common gitdir,
which aw4's sandbox mounts read-only: the add failed in 0-80 ms on every
full run there (i_1m9b53va88dee2bdmczjms, i_1m9bgf4ws3qdf8x47mcxqg), and
the skip that replaced the failure left D4 never run
(i_1m9bxn96ackf6m3me1zqs3). The test now copies the checkout's files
(`git ls-files --cached --others --exclude-standard`, a read) into a new
repository under `t.TempDir()`, commits them, adds both worktrees from
that, and runs the subset in both at once. `.git` is never copied: in a
linked worktree it is a file naming the real gitdir (fleet-ops 3a32161).

## Update 2026-12-11: a script, not a Go test

Carl (2026-12-11): "We should NOT build binaries in test." The guard runs
`go test` in two worktrees, which builds, by its nature: it cannot be a
test and keep its point. It is `tools/two-worktrees.sh` now, one of
`make test`'s parallel steps (tools/parallel.sh), with the same fixture
repository (this checkout's listed files copied to a temp dir, git init'd
and committed there; the real repository only read), the same subset
(`go test -trimpath -p 4 -count=1 ./internal/dund/...` in both at once,
4m bound) and the same checks: two separate trees with gitdirs inside the
fixture, both exit 0, both ran internal/dund, the runs overlap. Skipped
with CI set, as before, or SHORT=1. The go caches the two runs share are
the user's own (the script does not move HOME): the keepGoCaches note
above described the test's TestMain, which no longer exists.
