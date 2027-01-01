# Test plan: st_1mb8zcp4j847ah6sqfzfg3

Unloaded baseline: a temporary diagnostic test (deleted in the same block) times fixture, gateway start, /updates/check, bad-key press→`ran`, good press→file-change and press→`ran`, and the final polling `Until`, and counts `Detector.Start` probe starts. The file-change poll uses 5 ms `os.Stat` ticks only to mark when the rename lands; the shipped test is untouched.

```sh produces=diag-unloaded.log inputs=internal/acpgw/releaseinstall_test.go,internal/acpgw/updates.go,internal/acpgw/detect.go
cat > internal/acpgw/zz_diag_release_test.go <<'GOEOF'
package acpgw

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/std/testwait"
)

// Temporary diagnostic for st_1mb8zcp4j847ah6sqfzfg3: phase timings and
// probe-start counts for one bad-key press and one good install. Deleted
// by the testplan block that creates it; not part of the change.
func TestDiagReleaseInstallTiming(t *testing.T) {
	if testing.Short() {
		t.Skip("diagnostic")
	}
	t0 := time.Now()
	el := func() time.Duration { return time.Since(t0).Round(time.Millisecond) }
	uh, home := testfixture.ShmDir(t), testfixture.ShmDir(t)
	f := newRelFixture(t, home)
	t.Logf("DIAG phase=fixture elapsed=%s", el())
	bin := filepath.Join(uh, "bin")
	dun := place(t, fixture(t, "dun-v0.19.0"), bin, "dun", 0o750)
	var mu sync.Mutex
	var starts []string
	var cur, maxConc int64
	d := func(dt *Detector) {
		dt.Start = func(cmd *exec.Cmd) error {
			n := atomic.AddInt64(&cur, 1)
			for {
				m := atomic.LoadInt64(&maxConc)
				if n <= m || atomic.CompareAndSwapInt64(&maxConc, m, n) {
					break
				}
			}
			mu.Lock()
			starts = append(starts, cmd.Path+" @"+el().String())
			mu.Unlock()
			err := cmd.Start()
			atomic.AddInt64(&cur, -1)
			return err
		}
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(starts) }
	g := newDetGW(t, Config{}, home, uh, bin, f.m, watchEvery(20*time.Millisecond), d)
	t.Logf("DIAG phase=gateway elapsed=%s probes=%d", el(), count())
	ran := make(chan SelfUpdateRun, 4)
	c := &update.Checker{ManifestURL: f.srv.ManifestURL(), Keys: []update.PublicKey{f.key.Pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: f.plat, ran: func(_ string, r SelfUpdateRun) { ran <- r }})
	wait := func() SelfUpdateRun { return testwait.Recv(t, "the update's end", 0, ran) }
	press := func(u InstallUpdate) (int, string) {
		_, code, raw := updatesOf(t, g, "POST", "/updates/run", `{"id":"`+u.ID+`"}`)
		return code, raw
	}
	tc := time.Now()
	ans, code, raw := updatesOf(t, g, "POST", "/updates/check", "")
	t.Logf("DIAG phase=check dur=%s elapsed=%s code=%d probes=%d rawlen=%d", time.Since(tc).Round(time.Millisecond), el(), code, count(), len(raw))
	u, ok := installAt(ans, dun)
	if !ok || u.Action != ActionReleaseInstall {
		t.Fatalf("row: %+v %s", u, raw)
	}
	f.signWithAnother()
	before := count()
	tp := time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("bad-key press: %d %s", code, raw)
	}
	if r := wait(); r.State != "failed" || !strings.Contains(r.Error, "key") {
		t.Fatalf("bad-key run: %+v", r)
	}
	t.Logf("DIAG phase=badkey press_to_ran=%s elapsed=%s probes_delta=%d", time.Since(tp).Round(time.Millisecond), el(), count()-before)
	_ = os.Remove(update.StateFile(home))
	f.publish()
	before = count()
	fi, _ := os.Stat(dun)
	changed := make(chan time.Duration, 1)
	stop := make(chan struct{})
	go func() {
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				if now, err := os.Stat(dun); err == nil && (now.ModTime() != fi.ModTime() || now.Size() != fi.Size()) {
					changed <- time.Since(tp)
					return
				}
			}
		}
	}()
	tp = time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("press: %d %s", code, raw)
	}
	var fileDur time.Duration
	select {
	case fileDur = <-changed:
	case <-time.After(3 * time.Minute):
	}
	r := wait()
	close(stop)
	t.Logf("DIAG phase=good press_to_file=%s press_to_ran=%s file_to_ran=%s elapsed=%s probes_delta=%d state=%s", fileDur.Round(time.Millisecond), time.Since(tp).Round(time.Millisecond), time.Since(tp).Round(time.Millisecond)-fileDur.Round(time.Millisecond), el(), count()-before, r.State)
	if r.State != "done" {
		t.Fatalf("good run: %+v", r)
	}
	tu := time.Now()
	testwait.Until(t, "the installed dun's row, current", 0, func() bool {
		ans, _, _ := updatesOf(t, g, "GET", "/updates", "")
		u, ok = installAt(ans, dun)
		return ok && u.Current == "v0.20.3" && u.State == "current"
	})
	t.Logf("DIAG phase=final_until dur=%s elapsed=%s probes=%d max_concurrent_probes=%d", time.Since(tu).Round(time.Millisecond), el(), count(), atomic.LoadInt64(&maxConc))
	mu.Lock()
	for _, s := range starts {
		t.Logf("DIAG probe_start %s", s)
	}
	mu.Unlock()
}
GOEOF
echo "nproc=$(nproc)"; uptime
go test ./internal/acpgw/ -run '^TestDiagReleaseInstallTiming$' -count=1 -v -timeout 5m > "$OUT/diag-unloaded.log" 2>&1; rc=$?
grep -E 'DIAG|--- (PASS|FAIL)|^ok|^FAIL' "$OUT/diag-unloaded.log" || true
rm -f internal/acpgw/zz_diag_release_test.go
exit $rc
```

