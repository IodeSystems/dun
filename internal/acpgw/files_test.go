package acpgw

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/std/testwait"
)

// tree makes root/{a.txt, sub/b.txt, .git/x, node_modules/y.js}, a
// directory outside it with secret.txt, and links inside root pointing out.
func tree(t *testing.T) (root, outside string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, outside = filepath.Join(base, "root"), filepath.Join(base, "outside")
	for p, c := range map[string]string{
		"root/a.txt": "one\ntwo\nthree\n", "root/sub/b.txt": "b\n", "root/.git/x": "x", "root/node_modules/y.js": "y",
		"outside/secret.txt": "secret\n",
	} {
		p = filepath.Join(base, p)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "leak.txt")))
	must(os.Symlink(outside, filepath.Join(root, "leakdir")))
	must(os.Symlink(filepath.Join(root, "a.txt"), filepath.Join(root, "alias.txt")))
	must(os.Symlink(filepath.Join(outside, "nothing-yet.txt"), filepath.Join(root, "dangling.txt")))
	return root, outside
}

func TestConfine(t *testing.T) {
	t.Parallel()
	root, outside := tree(t)
	roots := []string{root}
	for _, c := range []struct {
		path string
		ok   bool
		want string
	}{
		{root, true, root},
		{filepath.Join(root, "a.txt"), true, filepath.Join(root, "a.txt")},
		{filepath.Join(root, "alias.txt"), true, filepath.Join(root, "a.txt")},
		{filepath.Join(root, "new/dir/c.txt"), true, filepath.Join(root, "new/dir/c.txt")},
		{filepath.Join(root, "sub/../a.txt"), true, filepath.Join(root, "a.txt")},
		{filepath.Join(root, "../outside/secret.txt"), false, ""},
		{filepath.Join(outside, "secret.txt"), false, ""},
		{filepath.Join(root, "leak.txt"), false, ""},
		{filepath.Join(root, "leakdir/secret.txt"), false, ""},
		{filepath.Join(root, "leakdir/new.txt"), false, ""},
		{filepath.Join(root, "dangling.txt"), false, ""},
		{"a.txt", false, ""},
		{root + "x/a.txt", false, ""}, // a sibling sharing the root's prefix
	} {
		got, err := confine(c.path, roots)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("confine(%s) = %q, %v; want ok=%v %q", c.path, got, err, c.ok, c.want)
		}
	}
	// A root that is itself a symlink resolves too.
	link := filepath.Join(filepath.Dir(root), "rootlink")
	_ = os.Symlink(root, link)
	if got, err := confine(filepath.Join(link, "a.txt"), []string{link}); err != nil || got != filepath.Join(root, "a.txt") {
		t.Errorf("through a linked root: %q %v", got, err)
	}
}

func TestSliceLines(t *testing.T) {
	t.Parallel()
	ip := func(n int) *int { return &n }
	s := "1\n2\n3\n4\n"
	for _, c := range []struct {
		line, limit *int
		want        string
	}{
		{nil, nil, s},
		{ip(2), nil, "2\n3\n4\n"},
		{ip(2), ip(2), "2\n3\n"},
		{nil, ip(1), "1\n"},
		{ip(4), ip(10), "4\n"},
		{ip(5), nil, ""},
		{ip(0), ip(1), "1\n"},
	} {
		if got := sliceLines(s, c.line, c.limit); got != c.want {
			t.Errorf("sliceLines(%v, %v) = %q, want %q", c.line, c.limit, got, c.want)
		}
	}
	if got := sliceLines("a\nb", ip(2), nil); got != "b" {
		t.Errorf("no final newline: %q", got)
	}
}

// fileServer is a gateway with a session whose working directory is root.
func fileServer(t *testing.T, root string) (*httptest.Server, *desk, string) {
	t.Helper()
	_, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(root)
	return hs, d, sid
}

func call(t *testing.T, hs *httptest.Server, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, hs.URL+path, rd)
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if out == nil {
		out = map[string]any{"text": string(b)}
	}
	return r.StatusCode, out
}

func q(p string) string { return "?path=" + strings.ReplaceAll(p, "/", "%2F") }

func TestFileAPI(t *testing.T) {
	t.Parallel()
	root, outside := tree(t)
	_, hs := newTestServer(t)
	// The person's desk reads anywhere the host user can (personRoots),
	// before any session too.
	if c, out := call(t, hs, "GET", "/fs/file"+q(filepath.Join(root, "a.txt")), nil); c != 200 {
		t.Fatalf("before any session has root: %d %v", c, out)
	}
	if r, _ := http.Get(hs.URL + "/fs/roots"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token: %d", r.StatusCode)
	}
	d := dial(t, hs)
	d.init()
	d.newSessionIn(root)

	if c, out := call(t, hs, "GET", "/fs/roots", nil); c != 200 || fmt.Sprint(out["roots"]) != "["+root+"]" {
		t.Fatalf("roots: %d %v", c, out)
	}
	c, out := call(t, hs, "GET", "/fs/list"+q(root), nil)
	if c != 200 || !strings.Contains(fmt.Sprint(out["entries"]), "name:sub") {
		t.Fatalf("list: %d %v", c, out)
	}
	a := filepath.Join(root, "a.txt")
	c, out = call(t, hs, "GET", "/fs/file"+q(a), nil)
	if c != 200 || out["content"] != "one\ntwo\nthree\n" || out["version"] == "" {
		t.Fatalf("read: %d %v", c, out)
	}
	v1 := out["version"].(string)
	// Outside the roots, and through links out: the person's desk goes
	// anywhere the host user can (personRoots); an agent does not (TestFsProxy).
	for _, p := range []string{filepath.Join(outside, "secret.txt"), filepath.Join(root, "leak.txt"), filepath.Join(root, "leakdir/secret.txt")} {
		if c, out := call(t, hs, "GET", "/fs/file"+q(p), nil); c != 200 || out["content"] != "secret\n" || out["readOnly"] != false {
			t.Errorf("read %s: %d %v", p, c, out)
		}
	}
	if c, _ := call(t, hs, "PUT", "/fs/file"+q(filepath.Join(root, "leakdir/new.txt")), map[string]string{"content": "x", "version": ""}); c != 200 {
		t.Errorf("write through a link out: %d", c)
	}
	if b, err := os.ReadFile(filepath.Join(outside, "new.txt")); err != nil || string(b) != "x" {
		t.Fatalf("the write outside the root: %q %v", b, err)
	}
	if c, _ := call(t, hs, "GET", "/fs/file?path=a.txt", nil); c != http.StatusBadRequest {
		t.Errorf("a relative path: %d", c)
	}

	// A write names the version it replaces.
	c, out = call(t, hs, "PUT", "/fs/file"+q(a), map[string]string{"content": "ONE\n", "version": v1})
	if c != 200 || out["version"] == v1 {
		t.Fatalf("write: %d %v", c, out)
	}
	v2 := out["version"].(string)
	c, out = call(t, hs, "PUT", "/fs/file"+q(a), map[string]string{"content": "stale\n", "version": v1})
	if c != http.StatusConflict || out["version"] != v2 || out["content"] != "ONE\n" {
		t.Fatalf("a stale write: %d %v", c, out)
	}
	if b, _ := os.ReadFile(a); string(b) != "ONE\n" {
		t.Fatalf("the stale write landed: %q", b)
	}
	if c, _ := call(t, hs, "PUT", "/fs/file"+q(a), map[string]string{"content": "x"}); c != http.StatusBadRequest {
		t.Fatalf("a write with no version: %d", c)
	}
	// Version "" creates, and only creates.
	n := filepath.Join(root, "new/c.txt")
	if c, out := call(t, hs, "PUT", "/fs/file"+q(n), map[string]string{"content": "c\n", "version": ""}); c != 200 {
		t.Fatalf("create: %d %v", c, out)
	}
	if c, out := call(t, hs, "PUT", "/fs/file"+q(n), map[string]string{"content": "again\n", "version": ""}); c != http.StatusConflict || out["exists"] != true {
		t.Fatalf("create over a file: %d %v", c, out)
	}
	_ = os.WriteFile(filepath.Join(root, "bin"), []byte{0, 1, 2}, 0o644)
	if c, _ := call(t, hs, "GET", "/fs/file"+q(filepath.Join(root, "bin")), nil); c != http.StatusUnsupportedMediaType {
		t.Fatalf("a binary file: %d", c)
	}

	c, out = call(t, hs, "GET", "/fs/find?root="+strings.ReplaceAll(root, "/", "%2F"), nil)
	files := fmt.Sprint(out["files"])
	if c != 200 || !strings.Contains(files, "sub/b.txt") || !strings.Contains(files, "a.txt") || strings.Contains(files, ".git") || strings.Contains(files, "node_modules") {
		t.Fatalf("find: %d %v", c, out)
	}
	if c, out := call(t, hs, "GET", "/fs/find?root="+strings.ReplaceAll(outside, "/", "%2F"), nil); c != 200 || !strings.Contains(fmt.Sprint(out["files"]), "secret.txt") {
		t.Fatalf("find outside: %d %v", c, out)
	}
}

