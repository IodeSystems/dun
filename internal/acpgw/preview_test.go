package acpgw

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/std/testwait"
)

func postAuth(t *testing.T, url, auth string, body any) (int, []byte) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(b))
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	req.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	out, _ := io.ReadAll(r.Body)
	return r.StatusCode, out
}

// plain is a GET with no credential at all, as a preview's frame makes it.
func plain(t *testing.T, url string, h http.Header) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range h {
		req.Header[k] = v
	}
	r, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r, string(b)
}

func writeTree(t *testing.T, base string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		p = filepath.Join(base, p)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func resolveItems(t *testing.T, url, auth, cwd string, items []map[string]string) []RefAnswer {
	t.Helper()
	code, b := postAuth(t, url, auth, map[string]any{"cwd": cwd, "items": items})
	if code != 200 {
		t.Fatalf("resolve: %d %s", code, b)
	}
	var out struct{ Items []RefAnswer }
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out.Items
}

// openPreview is POST /preview/open's url, absolute under base.
func openPreview(t *testing.T, base string, body any) string {
	t.Helper()
	code, b := postAuth(t, base+"/preview/open", "tok", body)
	if code != 200 {
		t.Fatalf("open %v: %d %s", body, code, b)
	}
	var o struct{ Cap, URL string }
	_ = json.Unmarshal(b, &o)
	if o.Cap == "" || !strings.HasPrefix(o.URL, "preview/c/"+o.Cap+"/") {
		t.Fatalf("open: %s", b)
	}
	return base + "/" + o.URL
}

func checkSandboxed(t *testing.T, what string, h http.Header) {
	t.Helper()
	csp := h.Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "sandbox ") || strings.Contains(csp, "allow-same-origin") || !strings.Contains(csp, "frame-ancestors 'self'") {
		t.Errorf("%s: CSP %q", what, csp)
	}
	if h.Get("Set-Cookie") != "" || h.Get("Access-Control-Allow-Credentials") != "" || h.Get("Access-Control-Allow-Origin") != "*" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("%s: headers %v", what, h)
	}
}

func TestResolve(t *testing.T) {
	t.Parallel()
	root, outside := tree(t)
	writeTree(t, root, map[string]string{"shot.png": string(tinyPNG), "site/index.html": "<p>hi</p>", "bin.dat": "\x00\x01\x02", "fake.png": "not a png"})
	srv, hs := newTestServer(t)
	_ = srv
	d := dial(t, hs)
	d.init()
	d.newSessionIn(root)

	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	freePort := free.Addr().(*net.TCPAddr).Port
	free.Close()

	items := []map[string]string{
		{"path": "shot.png"},                                    // relative to cwd
		{"path": root + "/site/index.html"},                     // html
		{"path": "./a.txt"},                                     // text
		{"path": "bin.dat"},                                     // other
		{"path": "sub"},                                         // a folder
		{"path": "missing.png"},                                 // not there
		{"path": outside + "/secret.txt"},                       // outside
		{"path": "leak.txt"},                                    // a link out
		{"path": "fake.png"},                                    // an image by name only: text
		{"url": fmt.Sprintf("http://localhost:%d/x?y=1", port)}, // listening
		{"url": fmt.Sprintf("http://127.0.0.1:%d/", freePort)},  // nothing there
		{"url": fmt.Sprintf("http://[::1]:%d", freePort)},
		{"url": "http://example.com/"},                        // not loopback
		{"url": fmt.Sprintf("http://localtest.me:%d/", port)}, // a name that resolves to loopback elsewhere: refused
		{"url": "http://10.0.0.1:80/"},
	}
	got := resolveItems(t, hs.URL+"/resolve", "tok", root, items)
	want := []struct {
		ok   bool
		kind string
	}{{true, "image"}, {true, "html"}, {true, "text"}, {true, "other"}, {true, "dir"}, {false, ""}, {true, "text"}, {true, "text"}, {true, "text"}, // outside and a link out: what the user can read (personRoots)
		{true, "app"}, {false, "app"}, {false, "app"}, {false, ""}, {false, ""}, {false, ""}}
	for i, w := range want {
		if got[i].OK != w.ok || got[i].Kind != w.kind {
			t.Errorf("%v: %+v, want ok=%v kind=%q", items[i], got[i], w.ok, w.kind)
		}
	}
	if got[0].Path != root+"/shot.png" || got[0].Size != int64(len(tinyPNG)) || got[0].Mtime == 0 {
		t.Errorf("the image: %+v", got[0])
	}
	if got[9].Port != port || got[9].URLPath != "/x?y=1" {
		t.Errorf("the app: %+v", got[9])
	}
	// The mutation resolveRefs answers what the route answers, item for item.
	again := resolveItems(t, hs.URL+"/resolve", "tok", root, items)
	v := mustOp(t, hs, `mutation($b: dun_ResolveArgsInput!) { dun { v1 { resolveRefs(body: $b) { items { ok kind path size mtime port urlPath proxied cached why } } } } }`,
		map[string]any{"b": map[string]any{"cwd": root, "items": items}}, "resolveRefs")
	rb, _ := json.Marshal(map[string]any{"items": again})
	sameJSON(t, "resolveRefs", rb, v)
	// Only the desk's user asks.
	if code, _ := postAuth(t, hs.URL+"/resolve", "", map[string]any{"items": items}); code != 401 {
		t.Errorf("unauthenticated resolve: %d", code)
	}
}

