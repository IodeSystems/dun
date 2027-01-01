package dund

import (
	"os"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/std/testwait"
)

// settleModel derives until no file timer is pending and nothing is
// stale, outwaiting several file settles first. A pending timer is
// not stale yet, so !stale alone can settle before its look marks
// anything, and that look can then derive inside a window counted
// after the baseline. An event delivered to the watcher channel but
// not yet processed by f.run leaves no timer and no stale mark
// either, so the outwait is what drains it: the session's start
// events are all already made when this is called. A timer stays
// listed while its look hashes the file, so an empty map means no
// look is in flight either.
func settleModel(t *testing.T, svc *Service) {
	t.Helper()
	f := svc.models.files
	if f == nil {
		t.Fatal("no file watch")
	}
	start := time.Now()
	testwait.Until(t, "the model settled", 0, func() bool {
		svc.models.deriveAll()
		f.mu.Lock()
		pending := len(f.timers) > 0
		f.mu.Unlock()
		return time.Since(start) >= 10*modelFileSettle && !pending && !svc.models.reads.stale()
	})
}

// A single write of a plan file can reach fsnotify as two WRITE events
// (measured: one WriteFile gave two, the next gave one). The file watch
// coalesces events processed before its timer fires, but a second event
// processed after the first timer has fired sets a fresh timer and
// dirties the plan again, so the hub derives twice for one write.
// The second event for an unchanged file must not derive again, and a
// real change after it must still derive.
func TestModelFilesDuplicateEventForUnchangedPlanDerivesNothing(t *testing.T) {
	svc, _, _ := newSvc(t)
	ws := t.TempDir()
	id, err := svc.Create(alice, ws, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	writePlan(t, ws, id, "doing")
	_ = watchModel(t, svc)
	f := svc.models.files
	if f == nil {
		t.Fatal("no file watch")
	}
	plan := harness.PlanFile(harness.SessionFile(ws, id))
	settleModel(t, svc)
	base := svc.models.derives.Load()
	ev := fsnotify.Event{Name: plan, Op: fsnotify.Write}
	f.event(ev)
	testwait.Until(t, "the first look derives", 0, func() bool { return svc.models.derives.Load() > base })
	// The duplicate event for the same write, processed after the first
	// timer fired. A negative assertion has no event to wait on: the
	// absence of a derivation. Wait via testwait until the duplicate's
	// timer has fired (no pending timer for the file) and the hub has
	// had well past its settle to derive from it, then count.
	f.event(ev)
	testwait.Until(t, "the duplicate look settles", 0, func() bool {
		f.mu.Lock()
		pending := len(f.timers) > 0
		f.mu.Unlock()
		return !pending
	})
	start := time.Now()
	testwait.Until(t, "past the hub settle for the duplicate", 0, func() bool {
		return time.Since(start) >= 10*modelSettle && !svc.models.reads.stale()
	})
	if got := svc.models.derives.Load(); got != base+1 {
		t.Fatalf("%d derivations for one write, want 1", got-base)
	}
	if svc.models.reads.stale() {
		t.Fatal("stale after a duplicate event for an unchanged plan")
	}
	// A real change still derives.
	writePlan(t, ws, id, "blocked")
	f.event(ev)
	testwait.Until(t, "the changed plan derives", 0, func() bool { return svc.models.derives.Load() > base+1 })
}

// A rewrite that keeps the file's size and modification time but
// changes its bytes still derives. Size and mtime do not discriminate
// a change: this test fails against a size+mtime seen-mark, which
// suppresses the rewrite forever, and passes against a content hash.
func TestModelFilesSameSizeSameMtimeRewriteDerives(t *testing.T) {
	svc, _, _ := newSvc(t)
	ws := t.TempDir()
	id, err := svc.Create(alice, ws, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	writePlan(t, ws, id, "doing")
	_ = watchModel(t, svc)
	f := svc.models.files
	if f == nil {
		t.Fatal("no file watch")
	}
	plan := harness.PlanFile(harness.SessionFile(ws, id))
	settleModel(t, svc)
	base := svc.models.derives.Load()
	ev := fsnotify.Event{Name: plan, Op: fsnotify.Write}
	f.event(ev)
	testwait.Until(t, "the first look derives", 0, func() bool { return svc.models.derives.Load() > base })

	b, err := os.ReadFile(plan)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(plan)
	if err != nil {
		t.Fatal(err)
	}
	// Change one byte, keeping length: a title word, not JSON syntax.
	changed := make([]byte, len(b))
	copy(changed, b)
	idx := -1
	for i := 0; i+4 <= len(changed); i++ {
		if string(changed[i:i+4]) == "Hero" {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("no Hero in plan to change")
	}
	changed[idx] = 'X'
	if err := os.WriteFile(plan, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(plan, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	st2, err := os.Stat(plan)
	if err != nil {
		t.Fatal(err)
	}
	if st2.Size() != st.Size() || !st2.ModTime().Equal(st.ModTime()) {
		t.Fatalf("precondition: size/mtime moved: %v -> %v", st, st2)
	}
	f.event(ev)
	testwait.Until(t, "the same-size/same-mtime rewrite derives", 0, func() bool {
		return svc.models.derives.Load() > base+1
	})
}
