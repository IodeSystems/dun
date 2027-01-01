// Package fswatch watches named files by their directories' fsnotify
// events. A box out of inotify instances (max_user_instances, 128 by
// default) gives no watch: the files are read every Look instead, each
// change sent as the event a watch would send, and the watch is tried
// again each time until it is made. Err says why there is none.
//
// The caller filters the events as it would a watch's: a watch sends
// every event in each file's directory; a read sends one per named file
// that changed (Create: it appeared, Remove: it went, Write: its bytes
// differ: a content hash, so a touch is none).
package fswatch

import (
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// NoWatchLook is how often the files are read while there is no watch.
const NoWatchLook = 5 * time.Second

// Options are a Watch's callbacks and knobs.
type Options struct {
	// New makes the fsnotify watch (nil: fsnotify.NewWatcher). A test's
	// fails, as a box out of inotify instances does.
	New func() (*fsnotify.Watcher, error)
	// Look is how often the files are read with no watch (0: NoWatchLook).
	Look time.Duration
	// Event is told each event, one at a time, from the Watch's goroutine.
	Event func(fsnotify.Event)
	// Error is told the watch's errors (nil: dropped).
	Error func(error)
	// Watched is told the watch was made, after a time with none (nil:
	// not told).
	Watched func()
}

// Watch is a watch of named files.
type Watch struct {
	o Options

	mu     sync.Mutex
	fw     *fsnotify.Watcher // nil while there is none (err why)
	err    error
	files  map[string]*sig // by path: the file as last read (nil: not read, a watch sends its events)
	dirs   map[string]bool // the directories fw watches
	closed bool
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
	if o.Look <= 0 {
		o.Look = NoWatchLook
	}
	w := &Watch{o: o, files: map[string]*sig{}, dirs: map[string]bool{}, stop: make(chan struct{}), done: make(chan struct{})}
	w.fw, w.err = o.New()
	go w.run()
	return w
}

// Err is why the files are read on a timer, not watched (nil: watched).
func (w *Watch) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// Look is how often the files are read with no watch.
func (w *Watch) Look() time.Duration { return w.o.Look }

// Add names path: its directory is watched, or, with no watch, path is
// read every Look. The error is the directory's watch failing (a
// directory not there: fs.ErrNotExist); path stays named, and Add again
// tries its directory again.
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
		if w.fw == nil {
			w.files[path] = read(path) // the read to compare the next with
		}
	}
	if w.fw == nil || w.dirs[dir] {
		return nil
	}
	if err := w.fw.Add(dir); err != nil {
		return err
	}
	w.dirs[dir] = true
	return nil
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

func (w *Watch) run() {
	defer close(w.done)
	for {
		w.mu.Lock()
		fw := w.fw
		w.mu.Unlock()
		if fw != nil {
			w.events(fw)
			return
		}
		select {
		case <-w.stop:
			return
		case <-time.After(w.o.Look):
		}
		// The watch first, then the read: a change made before the watch
		// is in the read, one after it an event.
		armed := w.arm()
		w.read()
		if armed && w.o.Watched != nil {
			w.o.Watched()
		}
	}
}

// arm makes the watch and watches each named file's directory in it (one
// not there is skipped: Add again once it is); whether it made one.
func (w *Watch) arm() bool {
	fw, err := w.o.New()
	w.mu.Lock()
	defer w.mu.Unlock()
	if err == nil && w.closed {
		fw.Close()
		return false
	}
	dirs := map[string]bool{}
	if err == nil {
		for path := range w.files {
			dir := filepath.Dir(path)
			if dirs[dir] {
				continue
			}
			if aerr := fw.Add(dir); aerr == nil {
				dirs[dir] = true
			} else if !errors.Is(aerr, fs.ErrNotExist) {
				fw.Close()
				err = aerr
				break
			}
		}
	}
	if err != nil {
		w.err = err
		return false
	}
	w.fw, w.err, w.dirs = fw, nil, dirs
	return true
}

// read reads each named file and sends an event for each that changed
// since the last read.
func (w *Watch) read() {
	w.mu.Lock()
	paths := make([]string, 0, len(w.files))
	for p := range w.files {
		paths = append(paths, p)
	}
	w.mu.Unlock()
	for _, p := range paths {
		now := read(p)
		w.mu.Lock()
		last, named := w.files[p]
		if named {
			w.files[p] = now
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

// events sends fw's events until it is closed.
func (w *Watch) events(fw *fsnotify.Watcher) {
	for {
		select {
		case ev, ok := <-fw.Events:
			if !ok {
				return
			}
			w.o.Event(ev)
		case err, ok := <-fw.Errors:
			if !ok {
				return
			}
			if w.o.Error != nil {
				w.o.Error(err)
			}
		}
	}
}
