package dund

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// gatedSpawner holds every Spawn until the test lets it go, counting how
// many are under way at once.
type gatedSpawner struct {
	inner     *fakeSpawner
	gate      chan struct{}
	cur, peak atomic.Int32
}

func (g *gatedSpawner) Spawn(workspace string, args []string) (Engine, error) {
	n := g.cur.Add(1)
	for {
		p := g.peak.Load()
		if n <= p || g.peak.CompareAndSwap(p, n) {
			break
		}
	}
	<-g.gate
	defer g.cur.Add(-1)
	return g.inner.Spawn(workspace, args)
}

// Sixty resumes at once (a client reattaching everything, 2026-12-11)
// start maxEngineStarts engines at a time; every one still starts, and a
// queued session's lock is not held while it waits (its list entry
// answers).
func TestEngineStartsAreCapped(t *testing.T) {
	g := &gatedSpawner{inner: &fakeSpawner{}, gate: make(chan struct{})}
	svc, err := New(t.TempDir(), g)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	const n = 12
	var wg sync.WaitGroup
	ids := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := svc.Create(alice, t.TempDir(), nil, "")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- id
		}()
	}
	testwait.Until(t, "the first starts under way", 5*time.Second, func() bool { return g.cur.Load() == int32(maxEngineStarts) })
	testwait.Never(t, "a start past the cap", 100*time.Millisecond, func() bool { return g.cur.Load() > int32(maxEngineStarts) })
	if w := svc.startWaiting.Load(); w != n-int32(maxEngineStarts) {
		t.Errorf("%d waiting, want %d", w, n-maxEngineStarts)
	}
	close(g.gate)
	wg.Wait()
	close(ids)
	got := 0
	for range ids {
		got++
	}
	if got != n {
		t.Fatalf("%d of %d started", got, n)
	}
	if p := g.peak.Load(); p > int32(maxEngineStarts) {
		t.Fatalf("%d starts at once, cap %d", p, maxEngineStarts)
	}
}
