package dunconfig

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// live.go — config.json as it is now, for a running engine (docs/nudges.md
// "Config"; docs/decisions.md "config.json is read live"). One reader for
// the whole file: Config stats it and, when its mtime or size changed since
// the last read, reads and decodes it whole (decodeConfig, as
// LoadConfigFile) and swaps the result in. Nudges are its first user
// (harness nudgeAt); a setting moves onto it by reading Live.Config at the
// point of use instead of a copy taken at start.
//
// A read or decode failure, or an empty file (a write caught between its
// truncate and its write), keeps the last good config and logs once until
// a read succeeds. A missing file is no config, as at start. Each reread
// skips migrateState: state moves out of config.json once, at start.

// LiveKeys are config.json's top-level keys a running engine reads through
// Live at the point of use, so an edit to them applies mid-turn. dund's
// config watch leaves them out of its compare (RestartJSON): an edit to
// them alone restarts no engine; an edit to any other key restarts each
// engine at idle (internal/dund configwatch.go). A key goes here only once
// every reader of it in the engine reads Live.
var LiveKeys = []string{"nudges"}

// liveStatEvery is how often Config stats the file at most. Config costs
// ~0.1 µs between stats and ~2.6 µs with one (BenchmarkLiveConfig, Ryzen
// 3900X); nudgeAt runs tens of times a turn. A change shows within it.
// Linux mtime is coarse (a few ms): two same-size writes that close
// together read as one; an edit by a person or dun is far apart.
const liveStatEvery = time.Second

// Live is config.json at path, reread when it changes. Its methods are
// safe for concurrent use; Config takes no lock.
type Live struct {
	path  string
	every time.Duration
	cur   atomic.Pointer[liveSnap]
	next  atomic.Int64 // UnixNano when the next stat is due
	mu    sync.Mutex   // one reread at a time; Config only TryLocks it
	gen   atomic.Uint64
	bad   bool // a failure was logged; under mu
}

type liveSnap struct {
	cfg   DunConfig
	size  int64
	mod   time.Time
	known bool // size and mod are the file's at the read of cfg
}

// NewLive is path's live reader, starting from start (what the caller's
// LoadConfigFile read). The first Config stats and rereads the file, so a
// change between that load and this call is not missed; a failure there
// keeps start.
func NewLive(path string, start DunConfig) *Live {
	return newLive(path, start, liveStatEvery)
}

// NewLiveEvery is NewLive with the stat interval every (0: every call).
// For tests.
func NewLiveEvery(path string, start DunConfig, every time.Duration) *Live {
	return newLive(path, start, every)
}

func newLive(path string, start DunConfig, every time.Duration) *Live {
	l := &Live{path: path, every: every}
	l.cur.Store(&liveSnap{cfg: start})
	return l
}

// Path is the file Live reads.
func (l *Live) Path() string { return l.path }

// Config is the file's config as of its last read, reread first when the
// stat is due and the file changed. The result shares maps with the other
// callers: read it, never write it.
func (l *Live) Config() DunConfig {
	now := time.Now().UnixNano()
	if next := l.next.Load(); now >= next && l.next.CompareAndSwap(next, now+int64(l.every)) {
		l.refresh()
	}
	return l.cur.Load().cfg
}

// Gen counts the rereads that swapped in a new config, from 0.
func (l *Live) Gen() uint64 { return l.gen.Load() }

// refresh stats the file and rereads it when it changed.
func (l *Live) refresh() {
	if !l.mu.TryLock() {
		return // another caller is rereading; this one reads the last good
	}
	defer l.mu.Unlock()
	old := l.cur.Load()
	fi, err := os.Stat(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		if old.known && old.size == -1 {
			return
		}
		c, _ := decodeConfig(nil, l.path)
		l.swap(&liveSnap{cfg: c, size: -1, known: true})
		return
	}
	if err != nil {
		l.fail(err)
		return
	}
	if old.known && fi.Size() == old.size && fi.ModTime().Equal(old.mod) {
		return
	}
	b, err := os.ReadFile(l.path)
	if err == nil && len(b) == 0 {
		err = errors.New("empty file")
	}
	var c DunConfig
	if err == nil {
		c, err = decodeConfig(b, l.path)
	}
	if err != nil {
		// Not read: the next stat that differs tries again. The failed
		// file's stat is recorded so a broken file is read once, not on
		// every call.
		l.fail(err)
		l.cur.Store(&liveSnap{cfg: old.cfg, size: fi.Size(), mod: fi.ModTime(), known: true})
		return
	}
	l.swap(&liveSnap{cfg: c, size: fi.Size(), mod: fi.ModTime(), known: true})
}

func (l *Live) swap(s *liveSnap) {
	l.cur.Store(s)
	l.gen.Add(1)
	l.bad = false
}

func (l *Live) fail(err error) {
	if !l.bad {
		log.Printf("config: %s not read (%v); the last good values stay in force", l.path, err)
		l.bad = true
	}
}
