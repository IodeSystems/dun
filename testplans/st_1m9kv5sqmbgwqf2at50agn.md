# Test plan: st_1m9kv5sqmbgwqf2at50agn

Benchmark of the D4 guard (`cmd/dun/twotrees_test.go`, TestTwoWorktreesRunTheSuiteAtOnceAndBothPass) with and without `-trimpath`, the latter toggled via `GOFLAGS` which the guard's inner `go test` inherits. The untrimmed guard is cold every run: the fixture worktrees live in fresh temp dirs, and a new absolute path is a new build-cache key, so both trees compile `internal/dund` from scratch. Trimmed builds are content-addressed: shared between the two trees and across runs via GOCACHE.

```sh produces=times.txt inputs=cmd/dun/twotrees_test.go
set -eu
: > "$OUT/times.txt"
run_guard() {
  label="$1"; shift
  s=$(date +%s)
  env "$@" go test -count=1 -timeout 10m -run TestTwoWorktreesRunTheSuiteAtOnceAndBothPass ./cmd/dun/ >/dev/null 2>&1
  e=$(date +%s)
  echo "$label: $((e-s))s" >> "$OUT/times.txt"
}
# Before: untrimmed. The fixture worktrees live in fresh temp dirs, so every
# run is a cold compile of internal/dund in both trees (new absolute paths are
# new build-cache keys).
run_guard "before no-trimpath run 1"
run_guard "before no-trimpath run 2"
# After: -trimpath via GOFLAGS, which the guard's inner go test inherits.
# Content-addressed keys are shared between the two worktrees and persist in
# GOCACHE; run 1 pays the outer rebuild under the new flags, 2-3 are warm.
run_guard "after  -trimpath run 1 (cold keys)" GOFLAGS=-trimpath
run_guard "after  -trimpath run 2" GOFLAGS=-trimpath
run_guard "after  -trimpath run 3" GOFLAGS=-trimpath
cat "$OUT/times.txt"
```

Benchmark of the guard's internal runs, corrected: FRESH copy directories every iteration (the guard's worktrees live in a new `t.TempDir` each run, and without `-trimpath` a new absolute path is a new build-cache key, so every run is cold). Two concurrent `go test -p 4 -count=1 ./internal/dund/...`, timed. Copy time is identical in both arms, so the difference is the compile.

```sh produces=times.txt
set -eu
root=$(pwd)
: > "$OUT/times.txt"
mkfresh() {  # fresh copy of the checkout into $1, like copyCheckout
  mkdir -p "$1"
  (cd "$root" && git ls-files -z --cached --others --exclude-standard | while IFS= read -r -d '' f; do
    case "$f" in .git/*) continue;; esac
    mkdir -p "$1/$(dirname "$f")" && cp -p "$root/$f" "$1/$f"
  done)
}
bench_pair() {  # label + env assignments
  label="$1"; shift
  d=$(mktemp -d)
  mkfresh "$d/wt1"; mkfresh "$d/wt2"
  s=$(date +%s)
  (cd "$d/wt1" && env "$@" go test -p 4 -count=1 -timeout 4m ./internal/dund/... >/dev/null 2>&1) & p1=$!
  (cd "$d/wt2" && env "$@" go test -p 4 -count=1 -timeout 4m ./internal/dund/... >/dev/null 2>&1) & p2=$!
  wait $p1 && wait $p2
  e=$(date +%s)
  echo "$label: $((e-s))s" >> "$OUT/times.txt"
  rm -rf "$d"
}
# Fresh dirs every iteration, as the guard does. Untrimmed: new absolute path
# every time, so both trees compile internal/dund from scratch on every run.
bench_pair "before no-trimpath run 1"
bench_pair "before no-trimpath run 2"
# Trimmed (via GOFLAGS, inherited by the inner go test): content-addressed
# keys, shared between the two trees and across runs in GOCACHE.
bench_pair "after  -trimpath run 1" GOFLAGS=-trimpath
bench_pair "after  -trimpath run 2" GOFLAGS=-trimpath
cat "$OUT/times.txt"
```

Isolate the compile cost of the guard's two concurrent internal runs. Two trees per arm; the untrimmed arm shows cold (fresh dirs, new absolute paths = new cache keys) vs warm (same dirs, keys already in GOCACHE); the trimmed arm uses two DIFFERENT fresh dir sets to show the mechanism: the first pays a cold compile whose content-addressed entries the second (and every later run, and the other tree) reuse.

```sh produces=times.txt
set -eu
root=$(pwd)
: > "$OUT/times.txt"
mkfresh() {
  mkdir -p "$1"
  (cd "$root" && git ls-files -z --cached --others --exclude-standard | while IFS= read -r -d '' f; do
    case "$f" in .git/*) continue;; esac
    mkdir -p "$1/$(dirname "$f")" && cp -p "$root/$f" "$1/$f"
  done)
}
run_pair() {  # dir + env; times the concurrent pair inside two given trees
  d="$1"; shift
  s=$(date +%s)
  (cd "$d/wt1" && env "$@" go test -p 4 -count=1 -timeout 4m ./internal/dund/... >/dev/null 2>&1) & p1=$!
  (cd "$d/wt2" && env "$@" go test -p 4 -count=1 -timeout 4m ./internal/dund/... >/dev/null 2>&1) & p2=$!
  wait "$p1" || true; wait "$p2" || true
  e=$(date +%s)
  echo "$((e-s))s" >> "$OUT/times.txt"
}
d=$(mktemp -d); mkfresh "$d/wt1"; mkfresh "$d/wt2"
echo -n "cold untrimmed (fresh dirs): " >> "$OUT/times.txt"; run_pair "$d"
echo -n "warm untrimmed (same dirs):  " >> "$OUT/times.txt"; run_pair "$d"
rm -rf "$d"
d=$(mktemp -d); mkfresh "$d/wt1"; mkfresh "$d/wt2"
echo -n "cold trimmed (fresh dirs):   " >> "$OUT/times.txt"; run_pair "$d" GOFLAGS=-trimpath
echo -n "warm trimmed (fresh dirs):   " >> "$OUT/times.txt"; run_pair "$d" GOFLAGS=-trimpath
rm -rf "$d"
cat "$OUT/times.txt"
```