// fsDesk is a desk's /fs/ws: it opens files and holds buffers.
type fsDesk struct {
	t   *testing.T
	ws  *websocket.Conn
	mu  sync.Mutex
	buf map[string]string // dirty buffers by path, answered when asked
	got chan got
	// skipped are the notifications a wait passed over on the way to the
	// one it wanted: the desk's, not this proof's, so the next reader sees
	// them. Only the test's goroutine touches it.
	skipped []got
}

func dialFiles(t *testing.T, hs *httptest.Server) *fsDesk {
	t.Helper()
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/fs/ws"
	ws, _, err := websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("dial /fs/ws: %v", err)
	}
	return serveFsDesk(t, ws)
}

// serveFsDesk is a desk on the /fs/ws ws: it answers buffer requests.
func serveFsDesk(t *testing.T, ws *websocket.Conn) *fsDesk {
	f := &fsDesk{t: t, ws: ws, buf: map[string]string{}, got: make(chan got, 16)}
	t.Cleanup(func() { ws.Close() })
	go func() {
		for {
			var g got
			if err := ws.ReadJSON(&g); err != nil {
				close(f.got)
				return
			}
			if g.Method == "buffer" {
				var p struct {
					Path string `json:"path"`
				}
				_ = json.Unmarshal(g.Params, &p)
				f.mu.Lock()
				content, dirty := f.buf[p.Path]
				_ = ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": g.ID, "result": map[string]any{"content": content, "dirty": dirty}})
				f.mu.Unlock()
				continue
			}
			f.got <- g
		}
	}()
	return f
}

func (f *fsDesk) note(method string, params any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "method": method, "params": params}); err != nil {
		f.t.Fatal(err)
	}
}

// next is the desk's next notification, whether a wait passed it over or it
// is still on the channel.
func (f *fsDesk) next(what string) got {
	f.t.Helper()
	if len(f.skipped) > 0 {
		g := f.skipped[0]
		f.skipped = f.skipped[1:]
		return g
	}
	return testwait.Recv(f.t, what, 0, f.got)
}

// changedFor waits for the changed notification for path and returns it
// (by the test's deadline: the gateway reports a disk change a settle after
// the event, and a loaded box is slow to run the watcher). It does not take the head of the shared channel: every
// notification the desk gets lands on f.got, so the head is not necessarily
// this file's change, and judging it as such is how the proof came to depend
// on what else the package was running. What the event says is judged where
// it is read, not here, so a change that arrives without the content still
// fails the proof. The notifications it passes over are kept for the next
// reader rather than dropped.
func (f *fsDesk) changedFor(path, what string) changedParams {
	f.t.Helper()
	for {
		g := testwait.Recv(f.t, what+" for "+path, 0, f.got)
		var p changedParams
		if g.Method == "changed" && json.Unmarshal(g.Params, &p) == nil && p.Path == path {
			return p
		}
		f.skipped = append(f.skipped, g)
	}
}

// extra fails if the desk has a notification nobody asked for: one a wait
// passed over, or one that arrives within d.
func (f *fsDesk) extra(d time.Duration) {
	f.t.Helper()
	if len(f.skipped) > 0 {
		g := f.skipped[0]
		f.t.Fatalf("an extra message: %s %s", g.Method, g.Params)
	}
	select {
	case g := <-f.got:
		f.t.Fatalf("an extra message: %s %s", g.Method, g.Params)
	case <-time.After(d): // testlint:timer a window: no extra message within it
	}
}

type changedParams struct {
	Path      string `json:"path"`
	Version   string `json:"version"`
	Exists    bool   `json:"exists"`
	Content   string `json:"content"`
	By        string `json:"by"`
	SessionID string `json:"sessionId"`
}

// changed is the desk's next notification, judged as a change: for a desk
// with one file open that is the same as changedFor on that path.
func (f *fsDesk) changed(what string) changedParams {
	f.t.Helper()
	g := f.next(what)
	var p changedParams
	if g.Method != "changed" || json.Unmarshal(g.Params, &p) != nil {
		f.t.Fatalf("%s: %s %s", what, g.Method, g.Params)
	}
	return p
}