Loaded run of the same diagnostic: 48 busy-loop hogs (2x the 24 CPUs) for the whole `go test`. Same phases and probe-start counts as the unloaded block, to see which phase grows and whether probe starts storm.

```sh produces=diag-loaded.log inputs=internal/acpgw/releaseinstall_test.go,internal/acpgw/updates.go,internal/acpgw/detect.go
cat > internal/acpgw/zz_diag_release_test.go <<'GOEOF'
package acpgw

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/std/testwait"
)

// Temporary diagnostic for st_1mb8zcp4j847ah6sqfzfg3: phase timings and
// probe-start counts for one bad-key press and one good install. Deleted
// by the testplan block that creates it; not part of the change.
func TestDiagReleaseInstallTiming(t *testing.T) {
	if testing.Short() {
		t.Skip("diagnostic")
	}
	t0 := time.Now()
	el := func() time.Duration { return time.Since(t0).Round(time.Millisecond) }
	uh, home := testfixture.ShmDir(t), testfixture.ShmDir(t)
	f := newRelFixture(t, home)
	t.Logf("DIAG phase=fixture elapsed=%s", el())
	bin := filepath.Join(uh, "bin")
	dun := place(t, fixture(t, "dun-v0.19.0"), bin, "dun", 0o750)
	var mu sync.Mutex
	var starts []string
	var cur, maxConc int64
	d := func(dt *Detector) {
		dt.Start = func(cmd *exec.Cmd) error {
			n := atomic.AddInt64(&cur, 1)
			for {
				m := atomic.LoadInt64(&maxConc)
				if n <= m || atomic.CompareAndSwapInt64(&maxConc, m, n) {
					break
				}
			}
			mu.Lock()
			starts = append(starts, cmd.Path+" @"+el().String())
			mu.Unlock()
			err := cmd.Start()
			atomic.AddInt64(&cur, -1)
			return err
		}
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(starts) }
	g := newDetGW(t, Config{}, home, uh, bin, f.m, watchEvery(20*time.Millisecond), d)
	t.Logf("DIAG phase=gateway elapsed=%s probes=%d", el(), count())
	ran := make(chan SelfUpdateRun, 4)
	c := &update.Checker{ManifestURL: f.srv.ManifestURL(), Keys: []update.PublicKey{f.key.Pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: f.plat, ran: func(_ string, r SelfUpdateRun) { ran <- r }})
	wait := func() SelfUpdateRun { return testwait.Recv(t, "the update's end", 0, ran) }
	press := func(u InstallUpdate) (int, string) {
		_, code, raw := updatesOf(t, g, "POST", "/updates/run", `{"id":"`+u.ID+`"}`)
		return code, raw
	}
	tc := time.Now()
	ans, code, raw := updatesOf(t, g, "POST", "/updates/check", "")
	t.Logf("DIAG phase=check dur=%s elapsed=%s code=%d probes=%d rawlen=%d", time.Since(tc).Round(time.Millisecond), el(), code, count(), len(raw))
	u, ok := installAt(ans, dun)
	if !ok || u.Action != ActionReleaseInstall {
		t.Fatalf("row: %+v %s", u, raw)
	}
	f.signWithAnother()
	before := count()
	tp := time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("bad-key press: %d %s", code, raw)
	}
	if r := wait(); r.State != "failed" || !strings.Contains(r.Error, "key") {
		t.Fatalf("bad-key run: %+v", r)
	}
	t.Logf("DIAG phase=badkey press_to_ran=%s elapsed=%s probes_delta=%d", time.Since(tp).Round(time.Millisecond), el(), count()-before)
	_ = os.Remove(update.StateFile(home))
	f.publish()
	before = count()
	fi, _ := os.Stat(dun)
	changed := make(chan time.Duration, 1)
	stop := make(chan struct{})
	go func() {
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				if now, err := os.Stat(dun); err == nil && (now.ModTime() != fi.ModTime() || now.Size() != fi.Size()) {
					changed <- time.Since(tp)
					return
				}
			}
		}
	}()
	tp = time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("press: %d %s", code, raw)
	}
	var fileDur time.Duration
	select {
	case fileDur = <-changed:
	case <-time.After(3 * time.Minute):
	}
	r := wait()
	close(stop)
	t.Logf("DIAG phase=good press_to_file=%s press_to_ran=%s file_to_ran=%s elapsed=%s probes_delta=%d state=%s", fileDur.Round(time.Millisecond), time.Since(tp).Round(time.Millisecond), time.Since(tp).Round(time.Millisecond)-fileDur.Round(time.Millisecond), el(), count()-before, r.State)
	if r.State != "done" {
		t.Fatalf("good run: %+v", r)
	}
	tu := time.Now()
	testwait.Until(t, "the installed dun's row, current", 0, func() bool {
		ans, _, _ := updatesOf(t, g, "GET", "/updates", "")
		u, ok = installAt(ans, dun)
		return ok && u.Current == "v0.20.3" && u.State == "current"
	})
	t.Logf("DIAG phase=final_until dur=%s elapsed=%s probes=%d max_concurrent_probes=%d", time.Since(tu).Round(time.Millisecond), el(), count(), atomic.LoadInt64(&maxConc))
	mu.Lock()
	for _, s := range starts {
		t.Logf("DIAG probe_start %s", s)
	}
	mu.Unlock()
}
GOEOF
echo "nproc=$(nproc)"; uptime
pids=""
for i in $(seq 1 48); do (while :; do :; done) & pids="$pids $!"; done
sleep 1; uptime
go test ./internal/acpgw/ -run '^TestDiagReleaseInstallTiming$' -count=1 -v -timeout 5m > "$OUT/diag-loaded.log" 2>&1; rc=$?
kill $pids 2>/dev/null || true
wait $pids 2>/dev/null || true
grep -E 'DIAG|--- (PASS|FAIL)|^ok|^FAIL' "$OUT/diag-loaded.log" || true
rm -f internal/acpgw/zz_diag_release_test.go
exit $rc
```

