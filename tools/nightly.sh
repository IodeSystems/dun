#!/usr/bin/env bash
# The nightly run's steps (nightly.yml; Carl 2026-12-28: "periodic sim
# tests for ideas, coverage, perf and confirming"; docs/notes/test-times.md
# "Three tiers"). Each step writes under OUT and its exit status to
# OUT/status/<step>; report reads them all.
#
#   tools/nightly.sh suite OUT          make test's three parts on this commit,
#                                       -count=1, the go test logs kept
#                                       (OUT/gotest) and coverage (OUT/cover)
#   tools/nightly.sh cover OUT          OUT/cover.md: each package's statement
#                                       coverage, and the total; OUT/cover.out
#   tools/nightly.sh startup OUT [N]    an engine's start and its first model
#                                       request, N times (5), against the ux
#                                       stub (OUT/startup.tsv)
#   tools/nightly.sh perf OUT [PREV]    OUT/perf.md: the slowest packages and
#                                       tests, the startup medians; against
#                                       the thresholds and PREV (last night's
#                                       OUT, if there is one): OUT/regressions.txt
#   tools/nightly.sh sims OUT [NAME…]   owner sims on corrallm's coding lane
#                                       (bin/ux-desk sim); none named: the
#                                       night's two (by the day of the year)
#   tools/nightly.sh walk OUT NAME      a walk (bin/ux or bin/ux-desk), then
#                                       the personas on it (bin/ux-round)
#   tools/nightly.sh e2e OUT            make e2e-systems
#   tools/nightly.sh report OUT URL     OUT/summary.md: each failed test
#                                       with its first failure line, then
#                                       the regressions; OUT/issue.md when a
#                                       step failed or a threshold was passed
#                                       (exit 1 then)
#   tools/nightly.sh file RUN_ID        on a machine with aw4: the run's
#                                       issue.md, filed (project dun)
#
# The thresholds (a regression):
#   - a top-level test over the 30 s budget not in tools/testbudget/allow.txt
#     (testbudget report; at night the box is at its quietest);
#   - a package (its slowest shard) at more than 2x last night's and 30 s
#     more;
#   - the engine's start or its first model request, median of N, over
#     1000 ms (measured 170-270 ms and 290-400 ms: test-times.md).
# A sim's verdicts are reported, not counted: a sim measures a prompt, read
# against the prompt's changes (ux/sims/README.md). A sim or walk that
# cannot run (its harness failed) is a failure.
#
# The model: corrallm's coding lane (UX_MODEL_URL, default
# http://127.0.0.1:8111/v1, model coding, key dun: bin/ux-round's), never
# a model's name. Its /models must list the lane as ready, or the sims and
# walks are skipped with a line: nothing here loads or unloads a model.
set -uo pipefail
cd "$(dirname "$0")/.."

