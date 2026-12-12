#!/usr/bin/env bash
# tools/parallel.sh 'cmd' 'cmd' ...: run each command (bash -c) at once,
# wait for all, and fail if any failed, naming each that did. Each step's
# wall time goes to stderr as it ends ("step 12s: cmd"), so the long pole
# is plain from the output.
#
# While steps run, a progress line goes to stderr every PROGRESS seconds
# (default 15; PROGRESS=0 turns it off): the elapsed time and the steps
# still running with their age, so a quiet minute of go test reads as
# working, not stuck. Steps are numbered at the start ("[2] go vet ./...")
# and the progress line names them by number and a short label.
#
# make test's steps (build, vet for Linux and macOS, go test, the
# recorder) read only and share the go command's build cache, which is
# safe for concurrent go commands; they ran one after another and the
# build and vets were 20-25 s of wall time before go test began
# (docs/notes/test-times.md, 2026-12-11).
set -uo pipefail
every=${PROGRESS-15}
run=$(mktemp -d)
trap 'rm -rf "$run"' EXIT
start=$SECONDS
pids=()
n=0
for c in "$@"; do
	n=$((n + 1))
	label=${c:0:40}
	echo "[$n] start: ${c:0:60}" >&2
	echo "$SECONDS $label" >"$run/$n"
	bash -c 's=$SECONDS; bash -c "$1"; rc=$?; rm -f "$2"; echo "step $((SECONDS - s))s: ${1:0:60}$([ $rc -ne 0 ] && echo " (exit $rc)")" >&2; exit $rc' _ "$c" "$run/$n" &
	pids+=($!)
done
ticker=
if [ "$every" -gt 0 ] 2>/dev/null; then
	(
		while sleep "$every"; do
			left=()
			for f in "$run"/*; do
				# A step can end between the glob and the read.
				l=$(cat "$f" 2>/dev/null) || continue
				left+=("[$(basename "$f")] ${l#* } ($((SECONDS - ${l%% *}))s)")
			done
			[ "${#left[@]}" -gt 0 ] || exit 0
			msg=$(printf '%s; ' "${left[@]}")
			echo "… $((SECONDS - start))s, ${#left[@]} running: ${msg%; }" >&2
		done
	) &
	ticker=$!
fi
status=0
for i in "${!pids[@]}"; do
	if ! wait "${pids[$i]}"; then
		echo "FAILED: ${*:$((i + 1)):1}" >&2
		status=1
	fi
done
[ -n "$ticker" ] && kill "$ticker" 2>/dev/null
echo "all steps: $((SECONDS - start))s" >&2
exit $status