Single-CPU contention: four busy loops and the test both pinned to CPU 0, so every probe and install contends for one core (the CI shape: few cores, many parallel tests). Same diagnostic as before.

```sh produces=diag-one-cpu.log inputs=internal/acpgw/releaseinstall_test.go,internal/acpgw/updates.go,internal/acpgw/detect.go
command -v taskset || exit 1
cat > internal/acpgw/zz_diag_release_test.go <<'GOEOF'
package acpgw

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/std/testwait"
)

// Temporary diagnostic for st_1mb8zcp4j847ah6sqfzfg3: phase timings and
// probe-start counts for one bad-key press and one good install. Deleted
// by the testplan block that creates it; not part of the change.
func TestDiagReleaseInstallTiming(t *testing.T) {
	if testing.Short() {
		t.Skip("diagnostic")
	}
	t0 := time.Now()
	el := func() time.Duration { return time.Since(t0).Round(time.Millisecond) }
	uh, home := testfixture.ShmDir(t), testfixture.ShmDir(t)
	f := newRelFixture(t, home)
	t.Logf("DIAG phase=fixture elapsed=%s", el())
	bin := filepath.Join(uh, "bin")
	dun := place(t, fixture(t, "dun-v0.19.0"), bin, "dun", 0o750)
	var mu sync.Mutex
	var starts []string
	var cur, maxConc int64
	d := func(dt *Detector) {
		dt.Start = func(cmd *exec.Cmd) error {
			n := atomic.AddInt64(&cur, 1)
			for {
				m := atomic.LoadInt64(&maxConc)
				if n <= m || atomic.CompareAndSwapInt64(&maxConc, m, n) {
					break
				}
			}
			mu.Lock()
			starts = append(starts, cmd.Path+" @"+el().String())
			mu.Unlock()
			err := cmd.Start()
			atomic.AddInt64(&cur, -1)
			return err
		}
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(starts) }
	g := newDetGW(t, Config{}, home, uh, bin, f.m, watchEvery(20*time.Millisecond), d)
	t.Logf("DIAG phase=gateway elapsed=%s probes=%d", el(), count())
	ran := make(chan SelfUpdateRun, 4)
	c := &update.Checker{ManifestURL: f.srv.ManifestURL(), Keys: []update.PublicKey{f.key.Pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: f.plat, ran: func(_ string, r SelfUpdateRun) { ran <- r }})
	wait := func() SelfUpdateRun { return testwait.Recv(t, "the update's end", 0, ran) }
	press := func(u InstallUpdate) (int, string) {
		_, code, raw := updatesOf(t, g, "POST", "/updates/run", `{"id":"`+u.ID+`"}`)
		return code, raw
	}
	tc := time.Now()
	ans, code, raw := updatesOf(t, g, "POST", "/updates/check", "")
	t.Logf("DIAG phase=check dur=%s elapsed=%s code=%d probes=%d rawlen=%d", time.Since(tc).Round(time.Millisecond), el(), code, count(), len(raw))
	u, ok := installAt(ans, dun)
	if !ok || u.Action != ActionReleaseInstall {
		t.Fatalf("row: %+v %s", u, raw)
	}
	f.signWithAnother()
	before := count()
	tp := time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("bad-key press: %d %s", code, raw)
	}
	if r := wait(); r.State != "failed" || !strings.Contains(r.Error, "key") {
		t.Fatalf("bad-key run: %+v", r)
	}
	t.Logf("DIAG phase=badkey press_to_ran=%s elapsed=%s probes_delta=%d", time.Since(tp).Round(time.Millisecond), el(), count()-before)
	_ = os.Remove(update.StateFile(home))
	f.publish()
	before = count()
	fi, _ := os.Stat(dun)
	changed := make(chan time.Duration, 1)
	stop := make(chan struct{})
	go func() {
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				if now, err := os.Stat(dun); err == nil && (now.ModTime() != fi.ModTime() || now.Size() != fi.Size()) {
					changed <- time.Since(tp)
					return
				}
			}
		}
	}()
	tp = time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("press: %d %s", code, raw)
	}
	var fileDur time.Duration
	select {
	case fileDur = <-changed:
	case <-time.After(3 * time.Minute):
	}
	r := wait()
	close(stop)
	t.Logf("DIAG phase=good press_to_file=%s press_to_ran=%s file_to_ran=%s elapsed=%s probes_delta=%d state=%s", fileDur.Round(time.Millisecond), time.Since(tp).Round(time.Millisecond), time.Since(tp).Round(time.Millisecond)-fileDur.Round(time.Millisecond), el(), count()-before, r.State)
	if r.State != "done" {
		t.Fatalf("good run: %+v", r)
	}
	tu := time.Now()
	testwait.Until(t, "the installed dun's row, current", 0, func() bool {
		ans, _, _ := updatesOf(t, g, "GET", "/updates", "")
		u, ok = installAt(ans, dun)
		return ok && u.Current == "v0.20.3" && u.State == "current"
	})
	t.Logf("DIAG phase=final_until dur=%s elapsed=%s probes=%d max_concurrent_probes=%d", time.Since(tu).Round(time.Millisecond), el(), count(), atomic.LoadInt64(&maxConc))
	mu.Lock()
	for _, s := range starts {
		t.Logf("DIAG probe_start %s", s)
	}
	mu.Unlock()
}
GOEOF
echo "nproc=$(nproc)"; uptime
pids=""
for i in 1 2 3 4; do taskset -c 0 sh -c 'while :; do :; done' & pids="$pids $!"; done
sleep 1; uptime
taskset -c 0 go test ./internal/acpgw/ -run '^TestDiagReleaseInstallTiming$' -count=1 -v -timeout 5m > "$OUT/diag-one-cpu.log" 2>&1; rc=$?
kill $pids 2>/dev/null || true
wait $pids 2>/dev/null || true
grep -E 'DIAG|--- (PASS|FAIL)|^ok|^FAIL' "$OUT/diag-one-cpu.log" || true
rm -f internal/acpgw/zz_diag_release_test.go
exit $rc
```

