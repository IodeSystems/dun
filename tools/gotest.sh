#!/usr/bin/env bash
# make test's go test step: `go test ./...`, with the packages SHARDS names
# split over several processes.
#
#   tools/gotest.sh [go test flags...]     (-json, -count=1, -race, ...)
#
# Why: inside one package Go runs the tests that are not t.Parallel one
# after another, and most tests in internal/harness and internal/acpgw
# cannot be (t.Setenv, a package var: test-times.md). Those serial tests
# were the whole run's long pole: harness 78-102 s of one-at-a-time tests
# while the other packages had finished. A shard is the same package run
# with -run naming every Nth of its top-level tests (`go test -list`), in a
# process of its own: its own TestMain, temp home and environment, so a
# t.Setenv in one shard cannot reach another. Every test runs exactly once,
# in exactly one shard; the shards and the rest run side by side.
#
# SHARDS is "pkg:n ..." (default below); SHARDS= runs plain `go test`.
# PKGS is the packages to test (default ./...); a package SHARDS names is
# sharded only when PKGS has it. go test's caching is kept: each shard is a
# go test of its own, cached on its flags like any other. Exit status:
# non-zero if any part failed.
#
# The time budget (tools/testbudget, 2026-12-22): each part runs with
# -json, its log shown as plain go test's; at the end the slowest packages
# and tests are listed, and the run fails when a top-level test took more
# than GOTEST_BUDGET (default 30s, 90s with -race) unless
# tools/testbudget/allow.txt names it with a reason, when
# GOTEST_BUDGET_STRICT=1; otherwise the overs are reported, not failed. GOTEST_BUDGET= turns
# it off; so does a caller's own -json (the caller reads the JSON). The
# report names the load average at the start and the end: an over on a busy
# box is read against it (Carl, 2026-12-26: "we need to be reasonable about
# loaded systems").
#
# For the nightly run (tools/nightly.sh): GOTEST_JSON_DIR=DIR keeps each
# part's -json log in DIR (N.json, N.json.status) for its perf report;
# GOTEST_COVER=DIR gives each part -coverprofile=DIR/N.out (a sharded
# package's shards cover its blocks in several files: tools/nightly.sh
# merges them).
set -uo pipefail

cd "$(dirname "$0")/.."
load_start=$(cut -d' ' -f1-3 /proc/loadavg 2>/dev/null || true)
shards=${SHARDS-./internal/harness:6 ./internal/acpgw:6 ./cmd/dun:3 ./internal/dund:4}
read -ra pkgs <<<"${PKGS:-./...}"

# A hung test panics with every goroutine's stack after 5 minutes, not go
# test's default 10: the slowest package is about 200 s under load
# (test-times.md), and CI's job timeout (ci.yml) kills the job without a
# word, so this one has to fire first. A -timeout the caller gives wins.
case " $* " in
*" -timeout"*) ;;
*) set -- -timeout "${GOTEST_TIMEOUT:-5m}" "$@" ;;
esac

# 30s: the slowest test of a whole suite at load 50-75 was 19 s
# (test-times.md, 2026-12-22); a budget that flakes on a busy runner would
# be ignored. -race runs the tests 2-3 times slower: its own default.
budget_default=30s
case " $* " in
*" -race "*) budget_default=90s ;;
esac
budget=${GOTEST_BUDGET-$budget_default}
case " $* " in
*" -json "* | *" -json=true "*) budget= ;;
esac
if [ -n "$budget" ]; then
	tmp=$(mktemp -d) || exit 1
	trap 'rm -rf "$tmp"' EXIT
	go build -o "$tmp/testbudget" ./tools/testbudget || exit 1
fi
# The JSON logs' dir: the temp dir, or GOTEST_JSON_DIR (kept).
logs=${tmp:-}
if [ -n "$budget" ] && [ -n "${GOTEST_JSON_DIR:-}" ]; then
	mkdir -p "$GOTEST_JSON_DIR" && logs=$GOTEST_JSON_DIR
fi
[ -z "${GOTEST_COVER:-}" ] || mkdir -p "$GOTEST_COVER"
part=0
pids=()

