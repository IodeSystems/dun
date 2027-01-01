# Test plan: st_1mb91mjdy6esnh4c6n6reb

Host systemd probe: --user --scope with and without --unit, cgroup v2 path shape, stdio/env/exit-code preservation, wrapper-vs-inner pid and pgid (ownGroup/killGroup), double-forked grandchild cgroup survival, grandchild holding stderr, man page for --scope/--unit/--wait.

```sh produces=probe.log inputs=internal/dund/enginelink.go,internal/dund/engine.go
set -u
OUT=${OUT:-.testplan-out}; mkdir -p "$OUT"
{
echo "=== host ==="; uname -a; id; echo "systemd:"; systemd --version 2>&1 | head -5; echo "systemd-run:"; systemd-run --version 2>&1 | head -3; echo "XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-unset} INVOCATION_ID=${INVOCATION_ID:-unset}"; echo "-- /proc/self/cgroup"; cat /proc/self/cgroup; echo "-- /proc/self/ns/mnt"; readlink /proc/self/ns/mnt || true
echo "=== probe plain --scope -- true ==="; systemd-run --user --scope -q --collect -- true; echo "exit=$?"
echo "=== probe --expand-environment=no ==="; systemd-run --user --scope -q --collect --expand-environment=no -- true 2>&1; echo "exit=$?"
echo "=== auto unit: inner cgroup, env, exit code ==="; MARKER=probe123 systemd-run --user --scope -q --collect --expand-environment=no -- sh -c 'echo inner_pid=$$ inner_ppid=$PPID inner_pgid=$(ps -o pgid= -p $$ 2>/dev/null | tr -d " "); echo MARKER=$MARKER; echo stdin=$(cat); cat /proc/self/cgroup; exit 7'; echo "exit=$?"
echo "=== named --unit: cgroup shape + stdin/stdout/stderr/env + pgid ==="
printf 'hello-stdin\n' | MARKER=named42 systemd-run --user --scope -q --collect --expand-environment=no --unit=dun-engine-99999-abc123.scope -- sh -c 'echo inner_pid=$$ inner_pgid=$(ps -o pgid= -p $$ 2>/dev/null | tr -d " "); echo MARKER=$MARKER HOME=$HOME; echo got=$(cat); echo err-line >&2; cat /proc/self/cgroup; exit 3' 2>"$OUT/named.stderr"; echo "exit=$?"; echo "-- stderr file:"; cat "$OUT/named.stderr"
echo "=== wrapper pid vs inner pid (background) ==="
( systemd-run --user --scope -q --collect --expand-environment=no --unit=dun-engine-88888-bg.scope -- sh -c 'echo inner_pid=$$ inner_pgid=$(ps -o pgid= -p $$ 2>/dev/null | tr -d " ")' >"$OUT/bg.out" 2>&1 & echo wrapper_pid=$!; wait $!; echo wait_exit=$?; echo "-- bg.out:"; cat "$OUT/bg.out" )
echo "=== double-fork: grandchild cgroup after inner exits ==="
rm -f "$OUT/grandchild.cgroup"
systemd-run --user --scope -q --collect --expand-environment=no --unit=dun-engine-77777-df.scope -- sh -c '( sleep 1; cat /proc/self/cgroup > "'"$OUT"'/grandchild.cgroup"; echo "grandchild pid=$$" >> "'"$OUT"'/grandchild.cgroup" ) & exit 0'; echo "inner_exit=$?"; sleep 2; echo "-- grandchild.cgroup:"; cat "$OUT/grandchild.cgroup" 2>&1 || echo MISSING
echo "=== grandchild holding stderr after inner exits ==="
timeout 5 systemd-run --user --scope -q --collect --expand-environment=no --unit=dun-engine-66666-hold.scope -- sh -c 'sleep 2 >&2 & echo main-done; exit 0' >"$OUT/hold.out" 2>"$OUT/hold.err"; echo "exit=$? (124=timeout)"; cat "$OUT/hold.out"; echo "-- hold.err:"; cat "$OUT/hold.err"
echo "=== man systemd-run --scope/--unit/--wait ==="; (man systemd-run 2>/dev/null | col -b 2>/dev/null | grep -iE -A3 -B1 -- '--scope|--unit=|--wait|--collect|--expand-environment' | head -80) || echo "no man page"
} | tee "$OUT/probe.log"
set -e
grep -q 'dun-engine-99999-abc123.scope' "$OUT/probe.log"
grep -q 'MARKER=named42' "$OUT/probe.log"
grep -q 'got=hello-stdin' "$OUT/probe.log"
grep -q 'dun-engine-77777-df.scope' "$OUT/grandchild.cgroup"
```