The real shipped test, twice, on CPU 0 with four Python busy loops also on CPU 0. No diagnostic code: does the 99.7 s / 60 s-wait failure reproduce at all with CPU contention alone?

```sh produces=real-one-cpu-python.log inputs=internal/acpgw/releaseinstall_test.go
command -v taskset python3 || exit 1
pids=""
for i in 1 2 3 4; do taskset -c 0 python3 -c 'while True: pass' & pids="$pids $!"; done
sleep 1; uptime
taskset -c 0 go test ./internal/acpgw/ -run '^TestReleaseInstallOverAnOldDun$' -count=2 -v -timeout 10m > "$OUT/real-one-cpu-python.log" 2>&1; rc=$?
kill $pids 2>/dev/null || true
wait $pids 2>/dev/null || true
grep -E '--- (PASS|FAIL)|^ok|^FAIL|release install' "$OUT/real-one-cpu-python.log" || true
exit $rc
```

The target test running in parallel with other heavy probe/install tests in the same package binary (the CI shape: `t.Parallel` tests share the box). Records per-test durations from `-v`.

```sh produces=parallel-heavy.log inputs=internal/acpgw/releaseinstall_test.go,internal/acpgw/detect_test.go
go test ./internal/acpgw/ -run '^(TestReleaseInstallOverAnOldDun|TestAutoUpdatesInstallOverAnOldDun|TestDetect|TestReleaseInstallShowsWhatItInstalled|TestBridgesWatcher)$' -count=1 -v -timeout 10m > "$OUT/parallel-heavy.log" 2>&1; rc=$?
grep -E -- '--- (PASS|FAIL|SKIP)|^(ok|FAIL)' "$OUT/parallel-heavy.log" || true
exit $rc
```

