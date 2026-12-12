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
set -uo pipefail

cd "$(dirname "$0")/.."
shards=${SHARDS-./internal/harness:4 ./internal/acpgw:3}
read -ra pkgs <<<"${PKGS:-./...}"

# A hung test panics with every goroutine's stack after 5 minutes, not go
# test's default 10: the slowest package is about 200 s under load
# (test-times.md), and CI's job timeout (ci.yml) kills the job without a
# word, so this one has to fire first. A -timeout the caller gives wins.
case " $* " in
*" -timeout"*) ;;
*) set -- -timeout "${GOTEST_TIMEOUT:-5m}" "$@" ;;
esac

if [ -z "$shards" ]; then
	exec go test "$@" "${pkgs[@]}"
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

pids=()
if [ "${#rest[@]}" -gt 0 ]; then
	go test "$@" "${rest[@]}" &
	pids+=($!)
fi

for s in "${spec[@]}"; do
	p=${s%:*} n=${s##*:}
	# Every top-level test, benchmark, fuzz test and example the package
	# has on this platform (the -list line ends with an "ok" line).
	names=$(go test -list '.*' "$p" | grep -E '^(Test|Benchmark|Fuzz|Example)[A-Za-z0-9_]*$') || {
		echo "gotest: listing $p failed" >&2
		go test "$@" "$p" # its own failure, said the usual way
		exit 1
	}
	mapfile -t all <<<"$names"
	for ((i = 0; i < n; i++)); do
		pick=()
		for ((j = i; j < ${#all[@]}; j += n)); do pick+=("${all[j]}"); done
		[ "${#pick[@]}" -gt 0 ] || continue
		re="^($(
			IFS='|'
			echo "${pick[*]}"
		))\$"
		go test "$@" -run "$re" "$p" &
		pids+=($!)
	done
done

status=0
for pid in "${pids[@]}"; do
	wait "$pid" || status=1
done
exit $status