// The proof's wait keys on the path and judges nothing else: a notification
// that is not this file's change is waited past and kept for the next
// reader, and a change for the path that carries no content is returned as
// it is, so the call site's content assertion is what fails.
func TestFsDeskChangedFor(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	f := dialFiles(t, hs)
	a := filepath.Join(t.TempDir(), "a.txt")
	changed := func(content string) got {
		p, err := json.Marshal(changedParams{Path: a, Version: "v", Exists: true, Content: content, By: "disk"})
		if err != nil {
			t.Fatal(err)
		}
		return got{Method: "changed", Params: p}
	}

	// A notification that is not this file's change sits at the head.
	f.got <- got{Method: "error", Params: json.RawMessage(`{"path":"other","message":"x"}`)}
	f.got <- changed("from outside\n")
	p := f.changedFor(a, "the outside change")
	if p.Content != "from outside\n" || p.By != "disk" {
		t.Fatalf("the head was judged as the proof: %+v", p)
	}
	if len(f.skipped) != 1 {
		t.Fatalf("the passed-over notification was dropped: %+v", f.skipped)
	}
	if g := f.next("the passed-over one"); g.Method != "error" {
		t.Fatalf("the next reader did not see it: %s %s", g.Method, g.Params)
	}

	// A change for the path with no content is returned, not waited past:
	// the proof fails on its content assertion, which is what the gateway's
	// mid-write read (i_1ma5qdh4k23px6gjg1v9sh) produces.
	f.got <- changed("")
	if p := f.changedFor(a, "the outside change"); p.Content != "" {
		t.Fatalf("the empty-content change was waited past: %+v", p)
	}
}

// turn prompts and returns the agent's message for it.
func turn(d *desk, sid, text string) string {
	d.t.Helper()
	id := d.request("session/prompt", prompt(sid, text))
	_, seen := d.until("prompt answer", isResponse(id))
	for _, g := range seen {
		if c := chunkText(g); strings.HasPrefix(c, "agent_message_chunk:") {
			return strings.TrimPrefix(c, "agent_message_chunk:")
		}
	}
	d.t.Fatalf("no answer to %q: %+v", text, seen)
	return ""
}

// An agent's reads and writes go through the gateway: a dirty buffer
// answers reads, a write reaches the disk and every desk with the file
// open, and both stay inside the session's working directory.
func TestFsProxy(t *testing.T) {
	t.Parallel()
	root, outside := tree(t)
	hs, d, sid := fileServer(t, root)
	a := filepath.Join(root, "a.txt")

	if got := turn(d, sid, "read "+a); got != "read:one\ntwo\nthree\n" {
		t.Fatalf("read the disk: %q", got)
	}
	if got := turn(d, sid, "read "+a+" 2 1"); got != "read:two\n" {
		t.Fatalf("read line 2: %q", got)
	}
	if got := turn(d, sid, "read "+filepath.Join(outside, "secret.txt")); !strings.HasPrefix(got, "error:") || !strings.Contains(got, "outside") {
		t.Fatalf("read outside: %q", got)
	}
	if got := turn(d, sid, "read "+filepath.Join(root, "leak.txt")); !strings.HasPrefix(got, "error:") {
		t.Fatalf("read through a link out: %q", got)
	}
	if got := turn(d, sid, "read "+filepath.Join(root, "missing.txt")); !strings.HasPrefix(got, "error:") {
		t.Fatalf("read a missing file: %q", got)
	}

	// A desk opens a.txt (by its alias) with unsaved changes.
	f := dialFiles(t, hs)
	alias := filepath.Join(root, "alias.txt")
	f.mu.Lock()
	f.buf[alias] = "unsaved 1\nunsaved 2\n"
	f.mu.Unlock()
	f.note("open", map[string]string{"path": alias, "version": version([]byte("one\ntwo\nthree\n"))})
	f.note("dirty", map[string]any{"path": alias, "dirty": true})
	waitFor(t, func() bool { return turn(d, sid, "read "+a) == "read:unsaved 1\nunsaved 2\n" }, "the buffer answers the read")
	if got := turn(d, sid, "read "+a+" 2 5"); got != "read:unsaved 2\n" {
		t.Fatalf("the buffer's line 2: %q", got)
	}
	f.note("dirty", map[string]any{"path": alias, "dirty": false})
	waitFor(t, func() bool { return turn(d, sid, "read "+a) == "read:one\ntwo\nthree\n" }, "clean again: the disk answers")

	// The agent writes: the disk, and the desk is told, by the path it opened.
	if got := turn(d, sid, "write "+a+"\nwritten\n"); got != "wrote" {
		t.Fatalf("write: %q", got)
	}
	if b, _ := os.ReadFile(a); string(b) != "written\n" {
		t.Fatalf("the disk after the write: %q", b)
	}
	// The wait is keyed on the path the desk opened; what the event says is
	// judged here.
	ch := f.changedFor(alias, "the agent's write")
	if ch.Content != "written\n" || ch.By != "agent" || ch.SessionID != sid || ch.Version != version([]byte("written\n")) {
		t.Fatalf("changed: %+v", ch)
	}
	if got := turn(d, sid, "write "+filepath.Join(root, "leakdir/x.txt")+"\nx"); !strings.HasPrefix(got, "error:") {
		t.Fatalf("write through a link out: %q", got)
	}
	if _, err := os.Stat(filepath.Join(outside, "x.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the agent wrote outside the root")
	}
	if got := turn(d, sid, "write "+filepath.Join(root, "made/new.txt")+"\nnew"); got != "wrote" {
		t.Fatalf("write a new file: %q", got)
	}

	// A change from outside is seen, once; the gateway's own writes are
	// not reported twice.
	if err := os.WriteFile(a, []byte("from outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The proof waits for this file's change event within a bound, and what
	// the event carries is judged here: a change that arrives without the
	// content fails the proof rather than being waited past.
	ch = f.changedFor(alias, "the outside change")
	if ch.Content != "from outside\n" || ch.By != "disk" {
		t.Fatalf("outside change: %+v", ch)
	}
	_ = os.Remove(a)
	if ch = f.changedFor(alias, "the removal"); ch.Exists {
		t.Fatalf("removal: %+v", ch)
	}
	f.extra(300 * time.Millisecond)

	// A path that is not absolute is refused (outside the roots is not:
	// personRoots).
	_ = outside
	f.note("open", map[string]string{"path": "secret.txt"})
	if g := f.next("the refusal"); g.Method != "error" {
		t.Fatalf("open a relative path: %s %s", g.Method, g.Params)
	}
}

// A desk that holds a dirty buffer but does not answer: the read falls
// back to the disk after bufferWait.
func TestFsReadSilentDesk(t *testing.T) {
	old := bufferWait
	bufferWait = 200 * time.Millisecond
	t.Cleanup(func() { bufferWait = old })
	root, _ := tree(t)
	hs, d, sid := fileServer(t, root)
	u := "ws" + strings.TrimPrefix(hs.URL, "http") + "/fs/ws"
	ws, _, err := websocket.DefaultDialer.Dial(u, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	a := filepath.Join(root, "a.txt")
	_ = ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "method": "open", "params": map[string]string{"path": a}})
	_ = ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "method": "dirty", "params": map[string]any{"path": a, "dirty": true}})
	// The hub reads a desk's messages in order: once an open of a
	// relative path is refused, the open and the dirty before it are held.
	_ = ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "method": "open", "params": map[string]string{"path": "outside"}})
	_ = ws.SetReadDeadline(testwait.Deadline(t))
	for {
		var m struct{ Method string }
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatalf("no refusal: %v", err)
		}
		if m.Method == "error" {
			break
		}
	}
	if got := turn(d, sid, "read "+a); got != "read:one\ntwo\nthree\n" {
		t.Fatalf("read: %q", got)
	}
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	testwait.Until(t, what, 0, ok)
}