Extreme single-CPU contention: 120 Python busy loops plus the test on CPU 0. If the probe-gated `ran` is the failure mode, `file_to_ran` should grow far beyond `press_to_file` here; if the install itself dominates, both grow together.

```sh produces=diag-120-hogs.log inputs=internal/acpgw/releaseinstall_test.go,internal/acpgw/updates.go,internal/acpgw/detect.go
command -v taskset python3 || exit 1
cat > internal/acpgw/zz_diag_release_test.go <<'GOEOF'
package acpgw

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/std/testwait"
)

// Temporary diagnostic for st_1mb8zcp4j847ah6sqfzfg3: phase timings and
// probe-start counts for one bad-key press and one good install. Deleted
// by the testplan block that creates it; not part of the change.
func TestDiagReleaseInstallTiming(t *testing.T) {
	if testing.Short() {
		t.Skip("diagnostic")
	}
	t0 := time.Now()
	el := func() time.Duration { return time.Since(t0).Round(time.Millisecond) }
	uh, home := testfixture.ShmDir(t), testfixture.ShmDir(t)
	f := newRelFixture(t, home)
	t.Logf("DIAG phase=fixture elapsed=%s", el())
	bin := filepath.Join(uh, "bin")
	dun := place(t, fixture(t, "dun-v0.19.0"), bin, "dun", 0o750)
	var mu sync.Mutex
	var starts []string
	var cur, maxConc int64
	d := func(dt *Detector) {
		dt.Start = func(cmd *exec.Cmd) error {
			n := atomic.AddInt64(&cur, 1)
			for {
				m := atomic.LoadInt64(&maxConc)
				if n <= m || atomic.CompareAndSwapInt64(&maxConc, m, n) {
					break
				}
			}
			mu.Lock()
			starts = append(starts, cmd.Path+" @"+el().String())
			mu.Unlock()
			err := cmd.Start()
			atomic.AddInt64(&cur, -1)
			return err
		}
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(starts) }
	g := newDetGW(t, Config{}, home, uh, bin, f.m, watchEvery(20*time.Millisecond), d)
	t.Logf("DIAG phase=gateway elapsed=%s probes=%d", el(), count())
	ran := make(chan SelfUpdateRun, 4)
	c := &update.Checker{ManifestURL: f.srv.ManifestURL(), Keys: []update.PublicKey{f.key.Pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: f.plat, ran: func(_ string, r SelfUpdateRun) { ran <- r }})
	wait := func() SelfUpdateRun { return testwait.Recv(t, "the update's end", 0, ran) }
	press := func(u InstallUpdate) (int, string) {
		_, code, raw := updatesOf(t, g, "POST", "/updates/run", `{"id":"`+u.ID+`"}`)
		return code, raw
	}
	tc := time.Now()
	ans, code, raw := updatesOf(t, g, "POST", "/updates/check", "")
	t.Logf("DIAG phase=check dur=%s elapsed=%s code=%d probes=%d rawlen=%d", time.Since(tc).Round(time.Millisecond), el(), code, count(), len(raw))
	u, ok := installAt(ans, dun)
	if !ok || u.Action != ActionReleaseInstall {
		t.Fatalf("row: %+v %s", u, raw)
	}
	f.signWithAnother()
	before := count()
	tp := time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("bad-key press: %d %s", code, raw)
	}
	if r := wait(); r.State != "failed" || !strings.Contains(r.Error, "key") {
		t.Fatalf("bad-key run: %+v", r)
	}
	t.Logf("DIAG phase=badkey press_to_ran=%s elapsed=%s probes_delta=%d", time.Since(tp).Round(time.Millisecond), el(), count()-before)
	_ = os.Remove(update.StateFile(home))
	f.publish()
	before = count()
	fi, _ := os.Stat(dun)
	changed := make(chan time.Duration, 1)
	stop := make(chan struct{})
	go func() {
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				if now, err := os.Stat(dun); err == nil && (now.ModTime() != fi.ModTime() || now.Size() != fi.Size()) {
					changed <- time.Since(tp)
					return
				}
			}
		}
	}()
	tp = time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("press: %d %s", code, raw)
	}
	var fileDur time.Duration
	select {
	case fileDur = <-changed:
	case <-time.After(3 * time.Minute):
	}
	r := wait()
	close(stop)
	t.Logf("DIAG phase=good press_to_file=%s press_to_ran=%s file_to_ran=%s elapsed=%s probes_delta=%d state=%s", fileDur.Round(time.Millisecond), time.Since(tp).Round(time.Millisecond), time.Since(tp).Round(time.Millisecond)-fileDur.Round(time.Millisecond), el(), count()-before, r.State)
	if r.State != "done" {
		t.Fatalf("good run: %+v", r)
	}
	tu := time.Now()
	testwait.Until(t, "the installed dun's row, current", 0, func() bool {
		ans, _, _ := updatesOf(t, g, "GET", "/updates", "")
		u, ok = installAt(ans, dun)
		return ok && u.Current == "v0.20.3" && u.State == "current"
	})
	t.Logf("DIAG phase=final_until dur=%s elapsed=%s probes=%d max_concurrent_probes=%d", time.Since(tu).Round(time.Millisecond), el(), count(), atomic.LoadInt64(&maxConc))
	mu.Lock()
	for _, s := range starts {
		t.Logf("DIAG probe_start %s", s)
	}
	mu.Unlock()
}
GOEOF
pids=""
for i in $(seq 1 120); do taskset -c 0 python3 -c 'while True: pass' & pids="$pids $!"; done
sleep 1; uptime
taskset -c 0 go test ./internal/acpgw/ -run '^TestDiagReleaseInstallTiming$' -count=1 -v -timeout 5m > "$OUT/diag-120-hogs.log" 2>&1; rc=$?
kill $pids 2>/dev/null || true
wait $pids 2>/dev/null || true
grep -E 'DIAG|--- (PASS|FAIL)|^(ok|FAIL)' "$OUT/diag-120-hogs.log" || true
rm -f internal/acpgw/zz_diag_release_test.go
exit $rc
```