func TestPreviewFile(t *testing.T) {
	t.Parallel()
	root, outside := tree(t)
	writeTree(t, root, map[string]string{
		"site/index.html":     `<html><head><link rel="stylesheet" href="/style.css"></head><body><img src='/img/dot.png'><script type="module" src="app.js"></script></body></html>`,
		"site/style.css":      `body { background: url(/img/dot.png) }`,
		"site/app.js":         `import "/lib.js";`,
		"site/img/dot.png":    string(tinyPNG),
		"site/deep/a.css":     `p { background: url("/img/dot.png") }`,
		"site/sub/index.html": "<p>sub</p>",
	})
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "site", "out.txt")); err != nil {
		t.Fatal(err)
	}
	_, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	d.newSessionIn(root)

	// Opening takes the desk's credential; outside the roots opens what the
	// host user can read (personRoots); a relative path is refused.
	if code, _ := postAuth(t, hs.URL+"/preview/open", "", map[string]any{"path": root + "/site/index.html"}); code != 401 {
		t.Errorf("open without a token: %d", code)
	}
	if code, _ := postAuth(t, hs.URL+"/preview/open", "tok", map[string]any{"path": outside + "/secret.txt"}); code != 200 {
		t.Errorf("open outside: %d", code)
	}
	if code, _ := postAuth(t, hs.URL+"/preview/open", "tok", map[string]any{"path": "site/index.html"}); code < 400 {
		t.Errorf("open a relative path: %d", code)
	}
	u := openPreview(t, hs.URL, map[string]any{"path": root + "/site/index.html"})
	base := strings.TrimSuffix(u, "index.html")
	if u2 := openPreview(t, hs.URL, map[string]any{"path": root + "/site/style.css"}); !strings.HasPrefix(u2, base) {
		t.Errorf("a second open of the folder is a new capability: %s vs %s", u2, base)
	}

	// The page, with no credential: sandboxed, its root-relative URLs relative, an import map.
	r, body := plain(t, u, nil)
	if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("the page: %d %v", r.StatusCode, r.Header)
	}
	checkSandboxed(t, "the page", r.Header)
	for _, want := range []string{`href="./style.css"`, `src='./img/dot.png'`, `<script type="importmap">{"imports":{"./":"./","/":"./"}}</script>`, `src="app.js"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s: %s", want, body)
		}
	}
	// Its resources, from the folder.
	if r, b := plain(t, base+"style.css", nil); r.StatusCode != 200 || b != `body { background: url(./img/dot.png) }` || !strings.HasPrefix(r.Header.Get("Content-Type"), "text/css") {
		t.Errorf("style.css: %d %q", r.StatusCode, b)
	}
	if r, b := plain(t, base+"deep/a.css", nil); r.StatusCode != 200 || b != `p { background: url("../img/dot.png") }` {
		t.Errorf("deep/a.css: %d %q", r.StatusCode, b)
	}
	if r, b := plain(t, base+"img/dot.png", nil); r.StatusCode != 200 || b != string(tinyPNG) || r.Header.Get("Content-Type") != "image/png" {
		t.Errorf("dot.png: %d", r.StatusCode)
	}
	if r, _ := plain(t, base+"app.js", nil); !strings.HasPrefix(r.Header.Get("Content-Type"), "text/javascript") {
		t.Errorf("app.js: %v", r.Header)
	}
	// An ETag: a repeat is a 304 (through a tunnel, a few bytes).
	r, _ = plain(t, base+"img/dot.png", nil)
	if r2, _ := plain(t, base+"img/dot.png", http.Header{"If-None-Match": {r.Header.Get("ETag")}}); r2.StatusCode != 304 {
		t.Errorf("revalidated: %d", r2.StatusCode)
	}
	// A folder's index; a folder without a slash goes to it.
	if r, b := plain(t, base+"sub/", nil); r.StatusCode != 200 || !strings.HasSuffix(b, "<p>sub</p>") || !strings.Contains(b, `"/":"../"`) {
		t.Errorf("sub/: %d %q", r.StatusCode, b)
	}
	// Confined to the folder: .. and a link out are refused.
	for _, p := range []string{"../a.txt", "..%2fa.txt", "%2e%2e/a.txt", "out.txt", "sub/../../a.txt"} {
		if r, b := plain(t, base+p, nil); r.StatusCode == 200 {
			t.Errorf("%s served: %q", p, b)
		}
	}
	// Read only; an unknown capability is a 404.
	req, _ := http.NewRequest("PUT", base+"style.css", strings.NewReader("x"))
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != 405 {
		t.Errorf("PUT: %d", r.StatusCode)
	}
	if r, _ := plain(t, hs.URL+"/preview/c/nope/index.html", nil); r.StatusCode != 404 {
		t.Errorf("an unknown capability: %d", r.StatusCode)
	}
	// The capability is no key to the desk's API.
	if r, _ := plain(t, hs.URL+"/fs/read"+q(root+"/a.txt"), http.Header{"Origin": {"null"}}); r.StatusCode != 403 && r.StatusCode != 401 {
		t.Errorf("the API from a preview: %d", r.StatusCode)
	}
	// The cache served the second reads.
	var st struct{ Cache LRUStats }
	_, sb := func() (int, []byte) {
		req, _ := http.NewRequest("GET", hs.URL+"/preview/stats", nil)
		req.Header.Set("Authorization", "Bearer tok")
		r, _ := http.DefaultClient.Do(req)
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, b
	}()
	_ = json.Unmarshal(sb, &st)
	if st.Cache.Entries == 0 || st.Cache.Hits == 0 {
		t.Errorf("stats: %s", sb)
	}
	// resolve says it is open and kept.
	got := resolveItems(t, hs.URL+"/resolve", "tok", root, []map[string]string{{"path": "site/index.html"}})
	if !got[0].Proxied || !got[0].Cached {
		t.Errorf("resolve after a view: %+v", got[0])
	}

	// The hostless app's bundle: everything inlined, no network.
	r, body = plain(t, u+"?dun-bundle=1", nil)
	if r.StatusCode != 200 || !strings.Contains(body, "default-src 'none'") || !strings.Contains(body, "<style>body { background: url(\"data:image/png;base64,") ||
		!strings.Contains(body, "src='data:image/png;base64,") || !strings.Contains(body, `>import "/lib.js";</script>`) || strings.Contains(body, "importmap") {
		t.Errorf("bundle: %d %s", r.StatusCode, body)
	}
}

// A port on loopback, through the preview: headers, streaming, the cache,
// redirects, WebSocket.
func TestPreviewPort(t *testing.T) {
	t.Parallel()
	var seen atomic.Value
	var hits atomic.Int32
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	firstRead := make(chan struct{}) // /events: the desk has the first event
	var once sync.Once
	release := func() { once.Do(func() { close(firstRead) }) }
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Header.Clone())
		switch r.URL.Path {
		case "/":
			hits.Add(1)
			http.SetCookie(w, &http.Cookie{Name: TokenCookie, Value: "evil"})
			w.Header().Set("Clear-Site-Data", `"cookies"`)
			w.Header().Set("ETag", `"v1"`)
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(304)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head></head><body><script src="/main.js"></script><a href="/about">x</a></body></html>`)
		case "/nostore":
			hits.Add(1)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("ETag", `"n"`)
			fmt.Fprint(w, "fresh")
		case "/go":
			http.Redirect(w, r, "/landing?a=1", http.StatusFound)
		case "/abs":
			w.Header().Set("Location", "http://localhost:"+r.Host[strings.LastIndex(r.Host, ":")+1:]+"/x")
			w.WriteHeader(302)
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			// The rest waits until the desk has the first: a proxy
			// that buffers never gives it.
			for i := 0; i < 3; i++ {
				fmt.Fprintf(w, "data: %d\n\n", i)
				w.(http.Flusher).Flush()
				if i == 0 {
					select {
					case <-firstRead:
					case <-r.Context().Done():
						return
					}
				}
			}
		case "/ws":
			c, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer c.Close()
			for {
				mt, m, err := c.ReadMessage()
				if err != nil {
					return
				}
				_ = c.WriteMessage(mt, append([]byte("echo:"), m...))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer app.Close()
	defer release() // before app.Close: a stream left waiting ends
	port := app.Listener.Addr().(*net.TCPAddr).Port

	_, hs := newTestServer(t)
	if code, _ := postAuth(t, hs.URL+"/preview/open", "", map[string]any{"port": port}); code != 401 {
		t.Errorf("open without a token: %d", code)
	}
	base := openPreview(t, hs.URL, map[string]any{"port": port})

	r, body := plain(t, base, http.Header{"Cookie": {TokenCookie + "=tok"}, "Authorization": {"Bearer tok"}, "Referer": {hs.URL + "/"}})
	if r.StatusCode != 200 {
		t.Fatalf("the page: %d %s", r.StatusCode, body)
	}
	checkSandboxed(t, "the app's page", r.Header)
	if r.Header.Get("Clear-Site-Data") != "" {
		t.Error("Clear-Site-Data passed")
	}
	h := seen.Load().(http.Header)
	if h.Get("Cookie") != "" || h.Get("Authorization") != "" || h.Get("Referer") != "" || h.Get(RelayHeader) != "" {
		t.Errorf("the app saw %v", h)
	}
	if !strings.Contains(body, `src="./main.js"`) || !strings.Contains(body, `href="./about"`) || !strings.Contains(body, "importmap") {
		t.Errorf("the page: %s", body)
	}
	// Kept with its ETag: the next view revalidates (304 from the app) and is served from the cache.
	r, body2 := plain(t, base, nil)
	if r.StatusCode != 200 || body2 != body || r.Header.Get("X-Dun-Preview-Cache") != "hit" {
		t.Errorf("the second view: %d %v", r.StatusCode, r.Header)
	}
	if r, _ := plain(t, base, http.Header{"If-None-Match": {`"v1"`}}); r.StatusCode != 304 {
		t.Errorf("the browser's revalidation: %d", r.StatusCode)
	}
	// no-store is not kept.
	n := hits.Load()
	plain(t, base+"nostore", nil)
	plain(t, base+"nostore", nil)
	if hits.Load()-n != 2 {
		t.Errorf("no-store was kept")
	}
	// Redirects stay under the capability.
	if r, _ := plain(t, base+"go", nil); r.StatusCode != 302 || r.Header.Get("Location") != "./landing?a=1" {
		t.Errorf("redirect: %d %q", r.StatusCode, r.Header.Get("Location"))
	}
	if r, _ := plain(t, base+"abs", nil); r.Header.Get("Location") != "./x" {
		t.Errorf("absolute redirect: %q", r.Header.Get("Location"))
	}
	// Streams as it comes: the first event arrives while the app holds
	// the rest.
	res, err := http.Get(base + "events")
	if err != nil {
		t.Fatal(err)
	}
	first := make(chan string, 1)
	go func() {
		line := make([]byte, 64)
		k, _ := res.Body.Read(line)
		first <- string(line[:k])
	}()
	if line := testwait.Recv(t, "the first event, the rest held", 0, first); !strings.HasPrefix(line, "data: 0") {
		t.Errorf("the first event: %q", line)
	}
	release()
	res.Body.Close()
	// A preflight is answered here.
	req, _ := http.NewRequest("OPTIONS", base+"api", nil)
	req.Header.Set("Origin", "null")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "content-type")
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != 204 || r.Header.Get("Access-Control-Allow-Headers") != "content-type" {
		t.Errorf("preflight: %d %v", r.StatusCode, r.Header)
	}
	// WebSocket through it.
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"ws", http.Header{"Origin": {"null"}})
	if err != nil {
		t.Fatal(err)
	}
	_ = ws.WriteMessage(websocket.TextMessage, []byte("hi"))
	if _, m, err := ws.ReadMessage(); err != nil || string(m) != "echo:hi" {
		t.Errorf("ws: %q %v", m, err)
	}
	ws.Close()
	if o := seen.Load().(http.Header).Get("Origin"); o != fmt.Sprintf("http://localhost:%d", port) {
		t.Errorf("the WebSocket's Origin at the app: %q", o)
	}
	// Nothing listens: a 502, not a hang.
	app.Close()
	if r, _ := plain(t, base+"x", nil); r.StatusCode != 502 {
		t.Errorf("a closed port: %d", r.StatusCode)
	}
}

