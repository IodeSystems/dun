package dund

import (
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/std/testwait"
)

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
	st := watchModel(t, svc)
	_ = st
	oldSettle := modelFileSettle
	modelFileSettle = 20 * time.Millisecond
	defer func() { modelFileSettle = oldSettle }()
	f := svc.models.files
	if f == nil {
		t.Fatal("no file watch")
	}
	plan := harness.PlanFile(harness.SessionFile(ws, id))
	testwait.Until(t, "the model settled", 0, func() bool { svc.models.deriveAll(); return !svc.models.reads.stale() })
	base := svc.models.derives.Load()
	ev := fsnotify.Event{Name: plan, Op: fsnotify.Write}
	f.event(ev)
	testwait.Until(t, "the first look derives", 0, func() bool { return svc.models.derives.Load() > base })
	// The duplicate event for the same write, processed after the first
	// timer fired: wait well past a fresh timer plus the hub's settle.
	f.event(ev)
	<-time.NewTimer(300 * time.Millisecond).C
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
