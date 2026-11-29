#!/usr/bin/env bash
# Proof for the preflight dispatch gate: run.sh preflight exits 0 when every
# check passes, and exits non-zero naming the check when it fails.
#
# The env is faked with a temp HOME, a stub docker on PATH, a stub harbor
# binary, and a minimal tasks dir, so the test needs no real docker daemon,
# harbor venv, or terminal-bench checkout.
set -u
cd "$(dirname "$0")"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# --- fake env ---------------------------------------------------------------
mkdir -p "$tmp/home/.dun" "$tmp/bin" "$tmp/tasks/some-task"
cat > "$tmp/home/.dun/config.json" <<EOF
{"url": "http://localhost:8422", "key": "test-key"}
EOF
printf 'task = "some-task"\n' > "$tmp/tasks/some-task/task.toml"

# stub docker: DUN_PREFLIGHT_DOCKER=ok (default) -> pass, =fail -> fail
cat > "$tmp/bin/docker" <<'EOF'
#!/usr/bin/env bash
[ "${DUN_PREFLIGHT_DOCKER:-ok}" = ok ] && exit 0 || exit 1
EOF
chmod +x "$tmp/bin/docker"

# stub harbor: prints a version when run with --version
cat > "$tmp/bin/harbor" <<'EOF'
#!/usr/bin/env bash
[ "$1" = --version ] && { echo "harbor 0.26.0-test"; exit 0; }
exit 0
EOF
chmod +x "$tmp/bin/harbor"

run() { # $1 = harbor binary path ("") means HARBOR unset
	( if [ -n "$1" ]; then export HARBOR="$1"; else unset HARBOR; fi
	  HOME="$tmp/home" TASKS="$tmp/tasks" PATH="$tmp/bin:$PATH" \
		  bash ./run.sh preflight )
}

fail=0

# 1. all checks pass -> exit 0, and the pass line is printed.
if out=$(run "$tmp/bin/harbor" 2>&1); then
	echo "ok: all-pass exits 0"
	case "$out" in
		*"preflight: all checks passed"*) : ;;
		*) echo "FAIL: pass output missing summary: $out"; fail=1 ;;
	esac
else
	echo "FAIL: all-pass did not exit 0: $out"; fail=1
fi

# 2. HARBOR unset -> non-zero, naming harbor.
if out=$(run "" 2>&1); then
	echo "FAIL: HARBOR unset should not exit 0: $out"; fail=1
else
	case "$out" in
		*"FAIL harbor"*) : ;;
		*) echo "FAIL: harbor failure not named: $out"; fail=1 ;;
	esac
fi

# 3. docker down -> non-zero, naming docker.
if out=$(DUN_PREFLIGHT_DOCKER=fail run "$tmp/bin/harbor" 2>&1); then
	echo "FAIL: docker down should not exit 0: $out"; fail=1
else
	case "$out" in
		*"FAIL docker"*) : ;;
		*) echo "FAIL: docker failure not named: $out"; fail=1 ;;
	esac
fi

# 4. tasks dir missing -> non-zero, naming tasks.
if out=$(HOME="$tmp/home" TASKS="$tmp/no-such-dir" PATH="$tmp/bin:$PATH" \
		HARBOR="$tmp/bin/harbor" bash ./run.sh preflight 2>&1); then
	echo "FAIL: missing TASKS should not exit 0: $out"; fail=1
else
	case "$out" in
		*"FAIL tasks"*) : ;;
		*) echo "FAIL: tasks failure not named: $out"; fail=1 ;;
	esac
fi

# 5. config missing -> non-zero, naming config.
if out=$(HOME="$tmp/empty-home" TASKS="$tmp/tasks" PATH="$tmp/bin:$PATH" \
		HARBOR="$tmp/bin/harbor" bash ./run.sh preflight 2>&1); then
	echo "FAIL: missing config should not exit 0: $out"; fail=1
else
	case "$out" in
		*"FAIL config"*) : ;;
		*) echo "FAIL: config failure not named: $out"; fail=1 ;;
	esac
fi

[ "$fail" -eq 0 ] || { echo "test_preflight: FAILED"; exit 1; }
echo "test_preflight: ok"
