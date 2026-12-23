package acpgw

// sockWatch wakes the model follower (model.go) when dund's socket appears,
// changes or goes: a file-system event, not a timer (docs/product.md
// "Phase 0, step by step", step 8: nothing polls). It watches the socket's
// directory with fsnotify, and only the socket's own name there counts (a
// dund home holds its log and its state, written all the time). A
// directory that is not there yet is waited for from its nearest existing
// parent, and the watch moves down as each directory on the way appears
// (and up again when one goes).

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"
)

type sockWatch struct {
	path string // the socket's path
	w    *fsnotify.Watcher
	// at is the directory watched: the socket's, or its nearest parent
	// that exists.
	mu sync.Mutex
	at string
	// c holds one wake: events that come while the follower is busy are
	// one look, not a queue.
	c    chan struct{}
	logf func(string, ...any)
}

// newSockWatch watches path; nil (no wakes, logged) when fsnotify cannot.
func newSockWatch(path string, logf func(string, ...any)) *sockWatch {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		logf("dun-acp: cannot watch dund's socket %s: %v", path, err)
		return nil
	}
	sw := &sockWatch{path: filepath.Clean(path), w: w, c: make(chan struct{}, 1), logf: logf}
	if err := sw.arm(); err != nil {
		logf("dun-acp: cannot watch dund's socket %s: %v", path, err)
	}
	go sw.loop()
	return sw
}

// wake is the channel a change on the socket's path is sent on; nil (never)
// for no watch.
func (sw *sockWatch) wake() <-chan struct{} {
	if sw == nil {
		return nil
	}
	return sw.c
}

func (sw *sockWatch) close() {
	if sw != nil {
		sw.w.Close()
	}
}

// arm watches the nearest existing directory on the socket's path.
func (sw *sockWatch) arm() error {
	dir := filepath.Dir(sw.path)
	for {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			break
		}
		up := filepath.Dir(dir)
		if up == dir {
			break
		}
		dir = up
	}
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if dir == sw.at {
		return nil
	}
	if sw.at != "" {
		_ = sw.w.Remove(sw.at) // gone with its directory, or moving down
	}
	sw.at = ""
	if err := sw.w.Add(dir); err != nil {
		return err
	}
	sw.at = dir
	return nil
}

// onPath: name is the socket, or a directory on the way to it.
func (sw *sockWatch) onPath(name string) bool {
	name = filepath.Clean(name)
	return name == sw.path || strings.HasPrefix(sw.path, name+string(filepath.Separator))
}

func (sw *sockWatch) loop() {
	said := ""
	for {
		select {
		case ev, ok := <-sw.w.Events:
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
				if err := sw.arm(); err != nil && err.Error() != said {
					said = err.Error()
					sw.logf("dun-acp: watching dund's socket %s: %v", sw.path, err)
				}
			}
			select {
			case sw.c <- struct{}{}:
			default:
			}
		case err, ok := <-sw.w.Errors:
			if !ok {
				return
			}
			if err.Error() != said { // once per new error
				said = err.Error()
				sw.logf("dun-acp: watching dund's socket %s: %v", sw.path, err)
			}
		}
	}
}
