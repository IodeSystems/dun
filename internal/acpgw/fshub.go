package acpgw

// The hub behind /fs/ws: which desk has which file open, and whether its
// buffer has unsaved changes; it tells desks when an open file changes (an
// agent's fs/write_text_file, another desk's save, or a change on disk
// from outside, seen with fsnotify), and asks a desk for its buffer when an
// agent reads a file it has unsaved changes in.
//
// The WebSocket carries JSON-RPC 2.0 messages, dun-acp's own:
//
//	desk → gateway  open  {path, version}     watch path (version: what the desk loaded)
//	                close {path}
//	                dirty {path, dirty}       the buffer has unsaved changes, or not
//	gateway → desk  changed {path, version, exists, content?, by, sessionId?, agent?}
//	                buffer  {path} → {content, dirty}   (a request)
//	                error   {path, message}   an open that was refused

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/gorilla/websocket"
)

// bufferWait bounds how long an agent's read waits on a desk's buffer
// before it reads the disk. dun waits 10s on its editor's answer.
var bufferWait = 3 * time.Second

// settle is how long the hub waits after a disk event before reading the
// file, so a burst of events is read once.
var settle = 60 * time.Millisecond

// emptyWait bounds how long an empty read waits for the next disk event
// before it is told. A truncate-then-write (os.WriteFile, an editor's
// save in place) sends an event at the truncate and another when its
// content lands; fsnotify exposes no close-of-write, so the end of that
// burst is the next event, and only a file truly left empty waits out
// this bound. Long, because a loaded box stalls the writer between its
// two steps for longer than a settle.
var emptyWait = 2 * time.Second

type fileHub struct {
	roots func() []string
	logf  func(string, ...any)

	// writeMu orders the gateway's writes (a desk's save, an agent's
	// write) with their version checks.
	writeMu sync.Mutex

	mu      sync.Mutex
	files   map[string]*openFile // by resolved path
	desks   map[*conn]bool
	asks    map[string]chan msg
	next    int64
	seq     int64
	watcher *fsnotify.Watcher
	dirs    map[string]int // watched directories, by how many open files are in them
	closed  bool

	// settleWait is recheck's window between its two reads (a settle);
	// a test replaces it to run a write inside the window.
	settleWait func()
	// stable, when set, runs when recheck's reads agree, before it tells
	// (a test's window for a write landing there).
	stable func()
	// emptyWait is recheck's bound on waiting for the next event after an
	// empty read; a test sets it past its deadline so only an event ends
	// the wait.
	emptyWait time.Duration
}

type openFile struct {
	real    string
	paths   map[*conn]string // the path each desk opened it by
	dirty   map[*conn]int64  // desks with unsaved changes, by when they said so
	version string           // the last version the desks were told of
	timer   *time.Timer
	// event is closed, and replaced, at each disk event for the file: a
	// recheck that sees it closed was overtaken by a newer event, whose
	// own recheck tells.
	event chan struct{}
}

// changeBy says who changed a file, for the desk to show.
type changeBy struct {
	By        string `json:"by"` // "agent", "desk" or "disk"
	SessionID string `json:"sessionId,omitempty"`
	Agent     string `json:"agent,omitempty"`
}

func newFileHub(roots func() []string, logf func(string, ...any)) *fileHub {
	return &fileHub{roots: roots, logf: logf, files: map[string]*openFile{}, desks: map[*conn]bool{},
		asks: map[string]chan msg{}, dirs: map[string]int{}, settleWait: func() { time.Sleep(settle) }, emptyWait: emptyWait}
}

func (h *fileHub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	if h.watcher != nil {
		_ = h.watcher.Close()
		h.watcher = nil
	}
}

func (h *fileHub) serve(w http.ResponseWriter, r *http.Request, proto string) {
	if !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "GET with Upgrade: websocket", http.StatusMethodNotAllowed)
		return
	}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }} // checked in gate
	if proto != "" {
		up.Subprotocols = []string{proto}
	}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(2 * maxFile)
	c := newConn(ws, h.logf)
	go c.write()
	h.mu.Lock()
	h.desks[c] = true
	h.mu.Unlock()
	defer func() {
		h.leave(c)
		c.shut()
	}()
	_ = ws.SetReadDeadline(time.Now().Add(readWait))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(readWait)) })
	for {
		typ, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		if typ != websocket.TextMessage {
			continue
		}
		m, err := parseMsg(b)
		if err != nil {
			continue
		}
		h.fromDesk(c, m)
	}
}