Same probe with XDG_RUNTIME_DIR/DBUS_SESSION_BUS_ADDRESS set to /run/user/<uid>/bus: named --unit cgroup shape, stdio/env/exit, wrapper vs inner pid/pgid, double-fork survival, stderr-holding grandchild, --unit without --scope, unit reuse after --collect exit.

```sh produces=probe2.log inputs=internal/dund/enginelink.go,internal/dund/engine.go
set -u
OUT=${OUT:-.testplan-out}; mkdir -p "$OUT"
export XDG_RUNTIME_DIR="/run/user/$(id -u)"
export DBUS_SESSION_BUS_ADDRESS="unix:path=$XDG_RUNTIME_DIR/bus"
{
echo "XDG_RUNTIME_DIR=$XDG_RUNTIME_DIR bus_exists=$(test -S $XDG_RUNTIME_DIR/bus && echo yes || echo no)"
echo "=== probe --scope -- true ==="; systemd-run --user --scope -q --collect -- true; echo "exit=$?"
echo "=== probe --expand-environment=no ==="; systemd-run --user --scope -q --collect --expand-environment=no -- true 2>&1; echo "exit=$?"
echo "=== auto unit ==="; MARKER=probe123 systemd-run --user --scope -q --collect --expand-environment=no -- sh -c 'echo inner_pid=$$ inner_ppid=$PPID inner_pgid=$(ps -o pgid= -p $$ 2>/dev/null | tr -d " "); echo MARKER=$MARKER; echo stdin=$(cat); cat /proc/self/cgroup; exit 7'; echo "exit=$?"
echo "=== named --unit ==="
printf 'hello-stdin\n' | MARKER=named42 systemd-run --user --scope -q --collect --expand-environment=no --unit=dun-engine-99999-abc123.scope -- sh -c 'echo inner_pid=$$ inner_pgid=$(ps -o pgid= -p $$ 2>/dev/null | tr -d " "); echo MARKER=$MARKER HOME=$HOME; echo got=$(cat); echo err-line >&2; cat /proc/self/cgroup; exit 3' 2>"$OUT/named2.stderr"; echo "exit=$?"; echo "-- stderr:"; cat "$OUT/named2.stderr"
echo "=== wrapper vs inner pid ==="
( systemd-run --user --scope -q --collect --expand-environment=no --unit=dun-engine-88888-bg.scope -- sh -c 'echo inner_pid=$$ inner_pgid=$(ps -o pgid= -p $$ 2>/dev/null | tr -d " ")' >"$OUT/bg2.out" 2>&1 & echo wrapper_pid=$!; wait $!; echo wait_exit=$?; echo "-- bg2.out:"; cat "$OUT/bg2.out" )
echo "=== double-fork grandchild ==="
rm -f "$OUT/grandchild2.cgroup"
systemd-run --user --scope -q --collect --expand-environment=no --unit=dun-engine-77777-df.scope -- sh -c '( sleep 1; cat /proc/self/cgroup > "'"$OUT"'/grandchild2.cgroup"; echo "grandchild pid=$$" >> "'"$OUT"'/grandchild2.cgroup" ) & exit 0'; echo "inner_exit=$?"; sleep 2; echo "-- grandchild2.cgroup:"; cat "$OUT/grandchild2.cgroup" 2>&1 || echo MISSING
echo "=== grandchild holding stderr ==="
timeout 5 systemd-run --user --scope -q --collect --expand-environment=no --unit=dun-engine-66666-hold.scope -- sh -c 'sleep 2 >&2 & echo main-done; exit 0' >"$OUT/hold2.out" 2>"$OUT/hold2.err"; echo "exit=$? (124=timeout)"; cat "$OUT/hold2.out"; echo "-- hold2.err:"; cat "$OUT/hold2.err"
echo "=== --unit without --scope (should refuse?) ==="; systemd-run --user -q --collect --unit=dun-engine-55555-x.scope -- true 2>&1; echo "exit=$?"
echo "=== unit name reuse after exit with --collect ==="; systemd-run --user --scope -q --collect --expand-environment=no --unit=dun-engine-99999-abc123.scope -- true; echo "exit=$? (0 means reusable)"
} | tee "$OUT/probe2.log"
set -e
grep -q 'dun-engine-99999-abc123.scope' "$OUT/probe2.log"
grep -q 'MARKER=named42' "$OUT/probe2.log"
grep -q 'got=hello-stdin' "$OUT/probe2.log"
grep -q 'dun-engine-77777-df.scope' "$OUT/grandchild2.cgroup"
```