cmd=${1:?usage: tools/nightly.sh suite|cover|startup|perf|sims|walk|e2e|report|file OUT …}
shift
LANE_URL=${UX_MODEL_URL:-http://127.0.0.1:8111/v1}
LANE=${UX_MODEL:-coding}
LANE_KEY=${UX_MODEL_KEY:-dun}

# status OUT STEP RC: record a step's exit status; returns RC.
status() {
	mkdir -p "$1/status"
	echo "$3" >"$1/status/$2"
	return "$3"
}

# lane_ready: corrallm answers and lists the lane as ready; else why not.
lane_ready() {
	local models
	models=$(curl -sf -m 10 -H "Authorization: Bearer $LANE_KEY" "$LANE_URL/models") || { echo "corrallm at $LANE_URL does not answer"; return 1; }
	jq -e --arg l "$LANE" '.data[] | select(.id == $l and (.state // "ready") == "ready")' <<<"$models" >/dev/null ||
		{ echo "corrallm at $LANE_URL lists no ready $LANE lane"; return 1; }
}

# docker_ready: the sims' and desk walks' container can start; else why not.
docker_ready() {
	docker info >/dev/null 2>&1 || { echo "docker does not answer for $(id -un) (the sims' container)"; return 1; }
}

suite() {
	local out=${1:?OUT} rc=0 s
	mkdir -p "$out"
	s=$(date +%s)
	echo "$(cut -d' ' -f1-3 /proc/loadavg)" >"$out/load-start"
	make test-build && make test-vet &&
		GOFLAGS=-count=1 GOTEST_JSON_DIR="$out/gotest" GOTEST_COVER="$out/cover" make test-go || rc=$?
	echo $(($(date +%s) - s)) >"$out/suite-seconds"
	status "$out" suite $rc
}

# cover: the shards' profiles in one (a block's count is the most any
# profile gave it: mode set), and per package the share of statements run.
cover() {
	local out=${1:?OUT}
	shopt -s nullglob
	local files=("$out"/cover/*.out)
	[ ${#files[@]} -gt 0 ] || { echo "no coverage profiles in $out/cover"; status "$out" cover 1; return; }
	awk 'FNR == 1 && /^mode:/ { next }
		{ n[$1] = $2; if ($3 > c[$1]) c[$1] = $3; else if (!($1 in c)) c[$1] = $3 }
		END { print "mode: set"; for (k in n) print k, n[k], (c[k] > 0 ? 1 : 0) }' "${files[@]}" >"$out/cover.out"
	{
		echo "| package | statements | covered |"
		echo "|---|---:|---:|"
		awk 'NR > 1 { f = $1; sub(/:.*/, "", f); sub(/\/[^\/]*$/, "", f); t[f] += $2; if ($3 > 0) k[f] += $2; T += $2; if ($3 > 0) K += $2 }
			END { for (p in t) printf "| %s | %d | %.1f%% |\n", p, t[p], 100 * k[p] / t[p]; printf "| **total** | %d | %.1f%% |\n", T, (T ? 100 * K / T : 0) }' "$out/cover.out" |
			sort -t'|' -k2,2 | sed 's|github.com/iodesystems/dun/||'
	} >"$out/cover.md"
	go tool cover -html="$out/cover.out" -o "$out/cover.html" 2>/dev/null || true
	status "$out" cover 0
}

startup() {
	local out=${1:?OUT} n=${2:-5} rc=0
	local scratch
	scratch=$(mktemp -d /tmp/dun-nightly-XXXXXX)
	local bin=$scratch/bin stub=""
	mkdir -p "$bin"
	# stop: the stub, then whatever else runs from this scratch bin (dund
	# the engine started), by PID.
	stop() {
		[ -z "$stub" ] || kill "$stub" 2>/dev/null
		local p
		for p in $(pgrep -f "^$bin/" 2>/dev/null); do kill "$p" 2>/dev/null; done
		rm -rf "$scratch"
	}
	trap stop RETURN
	go build -o "$bin/dun" ./cmd/dun && go build -o "$scratch/ux" ./tools/ux || { status "$out" startup 1; return; }
	"$scratch/ux" llm --port-file "$scratch/llm.addr" 2>"$scratch/llm.err" &
	stub=$!
	local i
	for i in $(seq 1 100); do [ -s "$scratch/llm.addr" ] && break; sleep 0.1; done # the stub writes its port file once it listens
	[ -s "$scratch/llm.addr" ] || { echo "the stub did not start: $(cat "$scratch/llm.err")"; status "$out" startup 1; return; }
	local url="http://$(cat "$scratch/llm.addr")/v1" model
	model=$(curl -sf "$url/models" | jq -r '.data[0].id')
	printf 'run\tstartup_ms\tfirst_request_ms\n' >"$out/startup.tsv"
	# DUN_P_DUND=0: the startup measure is one engine's, and a dund in a
	# scratch HOME would outlive the run (--new keeps it standalone too).
	for i in $(seq 1 "$n"); do
		local home=$scratch/h$i work=$scratch/w$i
		mkdir -p "$home/.dun" "$work"
		printf '{"provider": "stub", "providers": [{"name": "stub", "url": "%s", "key": "x"}], "model": "%s", "no_updates": true}\n' "$url" "$model" >"$home/.dun/config.json"
		git -C "$work" init -q
		(cd "$work" && env -i HOME="$home" DUN_HOME="$home/.dun" PATH="$bin:/usr/local/bin:/usr/bin:/bin" LANG=C.UTF-8 TERM=dumb \
			DUN_NO_BROWSER=1 DUN_NO_AUTOBUILD=1 GIT_CONFIG_NOSYSTEM=1 DUN_P_DUND=0 \
			"$bin/dun" -p --no-exec --no-rag --new --timeout 2m "say ok" >"$scratch/answer$i" 2>"$scratch/err$i") || rc=1
		local t
		t=$(find "$home/.dun" -name '*.timings.jsonl' | head -n1)
		[ -n "$t" ] || { echo "run $i: no timings file: $(tail -3 "$scratch/err$i")"; rc=1; continue; }
		printf '%s\t%s\t%s\n' "$i" \
			"$(jq -r 'select(.scope == "startup") | .timing.total_ms' "$t" | head -n1)" \
			"$(jq -r 'select(.scope == "turn") | .timing.total_ms' "$t" | head -n1)" >>"$out/startup.tsv"
	done
	status "$out" startup $rc
}

