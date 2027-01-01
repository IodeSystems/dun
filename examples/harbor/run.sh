#!/usr/bin/env bash
# Run dun on Terminal-Bench tasks one at a time, stopping once the spend measured
# from dun's usage events passes $BUDGET, or at the first clear harness error.
#
#   HARBOR=<venv>/bin/harbor TASKS=<terminal-bench-2-1>/tasks ./run.sh task1 task2 ...
#
#   TASKS=<tasks> ./run.sh task-path <task>
#
#   HARBOR=<venv>/bin/harbor TASKS=<tasks> ./run.sh preflight
#
# preflight checks the env in one command — the harbor binary and its version,
# the docker daemon, ~/.dun/config.json (url and key), and the TASKS dir — and
# exits 0 only if every check passes. A failed check is printed by name. It
# is the sweep-dispatch gate's proof (docs/decisions.md "The harbor sweep is
# gated on a proven env"), run before a sweep subtask is dispatched.
#
# HARBOR_TASK_CACHE (converted task.yaml trees; default
# $HOME/.cache/dun/harbor-tasks, keyed on source path, content, converter
# and TB_BUILD, never shared /tmp),
# DUN_URL / DUN_LLM_KEY / DUN_MODEL (default: ~/.dun/config.json's url and key),
# DUN_EFFORT (low), DUN_PRICE_IN/CACHED/OUT (USD per 1M tokens), BUDGET (0.80),
# ATTEMPTS (1, harbor -k), CONCURRENCY (unset: one task per harbor job, one at a
# time; N: every task in one job, N trials at once, harbor -n; the budget is then
# checked only before it), OUT (a jobs dir to add to; default a new one),
# DUN_HARBOR_BIN (the binaries to upload; default ./bin), HARBOR_ARGS (more harbor
# run flags, e.g. "--agent-timeout-multiplier 3" for a slower model),
# DUN_MEMORY (0: memory off; set 1 for a run that wants it), DUN_CODE_SEARCH (0: dund's
# code and docs search off; set 1 to turn it on), DUN_USER_RULES (0: the home
# directory's AGENTS.md / CLAUDE.md / .claude/CLAUDE.md not read; set 1 to read them),
# DUN_FORMAT_PROMPT (0: the answer-formatting prompt off; set 1 to add it),
# AGENT (dun; pi: harbor's pi on the same DUN_URL / key / model / effort, its
# context knobs from PI_* as pi_agent.py documents; oracle: the task's reference
# solution, no model, to prove a task builds and its tests pass when solved).
#
# A clear error stops the run (exit 2): a trial exception other than an agent
# timeout or a dun error, or dun ending before its first model request. Those
# are the harness's failures, not the model's, and every trial after one would
# be noise. RewardFileNotFoundError is a harness failure (broken shim), not a
# model outcome. dun's exit status (cmd/dun/headless_exit.go) reaches harbor
# through the adapter, which passes any nonzero status on (harbor records
# NonZeroAgentExitCodeError) and appends "dun exit N" to agent/dun.stderr:
#   0  finished, its own --timeout cut included: scored, the model's outcome.
#   3  the model endpoint failed (mid-run too): stops the run.
#   1  dun itself broke (a 400 for a request dun built, an unexpected error):
#      the trial fails as a dun error and the run goes on; each is printed as
#      it happens, and the end of the run lists them all (Carl 2026-12-07).
set -euo pipefail
cd "$(dirname "$0")"

