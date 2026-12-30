package acpgw

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// cpuNow is this process's CPU time (the gateway's, not its agent's): a
// busy box stretches the wall clock, not this.
func cpuNow() time.Duration {
	var r syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &r)
	return time.Duration(r.Utime.Nano() + r.Stime.Nano())
}

// BenchmarkSessionLoadLong times a windowed session/load (the desk's, 400
// entries) of a session the gateway does not hold: its agent replays every
// turn (the fake's "long:N", four updates a turn) and the gateway reads
// each before it sends the window. Opening a long chat after a restart, or
// one no desk has open, waits on this. gw-cpu-ms/op: the gateway's own
// CPU, the agent's left out. heap-MiB/session: the live heap the loaded
// session adds, after a GC (the gateway's log window, mostly).
//
//	go test ./internal/acpgw/ -run XXX -bench SessionLoadLong
func BenchmarkSessionLoadLong(b *testing.B) {
	check := rawCheck
	rawCheck = nil // rawdiff_test.go's encode is not the gateway's
	b.Cleanup(func() { rawCheck = check })
	for _, turns := range []int{500, 2000, 8000} {
		b.Run(fmt.Sprint(turns), func(b *testing.B) {
			home, cwd := b.TempDir(), b.TempDir()
			env := map[string]string{fakeLoadEnv: fmt.Sprintf("long:%d", turns)}
			g := newHomeServer(b, home, env)
			d := dial(b, g.hs)
			d.init()
			sid := d.newSessionIn(cwd)
			d.promptAll(sid, "call x")
			g.stop()
			var cpu time.Duration
			var heap uint64
			b.ResetTimer()
			for b.Loop() {
				b.StopTimer()
				h0 := liveHeap()
				g := newHomeServer(b, home, env) // not held: the agent replays it
				d := dial(b, g.hs)
				d.init()
				b.StartTimer()
				c0 := cpuNow()
				id := d.requestMeta("session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}}, map[string]any{windowMetaKey: 400})
				for !isResponse(id)(d.next()) {
				}
				cpu += cpuNow() - c0
				b.StopTimer()
				if h := liveHeap(); h > h0 {
					heap = max(heap, h-h0)
				}
				g.stop()
				b.StartTimer()
			}
			b.ReportMetric(float64(cpu.Milliseconds())/float64(b.N), "gw-cpu-ms/op")
			b.ReportMetric(float64(heap)/(1<<20), "heap-MiB/session")
		})
	}
}

// liveHeap is the heap in use after a full GC.
func liveHeap() uint64 {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

// BenchmarkSessionLoadAfterW is BenchmarkSessionLoadLong for a dun
// session whose saved log has its record seqs (docs/dun-acp.md "The
// incremental load"): the agent replays only what came after W, here
// nothing, so the load is the gateway's read of its own log and the
// desk's window. The fake's record (fakerecord_test.go) has N turns,
// replayed in full once to write the log.
//
//	go test ./internal/acpgw/ -run XXX -bench SessionLoadAfterW
func BenchmarkSessionLoadAfterW(b *testing.B) {
	check := rawCheck
	rawCheck = nil // rawdiff_test.go's encode is not the gateway's
	b.Cleanup(func() { rawCheck = check })
	for _, turns := range []int{2000, 8000} {
		b.Run(fmt.Sprint(turns), func(b *testing.B) {
			home, cwd := b.TempDir(), b.TempDir()
			record := filepath.Join(b.TempDir(), "record")
			var ids strings.Builder
			for i := 0; i < turns; i++ {
				fmt.Fprintf(&ids, "c%d\n", i)
			}
			if err := os.WriteFile(record, []byte(ids.String()), 0o600); err != nil {
				b.Fatal(err)
			}
			env := map[string]string{fakeLoadEnv: "1", fakeRecordEnv: record}
			g := newHomeServer(b, home, env)
			d := dial(b, g.hs)
			d.init()
			sid := d.newSessionIn(cwd)
			g.stop()
			load := func() {
				g := newHomeServer(b, home, env)
				d := dial(b, g.hs)
				d.init()
				id := d.requestMeta("session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}}, map[string]any{windowMetaKey: 400})
				for !isResponse(id)(d.next()) {
				}
				g.stop()
			}
			load() // the full replay: the log now has every turn and W
			var cpu time.Duration
			var heap uint64
			b.ResetTimer()
			for b.Loop() {
				b.StopTimer()
				h0 := liveHeap()
				g := newHomeServer(b, home, env)
				d := dial(b, g.hs)
				d.init()
				b.StartTimer()
				c0 := cpuNow()
				id := d.requestMeta("session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}}, map[string]any{windowMetaKey: 400})
				for !isResponse(id)(d.next()) {
				}
				cpu += cpuNow() - c0
				b.StopTimer()
				if h := liveHeap(); h > h0 {
					heap = max(heap, h-h0)
				}
				g.stop()
				b.StartTimer()
			}
			b.ReportMetric(float64(cpu.Milliseconds())/float64(b.N), "gw-cpu-ms/op")
			b.ReportMetric(float64(heap)/(1<<20), "heap-MiB/session")
		})
		// The reference: the same load of a session the gateway holds (a
		// desk had it open), answered from memory.
		b.Run(fmt.Sprintf("held-%d", turns), func(b *testing.B) {
			home, cwd := b.TempDir(), b.TempDir()
			record := filepath.Join(b.TempDir(), "record")
			var ids strings.Builder
			for i := 0; i < turns; i++ {
				fmt.Fprintf(&ids, "c%d\n", i)
			}
			if err := os.WriteFile(record, []byte(ids.String()), 0o600); err != nil {
				b.Fatal(err)
			}
			env := map[string]string{fakeLoadEnv: "1", fakeRecordEnv: record}
			g := newHomeServer(b, home, env)
			d := dial(b, g.hs)
			d.init()
			sid := d.newSessionIn(cwd)
			g.stop()
			g = newHomeServer(b, home, env)
			load := func() {
				d := dial(b, g.hs)
				d.init()
				id := d.requestMeta("session/load", map[string]any{"sessionId": sid, "cwd": cwd, "mcpServers": []any{}}, map[string]any{windowMetaKey: 400})
				for !isResponse(id)(d.next()) {
				}
			}
			load() // the full replay: the gateway holds the session now
			var cpu time.Duration
			b.ResetTimer()
			for b.Loop() {
				c0 := cpuNow()
				load()
				cpu += cpuNow() - c0
			}
			b.ReportMetric(float64(cpu.Milliseconds())/float64(b.N), "gw-cpu-ms/op")
		})
	}
}
