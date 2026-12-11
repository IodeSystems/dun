package acpgw

// The previews' cache (docs/dun-acp.md "Links resolve to previews"): what
// the preview route served, a file's bytes (as rewritten) or a loopback
// response, kept in memory and let go least recently used first past a
// byte and an entry budget. Carl 2026-12-11: "Proxied resources have a
// LRU." A file's key holds its mtime and size, so an edit is a new key; a
// loopback response is kept only with a validator or a max-age and is
// revalidated (preview.go).

import (
	"container/list"
	"net/http"
	"sync"
	"time"
)

// Budgets of the previews' cache; vars for tests.
var (
	previewCacheBytes   int64 = 64 << 20
	previewCacheEntries       = 4096
	previewCacheMaxItem int64 = 8 << 20
)

type cached struct {
	key    string
	status int
	header http.Header // Content-Type, ETag, Last-Modified, Cache-Control
	body   []byte
	stored time.Time
	maxAge time.Duration // fresh this long after stored; 0: revalidate
}

type lru struct {
	mu        sync.Mutex
	ll        *list.List // front: most recent
	items     map[string]*list.Element
	bytes     int64
	maxBytes  int64
	maxItems  int
	hits      int64
	misses    int64
	evictions int64
}

func newLRU(maxBytes int64, maxItems int) *lru {
	return &lru{ll: list.New(), items: map[string]*list.Element{}, maxBytes: maxBytes, maxItems: maxItems}
}

func (c *lru) get(key string) (*cached, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[key]; ok {
		c.ll.MoveToFront(e)
		c.hits++
		return e.Value.(*cached), true
	}
	c.misses++
	return nil, false
}

// has reports whether key is held, without counting or moving it.
func (c *lru) has(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.items[key]
	return ok
}

func (c *lru) put(v *cached) {
	n := int64(len(v.body))
	if n > previewCacheMaxItem || n > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[v.key]; ok {
		c.bytes -= int64(len(e.Value.(*cached).body))
		c.ll.Remove(e)
		delete(c.items, v.key)
	}
	c.items[v.key] = c.ll.PushFront(v)
	c.bytes += n
	for c.bytes > c.maxBytes || c.ll.Len() > c.maxItems {
		e := c.ll.Back()
		if e == nil {
			break
		}
		old := e.Value.(*cached)
		c.ll.Remove(e)
		delete(c.items, old.key)
		c.bytes -= int64(len(old.body))
		c.evictions++
	}
}

// drop forgets key (a loopback answer that is no longer cacheable).
func (c *lru) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[key]; ok {
		c.bytes -= int64(len(e.Value.(*cached).body))
		c.ll.Remove(e)
		delete(c.items, key)
	}
}

// LRUStats is GET /preview/stats.
type LRUStats struct {
	Entries    int   `json:"entries"`
	Bytes      int64 `json:"bytes"`
	MaxBytes   int64 `json:"maxBytes"`
	MaxEntries int   `json:"maxEntries"`
	Hits       int64 `json:"hits"`
	Misses     int64 `json:"misses"`
	Evictions  int64 `json:"evictions"`
}

func (c *lru) stats() LRUStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return LRUStats{Entries: c.ll.Len(), Bytes: c.bytes, MaxBytes: c.maxBytes, MaxEntries: c.maxItems, Hits: c.hits, Misses: c.misses, Evictions: c.evictions}
}