Moderate single-CPU contention: 16 Python busy loops plus the diagnostic on CPU 0, compilation warmed first with no hogs. Same phase split as the earlier blocks.

```sh produces=diag-16-hogs.log inputs=internal/acpgw/releaseinstall_test.go,internal/acpgw/updates.go,internal/acpgw/detect.go
command -v taskset python3 || exit 1
cat > internal/acpgw/zz_diag_release_test.go <<'GOEOF'
package acpgw

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testfixture"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/std/testwait"
)

// Temporary diagnostic for st_1mb8zcp4j847ah6sqfzfg3: phase timings and
// probe-start counts for one bad-key press and one good install. Deleted
// by the testplan block that creates it; not part of the change.
func TestDiagReleaseInstallTiming(t *testing.T) {
	if testing.Short() {
		t.Skip("diagnostic")
	}
	t0 := time.Now()
	el := func() time.Duration { return time.Since(t0).Round(time.Millisecond) }
	uh, home := testfixture.ShmDir(t), testfixture.ShmDir(t)
	f := newRelFixture(t, home)
	t.Logf("DIAG phase=fixture elapsed=%s", el())
	bin := filepath.Join(uh, "bin")
	dun := place(t, fixture(t, "dun-v0.19.0"), bin, "dun", 0o750)
	var mu sync.Mutex
	var starts []string
	var cur, maxConc int64
	d := func(dt *Detector) {
		dt.Start = func(cmd *exec.Cmd) error {
			n := atomic.AddInt64(&cur, 1)
			for {
				m := atomic.LoadInt64(&maxConc)
				if n <= m || atomic.CompareAndSwapInt64(&maxConc, m, n) {
					break
				}
			}
			mu.Lock()
			starts = append(starts, cmd.Path+" @"+el().String())
			mu.Unlock()
			err := cmd.Start()
			atomic.AddInt64(&cur, -1)
			return err
		}
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(starts) }
	g := newDetGW(t, Config{}, home, uh, bin, f.m, watchEvery(20*time.Millisecond), d)
	t.Logf("DIAG phase=gateway elapsed=%s probes=%d", el(), count())
	ran := make(chan SelfUpdateRun, 4)
	c := &update.Checker{ManifestURL: f.srv.ManifestURL(), Keys: []update.PublicKey{f.key.Pub}, Home: home, Fetch: &update.Fetcher{AllowHTTP: true}}
	g.s.EnableUpdates(&Updates{Checker: c, Platform: f.plat, ran: func(_ string, r SelfUpdateRun) { ran <- r }})
	wait := func() SelfUpdateRun { return testwait.Recv(t, "the update's end", 0, ran) }
	press := func(u InstallUpdate) (int, string) {
		_, code, raw := updatesOf(t, g, "POST", "/updates/run", `{"id":"`+u.ID+`"}`)
		return code, raw
	}
	tc := time.Now()
	ans, code, raw := updatesOf(t, g, "POST", "/updates/check", "")
	t.Logf("DIAG phase=check dur=%s elapsed=%s code=%d probes=%d rawlen=%d", time.Since(tc).Round(time.Millisecond), el(), code, count(), len(raw))
	u, ok := installAt(ans, dun)
	if !ok || u.Action != ActionReleaseInstall {
		t.Fatalf("row: %+v %s", u, raw)
	}
	f.signWithAnother()
	before := count()
	tp := time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("bad-key press: %d %s", code, raw)
	}
	if r := wait(); r.State != "failed" || !strings.Contains(r.Error, "key") {
		t.Fatalf("bad-key run: %+v", r)
	}
	t.Logf("DIAG phase=badkey press_to_ran=%s elapsed=%s probes_delta=%d", time.Since(tp).Round(time.Millisecond), el(), count()-before)
	_ = os.Remove(update.StateFile(home))
	f.publish()
	before = count()
	fi, _ := os.Stat(dun)
	changed := make(chan time.Duration, 1)
	stop := make(chan struct{})
	go func() {
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				if now, err := os.Stat(dun); err == nil && (now.ModTime() != fi.ModTime() || now.Size() != fi.Size()) {
					changed <- time.Since(tp)
					return
				}
			}
		}
	}()
	tp = time.Now()
	if code, raw := press(u); code != 200 {
		t.Fatalf("press: %d %s", code, raw)
	}
	var fileDur time.Duration
	select {
	case fileDur = <-changed:
	case <-time.After(3 * time.Minute):
	}
	r := wait()
	close(stop)
	t.Logf("DIAG phase=good press_to_file=%s press_to_ran=%s file_to_ran=%s elapsed=%s probes_delta=%d state=%s", fileDur.Round(time.Millisecond), time.Since(tp).Round(time.Millisecond), time.Since(tp).Round(time.Millisecond)-fileDur.Round(time.Millisecond), el(), count()-before, r.State)
	if r.State != "done" {
		t.Fatalf("good run: %+v", r)
	}
	tu := time.Now()
	testwait.Until(t, "the installed dun's row, current", 0, func() bool {
		ans, _, _ := updatesOf(t, g, "GET", "/updates", "")
		u, ok = installAt(ans, dun)
		return ok && u.Current == "v0.20.3" && u.State == "current"
	})
	t.Logf("DIAG phase=final_until dur=%s elapsed=%s probes=%d max_concurrent_probes=%d", time.Since(tu).Round(time.Millisecond), el(), count(), atomic.LoadInt64(&maxConc))
	mu.Lock()
	for _, s := range starts {
		t.Logf("DIAG probe_start %s", s)
	}
	mu.Unlock()
}
GOEOF
go test ./internal/acpgw/ -run '^$' -count=1 -timeout 2m > /dev/null 2>&1 || exit 1
pids=""
for i in $(seq 1 16); do taskset -c 0 python3 -c 'while True: pass' & pids="$pids $!"; done
sleep 1; uptime
taskset -c 0 go test ./internal/acpgw/ -run '^TestDiagReleaseInstallTiming$' -count=1 -v -timeout 5m > "$OUT/diag-16-hogs.log" 2>&1; rc=$?
kill $pids 2>/dev/null || true
wait $pids 2>/dev/null || true
grep -E 'DIAG|--- (PASS|FAIL)|^(ok|FAIL)' "$OUT/diag-16-hogs.log" || true
rm -f internal/acpgw/zz_diag_release_test.go
exit $rc
```

