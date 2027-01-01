package dund

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// TestPlanSlots_SixteenOwnersTimestampedDiag mirrors
// TestPlanSlots_SixteenOwnersRunThreeAtOnce and discriminates the three
// layers a first-three failure can come from, on one monotonic clock:
//
//   - (a) decide order: the first sample at which three owners hold is
//     not the first three spawned (by spawn rank, never by string sort:
//     "-10" sorts before "-2"), or their held stamps are not strictly
//     increasing in spawn rank (equal stamps fall back to the id in
//     decide).
//   - (b) pre-gate held loss: after that first full held set, any
//     pre-gate sample whose held set differs (a first-three id lost, a
//     fourth admitted, or a duplicate spawn) while the gate is closed.
//     Held grows only in decide, cap-checked, so a fourth admission
//     needs a held loss first; the held-set change is the signature,
//     even before a replacement spawn is recorded.
//   - (c) poll observation: held set and stamps are right at poll
//     return, yet the poll's spawnArgs list is not exactly the first
//     three (extra or duplicate): admission was right, the observed
//     start list was not.
//
// A fourth engine first seen after the gate closes is post-gate, not
// (a), (b) or (c): it is reported as such. On any failure the whole
// timestamped trace is written to diag-trace.log and failed with.
func TestPlanSlots_SixteenOwnersTimestampedDiag(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.gate = gate
	sp.mu.Unlock()
	t0 := time.Now()

	var mu sync.Mutex
	var events []string
	rec := func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, fmt.Sprintf("t=+%s "+format, append([]any{time.Since(t0).Round(time.Microsecond)}, args...)...))
	}
	type sample struct {
		at         time.Duration
		held       map[string]time.Time
		spawned    []string
		gateClosed bool
	}
	var samples []sample
	gateClosed := false
	heldKey := func(m map[string]time.Time) string {
		ids := make([]string, 0, len(m))
		for id := range m {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		var b strings.Builder
		for _, id := range ids {
			fmt.Fprintf(&b, "%s@%d;", id, m[id].UnixNano())
		}
		return b.String()
	}
	spawnedIDs := func() []string {
		var ids []string
		for _, a := range sp.spawnArgs() {
			if i := slices.Index(a, "--resume"); i >= 0 {
				ids = append(ids, a[i+1])
			}
		}
		return ids
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		lastHeld, lastSpawn := "\x00", "\x00"
		tick := time.NewTicker(100 * time.Microsecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			h, s := heldKey(svc.plans.HeldSince()), strings.Join(spawnedIDs(), ",")
			if h == lastHeld && s == lastSpawn {
				continue
			}
			lastHeld, lastSpawn = h, s
			mu.Lock()
			samples = append(samples, sample{at: time.Since(t0).Round(time.Microsecond), held: svc.plans.HeldSince(), spawned: spawnedIDs(), gateClosed: gateClosed})
			mu.Unlock()
		}
	}()

	var ids []string
	for range 16 {
		ids = append(ids, spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()}).ID)
		rec("spawn returned id=%s held=%s spawned=%q", ids[len(ids)-1], heldKey(svc.plans.HeldSince()), spawnedIDs())
	}
	rank := map[string]int{}
	for i, id := range ids {
		rank[id] = i
	}
	firstThree := func(m map[string]time.Time) bool {
		if len(m) != 3 {
			return false
		}
		for _, id := range ids[:3] {
			if _, ok := m[id]; !ok {
				return false
			}
		}
		return true
	}
	stampsStrict := func(m map[string]time.Time) bool {
		return m[ids[1]].After(m[ids[0]]) && m[ids[2]].After(m[ids[1]])
	}
	fail := func(class, why string) {
		close(stop)
		wg.Wait()
		mu.Lock()
		defer mu.Unlock()
		var b strings.Builder
		fmt.Fprintf(&b, "class=%s %s\npollHeld=%v firstThree=%q\ntrace:\n", class, why, heldKey(svc.plans.HeldSince()), ids[:3])
		for _, e := range events {
			b.WriteString(e + "\n")
		}
		for _, s := range samples {
			fmt.Fprintf(&b, "sample t=+%s gateClosed=%v held=%s spawned=%q\n", s.at, s.gateClosed, heldKey(s.held), s.spawned)
		}
		_ = os.WriteFile("diag-trace.log", []byte(b.String()), 0o600)
		t.Fatalf("%s", b.String())
	}

	var started []string
	testwait.Until(t, "three owners started", 0, func() bool {
		started = nil
		for _, id := range spawnedIDs() {
			if slices.Contains(ids, id) {
				started = append(started, id)
			}
		}
		return len(started) >= 3
	})
	pollHeld := svc.plans.HeldSince()
	rec("poll returned started=%q held=%s", started, heldKey(pollHeld))

	// (a) The first full held set, in spawn rank and strict stamp order.
	mu.Lock()
	var firstFull *sample
	for i := range samples {
		if len(samples[i].held) == 3 {
			firstFull = &samples[i]
			break
		}
	}
	mu.Unlock()
	if firstFull == nil {
		// The 100us sampler starved under load (GOMAXPROCS=1): the
		// per-spawn events and pollHeld still show the held set.
		// Judge (a) on pollHeld, not on a missing sample.
		if !firstThree(pollHeld) || !stampsStrict(pollHeld) {
			fail("(a)", fmt.Sprintf("no sample saw three held and poll held %s is not the first three in strict stamp order", heldKey(pollHeld)))
		}
	} else {
		if !firstThree(firstFull.held) {
			fail("(a)", fmt.Sprintf("first full held set %s is not the first three spawned %q", heldKey(firstFull.held), ids[:3]))
		}
		if !stampsStrict(firstFull.held) {
			fail("(a)", fmt.Sprintf("first full held stamps %s are not strictly increasing in spawn order %q", heldKey(firstFull.held), ids[:3]))
		}
	}
	// (b) Any pre-gate change of the held set after the first full set,
	// or a duplicate/extra spawn before the gate closes.
	mu.Lock()
	preGateBad := ""
	seenFirst := false
	for _, s := range samples {
		if s.gateClosed {
			break
		}
		if !seenFirst {
			if len(s.held) == 3 {
				seenFirst = true
			}
			continue
		}
		if !firstThree(s.held) {
			preGateBad = fmt.Sprintf("held set changed pre-gate to %s at t=+%s", heldKey(s.held), s.at)
			break
		}
		if dup := func() string {
			seen := map[string]int{}
			for _, id := range s.spawned {
				seen[id]++
				if seen[id] > 1 {
					return id
				}
			}
			return ""
		}(); dup != "" {
			preGateBad = fmt.Sprintf("id %s spawned twice pre-gate at t=+%s spawned=%q", dup, s.at, s.spawned)
			break
		}
	}
	mu.Unlock()
	if preGateBad != "" {
		fail("(b)", preGateBad)
	}
	// (c) Held admission right at poll, observed start list wrong.
	if !firstThree(pollHeld) || !stampsStrict(pollHeld) {
		fail("(c)", fmt.Sprintf("held at poll %s is not first three in strict stamp order, but first full set was", heldKey(pollHeld)))
	}
	if len(started) != 3 || !slices.Equal(slices.Sorted(slices.Values(started)), slices.Sorted(slices.Values(ids[:3]))) {
		fail("(c)", fmt.Sprintf("held at poll is the first three, but poll saw started=%q", started))
	}

	mu.Lock()
	gateClosed = true
	mu.Unlock()
	close(gate)
	rec("gate closed held=%s spawned=%q", heldKey(svc.plans.HeldSince()), spawnedIDs())
	if !testwait.Eventually(t, func() bool {
		for _, id := range ids {
			if !kickedOff(sp, id) {
				return false
			}
		}
		return true
	}) {
		fail("post-gate", "not every owner got its kickoff")
	}
	if m := sp.most.Load(); m > 3 || m < 1 {
		fail("post-gate", fmt.Sprintf("owner engines at once: %d, want at most 3 (held was the first three at poll, no pre-gate deviation); spawned=%q", m, spawnedIDs()))
	}
	close(stop)
	wg.Wait()
}
