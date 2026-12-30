package ragd

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/proto"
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

// A re-embed's sqlite writes (DropVectors, SyncEmbedModel) run off h.mu:
// one held at a gate blocks no call for another index, a second re-embed
// of the same index waits for it, and Close waits for it off the lock.
func TestAReembedInFlightBlocksNoOtherIndex(t *testing.T) {
	f := &fakeModels{dim: 8}
	url := f.serve(t)
	root, caps := t.TempDir(), t.TempDir()
	if r := probeOne(t, cfgWith(url, map[string]dunconfig.Facet{"embed": {Model: "nomic-embed-text"}}), caps, "embed"); r.Err != nil {
		t.Fatal(r.Err)
	}
	h := openWith(t, root, url, "nomic-embed-text", caps)
	ingest(t, h, proto.RagIngest{Project: "p", Index: "docs", Path: writeDoc(t, "a.md", "The harbor pilot logged a zeppelin sighting.\n")})
	held := storeOf(t, h, "p/docs")
	gate, entered := make(chan struct{}), make(chan struct{})
	var drops atomic.Int32
	old := dropVectors
	dropVectors = func(st *raglit.Store) (int, error) {
		if st == held {
			if drops.Add(1) == 1 {
				close(entered)
			}
			<-gate
		}
		return old(st)
	}
	t.Cleanup(func() { dropVectors = old })
	released := false
	release := func() {
		if !released {
			released = true
			close(gate)
		}
	}
	t.Cleanup(release)

	first, second := make(chan error, 1), make(chan error, 1)
	go func() { _, err := h.Reembed(proto.RagReembed{Project: "p", Index: "docs"}); first <- err }()
	select {
	case <-entered:
	case <-testwait.After(t):
		t.Fatal("the re-embed never began")
	}
	go func() { _, err := h.Reembed(proto.RagReembed{Project: "p", Index: "docs"}); second <- err }()
	ingest(t, h, proto.RagIngest{Index: "memories", Path: writeDoc(t, "b.md", "narwhal tusk survey\n")})
	if got := search(t, h, proto.RagSearch{Index: "memories", Query: "narwhal"}); len(got.Hits) == 0 {
		t.Fatalf("another index, with a re-embed held: %+v", got)
	}
	if n := drops.Load(); n != 1 {
		t.Fatalf("%d drops in flight on one index, want 1", n)
	}
	release()
	for _, ch := range []chan error{first, second} {
		select {
		case err := <-ch:
			if err != nil {
				t.Errorf("re-embed: %v", err)
			}
		case <-testwait.After(t):
			t.Fatal("a re-embed never ended")
		}
	}
	if n := drops.Load(); n != 2 {
		t.Errorf("%d drops, want 2: the second re-embed after the first", n)
	}
	h.Close(time.Second)
}
