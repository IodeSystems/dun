// Package fswatch watches named files by their directories' fsnotify
// events. A box out of inotify instances (max_user_instances, 128 by
// default) gives no watch, and one out of inotify watches
// (max_user_watches: ENOSPC) gives no watch of a directory: those files
// are read every Look instead, each change sent as the event a watch
// would send, and the watch is tried again each time until it is made.
// Err says why a file is read, not watched.
//
// The caller filters the events as it would a watch's: a watch sends
// every event in each file's directory; a read sends one per named file
// that changed (Create: it appeared, Remove: it went, Write: its bytes
// differ: a content hash, so a touch is none).
package fswatch

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// NoWatchLook is how often the files are read while they are not watched.
const NoWatchLook = 5 * time.Second

// Options are a Watch's callbacks and knobs.
type Options struct {
	// New makes the fsnotify watch (nil: fsnotify.NewWatcher). A test's
	// fails, as a box out of inotify instances does.
	New func() (*fsnotify.Watcher, error)
	// AddDir adds dir to fw (nil: fw.Add). A test's fails, as a box out
	// of inotify watches does.
	AddDir func(fw *fsnotify.Watcher, dir string) error
	// Look is how often the files not watched are read (0: NoWatchLook).
	Look time.Duration
	// Event is told each event, one at a time, from the Watch's goroutine.
	Event func(fsnotify.Event)
	// Error is told the watch's errors (nil: dropped).
	Error func(error)
	// Watched is told every named file is watched, after a time when one
	// was read instead (nil: not told).
	Watched func()
}

// Watch is a watch of named files.
type Watch struct {
	o Options

	mu     sync.Mutex
	fw     *fsnotify.Watcher // nil while there is none (err why)
	err    error
	files  map[string]*sig  // by path: the file as last read (nil: not read, a watch sends its events)
	dirs   map[string]bool  // the directories fw watches
	failed map[string]error // the directories fw could not watch (not a missing one): their files are read
	closed bool
	wake   chan struct{} // Add's: a directory is read now, the timer is to run
	stop   chan struct{}
	done   chan struct{}
}

// sig is a file as a read found it.
type sig struct {
	there bool
	sum   [sha256.Size]byte
}

// New starts a Watch with no files. It never fails: with no watch to be
// had, Err says why, and the files are read every o.Look.
func New(o Options) *Watch {
	if o.New == nil {
		o.New = fsnotify.NewWatcher
	}
	if o.AddDir == nil {
		o.AddDir = func(fw *fsnotify.Watcher, dir string) error { return fw.Add(dir) }
	}
	if o.Look <= 0 {
		o.Look = NoWatchLook
	}
	w := &Watch{o: o, files: map[string]*sig{}, dirs: map[string]bool{}, failed: map[string]error{},
		wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	w.fw, w.err = o.New()
	go w.run()
	return w
}

// Err is why some named file is read on a timer, not watched (nil: each
// is watched).
func (w *Watch) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.errLocked()
}

func (w *Watch) errLocked() error {
	if w.fw == nil {
		return w.err
	}
	if len(w.failed) == 0 {
		return nil
	}
	dirs := make([]string, 0, len(w.failed))
	for d := range w.failed {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)
	return fmt.Errorf("cannot watch %s: %w", dirs[0], w.failed[dirs[0]])
}

// Look is how often the files not watched are read.
func (w *Watch) Look() time.Duration { return w.o.Look }

// Add names path: its directory is watched, or, when it cannot be (no
// watch, or no watch of it left), path is read every Look. The error is
// only a directory not there (fs.ErrNotExist): path stays named, and Add
// again once it is there watches it.
func (w *Watch) Add(path string) error {
	path = filepath.Clean(path)
	dir := filepath.Dir(path)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return fsnotify.ErrClosed
	}
	if _, ok := w.files[path]; !ok {
		w.files[path] = nil
	}
	if w.fw == nil || w.dirs[dir] {
		w.baseLocked(path)
		return nil
	}
	if _, ok := w.failed[dir]; !ok {
		if err := w.o.AddDir(w.fw, dir); err == nil {
			w.dirs[dir] = true
			return nil
		} else if errors.Is(err, fs.ErrNotExist) {
			return err
		} else {
			w.failed[dir] = err
			select {
			case w.wake <- struct{}{}:
			default:
			}
		}
	}
	w.baseLocked(path)
	return nil
}