Attribution summary: phase numbers from blocks 1-3 and 7, plus the CI-commit facts read from 84c2a91f. The summary is the research deliverable; the dev subtask takes the ranked candidates from it.

```sh produces=attribution.md inputs=internal/acpgw/releaseinstall_test.go,internal/acpgw/updates.go,internal/acpgw/detect.go
set -e
cat > "$OUT/attribution.md" <<'EOF'
# Attribution: TestReleaseInstallOverAnOldDun (~100 s on CI)

Measured with a temporary diagnostic test (deleted by each block) that
times fixture, gateway start, /updates/check, bad-key press->ran, good
press->file-change and press->ran, and the final polling Until, and
counts Detector.Start probe starts. One install only (bin/dun); the
shipped test does two installs and four initial probes.

## Numbers (press_to_file vs file_to_ran; probes_delta for the phase)

| run | fixture | gateway | badkey press->ran | good press_to_file | good file_to_ran | final Until |
|---|---|---|---|---|---|---|
| unloaded (load ~60, 24 CPUs) | 438 ms | 749 ms | 3 ms, 0 probes | 771 ms | 109 ms, 1 probe | 1 ms |
| 48 busy loops, all CPUs | 1.76 s | 3.11 s | 2 ms, 0 probes | 2.09 s | 106 ms, 1 probe | 1 ms |
| 4 hogs on CPU 0, test on CPU 0 | 1.72 s | 2.89 s | 15 ms, 0 probes | 3.79 s | 350 ms, 1 probe | 1 ms |
| 16 Python hogs on CPU 0, test on CPU 0 | 3.24 s | 6.91 s | 14 ms, 0 probes | 12.16 s | 1.08 s, 1 probe | 1 ms |

Max concurrent probes was 1 in every run. The real shipped test, twice
on CPU 0 with four Python hogs, passed (block 4); five heavy tests in
parallel in one binary passed, target in 4.26 s (block 5). Block 6
(120 hogs on CPU 0) starved compilation itself and produced no result:
non-discriminating, not evidence.

## What the numbers rule in and out

1. The install itself dominates. press_to_file is 7x to 11x file_to_ran
   at every load level, and grows with load (771 ms -> 12.16 s). It is
   Fetch.Install (download, sha256 of the whole archive, gunzip,
   extract) plus syncFile and the directory sync in ReplaceRelease.
   KeepPrevious is a hard link, cheap. The shipped test pays this twice
   (bin, then the symlink target) plus the fixture copies of the
   74 MB binaries. This is the ~100 s, not a wait.
2. The bad-key refusal is free. 2-15 ms, zero probe starts, at every
   load level: the file is unchanged, so RefreshAgents is a cache hit,
   and verifiedSigned rejects the key after manifest + .minisig only.
   The brief's premise that wait() blocks on a probe round for the
   bad-key press is refuted.
3. RefreshAgents gating ran is real but second order: 109 ms unloaded,
   1.08 s at 16x single-CPU contention, exactly one probe. Moving ran
   ahead of RefreshAgents saves that amount, no more. It is the only
   wait the dev fix can remove without touching install work, but it
   must not just move the same probe wait into the final Until poll.
4. No watcher storm. With watchEvery 20 ms, probes_delta stayed 1 per
   install and max concurrency stayed 1, including at 16 hogs: the
   settling lock and the probe cache absorb the watcher. Do not spend
   the fix here.
5. The final polling Until is 1 ms in every run, because RefreshAgents
   already ran before wait() returned. Tightening it to an event gains
   nothing as the code stands; it only becomes a cost if ran is moved
   ahead of RefreshAgents.

## Why CI hit 60 s, and what is already fixed on current main

At the failing commit 84c2a91f the test used t.TempDir() (disk, not
/dev/shm), testDetector bounded every probe at 3 s, and testwait.Recv
honored a hard 60 s limit. Current main already has ShmDir for the
install tree, deadline-based waits, and a probe bound to the test
deadline. The last change reintroduces an unbounded file_to_ran: a
probe that starves now blocks ran for minutes instead of returning a
transient row after 3 s. A dev fix should bound the probe for this
test (TimeoutOf, as TestReleaseInstallShowsWhatItInstalled already
does with d.Timeout) or move ran ahead of RefreshAgents, and should
attack press_to_file only where it is redundant (the second install
re-downloads and re-extracts the same archive), not by weakening
verification.
EOF
grep -q 'press_to_file is 7x to 11x' "$OUT/attribution.md"
grep -q 'The bad-key refusal is free' "$OUT/attribution.md"
grep -q 'No watcher storm' "$OUT/attribution.md"
wc -l "$OUT/attribution.md"
```
