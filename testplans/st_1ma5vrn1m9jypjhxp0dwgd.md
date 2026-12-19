# Test plan: st_1ma5vrn1m9jypjhxp0dwgd

Baseline: what `TestBridgesWatcher` costs with nothing else running, under `-race`, at `-cpu 1`, `2` and `8`. This sizes every later run and says whether the test is cheap enough to repeat hundreds of times.

```sh produces=out.log
set -eu
{
  echo "cwd: $(pwd)"
  echo "cpus: $(nproc)"
  uptime
  go version
  command -v python3 || echo "no python3"
  go test -race -count=1 -cpu 1,2,8 -run '^TestBridgesWatcher$' -v ./internal/acpgw/ 2>&1
} 2>&1 | tee "$OUT/out.log"
```

Repeat `TestBridgesWatcher` under `-race` at `-test.cpu=8`, N times, each run timestamped line by line. Two things come out: the spread of its wall time (how much headroom the 10 s read deadline has left on this box, load average included), and, for any run that fails, the timestamp of the last line before the timeout — the gateway logs "moving it to" immediately before it stops the old bridge and spawns the new one, so a timeout after that line is the move, and a timeout with no such line is the detection that precedes it.

```sh produces=out.log,runs.log
set -eu
N=${N:-30}
CPU=${CPU:-8}
w=$(mktemp -d)
trap 'rm -rf "$w"' EXIT
go test -c -race -o "$w/acpgw.test" ./internal/acpgw/
: > "$OUT/runs.log"
pass=0; fail=0
for i in $(seq 1 "$N"); do
  s=$(date +%s.%N)
  rc=0
  "$w/acpgw.test" -test.run '^TestBridgesWatcher$' -test.v -test.cpu="$CPU" -test.timeout=5m \
    2>&1 | awk -v t0="$s" '{ "date +%s.%N" | getline t; close("date +%s.%N"); printf "%8.3f %s\n", t-t0, $0; fflush() }' > "$w/run.log" || true
  rc=$(sed -n 's/.*\(PASS\|FAIL\)$/\1/p' "$w/run.log" | tail -1)
  e=$(date +%s.%N)
  el=$(awk -v a="$s" -v b="$e" 'BEGIN{printf "%.2f", b-a}')
  [ "$rc" = PASS ] && pass=$((pass+1)) || { fail=$((fail+1)); cp "$w/run.log" "$OUT/fail-$i.log"; }
  echo "$i $el $(cut -d' ' -f1 /proc/loadavg) $rc" >> "$OUT/runs.log"
done
{
  echo "N=$N -test.cpu=$CPU -race; pass=$pass fail=$fail; loadavg column is /proc/loadavg 1-min at run start"
  cat "$OUT/runs.log"
  awk 'NR>0{print $2}' "$OUT/runs.log" | sort -n | awk '{a[NR]=$1} END{printf "wall s: min=%.2f p50=%.2f max=%.2f\n", a[1], a[int((NR+1)/2)], a[NR]}'
  ls "$OUT"/fail-*.log 2>/dev/null || echo "no failing run"
} > "$OUT/out.log" 2>&1
cat "$OUT/out.log"
```

What one exec of the test binary as the fake dun costs, with and without `-race`, timed from the shell until the child has exited: the detection's probe and the new bridge are each one such exec. Read it as an upper bound on what the gateway pays — the probe kills its child as soon as it has answered, so the exit is not always paid; block 5 times the answer alone.