# preflight checks the env in one command and exits 0 only if every check
# passes: the harbor binary and its version (it must answer `harbor --version`),
# the docker daemon (the trial's environment type is docker), ~/.dun/config.json
# (url and key present), and the TASKS dir (usable: at least one task dir with
# a task.toml, or a task.yaml that convert_task_yaml.py can convert). Each
# failed check is printed by name. This is the sweep-dispatch gate's proof
# (docs/decisions.md "The harbor sweep is gated on a proven env").
preflight() {
	local fails=0

	# harbor: binary exists, is executable, and reports a version.
	local harbor="${HARBOR:-}"
	if [ -n "$harbor" ] && [ -x "$harbor" ]; then
		local ver
		if ver=$("$harbor" --version 2>&1); then
			echo "ok: harbor $harbor ($ver)"
		else
			echo "FAIL harbor: $harbor is executable but --version failed: $ver"
			fails=$((fails+1))
		fi
	else
		echo "FAIL harbor: ${harbor:-<unset>} is not an executable file"
		fails=$((fails+1))
	fi

	# docker: the daemon is reachable.
	if docker info >/dev/null 2>&1; then
		echo "ok: docker daemon reachable"
	else
		echo "FAIL docker: daemon not reachable (docker info failed)"
		fails=$((fails+1))
	fi

	# config: ~/.dun/config.json has a url and a key.
	if python3 -c 'import json,sys; c=json.load(open(sys.argv[1])); assert c.get("url") and c.get("key")' \
		"$HOME/.dun/config.json" 2>/dev/null; then
		echo "ok: ~/.dun/config.json has url and key"
	else
		echo "FAIL config: ~/.dun/config.json missing, unreadable, or has no url/key"
		fails=$((fails+1))
	fi

	# tasks: dir exists and holds at least one usable task (task.toml, or a
	# task.yaml that convert_task_yaml.py converts).
	local tasks="${TASKS:-}"
	if [ -n "$tasks" ] && [ -d "$tasks" ]; then
		local usable=0 d
		for d in "$tasks"/*/; do
			[ -f "${d}task.toml" ] && { usable=1; break; }
		done
		if [ "$usable" -eq 0 ]; then
			for d in "$tasks"/*/; do
				if [ -f "${d}task.yaml" ] && \
					python3 "$(dirname "$0")/convert_task_yaml.py" "${d}task.yaml" /dev/null 2>/dev/null; then
					usable=1; break
				fi
			done
		fi
		if [ "$usable" -eq 1 ]; then
			echo "ok: TASKS $tasks has a usable task"
		else
			echo "FAIL tasks: $tasks has no usable task (task.toml, or a convertible task.yaml)"
			fails=$((fails+1))
		fi
	else
		echo "FAIL tasks: ${tasks:-<unset>} is not a directory"
		fails=$((fails+1))
	fi

	if [ "$fails" -gt 0 ]; then
		echo "preflight: $fails check(s) failed"
		return 1
	fi
	echo "preflight: all checks passed"
}

# task_cache_key prints the sha256 cache key for source dir $1, converter
# $2 and TB_BUILD flag $3: the canonicalised absolute source path, every
# entry under $1 in sorted relative-path order (path, type, executable
# bit, and file bytes or symlink target, symlinks not followed), the
# converter bytes, and the flag. Python 3 stdlib only.
task_cache_key() {
	python3 - "$1" "$2" "$3" <<'PY'
import hashlib
import os
import stat
import sys

src, converter, build = sys.argv[1], sys.argv[2], sys.argv[3]
h = hashlib.sha256()

def upd(data):
    h.update(len(data).to_bytes(8, "big"))
    h.update(data)

def upds(text):
    upd(text.encode())

upds(os.path.realpath(src))

entries = []
for root, dirs, files in os.walk(src, topdown=True, followlinks=False):
    for name in dirs + files:
        entries.append(os.path.relpath(os.path.join(root, name), src))
for rel in sorted(entries):
    full = os.path.join(src, rel)
    upds(rel)
    st = os.lstat(full)
    if stat.S_ISLNK(st.st_mode):
        upds("symlink")
        upd(os.fsencode(os.readlink(full)))
    elif stat.S_ISDIR(st.st_mode):
        upds("dir")
    elif stat.S_ISREG(st.st_mode):
        upds("file")
        upds("1" if st.st_mode & 0o111 else "0")
        with open(full, "rb") as f:
            while chunk := f.read(65536):
                upd(chunk)
    else:
        upds("other")

with open(converter, "rb") as f:
    while chunk := f.read(65536):
        upd(chunk)
upds(build)
print(h.hexdigest())
PY
}

# task_path resolves task $1 to a dir that has a task.toml. Harbor 0.26.0
# requires task.toml; TB2.1's original-tasks use task.yaml. If the task dir
# has no task.toml but has a task.yaml, convert it into a per-user cache
# dir under ${HARBOR_TASK_CACHE:-$HOME/.cache/dun/harbor-tasks} keyed on
# the source (path, content, converter, TB_BUILD), leaf named
# harbor-tasks-$task (compare.py strips that prefix from trial dir names),
# and return that path. Same source gives the same path, so a job resume
# finds its converted tree; any edit to the source gives a new key. The
# copy is built in a sibling temp dir and moved into place, so a partial
# tree is never handed to harbor. task.toml is regenerated on every call.
# Prints the path to stdout.
task_path() {
	local task="$1" src="$TASKS/$1"
	if [ -f "$src/task.toml" ]; then
		echo "$src"
		return
	fi
	if [ -f "$src/task.yaml" ]; then
		# Build the task's own Dockerfile when its TB2.0 image is not published.
		local build=0
		docker manifest inspect "alexgshaw/$task:20251031" >/dev/null 2>&1 || build=1
		local converter="$(dirname "$0")/convert_task_yaml.py"
		local key dest
		key=$(task_cache_key "$src" "$converter" "$build") || return 1
		local root="${HARBOR_TASK_CACHE:-$HOME/.cache/dun/harbor-tasks}"
		dest="$root/$key/harbor-tasks-$task"
		if [ -d "$dest" ]; then
			TB_BUILD=$build python3 "$converter" "$src" "$dest/task.toml" || return 1
			echo "$dest"
			return
		fi
		mkdir -p "$root/$key" || return 1
		local staging="$root/$key/.harbor-tasks-$task.tmp.$$"
		rm -rf "$staging"
		if ! cp -a "$src" "$staging" || ! TB_BUILD=$build python3 "$converter" "$src" "$staging/task.toml"; then
			rm -rf "$staging"
			return 1
		fi
		if [ -e "$dest" ] || ! mv "$staging" "$dest"; then
			rm -rf "$staging"
			return 1
		fi
		echo "$dest"
		return
	fi
	echo "no task.toml or task.yaml in $src" >&2
	return 1
}

