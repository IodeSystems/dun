package acpgw

// sockWatch wakes the model follower (model.go) when dund's socket appears,
// changes or goes: a file-system event, not a timer (docs/product.md
// "Phase 0, step by step", step 8: nothing polls). It watches the socket's
// directory with fsnotify, and only the socket's own name there counts (a
// dund home holds its log and its state, written all the time). A
// directory that is not there yet is waited for from its nearest existing
// parent, and the watch moves down as each directory on the way appears
// (and up again when one goes). Only a box out of inotify makes it a
// timer (noWatchLook), said, until a watch can be made.

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

type sockWatch struct {
	path string // the socket's path
	// at is the directory watched: the socket's, or its nearest parent
	// that exists. w is nil while fsnotify cannot watch (err why).
	mu  sync.Mutex
	w   *fsnotify.Watcher
	err error
	at  string
	// c holds one wake: events that come while the follower is busy are
	// one look, not a queue.
	c    chan struct{}
	stop chan struct{}
	once sync.Once
	logf func(string, ...any)
	// run is the watch's goroutine (loop, or poll until it hands over):
	// close waits for it, so nothing is logged after close returns.
	run sync.WaitGroup
}

// newSockWatch watches path. When fsnotify cannot (no inotify instance or
// watch left), it says so and wakes the follower every noWatchLook
// instead, trying for the watch again each time, until it has one.
func newSockWatch(path string, logf func(string, ...any)) *sockWatch {
	sw := &sockWatch{path: filepath.Clean(path), c: make(chan struct{}, 1), stop: make(chan struct{}), logf: logf}
	sw.run.Add(1)
	if err := sw.start(); err != nil {
		logf("dun-acp: cannot watch dund's socket %s (%v): looking for it every %s until it can", path, err, noWatchLook)
		go sw.poll()
		return sw
	}
	go sw.loop()
	return sw
}

// start makes the watch and arms it; the error when it cannot.
func (sw *sockWatch) start() error {
	w, err := newFSWatcher()
	if err != nil {
		sw.mu.Lock()
		sw.err = err
		sw.mu.Unlock()
		return err
	}
	sw.mu.Lock()
	select {
	case <-sw.stop: // closed while it was made
		sw.mu.Unlock()
		w.Close()
		return net.ErrClosed
	default:
	}
	sw.w, sw.at = w, ""
	sw.mu.Unlock()
	err = sw.arm()
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if err != nil {
		w.Close()
		sw.w = nil
	}
	sw.err = err
	return err
}

// poll stands in for the watch while there is none.
func (sw *sockWatch) poll() {
	for {
		select {
		case <-sw.stop:
			sw.run.Done()
			return
		case <-time.After(noWatchLook):
		}
		sw.wakeUp()
		if sw.start() == nil {
			sw.logf("dun-acp: watching dund's socket %s now", sw.path)
			sw.wakeUp()  // a change made while it was being armed
			go sw.loop() // it takes over poll's count in run
			return
		}
	}
}

func (sw *sockWatch) wakeUp() {
	select {
	case sw.c <- struct{}{}:
	default:
	}
}

// watchErr is why the socket is not watched (polled instead); nil when
// it is.
func (sw *sockWatch) watchErr() error {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	return sw.err
}

// wake is the channel a change on the socket's path is sent on; nil
// (never) with no sockWatch.
func (sw *sockWatch) wake() <-chan struct{} {
	if sw == nil {
		return nil
	}
	return sw.c
}

func (sw *sockWatch) close() {
	if sw == nil {
		return
	}
	sw.once.Do(func() {
		close(sw.stop)
		sw.mu.Lock()
		w := sw.w
		sw.mu.Unlock()
		if w != nil {
			// Not under mu: the watch's close waits for an event the loop
			// takes, and the loop's arm takes mu.
			w.Close()
		}
		// The loop ends as the closed watch's events end: one handling an
		// event then saw the watch closed under it, and logged after its
		// owner (a test) was gone.
		sw.run.Wait()
	})
}

// stopping: close has begun.
func (sw *sockWatch) stopping() bool {
	select {
	case <-sw.stop:
		return true
	default:
		return false
	}
}

// arm watches the nearest existing directory on the socket's path. It
// looks again after each watch it adds: a directory made between the
// look and the watch (mkdir -p making a, then a/b) sends that watch no
// event, so the watch moves down until the look and the watch agree.
// Bounded by the path's depth, plus a few tries for a directory that
// goes as it is watched.
func (sw *sockWatch) arm() error {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	var err error
	for range strings.Count(sw.path, string(filepath.Separator)) + 4 {
		dir := nearestDir(filepath.Dir(sw.path))
		if dir == sw.at {
			return nil
		}
		if err = sw.w.Add(dir); err != nil {
			continue // gone again as it was watched: look again
		}
		if sw.at != "" {
			_ = sw.w.Remove(sw.at) // gone with its directory, or moving down
		}
		sw.at = dir
	}
	return err
}

// nearestDir is dir, or its nearest parent that exists.
func nearestDir(dir string) string {
	for {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return dir
		}
		dir = up
	}
}

// onPath: name is the socket, or a directory on the way to it.
func (sw *sockWatch) onPath(name string) bool {
	name = filepath.Clean(name)
	return name == sw.path || strings.HasPrefix(sw.path, name+string(filepath.Separator))
}

func (sw *sockWatch) loop() {
	defer sw.run.Done()
	sw.mu.Lock()
	w := sw.w
	sw.mu.Unlock()
	said := ""
	for {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if !sw.onPath(ev.Name) {
				continue
			}
			if filepath.Clean(ev.Name) != sw.path {
				// A directory on the way came or went: watch from the
				// nearest one there now. The wake below is after it, so a
				// socket made at once in a new directory is looked for.
				if err := sw.arm(); err != nil && err.Error() != said && !sw.stopping() {
					said = err.Error()
					sw.logf("dun-acp: watching dund's socket %s: %v", sw.path, err)
				}
			}
			sw.wakeUp()
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			sw.wakeUp()                                // an overflow drops events: look
			if err.Error() != said && !sw.stopping() { // once per new error
				said = err.Error()
				sw.logf("dun-acp: watching dund's socket %s: %v", sw.path, err)
			}
		}
	}
}