```sh produces=out.log
set -eu
w=$(mktemp -d); trap 'rm -rf "$w"' EXIT
go test -c -race -o "$w/race.test" ./internal/acpgw/
go test -c        -o "$w/plain.test" ./internal/acpgw/
INIT='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false},"clientInfo":{"name":"dun-acp","title":"dun-acp agent detection"}}}'
: > "$OUT/times.log"
timeit() { # timeit <label> <n> <cmd...>
  label=$1; n=$2; shift 2
  f="$w/$(echo "$label" | tr ':' '-').times"
  : > "$f"
  for i in $(seq 1 "$n"); do
    a=$(date +%s.%N)
    "$@" >/dev/null 2>&1 || true
    b=$(date +%s.%N)
    awk -v a="$a" -v b="$b" 'BEGIN{printf "%.3f\n", b-a}' >> "$f"
  done
  sort -n "$f" | awk -v l="$label" '{a[NR]=$1} END{n=NR; printf "%-26s n=%d min=%.3f p50=%.3f max=%.3f\n", l, n, a[1], a[int((n+1)/2)], a[n]}' | tee -a "$OUT/times.log"
}
for kind in race plain; do
  bin=$w/$kind.test
  mkdir -p "$w/$kind"
  printf '#!/bin/sh\nACPGW_FAKE_AGENT=1 ACPGW_FAKE_NAME=dun ACPGW_FAKE_VERSION=v1 exec %s "$@"\n' "$bin" > "$w/$kind/dun"
  chmod +x "$w/$kind/dun"
  timeit "$kind:spawn" 15 timeout 10 sh -c "$w/$kind/dun </dev/null >/dev/null 2>&1"
  timeit "$kind:probe" 15 sh -c "printf '%s\n' '$INIT' | $w/$kind/dun"
  timeit "$kind:probe:gomaxprocs1" 15 env GOMAXPROCS=1 sh -c "printf '%s\n' '$INIT' | $w/$kind/dun"
done
{
  echo "one exec of the fake dun (the test binary as an agent), 15 each, loadavg $(cut -d' ' -f1 /proc/loadavg)"
  echo "'exec' = script + test binary start; 'probe' = that plus an ACP initialize answer on a pipe"
  cat "$OUT/times.log"
} > "$OUT/out.log" 2>&1
cat "$OUT/out.log"
```