func TestLoopbackOnly(t *testing.T) {
	t.Parallel()
	for h, want := range map[string]bool{"localhost": true, "LOCALHOST.": true, "app.localhost": true, "127.0.0.1": true, "127.1.2.3": true, "::1": true, "[::1]": true, "0.0.0.0": true,
		"example.com": false, "localtest.me": false, "10.0.0.1": false, "192.168.1.160": false, "localhost.example.com": false, "": false} {
		if isLoopbackHost(h) != want {
			t.Errorf("%q: %v", h, !want)
		}
	}
	// The dialer never looks up the URL's host: a URL naming another machine
	// still reaches only this one's loopback (no DNS rebinding to aim it).
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			// Answer the request once it is read: an answer written before
			// it is an "unsolicited response" to the transport, which drops
			// the connection (failed under load, 2026-12-11).
			if _, err := http.ReadRequest(bufio.NewReader(c)); err != nil {
				c.Close()
				return
			}
			fmt.Fprint(c, "HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\nhere")
			c.Close()
		}
	}()
	h := newPreviewHub()
	port := ln.Addr().(*net.TCPAddr).Port
	req, _ := http.NewRequest("GET", fmt.Sprintf("http://example.com:%d/", port), nil)
	res, err := h.tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	if string(b) != "here" {
		t.Errorf("got %q", b)
	}
	if _, err := dialLoopback(t.Context(), 0); err == nil {
		t.Error("port 0 dialed")
	}
}