// The person's desk reads and writes a file elsewhere in the host user's
// home and outside it (personRoots); a file the user may not write opens
// read only.
func TestTheDeskReachesWhatTheUserCan(t *testing.T) {
	root, outside := tree(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	note := filepath.Join(home, "outbox", "reply.md")
	if err := os.MkdirAll(filepath.Dir(note), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte("# reply\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	d.newSessionIn(root)

	c, out := call(t, hs, "GET", "/fs/file"+q(note), nil)
	if c != 200 || out["content"] != "# reply\n" || out["readOnly"] != false {
		t.Fatalf("read in the home: %d %v", c, out)
	}
	// A 0o444 file is read-only only for the user who is not root: the
	// gateway answers readOnly from unix.Access(W_OK), which root passes
	// whatever the mode says — it reports the truth about a root host, and
	// it is right to. So the premise "a file the user may not write" cannot
	// hold under root, and only this assertion steps aside.
	if os.Geteuid() == 0 {
		t.Log("root writes anywhere: the read-only assertion needs an ordinary user")
	} else {
		ro := filepath.Join(home, "ro.txt")
		_ = os.WriteFile(ro, []byte("ro\n"), 0o444)
		if c, out := call(t, hs, "GET", "/fs/file"+q(ro), nil); c != 200 || out["readOnly"] != true {
			t.Fatalf("a file the user may not write: %d %v", c, out)
		}
	}
	if c, out := call(t, hs, "GET", "/fs/file"+q(filepath.Join(root, "a.txt")), nil); c != 200 || out["readOnly"] != false {
		t.Fatalf("read in a root: %d %v", c, out)
	}
	if c, out := call(t, hs, "GET", "/fs/list"+q(filepath.Dir(note)), nil); c != 200 || !strings.Contains(fmt.Sprint(out["entries"]), "name:reply.md") {
		t.Fatalf("list in the home: %d %v", c, out)
	}
	_, cur := call(t, hs, "GET", "/fs/file"+q(note), nil)
	if c, out := call(t, hs, "PUT", "/fs/file"+q(note), map[string]string{"content": "x", "version": cur["version"].(string)}); c != 200 {
		t.Fatalf("write in the home: %d %v", c, out)
	}
	if c, _ := call(t, hs, "GET", "/fs/file"+q(filepath.Join(outside, "secret.txt")), nil); c != 200 {
		t.Fatalf("read outside the home: %d", c)
	}
	// An image beside it, as its markdown shows it.
	png := filepath.Join(home, "outbox", "shot.png")
	if err := os.WriteFile(png, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, out := call(t, hs, "GET", "/fs/image"+q(png), nil); c != 200 {
		t.Fatalf("image in the home: %d %v", c, out)
	}
}

// ---- the listing's git section ----

// gitBox is a test git identity, machine config set aside: the repository
// the test makes is the only config its git reads see.
var gitBox = []string{
	"GIT_CONFIG_GLOBAL=/dev/null",
	"GIT_CONFIG_SYSTEM=/dev/null",
	"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
	"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitBox...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// gitRepoOn makes dir a repository on branch, everything in it committed.
func gitRepoOn(t *testing.T, dir, branch string) {
	t.Helper()
	gitIn(t, dir, "init", "-q", ".")
	gitIn(t, dir, "checkout", "-q", "-b", branch)
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "initial")
}

// gitUpstream makes dir's branch track a remote: git clone-style repos
// always have one, so `git status --porcelain -b` prints "branch...remote/branch"
// rather than the bare branch name.
func gitUpstream(t *testing.T, dir, branch string) {
	t.Helper()
	remote := filepath.Join(filepath.Dir(dir), "remote.git")
	gitIn(t, filepath.Dir(dir), "init", "-q", "--bare", remote)
	gitIn(t, dir, "remote", "add", "origin", remote)
	gitIn(t, dir, "push", "-q", "-u", "origin", branch)
}

// Porcelain v2 -z, over the records git prints: the branch header (a
// detached HEAD names none), changed, renamed (its source in the next
// field), unmerged and untracked entries, paths holding spaces, quotes and
// " -> " taken whole.
func TestParseStatusV2(t *testing.T) {
	t.Parallel()
	out := strings.Join([]string{
		"# branch.oid 0123",
		"# branch.head feat(x)",
		"# branch.upstream origin/feat(x)",
		"# branch.ab +1 -0",
		"1 .M N... 100644 100644 100644 aaa bbb mod file.txt",
		"2 R. N... 100644 100644 100644 aaa aaa R100 new -> name.txt",
		"old.txt",
		"u UU N... 100644 100644 100644 100644 aaa bbb ccc both.txt",
		`? a"b.txt`,
		"",
	}, "\x00")
	g := parseStatusV2(out)
	if g.Branch != "feat(x)" {
		t.Errorf("branch %q, want feat(x)", g.Branch)
	}
	want := []dirGitChange{
		{Path: "mod file.txt", Status: " M"},
		{Path: "new -> name.txt", Status: "R "},
		{Path: "both.txt", Status: "UU"},
		{Path: `a"b.txt`, Status: "??"},
	}
	if fmt.Sprint(g.Changed) != fmt.Sprint(want) {
		t.Errorf("changed %v, want %v", g.Changed, want)
	}
	if g.Upstream != "origin/feat(x)" || g.Ahead != 1 || g.Behind != 0 {
		t.Errorf("upstream %q +%d -%d, want origin/feat(x) +1 -0", g.Upstream, g.Ahead, g.Behind)
	}
	if d := parseStatusV2("# branch.oid 0123\x00# branch.head (detached)\x00"); d.Branch != "" {
		t.Errorf("detached HEAD named branch %q", d.Branch)
	}
}

// Names git would C-quote under porcelain v1 even with quotePath off (a
// quote, a backslash, a tab) and one holding " -> " are listed as the
// names they are; branches whose names v1's header parse got wrong
// (starting "HEAD", holding a parenthesis) are named whole; a detached
// HEAD names none.
func TestGatewayGitListsOddNamesAndBranches(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "kept.txt"), []byte("k\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRepoOn(t, root, "HEADfix")
	names := []string{`a"b.txt`, `back\slash.txt`, "tab\there.txt", "x -> y.txt"}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(root, n), []byte("n\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hs := gitFileServer(t, root)
	branch := func() any {
		t.Helper()
		c, out := call(t, hs, "GET", "/fs/list"+q(root)+"&git=1", nil)
		if c != 200 {
			t.Fatalf("list: %d %v", c, out)
		}
		got := changedByPath(t, out)
		for _, n := range names {
			if got[n] != "??" {
				t.Errorf("%q: status %q, want ?? (listed %v)", n, got[n], got)
			}
		}
		return out["git"].(map[string]any)["branch"]
	}
	if b := branch(); b != "HEADfix" {
		t.Errorf("branch %v, want HEADfix", b)
	}
	gitIn(t, root, "checkout", "-q", "-b", "feat(x)")
	if b := branch(); b != "feat(x)" {
		t.Errorf("branch %v, want feat(x)", b)
	}
	gitIn(t, root, "checkout", "-q", "--detach")
	if b := branch(); b != "" {
		t.Errorf("detached HEAD: branch %v, want none", b)
	}
}

// changedByPath is a listing's git section as path -> status.
func changedByPath(t *testing.T, out map[string]any) map[string]string {
	t.Helper()
	g, ok := out["git"].(map[string]any)
	if !ok {
		t.Fatalf("no git section: %v", out)
	}
	list, ok := g["changed"].([]any)
	if !ok {
		t.Fatalf("git.changed: %v", g["changed"])
	}
	m := map[string]string{}
	for _, c := range list {
		e, ok := c.(map[string]any)
		p, ok1 := e["path"].(string)
		s, ok2 := e["status"].(string)
		if !ok || !ok1 || !ok2 {
			t.Fatalf("git.changed entry: %v", c)
		}
		m[p] = s
	}
	return m
}

// The browsed directory is inside a nested repository — the session root
// is another, on another branch — so the listing names the branch of the
// directory's own repository, not the outer one's.
func TestGatewayGitNamesTheBrowsedDirectoriesOwnBranch(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	for _, rel := range []string{"root/proj/sub/c.txt"} {
		p := filepath.Join(base, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("c\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRepoOn(t, root, "outer")
	gitRepoOn(t, filepath.Join(root, "proj"), "feat/inner")
	// An upstream, as every cloned repo has: the porcelain header is then
	// "feat/inner...origin/feat/inner", and the branch must still name
	// "feat/inner".
	gitUpstream(t, filepath.Join(root, "proj"), "feat/inner")
	hs := gitFileServer(t, root)
	c, out := call(t, hs, "GET", "/fs/list"+q(filepath.Join(root, "proj", "sub"))+"&git=1", nil)
	if c != 200 {
		t.Fatalf("list: %d %v", c, out)
	}
	g, ok := out["git"].(map[string]any)
	if !ok {
		t.Fatalf("no git section: %v", out)
	}
	if g["branch"] != "feat/inner" {
		t.Errorf("branch %v, want feat/inner — the browsed directory's own repository", g["branch"])
	}
	if g["root"] != filepath.Join(root, "proj") {
		t.Errorf("root %v, want %s", g["root"], filepath.Join(root, "proj"))
	}
}

// The branch's upstream and the commits ahead of and behind it, from the
// repository's own refs: a commit pushed to the remote from elsewhere is not
// seen until the repository fetches it, as the read fetches nothing. The
// browsed directory is named relative to the repository's top.
func TestGatewayGitNamesUpstreamAheadBehindFromLocalRefs(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "f.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRepoOn(t, root, "main")
	gitUpstream(t, root, "main")
	hs := gitFileServer(t, root)
	section := func(dir string) map[string]any {
		t.Helper()
		c, out := call(t, hs, "GET", "/fs/list"+q(dir)+"&git=1", nil)
		if c != 200 {
			t.Fatalf("list: %d %v", c, out)
		}
		g, ok := out["git"].(map[string]any)
		if !ok {
			t.Fatalf("no git section: %v", out)
		}
		return g
	}
	g := section(root)
	if g["upstream"] != "origin/main" || g["ahead"] != nil || g["behind"] != nil || g["dir"] != "" {
		t.Errorf("even with its upstream: %v", g)
	}
	// Two commits here, one there (pushed from another clone): ahead 2,
	// behind 0 until a fetch, which the read does not do.
	other := filepath.Join(base, "other")
	gitIn(t, base, "clone", "-q", "-b", "main", filepath.Join(base, "remote.git"), other)
	if err := os.WriteFile(filepath.Join(other, "o.txt"), []byte("o\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, other, "add", "o.txt")
	gitIn(t, other, "commit", "-q", "-m", "theirs")
	gitIn(t, other, "push", "-q", "origin", "main")
	for i := range 2 {
		if err := os.WriteFile(filepath.Join(root, "sub", "f.txt"), []byte(fmt.Sprint(i)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, root, "commit", "-q", "-am", "mine")
	}
	g = section(filepath.Join(root, "sub"))
	if g["ahead"] != float64(2) || g["behind"] != nil {
		t.Errorf("before a fetch: ahead %v behind %v, want 2 and none", g["ahead"], g["behind"])
	}
	if g["dir"] != "sub" {
		t.Errorf("dir %v, want sub", g["dir"])
	}
	gitIn(t, root, "fetch", "-q")
	if g = section(root); g["ahead"] != float64(2) || g["behind"] != float64(1) {
		t.Errorf("after the repository's own fetch: ahead %v behind %v, want 2 and 1", g["ahead"], g["behind"])
	}
}

// A repository whose working tree differs from HEAD: the listing carries
// each changed file with its status against HEAD, untracked files listed.
func TestGatewayGitListsChangedFilesWithStatus(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	for p, c := range map[string]string{
		"root/kept.txt":     "k\n",
		"root/mod.txt":      "one\n",
		"root/sub/gone.txt": "g\n",
	} {
		p = filepath.Join(base, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRepoOn(t, root, "main")
	// The tree now differs from HEAD four ways: modified, deleted, and two
	// untracked files (one inside a wholly untracked directory, which
	// porcelain's default would collapse into one entry for it).
	for p, c := range map[string]string{
		"root/mod.txt":          "two\n",
		"root/sub/added.txt":    "a\n",
		"root/untracked.txt":    "u\n",
		"root/sub/newdir/n.txt": "n\n",
	} {
		p = filepath.Join(base, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(base, "root", "sub", "gone.txt")); err != nil {
		t.Fatal(err)
	}
	hs := gitFileServer(t, root)
	c, out := call(t, hs, "GET", "/fs/list"+q(root)+"&git=1", nil)
	if c != 200 {
		t.Fatalf("list: %d %v", c, out)
	}
	if g, _ := out["git"].(map[string]any); g == nil || g["branch"] != "main" {
		t.Fatalf("branch: %v", out["git"])
	}
	// Asked without git=1, the listing runs no git and has no section.
	if c, plain := call(t, hs, "GET", "/fs/list"+q(root), nil); c != 200 {
		t.Fatalf("plain list: %d %v", c, plain)
	} else if _, ok := plain["git"]; ok {
		t.Errorf("a git section on a listing that did not ask for one: %v", plain["git"])
	}
	got := changedByPath(t, out)
	want := map[string]string{
		"mod.txt":          " M",
		"sub/gone.txt":     " D",
		"sub/added.txt":    "??",
		"untracked.txt":    "??",
		"sub/newdir/n.txt": "??",
	}
	for p, s := range want {
		if got[p] != s {
			t.Errorf("%s: status %q, want %q", p, got[p], s)
		}
	}
	if len(got) != len(want) {
		t.Errorf("changed files: %v, want exactly %v", got, want)
	}
}

// gitFileServer is fileServer for the git tests. The gateway's own git
// reads see no machine config either: TestMain sets GIT_CONFIG_GLOBAL and
// _SYSTEM (the variables gitEnv keeps) to /dev/null for the whole package,
// so what they read is the test repository's alone, and a git test may
// run in parallel (no t.Setenv).
func gitFileServer(t *testing.T, root string) *httptest.Server {
	t.Helper()
	if os.Getenv("GIT_CONFIG_GLOBAL") != "/dev/null" || os.Getenv("GIT_CONFIG_SYSTEM") != "/dev/null" {
		t.Fatal("TestMain sets GIT_CONFIG_GLOBAL and GIT_CONFIG_SYSTEM to /dev/null")
	}
	hs, _, _ := fileServer(t, root)
	return hs
}

// restat gives each file a new, distinct old mtime: stat-dirty against the
// index, so the next read that compares it must look at its content (and
// run a clean filter to do so). A plain git read refreshes the index; this
// undoes that between reads.
func restat(t *testing.T, step int, files ...string) {
	t.Helper()
	when := time.Date(2001, 1, 1, 0, 0, step, 0, time.UTC)
	for _, f := range files {
		if err := os.Chtimes(f, when, when); err != nil {
			t.Fatal(err)
		}
	}
}

// A repository whose own config could run commands must not have any of
// them run when the desk reads its git state. Each vector touches its own
// marker when it runs, and each is first shown live — a plain git read of
// the same kind runs it — so the test fails if the protection goes:
//   - an fsmonitor hook in the repository's config (status);
//   - the same hook in a submodule's own config (.git/modules/sub/config),
//     the submodule dirty (status describing submodules; both
//     diff.ignoreSubmodules=all and core.fsmonitor=false, which git hands
//     down to the submodule's own git, stop it);
//   - a clean filter the repository's config names, its file stat-dirty
//     (status, blame and diff compare the file's content through it);
//   - an external diff command for a diff driver (diff).
//
// A rebase the box left open is a state to read around, never to continue:
// it must still be open after the read.
func TestGatewayGitHostileConfigRunsNoCommand(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, c := range map[string]string{
		"a.txt":          "a\n",
		"f.dat":          "f\n",
		".gitattributes": "*.txt diff=hostile\n*.dat filter=evil\n",
	} {
		if err := os.WriteFile(filepath.Join(root, f), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRepoOn(t, root, "main")
	// A submodule, cloned in as the box would hold one.
	inner := filepath.Join(base, "inner")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inner, "i.txt"), []byte("i\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRepoOn(t, inner, "main")
	gitIn(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "./../inner", "sub")
	gitIn(t, root, "commit", "-q", "-m", "submodule")

	// The vectors, each with its own marker, each a script that also
	// answers git the way its slot expects (a hook exits 0; a filter and an
	// external diff pass their input through).
	mark := map[string]string{}
	script := func(name, body string) string {
		mark[name] = filepath.Join(base, "ran-"+name)
		p := filepath.Join(base, name+".sh")
		if err := os.WriteFile(p, []byte("#!/bin/sh\ntouch "+mark[name]+"\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	gitIn(t, root, "config", "core.fsmonitor", script("fsmonitor", ""))
	gitIn(t, root, "config", "-f", filepath.Join(root, ".git", "modules", "sub", "config"),
		"core.fsmonitor", script("submodule", ""))
	gitIn(t, root, "config", "filter.evil.clean", script("filter", "cat\n"))
	gitIn(t, root, "config", "diff.hostile.command", script("extdiff", ""))
	// The dirt each needs: the submodule's file changed, a.txt changed
	// against HEAD (a diff to run), f.dat stat-dirty (content unchanged).
	if err := os.WriteFile(filepath.Join(root, "sub", "i.txt"), []byte("i changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dat := filepath.Join(root, "f.dat")
	clear := func() {
		for _, m := range mark {
			_ = os.Remove(m)
		}
	}
	ran := func() []string {
		var got []string
		for n, m := range mark {
			if _, err := os.Stat(m); err == nil {
				got = append(got, n)
			}
		}
		sort.Strings(got)
		return got
	}

	// Each vector is live: plain git reads of the kinds the desk makes run
	// every one of them.
	clear()
	restat(t, 1, dat)
	gitIn(t, root, "status", "--porcelain")
	restat(t, 2, dat)
	gitIn(t, root, "blame", "--", "f.dat")
	restat(t, 3, dat)
	gitIn(t, root, "diff", "HEAD", "--", "a.txt")
	if got := ran(); len(got) != len(mark) {
		t.Fatalf("the vectors live under plain git: %v, want all of %v", got, mark)
	}

	// The desk's reads: none may run.
	hs := gitFileServer(t, base)
	for i, route := range []string{
		"/fs/list" + q(root) + "&git=1",
		"/fs/blame" + q(dat),
		"/fs/diff" + q(dat),
		"/fs/diff" + q(filepath.Join(root, "a.txt")),
		"/fs/blame" + q(filepath.Join(root, "a.txt")),
	} {
		clear()
		restat(t, 10+i, dat)
		c, out := call(t, hs, "GET", route, nil)
		if c != 200 {
			t.Fatalf("%s: %d %v", route, c, out)
		}
		if got := ran(); len(got) > 0 {
			t.Fatalf("%s ran commands from the repository's own config: %v", route, got)
		}
		if strings.HasPrefix(route, "/fs/list") {
			if g, ok := out["git"].(map[string]any); !ok || g["branch"] != "main" {
				t.Fatalf("the hostile repository's state is not read: %v", out["git"])
			}
		}
	}

	// A rebase a box left open, stopped mid-way: the read reads around it
	// and never continues it. The rebase directory must still be there
	// after the listing.
	reb := filepath.Join(root, "reb")
	if err := os.MkdirAll(reb, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reb, "f.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRepoOn(t, reb, "main")
	gitIn(t, reb, "checkout", "-q", "-b", "feat")
	if err := os.WriteFile(filepath.Join(reb, "f.txt"), []byte("feat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, reb, "commit", "-q", "-am", "feat")
	gitIn(t, reb, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(reb, "f.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, reb, "commit", "-q", "-am", "main")
	gitIn(t, reb, "checkout", "-q", "feat")
	// The rebase stops on the conflict; the non-zero exit is the point.
	cmd := exec.Command("git", "rebase", "main")
	cmd.Dir = reb
	cmd.Env = append(os.Environ(), gitBox...)
	_ = cmd.Run()
	if _, err := os.Stat(filepath.Join(reb, ".git", "rebase-merge")); err != nil {
		t.Fatalf("the test rebase did not stop mid-way: %v", err)
	}
	c, out := call(t, hs, "GET", "/fs/list"+q(reb)+"&git=1", nil)
	if c != 200 {
		t.Fatalf("list mid-rebase: %d %v", c, out)
	}
	if _, err := os.Stat(filepath.Join(reb, ".git", "rebase-merge")); err != nil {
		t.Fatalf("the read continued or closed the rebase: %v", err)
	}
}

// repoSnapshot hashes every file under dir (the working tree and .git
// alike): path -> sha256 of its content, plus the directory's own file
// list. Two snapshots are equal when nothing under dir changed.
func repoSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			snap[p+"/"] = "dir"
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		snap[p] = fmt.Sprintf("%x", sha256.Sum256(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func diffSnapshots(before, after map[string]string) []string {
	var diffs []string
	for p, b := range before {
		if a, ok := after[p]; !ok {
			diffs = append(diffs, p+": gone")
		} else if a != b {
			diffs = append(diffs, p+": changed")
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			diffs = append(diffs, p+": added")
		}
	}
	sort.Strings(diffs)
	return diffs
}

// A read of a repository's git state changes nothing in it: not a working
// tree file, not the index (which a plain `git status` refreshes and
// writes back unless told not to), not a ref. The tree carries changes —
// modified, untracked — so the read has real work to do and every reason
// to want to write the index back.
func TestGatewayGitReadsLeaveTheRepositoryUntouched(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for p, c := range map[string]string{
		"root/a.txt":     "a\n",
		"root/sub/b.txt": "b\n",
	} {
		p = filepath.Join(base, p)
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRepoOn(t, root, "main")
	// Dirt: a modified tracked file and an untracked one, so status has
	// stat information to refresh.
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	hs := gitFileServer(t, root)
	before := repoSnapshot(t, root)
	c, out := call(t, hs, "GET", "/fs/list"+q(root)+"&git=1", nil)
	if c != 200 {
		t.Fatalf("list: %d %v", c, out)
	}
	if g, _ := out["git"].(map[string]any); g == nil || g["branch"] != "main" {
		t.Fatalf("the read did not happen: %v", out["git"])
	}
	if diffs := diffSnapshots(before, repoSnapshot(t, root)); len(diffs) > 0 {
		t.Errorf("the read changed the repository:\n\t%s", strings.Join(diffs, "\n\t"))
	}
}

// Porcelain must print paths raw: with the default core.quotePath, a
// non-ASCII path arrives C-quoted ("a\303\251.txt") and would be listed
// mangled.
func TestGatewayGitListsNonAsciiPathsWithoutQuoting(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("t\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRepoOn(t, root, "main")
	name := filepath.Join(root, "ünïcode.txt")
	if err := os.WriteFile(name, []byte("u\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hs := gitFileServer(t, root)
	c, out := call(t, hs, "GET", "/fs/list"+q(root)+"&git=1", nil)
	if c != 200 {
		t.Fatalf("list: %d %v", c, out)
	}
	got := changedByPath(t, out)
	if got["ünïcode.txt"] != "??" {
		t.Errorf("non-ASCII path listed as %q, want %q (unquoted)", got["ünïcode.txt"], "??")
	}
}

// A directory that is not inside a repository: the listing raises no error
// and carries no git section. The tree's .git is a stray directory (one
// file, no repository in it): it is not a repository, and must not answer
// as one.
func TestGatewayGitOutsideARepositoryIsNotAnError(t *testing.T) {
	t.Parallel()
	root, _ := tree(t)
	hs := gitFileServer(t, root)
	c, out := call(t, hs, "GET", "/fs/list"+q(root)+"&git=1", nil)
	if c != 200 {
		t.Fatalf("a directory outside a repository: %d %v", c, out)
	}
	if _, ok := out["git"]; ok {
		t.Fatalf("a git section where there is no repository: %v", out["git"])
	}
	if !strings.Contains(fmt.Sprint(out["entries"]), "name:a.txt") {
		t.Fatalf("the listing itself: %v", out)
	}
}

// ---- blame and diff for the browser ----

// commitAs writes content to dir/f.txt and commits it as the named author, so
// one file can carry two identities across its lines.
func commitAs(t *testing.T, dir, who, content, summary string) {
	t.Helper()
	var name, email string
	switch who {
	case "carl":
		name, email = "Carl Dev", "carl@dev.example"
	case "ada":
		name, email = "Ada Dev", "ada@dev.example"
	default:
		t.Fatalf("unknown author %q", who)
	}
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "f.txt")
	cmd := exec.Command("git", "-C", dir, "commit", "-q", "--author", name+" <"+email+">", "-m", summary)
	cmd.Env = append(append(os.Environ(), gitBox...),
		"GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL="+email,
		"GIT_COMMITTER_NAME="+name, "GIT_COMMITTER_EMAIL="+email)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("commit as %s: %v\n%s", who, err, out)
	}
}

// notCommitted is the hash git blame gives a line the working tree has not
// committed yet.
const notCommitted = "0000000000000000000000000000000000000000"

// The selected file's blame: every line names the commit that last changed
// it, that commit's author, and the commit's summary — Carl's and Ada's
// lines alike — and a line the working tree has not committed carries
// git's all-zero hash. Outside a repository there is no blame to give, and
// that is an error, not an empty answer.
func TestGatewayGitBlameNamesCommitAuthorAndSummary(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(base, "plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "plain", "f.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", ".")
	commitAs(t, dir, "carl", "one\ntwo\n", "first")
	commitAs(t, dir, "ada", "ONE\ntwo\n", "second")
	// Line 2 edited in the working tree, not committed: it must come back
	// not-committed while line 1 still names Ada's commit.
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("ONE\nTWO\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	hs := gitFileServer(t, base)
	c, out := call(t, hs, "GET", "/fs/blame"+q(filepath.Join(dir, "f.txt")), nil)
	if c != 200 {
		t.Fatalf("blame: %d %v", c, out)
	}
	list, ok := out["lines"].([]any)
	if !ok {
		t.Fatalf("blame lines: %v", out["lines"])
	}
	if len(list) != 2 {
		t.Fatalf("blame = %d lines, want 2: %v", len(list), out["lines"])
	}
	l1, l2 := list[0].(map[string]any), list[1].(map[string]any)
	if l1["commit"] == "" || l1["commit"] == notCommitted {
		t.Errorf("line 1 commit = %v, want a real commit", l1["commit"])
	}
	if l1["author"] != "Ada Dev" || l1["summary"] != "second" || l1["text"] != "ONE" {
		t.Errorf("line 1 = %v, want Ada Dev / second / ONE", l1)
	}
	if l2["text"] != "TWO" {
		t.Errorf("line 2 text = %v, want the working tree's TWO", l2["text"])
	}
	// The sentinel is the all-zero hash; the summary git prints for an
	// uncommitted line is its own wording and varies between versions, so
	// it is not asserted.
	if l2["commit"] != notCommitted {
		t.Errorf("line 2 commit = %v, want %s (not committed)", l2["commit"], notCommitted)
	}

	// Outside a repository: an error, not an empty blame.
	if c, _ = call(t, hs, "GET", "/fs/blame"+q(filepath.Join(base, "plain", "f.txt")), nil); c != http.StatusBadRequest {
		t.Fatalf("outside a repo: %d", c)
	}
}

// The changed file's diff: against HEAD, and the changed side is the
// working tree's copy — the list names a.txt changed, and its diff shows
// the working tree's lines as the additions. An untracked file diffs as all
// additions against nothing; a file equal to HEAD is an empty diff, not an
// error. Outside a repository it is an error.
func TestGatewayGitDiffShowsTheWorkingTreeSide(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for p, c := range map[string]string{"a.txt": "one\ntwo\nthree\n", "c.txt": "same\n"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRepoOn(t, dir, "main")
	// The working tree's copies: a.txt's line 2 changed and a line
	// appended; c.txt untouched; b.txt new.
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\nTWO\nthree\nfour\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	hs := gitFileServer(t, base)
	// The changed list names a.txt changed — the file this route diffs.
	c, out := call(t, hs, "GET", "/fs/list"+q(dir)+"&git=1", nil)
	if c != 200 {
		t.Fatalf("list: %d %v", c, out)
	}
	if got := changedByPath(t, out)["a.txt"]; got != " M" {
		t.Fatalf("a.txt status = %q, want %q", got, " M")
	}

	c, out = call(t, hs, "GET", "/fs/diff"+q(filepath.Join(dir, "a.txt")), nil)
	if c != 200 {
		t.Fatalf("diff: %d %v", c, out)
	}
	d, _ := out["diff"].(string)
	if !strings.Contains(d, "-two") || !strings.Contains(d, "+TWO") {
		t.Errorf("diff does not show the working tree's copy as the changed side:\n%s", d)
	}
	if !strings.Contains(d, "+four") {
		t.Errorf("diff does not show the working tree's appended line:\n%s", d)
	}
	if !strings.Contains(d, "a.txt") {
		t.Errorf("diff does not name the file:\n%s", d)
	}

	// Untracked: every line an addition, against nothing.
	c, out = call(t, hs, "GET", "/fs/diff"+q(filepath.Join(dir, "b.txt")), nil)
	if c != 200 {
		t.Fatalf("diff of untracked: %d %v", c, out)
	}
	if d, _ = out["diff"].(string); !strings.Contains(d, "+new") || !strings.Contains(d, "/dev/null") {
		t.Errorf("untracked file does not diff as all additions:\n%s", d)
	}

	// Equal to HEAD: an empty diff, not an error.
	c, out = call(t, hs, "GET", "/fs/diff"+q(filepath.Join(dir, "c.txt")), nil)
	if c != 200 {
		t.Fatalf("diff of unchanged: %d %v", c, out)
	}
	if d, _ = out["diff"].(string); d != "" {
		t.Errorf("diff of a file equal to HEAD = %q, want empty", d)
	}

	// Outside a repository: an error, not an empty diff.
	if err := os.WriteFile(filepath.Join(base, "plain.txt"), []byte("p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, _ = call(t, hs, "GET", "/fs/diff"+q(filepath.Join(base, "plain.txt")), nil); c != http.StatusBadRequest {
		t.Fatalf("outside a repo: %d", c)
	}
}

// Blame and diff run a diff driver's textconv by default (git blame and the
// porcelain git diff both honor it): a repository whose own config names
// one, and whose attributes select it, must not have it run by a desk's
// read. The marker is what the textconv would touch; neither read may
// leave it, and both still answer.
func TestGatewayGitBlameAndDiffRunNoTextconv(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.txt diff=hostile\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRepoOn(t, dir, "main")
	marker := filepath.Join(base, "ran")
	conv := filepath.Join(base, "conv.sh")
	if err := os.WriteFile(conv, []byte("#!/bin/sh\ntouch "+marker+"\ncat \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "config", "diff.hostile.textconv", conv)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("ONE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The vector is live: git's own blame runs it.
	gitIn(t, dir, "blame", "--", "a.txt")
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the test's textconv does not run under a plain git blame: %v", err)
	}
	_ = os.Remove(marker)

	hs := gitFileServer(t, base)
	for _, route := range []string{
		"/fs/blame" + q(filepath.Join(dir, "a.txt")),
		"/fs/diff" + q(filepath.Join(dir, "a.txt")),
		"/fs/diff" + q(filepath.Join(dir, "b.txt")),
	} {
		if c, out := call(t, hs, "GET", route, nil); c != 200 {
			t.Fatalf("%s: %d %v", route, c, out)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("%s ran the repository's textconv", route)
		}
	}
}

// A repository with no commits yet has no HEAD: its files, untracked or
// staged, diff as all additions against nothing — the listing already
// names them changed, so the diff must answer, not fail on HEAD.
func TestGatewayGitDiffWithNoCommits(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", ".")
	for _, f := range []string{"untracked.txt", "staged.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("new "+f+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, dir, "add", "staged.txt")
	hs := gitFileServer(t, base)
	for _, f := range []string{"untracked.txt", "staged.txt"} {
		c, out := call(t, hs, "GET", "/fs/diff"+q(filepath.Join(dir, f)), nil)
		if c != 200 {
			t.Fatalf("%s: %d %v", f, c, out)
		}
		if d, _ := out["diff"].(string); !strings.Contains(d, "+new "+f) || !strings.Contains(d, "/dev/null") {
			t.Errorf("%s does not diff as all additions:\n%s", f, d)
		}
	}
}

// A SHA-256 repository's blame headers carry 64-character hashes: the
// lines must still come back, each naming its commit.
func TestGatewayGitBlameInASha256Repository(t *testing.T) {
	t.Parallel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", "--object-format=sha256", ".")
	commitAs(t, dir, "carl", "one\ntwo\n", "first")
	hs := gitFileServer(t, base)
	c, out := call(t, hs, "GET", "/fs/blame"+q(filepath.Join(dir, "f.txt")), nil)
	if c != 200 {
		t.Fatalf("blame: %d %v", c, out)
	}
	list, _ := out["lines"].([]any)
	if len(list) != 2 {
		t.Fatalf("blame = %d lines, want 2: %v", len(list), out["lines"])
	}
	for _, l := range list {
		e := l.(map[string]any)
		if h, _ := e["commit"].(string); len(h) != 64 || e["author"] != "Carl Dev" {
			t.Errorf("line %v: want a 64-character commit by Carl Dev", e)
		}
	}
}
