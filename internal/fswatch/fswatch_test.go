package fswatch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/std/testwait"
)

// events is what a Watch sent, by file.
type events struct {
	mu  sync.Mutex
	got []fsnotify.Event
}

func (e *events) add(ev fsnotify.Event) { e.mu.Lock(); defer e.mu.Unlock(); e.got = append(e.got, ev) }

func (e *events) has(name string, op fsnotify.Op) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ev := range e.got {
		if ev.Name == name && ev.Has(op) {
			return true
		}
	}
	return false
}

func (e *events) count(name string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, ev := range e.got {
		if ev.Name == name {
			n++
		}
	}
	return n
}

// write writes path whole, by a rename: a read never falls between an
// in-place write's truncate and its bytes (two changes, two events).
func write(t *testing.T, path, text string) {
	t.Helper()
	if err := fsutil.WriteAtomic(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A box out of inotify instances: the named files are read on the timer,
// each change sent as the event a watch would send (a new file Create, an
// edit Write, a removal Remove), a file not named or not changed sends
// none. Once the watch can be made it is (Watched told, Err nil), a change
// made meanwhile is still sent, and the next edit comes by fsnotify.
func TestNoInotifyReadsThenWatches(t *testing.T) {
	t.Parallel()
	var can atomic.Bool
	var watched atomic.Bool
	var e events
	w := New(Options{
		New: func() (*fsnotify.Watcher, error) {
			if !can.Load() {
				return nil, errors.New("couldn't initialize inotify: too many open files")
			}
			return fsnotify.NewWatcher()
		},
		Look:    5 * time.Millisecond, // the read stands in for the watch's events: this test is of it
		Event:   e.add,
		Watched: func() { watched.Store(true) },
	})
	t.Cleanup(w.Close)
	if w.Err() == nil {
		t.Fatal("watched with no inotify")
	}
	dir := t.TempDir()
	a, b, other := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json"), filepath.Join(dir, "other")
	write(t, b, "1")
	for _, p := range []string{a, b, filepath.Join(dir, "gone", "c.json")} {
		if err := w.Add(p); err != nil {
			t.Fatalf("add %s with no watch: %v", p, err)
		}
	}
	write(t, a, "1")
	testwait.Until(t, "a's create read", 0, func() bool { return e.has(a, fsnotify.Create) })
	write(t, b, "2")
	testwait.Until(t, "b's write read", 0, func() bool { return e.has(b, fsnotify.Write) })
	write(t, other, "x")
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "a's remove read", 0, func() bool { return e.has(a, fsnotify.Remove) })
	if o, n := e.count(other), e.count(b); o != 0 || n != 1 {
		t.Fatalf("a file not named, or not changed, sent events: other %d, b %d (want 0, 1)", o, n)
	}

	can.Store(true)
	write(t, b, "3") // between reads: the last read, or the watch, sends it
	testwait.Until(t, "the watch made", 0, func() bool { return w.Err() == nil && watched.Load() })
	testwait.Until(t, "b's change made before the watch", 0, func() bool { return e.count(b) >= 2 })
	n := e.count(b)
	write(t, b, "4")
	testwait.Until(t, "b's write by its event", 0, func() bool { return e.count(b) > n })
}

// A Watch with inotify sends fsnotify's events from each named file's
// directory; a directory not there is an error, and Add again once it is
// watches it.
func TestWatchedAddsDirectories(t *testing.T) {
	t.Parallel()
	var e events
	w := New(Options{Event: e.add})
	t.Cleanup(w.Close)
	if err := w.Err(); err != nil {
		t.Fatalf("no inotify instance: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "d")
	p := filepath.Join(dir, "f.json")
	if err := w.Add(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("add in a missing directory: %v", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(p); err != nil {
		t.Fatal(err)
	}
	write(t, p, "1")
	testwait.Until(t, "the file's event", 0, func() bool { return e.count(p) > 0 })
}

// A box out of inotify watches (max_user_watches: Add fails ENOSPC): the
// watch is made, but a directory it cannot add is read on the timer, said
// by Err; a directory it can add sends fsnotify's events meanwhile. Once
// the add can be done it is: Err nil, Watched told, and the next edit
// comes by its event.
func TestNoWatchOfADirectoryReadsIt(t *testing.T) {
	t.Parallel()
	full, ok := t.TempDir(), t.TempDir()
	var can, watched atomic.Bool
	var e events
	w := New(Options{
		AddDir: func(fw *fsnotify.Watcher, dir string) error {
			if dir == full && !can.Load() {
				return fmt.Errorf("%q: %w", dir, syscall.ENOSPC)
			}
			return fw.Add(dir)
		},
		Look:    5 * time.Millisecond, // the read stands in for the watch's events: this test is of it
		Event:   e.add,
		Watched: func() { watched.Store(true) },
	})
	t.Cleanup(w.Close)
	if err := w.Err(); err != nil {
		t.Fatalf("no inotify instance: %v", err)
	}
	a, b := filepath.Join(full, "a.json"), filepath.Join(ok, "b.json")
	for _, p := range []string{a, b} {
		if err := w.Add(p); err != nil {
			t.Fatalf("add %s: %v", p, err)
		}
	}
	if err := w.Err(); !errors.Is(err, syscall.ENOSPC) || !strings.Contains(err.Error(), full) {
		t.Fatalf("Err %v, want the full directory's ENOSPC", err)
	}
	write(t, a, "1")
	testwait.Until(t, "a read on the timer", 0, func() bool { return e.has(a, fsnotify.Create) })
	write(t, b, "1")
	testwait.Until(t, "b by its event", 0, func() bool { return e.count(b) > 0 })

	can.Store(true)
	testwait.Until(t, "the directory watched", 0, func() bool { return w.Err() == nil && watched.Load() })
	n := e.count(a)
	write(t, a, "2")
	testwait.Until(t, "a by its event", 0, func() bool { return e.count(a) > n })
}