Why no live --user --scope on this host (no user bus), man systemd-run text for --scope/--unit/--wait/--collect, and /proc/<pid>/cgroup readability after PR_SET_DUMPABLE 0 (engine non-dumpable) vs environ.

```sh produces=probe3.log inputs=cmd/dun/nodump_linux.go,internal/dund/insession.go
set -u
OUT=${OUT:-.testplan-out}; mkdir -p "$OUT"
{
echo "=== /run/user, systemctl --user ==="; ls -la /run/user/ 2>&1; ls -la /run/user/$(id -u)/ 2>&1 | head -20; systemctl --user is-system-running 2>&1 | head -3; echo "systemctl exit=$?"
echo "=== /proc permissions for self ==="; ls -l /proc/self/cgroup /proc/self/environ /proc/self/ns/mnt /proc/self/stat 2>&1
echo "=== non-dumpable: cgroup still readable by owner, environ not ==="
python3 -c '
import ctypes, os, sys
libc = ctypes.CDLL("libc.so.6", use_errno=True)
PR_SET_DUMPABLE = 4
r = libc.prctl(PR_SET_DUMPABLE, 0, 0, 0, 0)
print("prctl rc", r)
print("pid", os.getpid())
try:
    print("cgroup:", open("/proc/self/cgroup").read().strip())
except Exception as e:
    print("cgroup unreadable:", e)
try:
    d = open("/proc/self/environ","rb").read(); print("environ bytes", len(d))
except Exception as e:
    print("environ unreadable:", type(e).__name__, e)
' 2>&1 || echo "python3 nondumpable probe failed (exit $?)"
echo "=== man systemd-run: --scope ==="; man systemd-run 2>/dev/null | col -b 2>/dev/null | grep -n -A12 '^\s*--scope' | head -40
echo "=== man systemd-run: --unit ==="; man systemd-run 2>/dev/null | col -b 2>/dev/null | grep -n -A10 '^\s*--unit=' | head -30
echo "=== man systemd-run: --wait / --collect ==="; man systemd-run 2>/dev/null | col -b 2>/dev/null | grep -n -A6 '^\s*--wait\|^\s*--collect\|^\s*--expand-environment' | head -50
echo "=== man systemd-run: exec / synchronous scope ==="; man systemd-run 2>/dev/null | col -b 2>/dev/null | grep -n -i -B2 -A4 'synchronous\|exec.*in place\|will be executed by systemd' | head -60
} | tee "$OUT/probe3.log"
set -e
grep -q 'cgroup:' "$OUT/probe3.log"
grep -q 'environ unreadable' "$OUT/probe3.log"
grep -q -- '--scope' "$OUT/probe3.log"
```