# median FILE COLUMN: the median of a tsv column (header skipped).
median() {
	awk -F'\t' -v c="$2" 'NR > 1 && $c != "" && $c != "null" { print $c }' "$1" | sort -n |
		awk '{ a[NR] = $1 } END { if (NR) print a[int((NR + 1) / 2)] }'
}

# times OUT: packages.tsv (package, seconds: its slowest part) and
# tests.tsv (package, test, seconds) from the go test logs.
times() {
	local out=$1
	cat "$out"/gotest/*.json 2>/dev/null | jq -R -r 'fromjson? | select(.Action == "pass" or .Action == "fail") | select(.Elapsed != null) |
		if .Test == null then "P\t\(.Package)\t\(.Elapsed)" elif (.Test | contains("/")) then empty else "T\t\(.Package)\t\(.Test)\t\(.Elapsed)" end' |
		awk -F'\t' -v p="$out/packages.tsv" -v t="$out/tests.tsv" '
			$1 == "P" { if ($3 > m[$2]) m[$2] = $3 }
			$1 == "T" { print $2 "\t" $3 "\t" $4 > t }
			END { for (k in m) print k "\t" m[k] > p }'
	touch "$out/packages.tsv" "$out/tests.tsv"
}

perf() {
	local out=${1:?OUT} prev=${2:-} reg=$1/regressions.txt
	: >"$reg"
	times "$out"
	go build -o "$out/.testbudget" ./tools/testbudget || { status "$out" perf 1; return; }
	shopt -s nullglob
	local logs=("$out"/gotest/*.json)
	if [ ${#logs[@]} -gt 0 ]; then
		"$out/.testbudget" report -top 25 -budget 30s -allow tools/testbudget/allow.txt -load-start "$(cat "$out/load-start" 2>/dev/null)" "${logs[@]}" >"$out/slowest.txt" 2>&1 ||
			grep '^testbudget: FAIL' "$out/slowest.txt" | sed 's/^testbudget: FAIL /over the budget: /' >>"$reg"
	fi
	if [ -n "$prev" ] && [ -s "$prev/packages.tsv" ]; then
		awk -F'\t' 'NR == FNR { was[$1] = $2; next } ($1 in was) && $2 > 2 * was[$1] && $2 > was[$1] + 30 { printf "slower: %s %.1fs, last night %.1fs\n", $1, $2, was[$1] }' \
			"$prev/packages.tsv" "$out/packages.tsv" >>"$reg"
	fi
	local su fr
	if [ -s "$out/startup.tsv" ]; then
		su=$(median "$out/startup.tsv" 2) fr=$(median "$out/startup.tsv" 3)
		[ -z "$su" ] || [ "$su" -le 1000 ] || echo "slower: the engine's start, median ${su} ms, over 1000 ms" >>"$reg"
		[ -z "$fr" ] || [ "$fr" -le 1000 ] || echo "slower: the first model request, median ${fr} ms, over 1000 ms" >>"$reg"
	fi
	{
		echo "## Perf"
		echo
		echo "Load at the start: $(cat "$out/load-start" 2>/dev/null || echo "?"); the suite: $(cat "$out/suite-seconds" 2>/dev/null || echo "?") s."
		[ -z "${su:-}" ] || echo "Engine start, median: ${su} ms; first model request after the message: ${fr} ms (startup.tsv)."
		echo
		echo '```'
		sed -n '/slowest packages/,$p' "$out/slowest.txt" 2>/dev/null | grep -v '^testbudget: FAIL'
		echo '```'
	} >"$out/perf.md"
	if [ -s "$reg" ]; then status "$out" perf 1; else status "$out" perf 0; fi
}

sims() {
	local out=${1:?OUT} why
	shift
	mkdir -p "$out/sims"
	if ! why=$(lane_ready) || ! why=$(docker_ready); then
		echo "sims: skipped: $why" | tee "$out/sims/skipped"
		status "$out" sims 0
		return
	fi
	local names=("$@")
	if [ ${#names[@]} -eq 0 ]; then
		mapfile -t all < <(ls ux/sims/*.md | grep -v README | sed 's|ux/sims/||; s|\.md$||' | sort)
		local d=$((10#$(date -u +%j)))
		names=("${all[$((2 * d % ${#all[@]}))]}" "${all[$(((2 * d + 1) % ${#all[@]}))]}")
	fi
	local rc=0 n
	for n in "${names[@]}"; do
		[[ $n =~ ^[a-z0-9-]+$ ]] || { echo "sims: not a sim name: $n"; rc=1; continue; }
		echo "sims: $n on $LANE at $LANE_URL"
		UX_MODEL_URL=$LANE_URL UX_MODEL=$LANE UX_MODEL_KEY=$LANE_KEY UX_TRIAL_OUT="$out/sims" \
			UX_SIM_CENTS_PER_MTOK_IN=0 UX_SIM_CENTS_PER_MTOK_OUT=0 UX_SIM_MAX_TOKENS=${UX_SIM_MAX_TOKENS:-3000000} \
			bin/oom-pick-me -- bin/ux-desk sim "$n" --runs "${SIM_RUNS:-1}" || rc=1
	done
	status "$out" sims $rc
}

walk() {
	local out=${1:?OUT} name=${2:?walk name} why rc=0
	mkdir -p "$out/walks"
	[[ $name =~ ^[a-z0-9-]+$ ]] && [ -f "ux/walks/$name.json" ] || { echo "walk: no ux/walks/$name.json"; status "$out" walk 1; return; }
	local runner=bin/ux
	if [ "$(jq -r '.kind // ""' "ux/walks/$name.json")" = desk ]; then
		runner=bin/ux-desk
		why=$(docker_ready) || { echo "walk: skipped: $why" | tee "$out/walks/skipped"; status "$out" walk 0; return; }
	fi
	UX_DESK_OUT="$out/walks" bin/oom-pick-me -- "$runner" "$name" || rc=1
	# bin/ux writes under tmp/: its run directories move in with the rest.
	[ "$runner" = bin/ux ] && for d in tmp/ux-run-"$name"-*; do [ -d "$d" ] && mv "$d" "$out/walks/"; done
	if [ $rc = 0 ]; then
		if why=$(lane_ready); then
			bin/ux-round --url "$LANE_URL" --model "$LANE" --key "$LANE_KEY" "$out"/walks/ux-run-*"$name"-* || rc=1
		else
			echo "walk: the personas skipped: $why" | tee "$out/walks/skipped"
		fi
	fi
	status "$out" walk $rc
}

e2e() {
	local out=${1:?OUT} rc=0
	command -v google-chrome >/dev/null || command -v chromium >/dev/null || [ -n "${CHROME:-}" ] ||
		{ echo "e2e: skipped: no Chrome (CHROME=…)" | tee "$out/e2e-skipped"; status "$out" e2e 0; return; }
	make e2e-systems E2E_SYSTEMS="$out/e2e" || rc=1
	status "$out" e2e $rc
}

# failed_tests OUT: from the go test logs, one line per failed test (a
# subtest when it failed, not its parent too) with its first failure line
# (t.Error's or t.Fatal's: test2json's OutputType "error"; else the first
# file.go:N: line or panic), and one per package that failed with no
# failed test (a build failure, a timeout) with its first such line.
failed_tests() {
	cat "$1"/gotest/*.json 2>/dev/null | jq -R -n -r '
		reduce (inputs | fromjson? | select(type == "object")) as $e ({t: {}, p: {}};
			($e.Package // "" | sub("^github.com/iodesystems/dun/"; "")) as $pkg |
			($e.Output // "" | rtrimstr("\n")) as $o |
			if $e.Test then ($pkg + " " + $e.Test) as $k |
				if $e.Action == "fail" then .t[$k].s = ($e.Elapsed // 0)
				elif $e.Action == "output" and $e.OutputType == "error" and .t[$k].err == null then .t[$k].err = ($o | sub("^\\s+"; ""))
				elif $e.Action == "output" and .t[$k].line == null and ($o | test("^\\s+\\S+\\.go:[0-9]+: |^panic: ")) then .t[$k].line = ($o | sub("^\\s+"; ""))
				else . end
			elif $pkg == "" then .
			elif $e.Action == "fail" then .p[$pkg].fail = true
			elif $e.Action == "output" and .p[$pkg].line == null and ($o | test("^panic: |\\.go:[0-9]+:[0-9]+: |\\[setup failed\\]|^FAIL\\s.*\\[build failed\\]")) then .p[$pkg].line = $o
			else . end)
		| (.t | with_entries(select(.value.s != null))) as $f
		| ($f | keys) as $ks
		| ($ks[] | . as $k | select(any($ks[]; startswith($k + "/")) | not)
			| "\($k) (\($f[$k].s) s): \($f[$k].err // $f[$k].line // "no failure line: read its log")"),
		  (.p | to_entries[] | select(.value.fail) | .key as $pkg | select(any($ks[]; startswith($pkg + " ")) | not)
			| "\($pkg): \(.value.line // "failed with no failed test: read its log")")'
}

report() {
	local out=${1:?OUT} url=${2:-} bad=() f failed
	for f in "$out"/status/*; do
		[ -e "$f" ] || continue
		[ "$(cat "$f")" = 0 ] || bad+=("$(basename "$f")")
	done
	{
		echo "# Nightly, $(git rev-parse --short HEAD) on $(git rev-parse --abbrev-ref HEAD), $(date -u +%F)"
		echo
		[ -z "$url" ] || echo "Run: $url"
		echo
		echo "Steps: $(for f in "$out"/status/*; do [ -e "$f" ] && printf '%s %s; ' "$(basename "$f")" "$([ "$(cat "$f")" = 0 ] && echo ok || echo FAILED)"; done)"
		echo
		failed=$(failed_tests "$out")
		if [ -n "$failed" ]; then echo "## Failed tests"; echo; sed 's/^/- /' <<<"$failed"; echo; fi
		if [ -s "$out/regressions.txt" ]; then echo "## Regressions"; echo; sed 's/^/- /' "$out/regressions.txt"; echo; fi
		[ ! -s "$out/perf.md" ] || { cat "$out/perf.md"; echo; }
		if [ -s "$out/cover.md" ]; then echo "## Coverage"; echo; grep '\*\*total' "$out/cover.md"; echo; echo "Per package: cover.md in the run's artifact."; echo; fi
		for f in "$out"/sims/skipped "$out"/walks/skipped "$out"/e2e-skipped; do [ -s "$f" ] && cat "$f"; done
		for f in "$out"/sims/sim-*/summary.md; do [ -s "$f" ] && { echo "## $(basename "$(dirname "$f")")"; echo; cat "$f"; echo; }; done
	} >"$out/summary.md"
	rm -f "$out/issue.md"
	if [ ${#bad[@]} -gt 0 ]; then
		{
			echo "nightly $(date -u +%F): ${bad[*]} failed on $(git rev-parse --abbrev-ref HEAD) $(git rev-parse --short HEAD)"
			echo
			cat "$out/summary.md"
		} >"$out/issue.md"
		return 1
	fi
}

# file RUN_ID: the run's issue, filed with aw4 (from its repo; AW4_BY
# names who files: the one running this). CI has no aw4 (its home is a
# person's): the run leaves issue.md in its artifact, and this files it.
file() {
	local id=${1:?RUN_ID} d by=${AW4_BY:?AW4_BY: who files}
	d=$(mktemp -d)
	gh run download "$id" -n nightly -D "$d" || return 1
	[ -s "$d/issue.md" ] || { echo "run $id left no issue.md: nothing to file"; return 0; }
	local title body
	title=$(head -n1 "$d/issue.md")
	body=$(tail -n +3 "$d/issue.md")
	(cd "${AW4_DIR:-$HOME/local/src/iodesystems/aw4}" && aw4 issue ask "$title" --body "$body" --project dun --by "$by")
}

case "$cmd" in
suite | cover | startup | perf | sims | walk | e2e | report | file) "$cmd" "$@" ;;
*) echo "tools/nightly.sh: unknown step $cmd" >&2; exit 2 ;;
esac