# gotest ARGS...: one go test in the background, its pid in pids. With the
# budget it runs with -json: the JSON is kept for the report and shown as
# go test's usual text, and its exit status kept beside it. testbudget
# copies the JSON, not tee: uutils tee aborted mid-run (testbudget's
# textCopy says why).
gotest() {
	part=$((part + 1))
	[ -z "${GOTEST_COVER:-}" ] || set -- -coverprofile="$GOTEST_COVER/$part.out" "$@"
	if [ -z "$budget" ]; then
		go test "$@" &
		pids+=($!)
		return
	fi
	local j="$logs/$part.json"
	{
		go test -json "$@" 2>&1
		echo $? >"$j.status"
	} | "$tmp/testbudget" text -copy "$j" &
	pids+=($!)
}

# finish: wait for every part, then the budget's report; the exit status.
finish() {
	local status=0 pid f
	for pid in "${pids[@]}"; do
		wait "$pid" || status=1
	done
	if [ -n "$budget" ]; then
		for f in "$logs"/*.json.status; do
			[ "$(cat "$f")" = 0 ] || status=1
		done
		# Report-only unless GOTEST_BUDGET_STRICT=1: CI shares its box with
		# the builders, and at load ~50 three tests passed 30s on two runs in
		# a row with no slowdown of their own (2026-12-23); a wall-time gate
		# there fails for the box's load, not the test's.
		if ! "$tmp/testbudget" report -budget "$budget" -allow tools/testbudget/allow.txt -load-start "$load_start" "$logs"/*.json; then
			[ "${GOTEST_BUDGET_STRICT:-}" != 1 ] || status=1
		fi
	fi
	exit $status
}

if [ -z "$shards" ]; then
	gotest "$@" "${pkgs[@]}"
	finish
fi

# Every package to test, as import paths; the ones to shard among them;
# the rest.
declare -A want=()
listed=$(go list "${pkgs[@]}") || exit 1
for ip in $listed; do want[$ip]=1; done
declare -A sharded=()
spec=()
for s in $shards; do
	p=${s%:*} n=${s##*:}
	ip=$(go list "$p") || exit 1
	[ -n "${want[$ip]:-}" ] || continue
	sharded[$ip]=1
	spec+=("$p:$n")
done
rest=()
for ip in $listed; do
	[ -n "${sharded[$ip]:-}" ] || rest+=("$ip")
done

if [ "${#rest[@]}" -gt 0 ]; then
	gotest "$@" "${rest[@]}"
fi

# Every top-level test, benchmark, fuzz test and example each sharded
# package has on this platform, from one go test -list of them all: one go
# command builds their test binaries side by side. A list per package, one
# after another, held the second package's shards back by its build: 27 s
# at load 150 (test-times.md "The smoke's time", 2026-12-29). go test prints
# each package's names, then its "ok  <import path>" line.
declare -A names=()
if [ "${#spec[@]}" -gt 0 ]; then
	sp=()
	for s in "${spec[@]}"; do sp+=("${s%:*}"); done
	listing=$(go test -list '.*' "${sp[@]}") || {
		echo "gotest: listing ${sp[*]} failed" >&2
		go test "$@" "${sp[@]}" # their own failure, said the usual way
		exit 1
	}
	acc=""
	while IFS= read -r l; do
		case "$l" in
		Test* | Benchmark* | Fuzz* | Example*)
			[[ "$l" =~ ^(Test|Benchmark|Fuzz|Example)[A-Za-z0-9_]*$ ]] && acc+="$l"$'\n' ;;
		ok*)
			read -r _ ip _ <<<"$l"
			names[$ip]=$acc
			acc="" ;;
		esac
	done <<<"$listing"
fi

for s in "${spec[@]}"; do
	p=${s%:*} n=${s##*:}
	ip=$(go list "$p") || exit 1
	[ -n "${names[$ip]:-}" ] || { echo "gotest: no tests listed for $p" >&2; exit 1; }
	mapfile -t all <<<"${names[$ip]%$'\n'}"
	for ((i = 0; i < n; i++)); do
		pick=()
		for ((j = i; j < ${#all[@]}; j += n)); do pick+=("${all[j]}"); done
		[ "${#pick[@]}" -gt 0 ] || continue
		re="^($(
			IFS='|'
			echo "${pick[*]}"
		))\$"
		gotest "$@" -run "$re" "$p"
	done
done

finish