if [ "${1:-}" = "task-path" ]; then
	: "${TASKS:?path to the tasks directory}"
	if [ -z "${2:-}" ]; then
		echo "usage: task-path <task>" >&2
		exit 1
	fi
	if task_path "$2"; then
		exit 0
	else
		exit 1
	fi
fi

if [ "${1:-}" = "preflight" ]; then
	preflight
	exit $?
fi

: "${HARBOR:?path to the harbor CLI}" "${TASKS:?path to the tasks directory}"
cfg=~/.dun/config.json
export DUN_URL=${DUN_URL:-$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["url"])' "$cfg")}
export DUN_LLM_KEY=${DUN_LLM_KEY:-$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["key"])' "$cfg")}
export DUN_MODEL=${DUN_MODEL:-fireworks-glm-5p3-flash} DUN_EFFORT=${DUN_EFFORT:-low}
export DUN_PRICE_IN=${DUN_PRICE_IN:-0.15} DUN_PRICE_CACHED=${DUN_PRICE_CACHED:-0.03} DUN_PRICE_OUT=${DUN_PRICE_OUT:-0.5}
export PYTHONPATH=$PWD
# AGENT=pi runs harbor's pi (pi_agent.py) instead of dun, on the same endpoint.
[ "${AGENT:-dun}" = pi ] && export OPENAI_API_KEY=$DUN_LLM_KEY
BUDGET=${BUDGET:-0.80}
ATTEMPTS=${ATTEMPTS:-1}
out=${OUT:-jobs/$(date +%Y%m%d-%H%M%S)-$DUN_MODEL-$DUN_EFFORT}

# The endpoint answers, takes the key and serves the model, before any trial:
# trials against a dead or refusing endpoint score 0.0 like a model's failure
# (2026-12-04: an n=16 arm ran 17 trials into an unreachable server).
models=$(curl -sS -m 10 -H "Authorization: Bearer $DUN_LLM_KEY" "${DUN_URL%/}/models" 2>&1) || {
	echo "abort: ${DUN_URL%/}/models unreachable: $models"
	exit 2
}
python3 -c '
import json, sys
try:
    ids = [m.get("id") for m in json.loads(sys.argv[1]).get("data", [])]
except Exception:
    sys.exit("abort: /models did not answer a model list (wrong URL or key?): " + sys.argv[1][:200])
if sys.argv[2] not in ids:
    sys.exit("abort: model %s not served; served: %s" % (sys.argv[2], ", ".join(map(str, ids))))
' "$models" "$DUN_MODEL" || exit 2
# ...and answers a request with this key: /models alone passes while the
# backend behind a proxy is down, or a key may list a model it cannot call or
# have its budget spent (Carl 2026-12-07: a bad key "should not happen"
# mid-run). One token; the key is sent, never printed.
pf=$(mktemp)
chat=$(curl -sS -m 300 -o /dev/stderr -w '%{http_code}' -H "Authorization: Bearer $DUN_LLM_KEY" \
	-H 'Content-Type: application/json' "${DUN_URL%/}/chat/completions" \
	-d "{\"model\":\"$DUN_MODEL\",\"max_tokens\":1,\"messages\":[{\"role\":\"user\",\"content\":\"ok\"}]}" 2>"$pf") || true
if [ "$chat" != 200 ]; then
	echo "abort: a one-token request to $DUN_MODEL answered ${chat:-nothing}: $(head -c 300 "$pf")"
	rm -f "$pf"
	exit 2
fi
rm -f "$pf"
mkdir -p "$out"

spent() {
	python3 - "$out" <<'EOF'
import json, pathlib, sys
print(sum((json.loads(p.read_text()).get("agent_result") or {}).get("cost_usd") or 0
          for p in pathlib.Path(sys.argv[1]).glob("*/*__*/result.json")))
EOF
}