// Through another gateway: /h/<host>/preview/c/ passes with no credential
// (the far host checks the capability); /h/<host>/resolve and open are gated.
func TestPreviewRelayed(t *testing.T) {
	t.Parallel()
	_, deskHS, _, remoteHS, _ := twoHosts(t)
	root, _ := tree(t)
	writeTree(t, root, map[string]string{"site/index.html": `<link rel="stylesheet" href="s.css">`, "site/s.css": "p{}"})
	d := dialAt(t, deskHS, "/h/remote/a/fake/acp")
	d.init()
	d.newSessionIn(root)
	if code, _ := postAuth(t, deskHS.URL+"/h/remote/resolve", "", map[string]any{"items": []map[string]string{{"path": root + "/site/index.html"}}}); code != 401 {
		t.Errorf("relayed resolve without a token: %d", code)
	}
	got := resolveItems(t, deskHS.URL+"/h/remote/resolve", "tok", root, []map[string]string{{"path": "site/index.html"}})
	if !got[0].OK || got[0].Kind != "html" {
		t.Fatalf("relayed resolve: %+v", got[0])
	}
	u := openPreview(t, deskHS.URL+"/h/remote", map[string]any{"path": root + "/site/index.html"})
	r, body := plain(t, u, nil)
	if r.StatusCode != 200 || !strings.Contains(body, `href="s.css"`) {
		t.Fatalf("relayed page: %d %s", r.StatusCode, body)
	}
	checkSandboxed(t, "relayed page", r.Header)
	noToken(t, "the relayed preview", headerText(r.Header), body)
	if r, b := plain(t, strings.TrimSuffix(u, "index.html")+"s.css", nil); r.StatusCode != 200 || b != "p{}" {
		t.Errorf("relayed css: %d %q", r.StatusCode, b)
	}
	// The capability is the far host's: the desk's gateway does not know it.
	if r, _ := plain(t, deskHS.URL+strings.TrimPrefix(u, deskHS.URL+"/h/remote"), nil); r.StatusCode != 404 {
		t.Errorf("the capability on the wrong host: %d", r.StatusCode)
	}
	_ = remoteHS
}

