# Test plan: st_1mb9b0x75eh45bnsqsm6ws

Prescribed reproduction: TestWatcher_SaveAppliesOrErrors under load, -count=200 -race, at the branch tip. Counts runs and failures; fails the block if go test fails.

```sh produces=out.log
set -e
go version > "$OUT/out.log" 2>&1
bin/oom-pick-me -- go test ./internal/plansvc/ -run TestWatcher_SaveAppliesOrErrors -count=200 -race -v >> "$OUT/out.log" 2>&1 || { tail -100 "$OUT/out.log"; exit 1; }
echo "runs=$(grep -c '^=== RUN   TestWatcher_SaveAppliesOrErrors' "$OUT/out.log") fails=$(grep -c '^--- FAIL' "$OUT/out.log" || true)" | tee -a "$OUT/out.log"
grep -E '^(--- FAIL|FAIL|ok )' "$OUT/out.log" | head -20 | tee -a "$OUT/out.log"
```

Deterministic repro A: interpose a save between put's base read and WriteAtomic's rename by watching for put's temp file. The repro test expects the save preserved; the block passes only if it fails with DROPPED.

```sh produces=out.log
cat > internal/plansvc/repro_put_test.go <<'EOF'
package plansvc

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Research repro: put's base read, then WriteAtomic's rename. A save
// landing between the read and the rename is overwritten, f.last is set
// to the written text, and the follow-up Look sees file == last.
func TestReproPutOverwrite(t *testing.T) {
	s := &Service{Store: &MapStore{}, Runner: shRunner}
	w, path := watched(t, s)
	save(t, path, watchPlan)
	w.Look("p")
	base := read(t, path)
	if !strings.Contains(base, "| 2 | todo | test | 1 |") {
		t.Fatalf("first save not applied: %s", base)
	}
	f := w.file("p")
	bad := strings.Replace(base, "needs: 1", "needs: 9", 1)
	newText := base + strings.Repeat("\n<!-- pad -->\n", 200000)
	seen := make(chan struct{})
	var seenOnce atomic.Bool
	go func() {
		for !seenOnce.Load() {
			ents, _ := os.ReadDir(filepath.Dir(path))
			for _, e := range ents {
				if strings.HasPrefix(e.Name(), "."+filepath.Base(path)+".tmp-") {
					seenOnce.Store(true)
					close(seen)
					return
				}
			}
		}
	}()
	done := make(chan error, 1)
	f.write.Lock()
	go func() { done <- w.put(f, newText, &base, true) }()
	<-seen // put has read base and created its temp file; rename pending
	save(t, path, bad)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f.write.Unlock()
	got := read(t, path)
	if !strings.Contains(got, "needs: 9") {
		t.Fatalf("DROPPED: save landing between put's base read and rename was overwritten; file has needs:9=%v, last==written=%v, len=%d", strings.Contains(got, "needs: 9"), f.last == newText, len(got))
	}
	_ = time.Now()
}
EOF
set +e
go test ./internal/plansvc/ -run TestReproPutOverwrite -count=1 -race -v > "$OUT/out.log" 2>&1
st=$?
set -e
rm internal/plansvc/repro_put_test.go
cat "$OUT/out.log"
if [ "$st" -eq 0 ]; then echo "REPRO PASSED: save preserved (no drop)"; exit 1; fi
grep -q DROPPED "$OUT/out.log" || { echo "repro failed for another reason"; exit 1; }
echo "REPRO CONFIRMED: put read-then-rename dropped the save"
```

Deterministic repro B: hook Service.Changed (runs just before w.changed) to land a needs:9 save during ApplyText. The repro test expects needs:9 and errors:1 after two Looks; the block passes only if it fails with DROPPED.

```sh produces=out.log
cat > internal/plansvc/repro_changed_test.go <<'EOF'
package plansvc

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Research repro: a save landing during Look's ApplyText, just before
// w.changed reads the file, is patched back by changed() (applied=false
// still writes), so its own Look applies the patched, valid text.
func TestReproChangedPatchesLaterSave(t *testing.T) {
	s := &Service{Store: &MapStore{}, Runner: shRunner}
	path := filepath.Join(SessionDir(t.TempDir(), "claude", "s1"), PlanName)
	var once sync.Once
	s.Changed = func(plan string, before, after *taskgraph.Graph) {
		once.Do(func() {
			bad := strings.Replace(watchPlan, "needs: 1", "needs: 9", 1)
			if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
				t.Error(err)
			}
		})
	}
	w := NewWatcher(s)
	t.Cleanup(w.Close)
	if err := w.Watch("p", path, "p"); err != nil {
		t.Fatal(err)
	}
	save(t, path, watchPlan)
	w.Look("p")
	w.Look("p") // the later save's own look, as its timer would run it
	got := read(t, path)
	if !strings.Contains(got, "needs: 9") || !strings.Contains(got, "errors: 1") {
		t.Fatalf("DROPPED: later save patched away by changed(): needs:9=%v errors:1=%v\n%s", strings.Contains(got, "needs: 9"), strings.Contains(got, "errors: 1"), got)
	}
}
EOF
set +e
go test ./internal/plansvc/ -run TestReproChangedPatchesLaterSave -count=1 -race -v > "$OUT/out.log" 2>&1
st=$?
set -e
rm internal/plansvc/repro_changed_test.go
cat "$OUT/out.log"
if [ "$st" -eq 0 ]; then echo "REPRO PASSED: later save preserved"; exit 1; fi
grep -q DROPPED "$OUT/out.log" || { echo "repro failed for another reason"; exit 1; }
echo "REPRO CONFIRMED: changed() patched the later save away"
```