The chain the 10 s deadline covers, measured phase by phase, with nothing else running. A temporary in-package test replays `TestBridgesWatcher`'s steps with the gateway's log lines on one clock: `replaced` is the moment the fake dun's file changes, `detect` is from there to the gateway's "moving it to" line (the watcher's look, the recheck and the probe), `move` is from that line to the note (stop the old bridge, spawn the new one, load the session), `chain` is the whole wait the deadline bounds. Run 20 times under `-race` at `-test.cpu=8`. The file is deleted when the block ends, so the tree keeps no copy of it. Block 6 runs the same test with the rest of the suite beside it.

```sh produces=out.log,raw.log
set -eu
N=${N:-20}
CPU=${CPU:-8}
f=internal/acpgw/zz_chain_measure_test.go
trap 'rm -f "$f"' EXIT
cat > "$f" <<'GO'
package acpgw

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// TestZZChainTimes measures the watcher's chain phase by phase: the steps
// TestBridgesWatcher waits on, with the gateway's own log lines on the same
// clock. A measurement, not an assertion; the plan deletes it after the run.
func TestZZChainTimes(t *testing.T) {
	t0 := time.Now()
	mark := func(what string) { fmt.Printf("%.3f ZZ %s\n", time.Since(t0).Seconds(), what) }
	old := bridgeWatchEvery
	bridgeWatchEvery = 20 * time.Millisecond
	t.Cleanup(func() { bridgeWatchEvery = old })
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	s := NewServer(Config{}, "tok", func(format string, args ...any) {
		fmt.Printf("%.3f GW %s\n", time.Since(t0).Seconds(), fmt.Sprintf(format, args...))
	})
	s.Home = home
	s.EnableDetection(context.Background(), testDetector(t, home, uh, bin), nil)
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dialAgent(t, hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	p := procOf(s.agent("dun.local-bin"), sid)
	mark("ready")
	bridgeDun(t, bin, bridgeNew) // the file replaced; the watcher has not looked
	mark("replaced")
	n, _ := d.until("the move", isMethod(noteSessionRestored))
	mark("note")
	if s2, m := restoredOf(n); s2 != sid {
		t.Errorf("note: %s %s", s2, m)
	}
	waitGone(t, p)
	mark("oldGone")
	d.promptAll(sid, "hello")
	mark("done")
}
GO
w=$(mktemp -d)
go test -c -race -o "$w/m.test" ./internal/acpgw/
: > "$OUT/raw.log"
for i in $(seq 1 "$N"); do
  echo "### run $i loadavg $(cut -d' ' -f1 /proc/loadavg)" >> "$OUT/raw.log"
  "$w/m.test" -test.run '^TestZZChainTimes$' -test.v -test.cpu="$CPU" -test.timeout=5m >> "$OUT/raw.log" 2>&1 || echo "### run $i FAILED" >> "$OUT/raw.log"
done
python3 - "$OUT/raw.log" <<'PY' | tee "$OUT/out.log"
import re,sys
runs=[];cur=None
def flush():
    global cur
    if cur: runs.append(cur); cur=None
for line in open(sys.argv[1]):
    if line.startswith('### '):
        flush(); cur={'fail':'FAILED' in line}; continue
    if cur is None: continue
    m=re.match(r'^\s*([\d.]+) ZZ (\w+)',line)
    if m: cur[m.group(2)]=float(m.group(1)); continue
    if 'moving it to' in line:
        m2=re.match(r'^\s*([\d.]+) GW',line)
        if m2: cur['moving']=float(m2.group(1))
flush()
def stat(name,vals):
    if not vals: print("%-10s none"%name); return
    v=sorted(vals); n=len(v)
    print("%-10s n=%2d min=%6.3f p50=%6.3f max=%6.3f"%(name,n,v[0],v[n//2],v[-1]))
for k in ['ready','replaced','note','oldGone','done']:
    stat(k,[r[k] for r in runs if k in r])
stat('detect',[r['moving']-r['replaced'] for r in runs if 'moving' in r and 'replaced' in r])
stat('move',[r['note']-r['moving'] for r in runs if 'moving' in r and 'note' in r])
stat('chain',[r['note']-r['replaced'] for r in runs if 'note' in r and 'replaced' in r])
print("runs:",len(runs),"failed:",sum(1 for r in runs if r.get('fail')))
for i,r in enumerate(runs):
    if r.get('fail'): print("failed run",i,{k:round(v,3) for k,v in r.items() if isinstance(v,float)})
PY
```

What the two execs inside the 10 s window actually pay: the time from `exec` to the child's `initialize` answer (what the probe waits for, and what the new bridge's start costs), and separately the time to reap the child after the kill. Block 3 measured exec-to-exit, which charged the race runtime's teardown to the probe; this separates the two, because the probe kills its child as soon as it has answered.

```sh produces=out.log
set -eu
w=$(mktemp -d); trap 'rm -rf "$w"' EXIT
go test -c -race -o "$w/race.test" ./internal/acpgw/
go test -c        -o "$w/plain.test" ./internal/acpgw/
: > "$OUT/times.log"
for kind in race plain; do
  printf '#!/bin/sh\nACPGW_FAKE_AGENT=1 ACPGW_FAKE_NAME=dun ACPGW_FAKE_VERSION=v1 exec %s "$@"\n' "$w/$kind.test" > "$w/$kind.sh"
  chmod +x "$w/$kind.sh"
  for gmp in 0 1; do
    python3 - "$w/$kind.sh" "$gmp" "$kind" <<'PY' | tee -a "$OUT/times.log"
import os,subprocess,sys,time
script,gmp,kind=sys.argv[1],sys.argv[2],sys.argv[3]
INIT=b'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false},"clientInfo":{"name":"dun-acp"}}}\n'
env=dict(os.environ)
if gmp!="0": env["GOMAXPROCS"]=gmp
ans=[]; reap=[]
for i in range(20):
    t0=time.time()
    p=subprocess.Popen([script],stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,env=env)
    p.stdin.write(INIT); p.stdin.flush()
    p.stdout.readline()
    t1=time.time()
    p.kill(); p.wait()
    ans.append(t1-t0); reap.append(time.time()-t1)
ans.sort(); reap.sort()
n=len(ans)
print("%-24s answer min=%.3f p50=%.3f max=%.3f | reap min=%.3f p50=%.3f max=%.3f"%(
    kind+("" if gmp=="0" else " gmp"+gmp), ans[0], ans[n//2], ans[-1], reap[0], reap[n//2], reap[-1]))
PY
  done
done
{
  echo "one exec of the test binary as the fake dun: time to its initialize answer, and to reaping it after the kill (detect.go's probe does both). 20 each."
  echo "loadavg $(cut -d' ' -f1-3 /proc/loadavg); gmp0 = the child's GOMAXPROCS as given, gmp1 = GOMAXPROCS=1"
  cat "$OUT/times.log"
} > "$OUT/out.log" 2>&1
cat "$OUT/out.log"
```