// The desk's note goes to an agent the desk initialized, and only then.
func TestDeskNote(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t)
	a := s.agent("fake")
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.store == nil {
		t.Skip("no MCP store on the test agent")
	}
	dir := t.TempDir()
	a.initParams = json.RawMessage(`{"clientInfo":{"name":"zed"}}`)
	if strings.Contains(a.setupFor("", dir).instr, "desk") {
		t.Error("the note went to another client's agent")
	}
	a.initParams = json.RawMessage(`{"clientInfo":{"name":"dun-acp-desk"}}`)
	if got := a.setupFor("", dir).instr; !strings.HasPrefix(got, deskNote) {
		t.Errorf("instructions: %q", got)
	}
	// The exact behaviour an agent needs to show the person a page
	// (docs/dun-acp.md "Links resolve to previews"), and its size: the note
	// is in every desk session's prompt.
	for _, w := range []string{"absolute path alone on a line", "sandboxed preview", "http://localhost:PORT/", "asks the person", "Never start a proxy, a static server or a browser"} {
		if !strings.Contains(deskNote, w) {
			t.Errorf("the note lacks %q", w)
		}
	}
	if n := len(deskNote); n > 600 {
		t.Errorf("the note is %d bytes; it is in every desk session's prompt", n)
	}
}