// baseLocked reads path, when it is read, not watched, and was not read
// yet: the read to compare the next with.
func (w *Watch) baseLocked(path string) {
	if w.files[path] == nil && w.readLocked(path) {
		w.files[path] = read(path)
	}
}

// readLocked: path is read on a timer, not watched.
func (w *Watch) readLocked(path string) bool {
	if w.fw == nil {
		return true
	}
	_, failed := w.failed[filepath.Dir(path)]
	return failed
}

// Remove stops naming path (its directory stays watched).
func (w *Watch) Remove(path string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.files, filepath.Clean(path))
}

// Close stops the watch; no event is sent after it returns.
func (w *Watch) Close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	fw := w.fw
	w.mu.Unlock()
	close(w.stop)
	if fw != nil {
		_ = fw.Close()
	}
	<-w.done
}

func read(path string) *sig {
	b, err := os.ReadFile(path)
	return &sig{there: err == nil, sum: sha256.Sum256(b)}
}

// run sends the watch's events and, while a file is read, not watched,
// reads the files every Look: one goroutine, so the caller is told one
// event at a time. The read's timer runs from its last read, events or
// not.
func (w *Watch) run() {
	defer close(w.done)
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		w.mu.Lock()
		fw, reading := w.fw, w.fw == nil || len(w.failed) > 0
		w.mu.Unlock()
		var evs chan fsnotify.Event
		var errs chan error
		if fw != nil {
			evs, errs = fw.Events, fw.Errors
		}
		var tick <-chan time.Time
		switch {
		case reading && timer == nil:
			timer = time.NewTimer(w.o.Look)
			tick = timer.C
		case reading:
			tick = timer.C
		case timer != nil:
			timer.Stop()
			timer = nil
		}
		select {
		case <-w.stop:
			return
		case <-w.wake: // look again at reading
		case ev, ok := <-evs:
			if !ok {
				return
			}
			w.o.Event(ev)
		case err, ok := <-errs:
			if !ok {
				return
			}
			if w.o.Error != nil {
				w.o.Error(err)
			}
		case <-tick:
			timer = nil
			// The watch first, then the read: a change made before the
			// watch is in the read, one after it an event.
			if w.arm() {
				w.read()
				if w.Err() == nil && w.o.Watched != nil {
					w.o.Watched()
				}
				continue
			}
			w.read()
		}
	}
}

// arm makes the watch when there is none, and watches each directory not
// watched yet (one not there is skipped: Add again once it is); whether
// it watched more than before.
func (w *Watch) arm() bool {
	w.mu.Lock()
	fw := w.fw
	w.mu.Unlock()
	made := false
	if fw == nil {
		var err error
		if fw, err = w.o.New(); err != nil {
			w.mu.Lock()
			w.err = err
			w.mu.Unlock()
			return false
		}
		made = true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		if made {
			fw.Close()
		}
		return false
	}
	if made {
		w.fw, w.err, w.dirs, w.failed = fw, nil, map[string]bool{}, map[string]error{}
		for path := range w.files {
			w.failed[filepath.Dir(path)] = nil // each tried below
		}
	}
	more := made
	for dir := range w.failed {
		err := w.o.AddDir(fw, dir)
		switch {
		case err == nil:
			w.dirs[dir] = true
			delete(w.failed, dir)
			more = true
		case errors.Is(err, fs.ErrNotExist):
			delete(w.failed, dir) // Add again once it is there
		default:
			w.failed[dir] = err
		}
	}
	return more
}

// read reads each file read on a timer and sends an event for each that
// changed since the last read. A file watched now is read once more (a
// change made before its watch), then no more.
func (w *Watch) read() {
	w.mu.Lock()
	paths := make([]string, 0, len(w.files))
	for p, s := range w.files {
		if s != nil {
			paths = append(paths, p)
		}
	}
	w.mu.Unlock()
	for _, p := range paths {
		now := read(p)
		w.mu.Lock()
		last, named := w.files[p]
		if named {
			w.files[p] = now
			if !w.readLocked(p) {
				w.files[p] = nil
			}
		}
		w.mu.Unlock()
		if !named || last == nil || *last == *now {
			continue
		}
		op := fsnotify.Write
		switch {
		case !last.there:
			op = fsnotify.Create
		case !now.there:
			op = fsnotify.Remove
		}
		select {
		case <-w.stop:
			return
		default:
		}
		w.o.Event(fsnotify.Event{Name: p, Op: op})
	}
}
