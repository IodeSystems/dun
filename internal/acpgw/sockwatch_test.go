package acpgw

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iodesystems/std/testwait"
)

// woken waits for a wake from sw.
func woken(t *testing.T, sw *sockWatch, what string) {
	t.Helper()
	select {
	case <-sw.wake():
	case <-testwait.After(t):
		t.Fatalf("no wake: %s", what)
	}
}

// The watch moves down a path made all at once (mkdir -p) to the
// socket's directory, however the directories' events fall: arm looks
// again after each watch it adds.
func TestSockWatchFollowsAPathMadeAtOnce(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sock := filepath.Join(root, "a", "b", "c", "dund.sock")
	sw := newSockWatch(sock, t.Logf)
	t.Cleanup(sw.close)
	// A box out of inotify instances (this package's parallel tests make
	// many) has the watch made at a later try (noWatchLook).
	testwait.Until(t, "the socket watched", 0, func() bool { return sw.watchErr() == nil })
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the watch at the socket's directory", 0, func() bool {
		sw.mu.Lock()
		defer sw.mu.Unlock()
		return sw.at == filepath.Dir(sock)
	})
	for len(sw.wake()) > 0 {
		<-sw.wake()
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	woken(t, sw, "the socket made")
}

// With no inotify to be had, the socket watch says so and wakes the
// follower every noWatchLook, then watches once a watch can be made.
func TestSockWatchWithNoWatchStillWakes(t *testing.T) {
	oldLook, oldNew := noWatchLook, newFSWatcher
	noWatchLook = 10 * time.Millisecond
	var can atomic.Bool
	newFSWatcher = func() (*fsnotify.Watcher, error) {
		if !can.Load() {
			return nil, errors.New("too many open files")
		}
		return oldNew()
	}
	t.Cleanup(func() { noWatchLook, newFSWatcher = oldLook, oldNew })
	var mu sync.Mutex
	var said []string
	logf := func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		said = append(said, f)
	}
	sock := filepath.Join(t.TempDir(), "dund.sock")
	sw := newSockWatch(sock, logf)
	t.Cleanup(sw.close)
	if sw.watchErr() == nil {
		t.Fatal("watched with no watcher to be had")
	}
	mu.Lock()
	if len(said) == 0 || !strings.Contains(said[0], "cannot watch") {
		t.Fatalf("no watch, and not said: %q", said)
	}
	mu.Unlock()
	woken(t, sw, "a look with no watch")
	can.Store(true)
	testwait.Until(t, "the socket watched once a watch can be made", 0, func() bool { return sw.watchErr() == nil })
	for len(sw.wake()) > 0 {
		<-sw.wake()
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	woken(t, sw, "the socket made, watched")
}
