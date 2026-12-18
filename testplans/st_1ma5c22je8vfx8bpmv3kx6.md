# Test plan: st_1ma5c22je8vfx8bpmv3kx6

What the finding is, and which block carries it. `TestFsProxy` itself did not
fail under the load measured here: 0 of 126 (block 3), and 0 of 6 at a lighter
load (block 2). The mechanism behind the reported payload is real and is
reproduced in block 5: the hub's `recheck` (`internal/acpgw/fshub.go:272`)
reads the file a `settle` after the event and takes any read that succeeds as
the file's new content, so a writer still between its `open(O_TRUNC)` and its
`write()` is reported as a disk change whose content is the empty string — the
payload block 5 prints, with the empty string's sha256 beside it, is exactly
what the desk's `changed()` helper would judge at `files_test.go:401`. Block 4
puts that mechanism under the load the gate runs and shows the settle the
gateway uses is longer than the gap it has to catch.

Three earlier sweeps of this are not in the plan: two were broken by the
harness rather than by the code (writing before the hub had watched the
directory, and one server per iteration held open until the test ended, which
exhausted the box's 128 inotify instances), and the third was cut by the tool's
own time bound. The inotify line they produced is a defect of its own and is
reported separately: `watchLocked` (`fshub.go:225`) counts the directory
before it creates the watcher and does not undo the count when the watcher
fails to start, so a directory whose watcher failed is never watched again.

Baseline: the machine's shape (cores, memory, go) and `TestFsProxy` alone in
`internal/acpgw`, with its cost in seconds, plus which of the package's tests
the declared 3-way shard would put it in. Everything later is measured against
this.

```sh produces=baseline.log
set -uo pipefail
echo "== env"
nproc
free -m | head -2
go version
echo "== baseline: TestFsProxy alone"
s=$(date +%s)
go test ./internal/acpgw -run '^TestFsProxy$' -count=1 -v > "$OUT/baseline.log" 2>&1
rc=$?
echo "rc=$rc elapsed=$(( $(date +%s) - s ))s"
grep -E '^(=== RUN|--- |ok|FAIL|PASS)' "$OUT/baseline.log" | head -20
echo "== TestFsProxy in the package list (shard placement)"
go test -list '.*' ./internal/acpgw | grep -n '^TestFsProxy$'
echo "total tests:"; go test -list '.*' ./internal/acpgw | grep -cE '^(Test|Benchmark|Fuzz|Example)[A-Za-z0-9_]*$'
exit $rc
```

Reproduction under load: six copies of `go test ./internal/acpgw -run
TestFsProxy` beside twelve CPU spinners, through the gate's own
`tools/parallel.sh`. This block is red exactly when a rep failed, so a
reproduction shows here and its text below; green means the load was not
enough and the next block raises it.

```sh produces=load.log
set -uo pipefail
cd "$(git rev-parse --show-toplevel)"
s=$(date +%s)
steps=()
for i in 1 2 3 4 5 6; do
  steps+=("go test ./internal/acpgw -run '^TestFsProxy\$' -count=1 -v")
done
# CPU load beside them: the declared gate runs ~15 concurrent steps, most of
# them CPU-heavy (four harness shards, three acpgw shards, the vets).
for i in 1 2 3 4 5 6 7 8 9 10 11 12; do
  steps+=("for j in 1 2; do ( while [ \$SECONDS -lt 150 ]; do :; done ) & done; wait")
done
tools/parallel.sh "${steps[@]}" > "$OUT/load.log" 2>&1
rc=$?
echo "parallel.sh rc=$rc elapsed=$(( $(date +%s) - s ))s"
echo "== per-rep verdicts"
echo "pass: $(grep -cE '^--- PASS: TestFsProxy' "$OUT/load.log")"
echo "fail: $(grep -cE '^--- FAIL: TestFsProxy' "$OUT/load.log")"
echo "== failures"
grep -B2 -A6 -E '^--- FAIL: TestFsProxy' "$OUT/load.log" | head -80
grep -E '^(FAILED|all steps)' "$OUT/load.log"
exit $rc
```

A hundred and twenty reps of `TestFsProxy` (12 processes x `-count=10`) beside
twelve spinners, through `tools/parallel.sh`, and every failing line the log
holds — the payload the desk actually received, not an inference about it.
Red here means a rep failed; the payload is printed below either way.

```sh produces=reps.log
set -uo pipefail
cd "$(git rev-parse --show-toplevel)"
s=$(date +%s)
steps=()
for i in $(seq 1 12); do
  steps+=("go test ./internal/acpgw -run '^TestFsProxy\$' -count=10 -timeout 300s -v")
done
for i in $(seq 1 12); do
  steps+=("for j in 1 2; do ( while [ \$SECONDS -lt 200 ]; do :; done ) & done; wait")
done
tools/parallel.sh "${steps[@]}" > "$OUT/reps.log" 2>&1
rc=$?
echo "parallel.sh rc=$rc elapsed=$(( $(date +%s) - s ))s"
echo "reps run:    $(grep -cE '^=== RUN   TestFsProxy$' "$OUT/reps.log")"
echo "reps passed: $(grep -cE '^--- PASS: TestFsProxy' "$OUT/reps.log")"
echo "reps failed: $(grep -cE '^--- FAIL: TestFsProxy' "$OUT/reps.log")"
echo "== every failing line in the log"
grep -nE 'files_test\.go:[0-9]+:' "$OUT/reps.log" | head -40
echo "== failure context"
grep -B4 -A10 -E '^\s+files_test\.go:4(0[0-9]|1[0-9]):' "$OUT/reps.log" | head -80
echo "== any other failure shape at all"
grep -nE 'no the |extra message|panic|DATA RACE' "$OUT/reps.log" | head -20
exit $rc
```

600 outside writes at the gateway's real 60ms settle, six processes of a hundred
each beside eight spinners, each iteration's server closed so no watcher is held
across iterations. Counts: right change, empty content, something else, nothing,
no watch at all.

```sh produces=settle60b.log
set -uo pipefail
cd "$(git rev-parse --show-toplevel)"
cat > internal/acpgw/zzspike_test.go <<'EOF'
package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSpikeSettle60 writes a.txt from outside N times at the settle the
// gateway runs with and counts what the desk's next message off the shared
// channel says: the right change, a change with empty content, something
// else, or nothing at all. Each server is closed as its iteration ends, so
// the hub's inotify watcher is not held across iterations.
func TestSpikeSettle60(t *testing.T) {
	old := settle
	settle = 60 * time.Millisecond
	defer func() { settle = old }()
	right, empty, other, none, nowatch := 0, 0, 0, 0, 0
	sample := ""
	for i := 0; i < 100; i++ {
		root, _ := tree(t)
		srv, hs := newTestServer(t)
		a := filepath.Join(root, "a.txt")
		f := dialFiles(t, hs)
		f.note("open", map[string]string{"path": a, "version": version([]byte("one\ntwo\nthree\n"))})
		deadline := time.Now().Add(20 * time.Second)
		watched := false
		for {
			srv.hub.mu.Lock()
			n, w := srv.hub.dirs[filepath.Dir(a)], srv.hub.watcher != nil
			srv.hub.mu.Unlock()
			if n > 0 && w {
				watched = true
				break
			}
			if time.Now().After(deadline) {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if !watched {
			nowatch++
			f.ws.Close()
			hs.Close()
			srv.Close()
			continue
		}
		if err := os.WriteFile(a, []byte("from outside\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var p changedParams
		select {
		case g := <-f.got:
			if g.Method != "changed" || json.Unmarshal(g.Params, &p) != nil {
				other++
				if sample == "" {
					sample = "not-a-changed " + g.Method + " " + string(g.Params)
				}
				continue
			}
		case <-time.After(2 * time.Second):
			none++
		}
		switch {
		case p.Content == "from outside\n" && p.By == "disk":
			right++
		case p.Content == "":
			empty++
			if sample == "" {
				sample = "payload " + string(spikeJSON(p))
			}
		case p.Content != "":
			other++
			if sample == "" {
				sample = "payload " + string(spikeJSON(p))
			}
		}
		f.ws.Close()
		hs.Close()
		srv.Close()
	}
	t.Logf("settle=60ms right=%d empty=%d other=%d none=%d nowatch=%d %s",
		right, empty, other, none, nowatch, sample)
}

func spikeJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
EOF
gofmt -w internal/acpgw/zzspike_test.go
go vet ./internal/acpgw > "$OUT/vet.log" 2>&1 || { cat "$OUT/vet.log"; exit 1; }
steps=()
for i in 1 2 3 4 5 6; do
  steps+=("go test ./internal/acpgw -run '^TestSpikeSettle60\$' -count=1 -v -timeout 400s")
done
for i in 1 2 3 4 5 6 7 8; do
  steps+=("for j in 1 2; do ( while [ \$SECONDS -lt 200 ]; do :; done ) & done; wait")
done
tools/parallel.sh "${steps[@]}" > "$OUT/settle60b.log" 2>&1
echo "parallel.sh rc=$?"
grep -E 'settle=60ms' "$OUT/settle60b.log"
echo "== empty-content payloads:"; grep -c '"content":"","by":"disk"' "$OUT/settle60b.log"
echo "== watcher failures:";       grep -c "couldn't initialize inotify" "$OUT/settle60b.log"
echo "== nowatch lines:";          grep -c 'nowatch=[1-9]' "$OUT/settle60b.log"
rm -f internal/acpgw/zzspike_test.go
n=$(grep -c '"content":"","by":"disk"' "$OUT/settle60b.log")
[ "$n" -eq 0 ] && exit 0 || exit 1
```

The mechanism in one block: at a settle short enough to land inside the writer's
own truncate-then-write gap the hub reports a disk change whose content is the
empty string (payload printed, and the empty string's sha256 shown beside it);
at a settle longer than that gap, the same writes are all right. This block
fails if the empty change does not reproduce at settle=0.

```sh produces=mechanism.log
set -uo pipefail
cd "$(git rev-parse --show-toplevel)"
cat > internal/acpgw/zzspike_test.go <<'EOF'
package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSpikeEmptyChange is the mechanism, not a hypothesis: at a settle short
// enough to land inside the writer's own truncate-then-write gap, the hub
// reports a disk change whose content is the empty string, and the payload is
// printed. At a settle longer than that gap the same writes are all right.
// Each server is closed as its iteration ends, so no watcher is held across
// iterations.
func TestSpikeEmptyChange(t *testing.T) {
	for _, ms := range []int{0, 1, 60} {
		old := settle
		settle = time.Duration(ms) * time.Millisecond
		empty, right := 0, 0
		var payload string
		for i := 0; i < 40; i++ {
			root, _ := tree(t)
			srv, hs := newTestServer(t)
			a := filepath.Join(root, "a.txt")
			f := dialFiles(t, hs)
			f.note("open", map[string]string{"path": a, "version": version([]byte("one\ntwo\nthree\n"))})
			deadline := time.Now().Add(20 * time.Second)
			for {
				srv.hub.mu.Lock()
				n, w := srv.hub.dirs[filepath.Dir(a)], srv.hub.watcher != nil
				srv.hub.mu.Unlock()
				if n > 0 && w {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("settle=%dms: the hub never watched %s", ms, filepath.Dir(a))
				}
				time.Sleep(time.Millisecond)
			}
			if err := os.WriteFile(a, []byte("from outside\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			var p changedParams
			select {
			case g := <-f.got:
				if g.Method != "changed" || json.Unmarshal(g.Params, &p) != nil {
					t.Fatalf("settle=%dms: %s %s", ms, g.Method, g.Params)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("settle=%dms: no change at all", ms)
			}
			if p.Content == "" {
				empty++
				if payload == "" {
					b, _ := json.Marshal(p)
					payload = string(b)
				}
			} else if p.Content == "from outside\n" && p.By == "disk" {
				right++
			}
			f.ws.Close()
			hs.Close()
			srv.Close()
		}
		settle = old
		t.Logf("settle=%-3dms right=%-3d empty=%-3d payload=%s", ms, right, empty, payload)
		if ms == 0 && empty == 0 {
			t.Errorf("settle=0ms: the empty-content change did not reproduce")
		}
		if ms > 0 && empty > 0 {
			t.Errorf("settle=%dms: %d empty-content changes", ms, empty)
		}
	}
}
EOF
gofmt -w internal/acpgw/zzspike_test.go
go test ./internal/acpgw -run '^TestSpikeEmptyChange$' -count=1 -v -timeout 300s > "$OUT/mechanism.log" 2>&1
rc=$?
echo "rc=$rc"
grep -E 'settle=|--- |^ok|^FAIL|\.go:[0-9]+:' "$OUT/mechanism.log" | head -20
echo "== sha256 of the empty string, first 16 bytes, is what version() would compute:"
printf '' | sha256sum | cut -c1-32
rm -f internal/acpgw/zzspike_test.go
exit $rc
```