# clear_error prints why the trials of job $1 stop the run, if any; dun_errors
# lists every dun-error trial so far. trials.py says which is which: a trial
# harbor's agent timeout or dun's own --timeout ended is the model's outcome; a
# dun exit 1 (dun itself broke) fails its trial as a dun error and the run goes
# on; a dun exit 3 (the model endpoint failed), any other exception
# (RewardFileNotFoundError: a broken test shim) or dun ending before its first
# model request stops it.
clear_error() {
	python3 trials.py check "$out/$1" "${AGENT:-dun}"
}
dun_errors() {
	[ "${AGENT:-dun}" = dun ] || return 0
	local rows
	rows=$(python3 trials.py dun-errors "$out")
	[ -n "$rows" ] || return 0
	echo "dun errors ($(grep -c . <<<"$rows") trials, failed, not scored as the model's):"
	sed 's/^/  /' <<<"$rows"
}

# jobconfig writes a JobConfig YAML for task $1 to $2.
# The dun agent reads its URL and key from DUN_URL / DUN_LLM_KEY env vars
# (exported above), not from the harbor AgentConfig's base_url field.
# jobconfig DEST TASK...: a harbor JobConfig running each TASK with dun.
jobconfig() {
	local dest="$1" task taskdir
	shift
	echo "tasks:" > "$dest"
	for task in "$@"; do
		taskdir=$(task_path "$task") || exit 1
		echo "  - path: \"$taskdir\"" >> "$dest"
	done
	cat >> "$dest" <<EOF
environment:
  type: docker
agents:
EOF
	if [ "${AGENT:-dun}" = oracle ]; then
		# The task's reference solution (solution/solve.sh): no model.
		echo "  - name: oracle" >> "$dest"
	elif [ "${AGENT:-dun}" = pi ]; then
		# Harbor's pi (pi_agent.py) on the same endpoint, key and effort as dun:
		# an OpenAI-completions custom endpoint, the key read from OPENAI_API_KEY.
		cat >> "$dest" <<EOF
  - import_path: "pi_agent:Pi"
    model_name: "openai/$DUN_MODEL"
    base_url: "$DUN_URL"
    model_api_key_name: OPENAI_API_KEY
    kwargs:
      model_api: openai-completions
      reasoning_effort: $DUN_EFFORT
EOF
	else
		cat >> "$dest" <<EOF
  - import_path: "dun_agent:Dun"
    model_name: "$DUN_MODEL"
EOF
	fi
}

if [ -n "${CONCURRENCY:-}" ]; then
	job=${JOB_NAME:-all-n$CONCURRENCY}
	echo "== $* (CONCURRENCY=$CONCURRENCY, spent so far \$$(spent))"
	cfgfile=$(mktemp /tmp/harbor-jobconfig-XXXXXX.yaml)
	jobconfig "$cfgfile" "$@"
	if ! "$HARBOR" run --config "$cfgfile" \
		-o "$out" -k "$ATTEMPTS" -n "$CONCURRENCY" \
		--job-name "$job" ${HARBOR_ARGS:-} 2>&1 | tee "$out/harbor-$job.log"; then
		echo "abort: harbor run failed; see $out/harbor-$job.log"
		rm -f "$cfgfile"
		exit 2
	fi
	grep -E "Mean|Exceptions|│ +[0-9]" "$out/harbor-$job.log" || true
	rm -f "$cfgfile"
	if why=$(clear_error "$job") && [ -n "$why" ]; then
		dun_errors
		echo "abort: $why"
		exit 2
	fi
	dun_errors
	echo "spent \$$(spent) -> $out"
	exit 0
fi

for t in "$@"; do
	s=$(spent)
	if python3 -c "import sys; sys.exit(float('$s') < float('$BUDGET'))"; then
		echo "stop: spent \$$s >= \$$BUDGET before $t"
		break
	fi
	echo "== $t (spent so far \$$s)"
	cfgfile=$(mktemp /tmp/harbor-jobconfig-XXXXXX.yaml)
	jobconfig "$cfgfile" "$t"
	# No grep filter: harbor's real exit code must reach set -e, and a crash
	# traceback must not be hidden. The summary lines are shown for convenience.
	if ! "$HARBOR" run --config "$cfgfile" \
		-o "$out" -k "$ATTEMPTS" -n 1 \
		--job-name "$t" ${HARBOR_ARGS:-} 2>&1 | tee "$out/harbor-$t.log"; then
		echo "abort: harbor run for $t failed; see $out/harbor-$t.log"
		rm -f "$cfgfile"
		exit 2
	fi
	grep -E "Mean|Exceptions|│ +[0-9]" "$out/harbor-$t.log" || true
	rm -f "$cfgfile"
	if why=$(clear_error "$t") && [ -n "$why" ]; then
		dun_errors
		echo "abort: $why"
		exit 2
	fi
	[ "${AGENT:-dun}" != dun ] || python3 trials.py dun-errors "$out" | grep "^$t/" | sed 's/^/dun error: /' || true
done
dun_errors
echo "spent \$$(spent) -> $out"