func (h *fileHub) fromDesk(c *conn, m msg) {
	if m.isResponse() {
		h.mu.Lock()
		ch := h.asks[idKey(m.get("id"))]
		delete(h.asks, idKey(m.get("id")))
		h.mu.Unlock()
		if ch != nil {
			ch <- m
		}
		return
	}
	var p struct {
		Path    string `json:"path"`
		Version string `json:"version"`
		Dirty   bool   `json:"dirty"`
	}
	_ = json.Unmarshal(m.get("params"), &p)
	switch m.method() {
	case "open":
		real, err := confine(p.Path, h.roots())
		if err != nil {
			c.send(notification("error", map[string]string{"path": p.Path, "message": err.Error()}))
			return
		}
		h.open(c, real, p.Path, p.Version)
	case "close", "dirty":
		real, err := resolve(p.Path)
		if err != nil {
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		f := h.files[real]
		if f == nil || f.paths[c] == "" {
			return
		}
		if m.method() == "dirty" {
			if p.Dirty {
				h.seq++
				f.dirty[c] = h.seq
			} else {
				delete(f.dirty, c)
			}
			return
		}
		h.drop(f, c)
	}
}

func (h *fileHub) open(c *conn, real, path, v string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.files[real]
	if f == nil {
		f = &openFile{real: real, paths: map[*conn]string{}, dirty: map[*conn]int64{}, version: v, event: make(chan struct{})}
		h.files[real] = f
		h.watchLocked(filepath.Dir(real))
		if v != "" {
			// One look after the watch: a write between the desk's read
			// (v) and the watch sent no event.
			go h.recheck(real)
		}
	}
	f.paths[c] = path
}

// drop forgets c's hold on f, and f when no desk holds it.
func (h *fileHub) drop(f *openFile, c *conn) {
	delete(f.paths, c)
	delete(f.dirty, c)
	if len(f.paths) > 0 {
		return
	}
	delete(h.files, f.real)
	if f.timer != nil {
		f.timer.Stop()
	}
	dir := filepath.Dir(f.real)
	if h.dirs[dir]--; h.dirs[dir] <= 0 {
		delete(h.dirs, dir)
		if h.watcher != nil {
			_ = h.watcher.Remove(dir)
		}
	}
}

func (h *fileHub) leave(c *conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.desks, c)
	for _, f := range h.files {
		if _, ok := f.paths[c]; ok {
			h.drop(f, c)
		}
	}
}

// watchLocked watches dir (a file's directory, so a rename over the file
// is seen too).
func (h *fileHub) watchLocked(dir string) {
	if h.dirs[dir]++; h.dirs[dir] > 1 || h.closed {
		return
	}
	if h.watcher == nil {
		w, err := fsnotify.NewWatcher()
		if err != nil {
			h.logf("dun-acp: watching files: %v", err)
			return
		}
		h.watcher = w
		go h.watch(w)
	}
	if err := h.watcher.Add(dir); err != nil {
		h.logf("dun-acp: watching %s: %v", dir, err)
	}
}

func (h *fileHub) watch(w *fsnotify.Watcher) {
	for {
		select {
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if ev.Op == fsnotify.Chmod {
				continue
			}
			h.mu.Lock()
			if f := h.files[ev.Name]; f != nil {
				close(f.event)
				f.event = make(chan struct{})
				if f.timer != nil {
					f.timer.Stop()
				}
				real := f.real
				f.timer = time.AfterFunc(settle, func() { h.recheck(real) })
			}
			h.mu.Unlock()
		case _, ok := <-w.Errors:
			if !ok {
				return
			}
		}
	}
}

