package dund

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// TestPlanSlots_SixteenOwnersTimestampedDiag mirrors
// TestPlanSlots_SixteenOwnersRunThreeAtOnce, with one clock over every
// fact the flake turns on: when each spawn returns, when the queue's
// held set changes (decide marks held before it launches a start, so a
// first HeldSince appearance is admission order), when spawnArgs gains
// an id (start-goroutine order), when the poll returns, and when the
// gate closes. A held loss of a first-three id strictly before the poll
// return (gate still closed) is a yield or a start-failure drop before
// observation; a first held appearance out of spawn order is decide
// order. On mismatch the whole timestamped trace is the failure.
func TestPlanSlots_SixteenOwnersTimestampedDiag(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.gate = gate
	sp.mu.Unlock()
	t0 := time.Now()
	type sample struct {
		held, spawned []string
		gateClosed    bool
	}
	var samples []sample
	gateClosed := false
	var mu sync.Mutex
	var events []string
	rec := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, fmt.Sprintf("t=+%s "+format, append([]any{time.Since(t0).Round(time.Microsecond)}, args...)...))
	}
	heldKey := func(m map[string]time.Time) string {
		ids := make([]string, 0, len(m))
		for id := range m {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return fmt.Sprintf("%v", ids)
	}
	spawnedKey := func() string {
		var ids []string
		for _, a := range sp.spawnArgs() {
			if i := slices.Index(a, "--resume"); i >= 0 {
				ids = append(ids, a[i+1])
			}
		}
		return fmt.Sprintf("%v", ids)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		lastHeld, lastSpawn := "\x00", "\x00"
		tick := time.NewTicker(200 * time.Microsecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			h, s := heldKey(svc.plans.HeldSince()), spawnedKey()
			if h != lastHeld || s != lastSpawn {
				rec("sample held=%s spawned=%s", h, s)
				lastHeld, lastSpawn = h, s
				mu.Lock()
				var heldIDs, spawnedIDs []string
				for id := range svc.plans.HeldSince() {
					heldIDs = append(heldIDs, id)
				}
				for _, a := range sp.spawnArgs() {
					if i := slices.Index(a, "--resume"); i >= 0 {
						spawnedIDs = append(spawnedIDs, a[i+1])
					}
				}
				samples = append(samples, sample{held: heldIDs, spawned: spawnedIDs, gateClosed: gateClosed})
				mu.Unlock()
			}
		}
	}()
	var ids []string
	for range 16 {
		ids = append(ids, spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()}).ID)
		rec("spawn returned id=%s held=%s spawned=%s", ids[len(ids)-1], heldKey(svc.plans.HeldSince()), spawnedKey())
	}
	var started []string
	testwait.Until(t, "three owners started", 0, func() bool {
		started = nil
		for _, a := range sp.spawnArgs() {
			if i := slices.Index(a, "--resume"); i >= 0 && slices.Contains(ids, a[i+1]) {
				started = append(started, a[i+1])
			}
		}
		return len(started) >= 3
	})
	pollReturn := time.Since(t0).Round(time.Microsecond)
	heldAtPoll := svc.plans.HeldSince()
	rec("poll returned started=%q held=%s", started, heldKey(heldAtPoll))
	var heldIDs []string
	for id := range heldAtPoll {
		heldIDs = append(heldIDs, id)
	}
	sort.Strings(heldIDs)
	// Strictly increasing in spawn order: equal stamps fall back to the
	// id in decide, and ids sort out of spawn order past "-9".
	stampsOrdered := heldAtPoll[ids[1]].After(heldAtPoll[ids[0]]) && heldAtPoll[ids[2]].After(heldAtPoll[ids[1]])
	if !slices.Equal(heldIDs, slices.Sorted(slices.Values(ids[:3]))) ||
		!stampsOrdered ||
		!slices.Equal(slices.Sorted(slices.Values(started)), slices.Sorted(slices.Values(ids[:3]))) {
		mu.Lock()
		trace := fmt.Sprintf("pollReturn=+%s gate=closed heldAtPoll=%v firstThree=%q started=%q\ntrace:\n", pollReturn, heldIDs, ids[:3], started)
		for _, e := range events {
			trace += e + "\n"
		}
		mu.Unlock()
		_ = os.WriteFile("diag-trace.log", []byte(trace), 0o600)
		close(stop)
		wg.Wait()
		t.Fatalf("%s", trace)
	}
	mu.Lock()
	gateClosed = true
	mu.Unlock()
	close(gate)
	rec("gate closed held=%s spawned=%s", heldKey(svc.plans.HeldSince()), spawnedKey())
	// Any fourth held or spawned id before the gate closed is a turnover
	// while the first three engines were still gated, even if the poll
	// returned before that spawn was recorded.
	mu.Lock()
	preGate := []sample{}
	for _, s := range samples {
		if s.gateClosed {
			break
		}
		for _, id := range append(append([]string{}, s.held...), s.spawned...) {
			if !slices.Contains(ids[:3], id) && len(s.spawned) >= 3 {
				preGate = append(preGate, s)
				break
			}
		}
	}
	if len(preGate) > 0 {
		trace := fmt.Sprintf("pre-gate turnover: first sample held=%v spawned=%v firstThree=%q\n", preGate[0].held, preGate[0].spawned, ids[:3])
		for _, e := range events {
			trace += e + "\n"
		}
		mu.Unlock()
		_ = os.WriteFile("diag-trace.log", []byte(trace), 0o600)
		close(stop)
		wg.Wait()
		t.Fatalf("%s", trace)
	}
	mu.Unlock()
	if !testwait.Eventually(t, func() bool {
		for _, id := range ids {
			if !kickedOff(sp, id) {
				return false
			}
		}
		return true
	}) {
		t.Fatal("not every owner got its kickoff")
	}
	close(stop)
	wg.Wait()
	if m := sp.most.Load(); m > 3 || m < 1 {
		t.Fatalf("owner engines at once: %d, want at most 3", m)
	}
}
