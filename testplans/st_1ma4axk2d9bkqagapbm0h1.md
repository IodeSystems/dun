# Test plan: st_1ma4axk2d9bkqagapbm0h1

Recon, read-only: where the shared GOMODCACHE is, which versions of `github.com/iodesystems/gwag/v2` and `github.com/danielgtaylor/huma/v2` it holds with a full `.mod` + `.zip`, whether `vendor/` is present in this worktree, and what `go.mod`/`go.sum` carry today. Nothing is mutated here; the bind is the next block.

```sh
set -eu
echo "== go env =="
go env GOMODCACHE GOPROXY GOFLAGS GOSUMDB GOWORK
MC=$(go env GOMODCACHE)
[ -d vendor ] && echo "vendor present: $(du -sh vendor | cut -f1), modules.txt lines: $(wc -l < vendor/modules.txt)" || echo "vendor ABSENT"
echo "== go.mod / go.sum today =="
grep -nE 'gwag|danielgtaylor/huma' go.mod go.sum || echo "  neither module is in go.mod or go.sum"
for m in github.com/iodesystems/gwag/v2 github.com/danielgtaylor/huma/v2; do
  d="$MC/cache/download/$m/@v"
  echo "== $m =="
  [ -d "$d" ] || { echo "  ABSENT"; continue; }
  for f in "$d"/*.zip; do
    [ -e "$f" ] || continue
    v=$(basename "$f" .zip)
    s=""; [ -f "$d/$v.mod" ] || s="$s no-.mod"; [ -f "$d/$v.info" ] || s="$s no-.info"
    echo "  $v${s:+ (INCOMPLETE:$s )}"
  done
done
echo "== gwag v2.11.0's own go.mod =="
grep -E '^(module |go )' "$MC/cache/download/github.com/iodesystems/gwag/v2/@v/v2.11.0.mod"
grep -n 'huma' "$MC/cache/download/github.com/iodesystems/gwag/v2/@v/v2.11.0.mod" || true
echo "== tree clean? =="
git status --porcelain | head -20
echo "(end)"
```

The bind: an offline `go get` of the two modules at the versions the recon shows the shared cache holding (`GOPROXY=off`, no sumdb, `-mod=mod`), then `make setup` to resync `vendor/` — `go get` touches `go.mod`/`go.sum` only, so the vendor tree goes stale until this runs — then the declared check (`go build ./...`, `go vet ./...`) on the resynced tree. Nothing here reaches the network: every version resolved is one `GOMODCACHE` already holds.

```sh
set -eu
export GOPROXY=off GOSUMDB=off GOFLAGS=-mod=mod GOPRIVATE='github.com/iodesystems/*'
echo "== offline go get =="
go get github.com/iodesystems/gwag/v2@v2.11.0 github.com/danielgtaylor/huma/v2@v2.41.0
echo "== go.mod: the two requires =="
grep -nE 'gwag|danielgtaylor/huma' go.mod
echo "== go.sum: both modules, h1 and /go.mod =="
grep -nE 'gwag|danielgtaylor/huma' go.sum
echo "== diff stat =="
git diff --stat -- go.mod go.sum
echo "== make setup (offline vendor from the local cache) =="
make setup
echo "== vendor/modules.txt: are the two listed? =="
grep -nE 'gwag|danielgtaylor/huma' vendor/modules.txt || echo "  not listed: nothing in dun imports them yet, so go mod vendor carries no package of theirs"
echo "== build + vet with the resynced tree =="
GOWORK=off go build ./... && echo "  build ok"
GOWORK=off go vet ./... && echo "  vet ok"
echo "== tree state =="
git status --porcelain
```

D9 after the bind: the setup target is still reproducible offline from what the machine already has, with the two new modules in `go.mod`/`go.sum`. Runs `make setup` a second time (idempotent, `GOPROXY=off` inside the target), asserts `go.mod` carries both requires and `go.sum` carries an `h1` and a `/go.mod` hash for each, prints the versions MVS selected, and runs the declared check — `go build ./...`, `go vet ./...` — on the resynced vendor tree, plus the D9 guard test `TestSetupTargetDeclared`.

```sh inputs=go.mod,go.sum
set -eu
export GOPROXY=off GOSUMDB=off GOPRIVATE='github.com/iodesystems/*'
echo "== setup target, run again: idempotent and still offline =="
make setup
echo "== go.mod carries both requires =="
grep -nE 'gwag/v2 v|danielgtaylor/huma/v2 v' go.mod
echo "== go.sum carries two hashes per module (h1 and /go.mod) =="
for m in github.com/iodesystems/gwag/v2 github.com/danielgtaylor/huma/v2; do
  n=$(grep -c "^$m " go.sum)
  echo "  $m: $n line(s)"
  [ "$n" = 2 ] || { echo "  FAIL: want an h1 and a /go.mod hash"; exit 1; }
done
echo "== the versions selected are the ones the cache holds =="
GOFLAGS=-mod=mod go list -m github.com/iodesystems/gwag/v2 github.com/danielgtaylor/huma/v2
echo "== declared check on the resynced tree =="
GOWORK=off go build ./... && echo "  build ok"
GOWORK=off go vet ./... && echo "  vet ok"
echo "== D9 guard: the setup target is still declared and documented =="
go test ./cmd/dun/ -run TestSetupTargetDeclared -count=1
```