// recheck reads an open file after a disk event and tells its desks if
// it is not what they were last told. The read is only told once it is
// stable: a write that truncates before it writes fires its first
// event before the content lands, and under load the watch loop can
// miss the next event until after the settle timer fires, so a single
// read can see the truncated (empty) file. Read again after a settle
// and retry while the two reads disagree, so a mid-write snapshot that
// moves within the settle is not told.
//
// A recheck an event overtook (one that arrived after it began) tells
// nothing: that event's recheck reads the file after it. An existing
// empty file is told only when no event follows within emptyWait: it is
// the middle of a truncate-then-write until the write's event says
// otherwise, which two reads a settle apart cannot tell on a loaded box.
func (h *fileHub) recheck(real string) {
	h.mu.Lock()
	var next <-chan struct{}
	if f := h.files[real]; f != nil {
		next = f.event
	}
	h.mu.Unlock()
	if next == nil {
		return
	}
	var content, v string
	var exists bool
	for attempt := 0; attempt < 5; attempt++ {
		_, ver, err := readText(real)
		ex := err == nil
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return // unreadable for now (mid-write, or not text): wait for the next event
		}
		h.settleWait()
		c2, ver2, err2 := readText(real)
		if err2 != nil && !errors.Is(err2, os.ErrNotExist) {
			return
		}
		if ex != (err2 == nil) || ver != ver2 {
			continue // still changing: read again
		}
		content, v, exists = c2, ver2, err2 == nil
		goto stable
	}
	return // kept changing: the next disk event rechecks
stable:
	// The gateway's own writes (an agent's, a desk's save) hold writeMu
	// from their expect to their changed: read once more under it, so what
	// is told is the disk as it is with no write of ours half done, never a
	// read from before one (told after the write's expect, it would report
	// the old content as an outside change). If it moved on, the event
	// that moved it rechecks.
	if h.stable != nil {
		h.stable()
	}
	h.mu.Lock()
	f := h.files[real]
	emptied := exists && content == "" && f != nil && f.version != v
	h.mu.Unlock()
	if emptied {
		select {
		case <-next:
			return
		case <-time.After(h.emptyWait):
		}
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if _, v3, err := readText(real); (err == nil) != exists || exists && v3 != v {
		return
	}
	h.mu.Lock()
	f = h.files[real]
	same := f == nil || f.version == v
	select {
	case <-next:
		same = true // overtaken: the newer event's recheck tells
	default:
	}
	h.mu.Unlock()
	if same {
		return
	}
	if exists {
		h.changed(real, content, v, changeBy{By: "disk"})
	} else {
		h.removed(real)
	}
}

// expect records v as an open file's version before the gateway writes
// it, so the write's own disk event is not reported as an outside change.
func (h *fileHub) expect(real, v string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if f := h.files[real]; f != nil {
		f.version = v
	}
}

// changed tells every desk with real open of its new content.
func (h *fileHub) changed(real, content, v string, by changeBy) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.files[real]
	if f == nil {
		return
	}
	f.version = v
	for c, p := range f.paths {
		c.send(notification("changed", struct {
			Path    string `json:"path"`
			Version string `json:"version"`
			Exists  bool   `json:"exists"`
			Content string `json:"content"`
			changeBy
		}{p, v, true, content, by}))
	}
}

func (h *fileHub) removed(real string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.files[real]
	if f == nil {
		return
	}
	f.version = ""
	for c, p := range f.paths {
		c.send(notification("changed", map[string]any{"path": p, "version": "", "exists": false, "by": "disk"}))
	}
}

// buffer is the unsaved text of real in the desk that most recently said
// it has unsaved changes, if any desk does and answers in time.
func (h *fileHub) buffer(real string) (string, bool) {
	h.mu.Lock()
	f := h.files[real]
	var to *conn
	var best int64
	if f != nil {
		for c, at := range f.dirty {
			if at > best {
				to, best = c, at
			}
		}
	}
	if to == nil {
		h.mu.Unlock()
		return "", false
	}
	h.next++
	id := rawString("b" + strconv.FormatInt(h.next, 10))
	ch := make(chan msg, 1)
	h.asks[idKey(id)] = ch
	path := f.paths[to]
	h.mu.Unlock()
	to.send(msg{f: fields{"jsonrpc": rawString("2.0"), "id": id, "method": rawString("buffer"), "params": mustJSON(map[string]string{"path": path})}})
	defer func() {
		h.mu.Lock()
		delete(h.asks, idKey(id))
		h.mu.Unlock()
	}()
	select {
	case m := <-ch:
		var r struct {
			Content *string `json:"content"`
			Dirty   bool    `json:"dirty"`
		}
		if _, failed := m.lookup("error"); failed || json.Unmarshal(m.get("result"), &r) != nil || r.Content == nil || !r.Dirty {
			return "", false
		}
		return *r.Content, true
	case <-to.done:
	case <-time.After(bufferWait):
		h.logf("dun-acp: a desk did not answer for its buffer of %s in %s; reading the disk", real, bufferWait)
	}
	return "", false
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