Corrected deterministic repro B: hook Service.Changed (runs just before w.changed) to land a needs:9 save during ApplyText. Block passes only if the repro test fails with DROPPED.

```sh produces=out.log
cat > internal/plansvc/repro_changed_test.go <<'EOF'
package plansvc

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Research repro: a save landing during Look's ApplyText, just before
// w.changed reads the file, is patched back by changed() (applied=false
// still writes), so its own Look applies the patched, valid text.
func TestReproChangedPatchesLaterSave(t *testing.T) {
	s := &Service{Store: &MapStore{}, Runner: shRunner}
	path := filepath.Join(SessionDir(t.TempDir(), "claude", "s1"), PlanName)
	var once sync.Once
	s.Changed = func(plan string, before, after *taskgraph.Graph) {
		once.Do(func() {
			bad := strings.Replace(watchPlan, "needs: 1", "needs: 9", 1)
			if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
				t.Error(err)
			}
		})
	}
	w := NewWatcher(s)
	t.Cleanup(w.Close)
	if err := w.Watch("p", path, "p"); err != nil {
		t.Fatal(err)
	}
	save(t, path, watchPlan)
	w.Look("p")
	w.Look("p") // the later save's own look, as its timer would run it
	got := read(t, path)
	if !strings.Contains(got, "needs: 9") || !strings.Contains(got, "errors: 1") {
		t.Fatalf("DROPPED: later save patched away by changed(): needs:9=%v errors:1=%v\n%s", strings.Contains(got, "needs: 9"), strings.Contains(got, "errors: 1"), got)
	}
}
EOF
set +e
go test ./internal/plansvc/ -run TestReproChangedPatchesLaterSave -count=1 -race -v > "$OUT/out.log" 2>&1
st=$?
set -e
rm internal/plansvc/repro_changed_test.go
cat "$OUT/out.log"
if [ "$st" -eq 0 ]; then echo "REPRO PASSED: later save preserved"; exit 1; fi
grep -q DROPPED "$OUT/out.log" || { echo "repro failed for another reason"; exit 1; }
echo "REPRO CONFIRMED: changed() patched the later save away"
```

Probe C: does Reset on an expired AfterFunc whose callback is blocked on w.mu cancel the pending Look? Counts callbacks (0=lost, 1=one, 2=duplicate). Always reports the count; the probe test itself passes.

```sh produces=out.log
cat > internal/plansvc/repro_timer_test.go <<'EOF'
package plansvc

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Probe: replicate event()'s timer shape. Callback blocks on mu after
// expiry; a second event Resets the still-mapped timer while the
// callback is blocked. Count callbacks: 0 = Reset cancelled the pending
// callback (a Look lost), 1 = one Look, 2 = duplicate Look.
func TestProbeTimerResetAfterExpiry(t *testing.T) {
	var mu sync.Mutex
	var count atomic.Int32
	timers := map[string]*time.Timer{}
	mk := func() {
		timers["p"] = time.AfterFunc(30*time.Millisecond, func() {
			mu.Lock()
			delete(timers, "p")
			mu.Unlock()
			count.Add(1)
		})
	}
	mu.Lock() // hold mu so the fired callback blocks on mu, entry still mapped
	mk()
	time.Sleep(60 * time.Millisecond)
	timers["p"].Reset(30 * time.Millisecond) // event() while callback blocked
	mu.Unlock()
	time.Sleep(120 * time.Millisecond)
	t.Logf("PROBE callbacks=%d", count.Load())
}
EOF
set -e
go test ./internal/plansvc/ -run TestProbeTimerResetAfterExpiry -count=1 -race -v > "$OUT/out.log" 2>&1 || true
rm internal/plansvc/repro_timer_test.go
cat "$OUT/out.log"
grep -E 'PROBE callbacks=[0-9]+' "$OUT/out.log" | tee -a "$OUT/out.log"
```