The suite run this worktree made failed 17 tests, every one with the same line: "test fixture dun is stale (older than vendor/modernc.org/sqlite/vtab/vtab.go): run make test-build". That is the fixture rebuild the previous `make setup` invalidated — `go mod vendor` rewrote `vendor/`, and the fixture binary in `tmp/testfixtures` predates it. This block rebuilds the fixtures and re-runs the failing package, so the failure is answered rather than assumed.

```sh
set -eu
echo "== rebuild the binaries the tests run (vendor/ was just rewritten by make setup) =="
make test-fixtures
echo "== the packages the last suite run failed in =="
go test ./cmd/dun/ -count=1 2>&1 | tail -5
```

The declared check on the resynced tree, as the pre-commit stage runs it: `make test-changed BASE=origin/dev` — the packages changed against `origin/dev` and the packages that import them, with new or changed tests at `-count=5`. `done` runs this and it came back red, so the block runs it plainly and keeps the whole log rather than a tail.

```sh
set -eu
make test-changed BASE=origin/dev
```

The landing refusal and the same failure on main are fixture-state failures, not diff failures: the same test fails identically with an empty fixture dir and passes with the fixture present, on this branch which carries the bind. The block also prints this branch's commit messages, which no earlier session could read.

```sh
set -eu
echo "== this branch's commits =="
git log --oneline -5
echo "== empty fixture dir: the landing refusal's exact line, on this branch =="
empty=$(mktemp -d)
set +e
out=$(DUN_TEST_FIXTURES="$empty" go test ./internal/harness/ -run '^Test_BashKill$' -count=1 2>&1)
code=$?
set -e
echo "$out" | tail -3
[ "$code" != 0 ] || { echo "FAIL: expected failure with an empty fixture dir"; exit 1; }
echo "$out" | grep -q "no test fixture dun" || { echo "FAIL: expected the landing's line"; exit 1; }
rm -rf "$empty"
echo "== fixture present (rebuilt): the same test passes =="
make test-fixtures
go test ./internal/harness/ -run '^Test_BashKill$' -count=1
echo "== discrimination ok: the failure tracks fixture presence, not the diff =="
```

Probe: does the test runner's worktree (/tmp/aw4-run/w/…) persist between runs, and does it carry tmp/testfixtures? Decides whether the fixture gap can be closed from this side at all.

```sh
set -eu
echo "== does the runner's worktree persist? =="
ls -la /tmp/aw4-run/w/ 2>/dev/null || echo "no /tmp/aw4-run/w"
for d in /tmp/aw4-run/w/dun.wt1 /tmp/aw4-run/w/dun.wt1.*; do
  [ -d "$d" ] || continue
  echo "-- $d"
  stat -c '%y %n' "$d" 2>/dev/null | head -1
  ls "$d/tmp/testfixtures" 2>/dev/null | head -5 || echo "  no tmp/testfixtures"
done
```

The landing gate refuses any go.mod change in a fresh runner worktree because `tmp/testfixtures/dun` is gitignored and only `make test-fixtures` builds it — reproduced on main@4cb9ec709, so it is not this diff (i_1ma1jd5610g3b3jj15d9h4). This block applies the remedy the refusal itself names, in this worktree: build the fixtures, then run the five tests the refusal quoted plus the D9 guard, all of which fail without the fixture and pass with it.

```sh
set -eu
echo "== build this worktree's fixtures (tmp/ is gitignored; a fresh worktree has none) =="
make test-fixtures
echo "== the tests the landing refusal named, on this tree =="
go test ./internal/harness/ -run 'Test_BashKill|Test_CLIThroughBash_Host|TestMCP_ThroughBash_Host|TestMCP_ThroughBash_CodeServer|Test_RecapCLI_FoldAtBashResult' -count=1
echo "== cmd/dun setup guard =="
go test ./cmd/dun/ -run 'TestSetupTargetDeclared' -count=1
echo "(end)"
```

Diagnostic: the done-gate refused with test-changed exit 1 plus a leaked-testdb guard line. This block runs the same gate (bin/pre-commit.sh) in this worktree and prints the failing lines, so the failure is named rather than inferred. If the leak guard is the only failure and no test fails, the block still exits non-zero — that is the host condition the sibling node's plan records, not this diff.

```sh produces=pc.log inputs=go.mod,go.sum
set -u
bin/pre-commit.sh > "$OUT/pc.log" 2>&1; rc=$?
echo "== pre-commit rc=$rc =="
grep -nE '^(FAIL|--- FAIL|ok +.*FAIL)|Error|leak|database' "$OUT/pc.log" | head -60
exit $rc
```