The same chain, with the rest of the suite beside it: `go test -race` over internal/acpgw, internal/harness and internal/tui runs while `TestZZChainTimes` is repeated 25 times at `-test.cpu=8`. This is the condition the flake was reported in — the box is running the rest of the tests while this one waits — and it is the run that can catch the 10 s timeout with its timeline intact. A failing run's own lines are printed.

```sh produces=out.log,raw.log
set -eu
N=${N:-25}
CPU=${CPU:-8}
echo "box: $(nproc) cpus; cpu.max $(cat /sys/fs/cgroup/cpu.max 2>/dev/null || echo none); mem avail $(free -m | awk 'NR==2{print $7}')M; loadavg $(cat /proc/loadavg)"
f=internal/acpgw/zz_chain_measure_test.go
trap 'rm -f "$f"' EXIT
cat > "$f" <<'GO'
package acpgw

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// TestZZChainTimes measures the watcher's chain phase by phase: the steps
// TestBridgesWatcher waits on, with the gateway's own log lines on the same
// clock. A measurement, not an assertion; the plan deletes it after the run.
func TestZZChainTimes(t *testing.T) {
	t0 := time.Now()
	mark := func(what string) { fmt.Printf("%.3f ZZ %s\n", time.Since(t0).Seconds(), what) }
	old := bridgeWatchEvery
	bridgeWatchEvery = 20 * time.Millisecond
	t.Cleanup(func() { bridgeWatchEvery = old })
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	s := NewServer(Config{}, "tok", func(format string, args ...any) {
		fmt.Printf("%.3f GW %s\n", time.Since(t0).Seconds(), fmt.Sprintf(format, args...))
	})
	s.Home = home
	s.EnableDetection(context.Background(), testDetector(t, home, uh, bin), nil)
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dialAgent(t, hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	p := procOf(s.agent("dun.local-bin"), sid)
	mark("ready")
	bridgeDun(t, bin, bridgeNew) // the file replaced; the watcher has not looked
	mark("replaced")
	n, _ := d.until("the move", isMethod(noteSessionRestored))
	mark("note")
	if s2, m := restoredOf(n); s2 != sid {
		t.Errorf("note: %s %s", s2, m)
	}
	waitGone(t, p)
	mark("oldGone")
	d.promptAll(sid, "hello")
	mark("done")
}
GO
w=$(mktemp -d)
go test -c -race -o "$w/m.test" ./internal/acpgw/
( go test -race -count=1 -timeout 6m ./internal/acpgw/ ./internal/harness/ ./internal/tui/ > "$w/load.log" 2>&1; echo "load rc=$?" >> "$w/load.log" ) &
lp=$!
: > "$OUT/raw.log"
pass=0; fail=0
for i in $(seq 1 "$N"); do
  echo "### run $i loadavg $(cut -d' ' -f1 /proc/loadavg)" >> "$OUT/raw.log"
  if "$w/m.test" -test.run '^TestZZChainTimes$' -test.v -test.cpu="$CPU" -test.timeout=5m >> "$OUT/raw.log" 2>&1; then
    pass=$((pass+1))
  else
    fail=$((fail+1)); echo "### run $i FAILED" >> "$OUT/raw.log"
  fi
done
wait "$lp" || true
{ echo "load step:"; tail -4 "$w/load.log"; } >> "$OUT/raw.log"
python3 - "$OUT/raw.log" "$pass" "$fail" <<'PY' | tee "$OUT/out.log"
import re,sys
path,passn,failn=sys.argv[1],int(sys.argv[2]),int(sys.argv[3])
secs=[];cur=None
for line in open(path):
    if line.startswith('### '):
        if cur: secs.append(cur)
        cur={'head':line.strip(),'lines':[]}
        continue
    if cur is not None: cur['lines'].append(line.rstrip())
if cur: secs.append(cur)
def marks(s):
    out={}
    for l in s['lines']:
        m=re.match(r'^\s*([\d.]+) ZZ (\w+)',l)
        if m: out[m.group(2)]=float(m.group(1))
        if 'moving it to' in l:
            m2=re.match(r'^\s*([\d.]+) GW',l)
            if m2: out['moving']=float(m2.group(1))
    return out
runs=[(s,marks(s)) for s in secs if 'FAILED' not in s['head']]
def stat(name,vals):
    if not vals: print("%-10s none"%name); return
    v=sorted(vals); n=len(v)
    print("%-10s n=%2d min=%6.3f p50=%6.3f max=%6.3f"%(name,n,v[0],v[n//2],v[-1]))
for k in ['ready','replaced','note','oldGone','done']:
    stat(k,[m[k] for _,m in runs if k in m])
stat('detect',[m['moving']-m['replaced'] for _,m in runs if 'moving' in m and 'replaced' in m])
stat('move',[m['note']-m['moving'] for _,m in runs if 'moving' in m and 'note' in m])
stat('chain',[m['note']-m['replaced'] for _,m in runs if 'note' in m and 'replaced' in m])
print("pass=%d fail=%d"%(passn,failn))
for s,_ in secs:
    if 'FAILED' in s['head']:
        print("--- "+s['head'])
        for l in s['lines']: print("    "+l)
PY
```

