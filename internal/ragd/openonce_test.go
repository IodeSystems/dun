package ragd

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/iodesystems/raglit"
	"github.com/iodesystems/std/testwait"
)

// An index's open runs off h.mu (openOnce): one held in its sqlite write
// (a starved disk's fsync, here a gate) blocks no call for another index,
// nor Close's lock; a second caller for the same index waits for that one
// open, not a second; Close waits for it off the lock, and it ends
// stopping, its store closed.
func TestAnOpenInFlightBlocksNoOtherIndexNorClose(t *testing.T) {
	h, err := Open(t.TempDir(), Roles{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	slow, err := Name("slow", "docs")
	if err != nil {
		t.Fatal(err)
	}
	fast, _ := Name("fast", "docs")
	other, _ := Name("other", "docs")
	gate, entered := make(chan struct{}), make(chan struct{})
	var slowOpens atomic.Int32
	old := openHome
	openHome = func(home raglit.Home) (*raglit.Store, error) {
		if home == raglit.Home(h.root+"/"+slow) {
			if slowOpens.Add(1) == 1 {
				close(entered)
			}
			<-gate
		}
		return old(home)
	}
	t.Cleanup(func() { openHome = old })
	released := false
	release := func() {
		if !released {
			released = true
			close(gate)
		}
	}
	t.Cleanup(release)

	type res struct {
		st  *raglit.Store
		err error
	}
	first, second := make(chan res, 1), make(chan res, 1)
	go func() { st, err := h.store(slow, true); first <- res{st, err} }()
	select {
	case <-entered:
	case <-testwait.After(t):
		t.Fatal("the slow open never began")
	}
	go func() { st, err := h.store(slow, true); second <- res{st, err} }()

	if st, err := h.store(fast, true); err != nil || st == nil {
		t.Fatalf("another index, with an open in flight: %v %v", st, err)
	}
	closed := make(chan bool, 1)
	go func() { closed <- h.Close(0) }()
	// Close took the lock and let it go: a new open is refused, and the
	// lock is free for a read.
	testwait.Until(t, "Close begun", 0, func() bool {
		_, err := h.store(other, true)
		return errors.Is(err, errStopping)
	})
	if _, err := h.Existing(fast); err != nil {
		t.Fatalf("an open index, while Close waits: %v", err)
	}
	select {
	case <-closed:
		t.Fatal("Close returned with an open in flight")
	default:
	}
	release()
	for _, ch := range []chan res{first, second} {
		select {
		case r := <-ch:
			if !errors.Is(r.err, errStopping) || r.st != nil {
				t.Errorf("an open across Close: %v %v", r.st, r.err)
			}
		case <-testwait.After(t):
			t.Fatal("an open never ended")
		}
	}
	select {
	case <-closed:
	case <-testwait.After(t):
		t.Fatal("Close never returned")
	}
	if n := slowOpens.Load(); n != 1 {
		t.Errorf("the slow index opened %d times, want 1", n)
	}
	if _, ok := h.stores[slow]; ok {
		t.Error("the open across Close left its store in")
	}
}
