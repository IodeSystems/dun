#!/usr/bin/env bash
# tools/parallel.sh 'cmd' 'cmd' ...: run each command (bash -c) at once,
# wait for all, and fail if any failed, naming each that did. Each step's
# wall time goes to stderr as it ends ("step 12s: cmd"), so the long pole
# is plain from the output.
#
# make test's steps (build, vet for Linux and macOS, go test, the
# recorder) read only and share the go command's build cache, which is
# safe for concurrent go commands; they ran one after another and the
# build and vets were 20-25 s of wall time before go test began
# (docs/notes/test-times.md, 2026-12-11).
set -uo pipefail
pids=()
for c in "$@"; do
	bash -c 's=$SECONDS; bash -c "$1"; rc=$?; echo "step $((SECONDS - s))s: ${1:0:60}" >&2; exit $rc' _ "$c" &
	pids+=($!)
done
status=0
for i in "${!pids[@]}"; do
	if ! wait "${pids[$i]}"; then
		echo "FAILED: ${*:$((i + 1)):1}" >&2
		status=1
	fi
done
exit $status