The same chain with the rest of the suite beside it — the condition the flake was reported in: `go test -race` over `internal/acpgw` and `internal/harness` runs while `TestZZChainTimes` is repeated 15 times at `-test.cpu=8`. This is the block that can catch the flake: every failing run's own timestamped lines are printed, so if a run times out the plan says whether the 10 s went before the gateway's "moving it to" line (the detection and probe) or after it (the spawn and load). Output is teed line by line, so a run that is cut short still leaves its artefact.

```sh produces=out.log,raw.log
set -eu
f=internal/acpgw/zz_chain_measure_test.go
rm -f "$f"; trap 'rm -f "$f"' EXIT
cat > "$f" <<'GO'
package acpgw

import (
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// TestZZChainTimes measures the watcher's chain phase by phase: the steps
// TestBridgesWatcher waits on, with the gateway's own log lines on the same
// clock. A measurement, not an assertion; the plan deletes it after the run.
func TestZZChainTimes(t *testing.T) {
	t0 := time.Now()
	mark := func(what string) { fmt.Printf("%.3f ZZ %s\n", time.Since(t0).Seconds(), what) }
	old := bridgeWatchEvery
	bridgeWatchEvery = 20 * time.Millisecond
	t.Cleanup(func() { bridgeWatchEvery = old })
	uh, home, cwd := t.TempDir(), t.TempDir(), t.TempDir()
	bin := filepath.Join(uh, ".local", "bin")
	bridgeDun(t, bin, bridgeOld)
	s := NewServer(Config{}, "tok", func(format string, args ...any) {
		fmt.Printf("%.3f GW %s\n", time.Since(t0).Seconds(), fmt.Sprintf(format, args...))
	})
	s.Home = home
	s.EnableDetection(context.Background(), testDetector(t, home, uh, bin), nil)
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dialAgent(t, hs, "dun.local-bin")
	d.init()
	sid := d.newSessionIn(cwd)
	d.promptAll(sid, "hello")
	p := procOf(s.agent("dun.local-bin"), sid)
	mark("ready")
	bridgeDun(t, bin, bridgeNew) // the file replaced; the watcher has not looked
	mark("replaced")
	n, _ := d.until("the move", isMethod(noteSessionRestored))
	mark("note")
	if s2, m := restoredOf(n); s2 != sid {
		t.Errorf("note: %s %s", s2, m)
	}
	waitGone(t, p)
	mark("oldGone")
	d.promptAll(sid, "hello")
	mark("done")
}
GO
w=$(mktemp -d)
go test -c -race -o "$w/m.test" ./internal/acpgw/
{
echo "box: $(nproc) cpus; loadavg $(cut -d' ' -f1-3 /proc/loadavg); cgroup cpu.max $(cat /sys/fs/cgroup/cpu.max 2>/dev/null || echo none)"
echo "load: go test -race ./internal/acpgw/ ./internal/harness/ (bounded 150s) running beside the repeats below"
( timeout 150 go test -race -count=1 -timeout 4m ./internal/acpgw/ ./internal/harness/ > "$w/load.log" 2>&1; echo "load rc=$?" >> "$w/load.log" ) &
lp=$!
: > "$OUT/raw.log"
pass=0; fail=0
for i in $(seq 1 "${N:-15}"); do
  echo "### run $i loadavg $(cut -d' ' -f1 /proc/loadavg)" >> "$OUT/raw.log"
  if "$w/m.test" -test.run '^TestZZChainTimes$' -test.v -test.cpu="${CPU:-8}" -test.timeout=5m >> "$OUT/raw.log" 2>&1; then
    pass=$((pass+1)); echo "run $i ok   loadavg $(cut -d' ' -f1 /proc/loadavg)"
  else
    fail=$((fail+1)); echo "run $i FAILED   loadavg $(cut -d' ' -f1 /proc/loadavg)"; echo "### run $i FAILED" >> "$OUT/raw.log"
  fi
done
wait "$lp" || true
echo "load step: $(tail -2 "$w/load.log" | tr '\n' ' ')"
python3 - "$OUT/raw.log" "$pass" "$fail" <<'PY'
import re,sys
path,passn,failn=sys.argv[1],int(sys.argv[2]),int(sys.argv[3])
secs=[];cur=None
for line in open(path):
    if line.startswith('### '):
        if cur: secs.append(cur)
        cur={'head':line.strip(),'lines':[]}
        continue
    if cur is not None: cur['lines'].append(line.rstrip())
if cur: secs.append(cur)
def marks(s):
    out={}
    for l in s['lines']:
        m=re.match(r'^\s*([\d.]+) ZZ (\w+)',l)
        if m: out[m.group(2)]=float(m.group(1))
        if 'moving it to' in l:
            m2=re.match(r'^\s*([\d.]+) GW',l)
            if m2: out['moving']=float(m2.group(1))
    return out
runs=[(s,marks(s)) for s in secs if 'FAILED' not in s['head']]
def stat(name,vals):
    if not vals: print("%-10s none"%name); return
    v=sorted(vals); n=len(v)
    print("%-10s n=%2d min=%6.3f p50=%6.3f max=%6.3f"%(name,n,v[0],v[n//2],v[-1]))
for k in ['ready','replaced','note','oldGone','done']:
    stat(k,[m[k] for _,m in runs if k in m])
stat('detect',[m['moving']-m['replaced'] for _,m in runs if 'moving' in m and 'replaced' in m])
stat('move',[m['note']-m['moving'] for _,m in runs if 'moving' in m and 'note' in m])
stat('chain',[m['note']-m['replaced'] for _,m in runs if 'note' in m and 'replaced' in m])
print("pass=%d fail=%d"%(passn,failn))
for s,_ in secs:
    if 'FAILED' in s['head']:
        print("--- "+s['head'])
        for l in s['lines']: print("    "+l)
PY
} 2>&1 | tee "$OUT/out.log"
```
