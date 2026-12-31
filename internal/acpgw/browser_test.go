package acpgw

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/std/testwait"
)

// The cobrowsing tests run a real headless browser (FindBrowser's: on
// PATH or Playwright's), skipped with a message where there is none. They
// load only their own pages on 127.0.0.1, so they run it without its
// sandbox, which Ubuntu 23.10 and later do not let it set up, unless the
// headless shell in /opt (sandboxedShell) is there, which can.

func needBrowser(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("a real browser: not in -short")
	}
	bin, err := FindBrowser(BrowserConfig{})
	if err != nil {
		t.Skipf("no browser for the cobrowsing tests (%v): install Chromium, or npx playwright install chromium-headless-shell", err)
	}
	browserSlot(t, 1)
	return bin
}

// browserSlots bounds the browsers the package's parallel tests run at
// once. A tab capture runs alone (browserAlone): with several Chromes
// beside it, "Error starting tab capture" failed TestBrowserVideo in 2 of
// 4 -race runs (2026-12-31).
const browserSlots = 3

var (
	browserSem   = make(chan struct{}, browserSlots)
	browserAll   sync.Mutex // one test at a time takes its slots
	browserTests sync.Map   // testing.TB -> true: its slots are taken
)

// browserSlot takes n of the browser slots for t until its end, once a
// test: a later call is a no-op. It is taken before t starts a browser,
// so the browser's own cleanup runs first.
func browserSlot(t testing.TB, n int) {
	t.Helper()
	if _, held := browserTests.LoadOrStore(t, true); held {
		return
	}
	// Each taker queues on browserAll: a test gathering every slot is not
	// overtaken by the ones that start after it, and two gatherers never
	// hold half the slots each.
	browserAll.Lock()
	defer browserAll.Unlock()
	for range n {
		select {
		case browserSem <- struct{}{}:
		case <-testwait.After(t):
			t.Fatalf("no browser slot by the test's deadline (%d of %d taken)", len(browserSem), browserSlots)
		}
	}
	t.Cleanup(func() {
		for range n {
			<-browserSem
		}
	})
}

// browserAlone takes every browser slot for t: no other test's browser
// runs beside it. Call it before needBrowser or needChrome.
func browserAlone(t testing.TB) { browserSlot(t, browserSlots) }

// sandboxedShell is a headless shell installed with what its sandbox
// needs (an AppArmor profile, or a setuid sandbox helper): the tests run
// it with its sandbox where it is there.
const sandboxedShell = "/opt/chrome-headless-shell/chrome-headless-shell"

// probed remembers each bin's probeBrowser answer: the probe launches a
// real browser, once per bin per test process.
var probed sync.Map // bin -> error

// probeBrowser says whether bin starts headless with its sandbox, the way
// these tests run it: one launch of about:blank. A browser aborts at
// launch when its sandbox cannot run (Chrome's setuid helper not
// root-owned mode 4755 is the common case) — the host's environment, not
// the code under test — so a host whose browsers cannot sandbox skips the
// sandboxed tests (or falls back to the sandbox-less engine, browserGateway
// and engineConfig) instead of failing them.
func probeBrowser(bin string) error {
	if v, ok := probed.Load(bin); ok {
		err, _ := v.(error) // a nil answer is stored as nil: the browser started
		return err
	}
	dir, err := os.MkdirTemp("", "browserprobe")
	if err != nil {
		probed.Store(bin, err)
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), browserStartTimeout) // testlint:timer a probe: a browser that does not start in time is skipped, never a failure
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--headless", "--disable-gpu", "--no-first-run",
		"--no-default-browser-check", "--user-data-dir="+dir, "--dump-dom", "about:blank")
	out, err := cmd.CombinedOutput()
	if err != nil {
		if s := strings.TrimSpace(lastLines(string(out), 3)); s != "" {
			err = fmt.Errorf("%w: %s", err, s)
		}
	}
	probed.Store(bin, err)
	return err
}

func browserGateway(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	bin := needBrowser(t)
	cfg := BrowserConfig{Command: bin, NoSandbox: true, Args: []string{testResolver}}
	if probeBrowser(sandboxedShell) == nil {
		cfg = BrowserConfig{Command: sandboxedShell, Args: []string{testResolver}}
	}
	s, hs := newTestServer(t)
	s.SetBrowserConfig(cfg)
	s.SetSelfURL(hs.URL)
	return s, hs
}

// testResolver sends every *.test name to 127.0.0.1, so a test page has
// an origin that is not loopback (script there is asked: browserscript.go).
const testResolver = "--host-resolver-rules=MAP *.test 127.0.0.1"

// siteURL is u (an httptest server's 127.0.0.1 URL) at name, a *.test
// host testResolver maps back to 127.0.0.1.
func siteURL(u, name string) string {
	return strings.Replace(u, "127.0.0.1", name, 1)
}

// testPages is a page with a button, a field and a form posting to
// another origin (other), which answers "posted".
func testPages(t *testing.T) (page, other *httptest.Server) {
	t.Helper()
	other = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_ = r.ParseForm()
		fmt.Fprintf(w, `<!doctype html><title>Posted</title><p id=got>posted %s q=%s</p>`, r.Method, r.FormValue("q"))
	}))
	t.Cleanup(other.Close)
	page = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/two" {
			fmt.Fprint(w, `<!doctype html><title>Two</title><h1>Page two</h1>`)
			return
		}
		fmt.Fprintf(w, `<!doctype html><title>Test page</title>
<h1>Cobrowse test</h1>
<p id=out>not yet</p>
<button id=go onclick="document.getElementById('out').textContent='clicked'">Go</button>
<input id=name name=name placeholder="Your name">
<form id=f method=post action="%s/submit"><input name=q value=hello><button id=send type=submit>Send</button></form>
<a href="/two">Two</a>`, other.URL)
	}))
	t.Cleanup(page.Close)
	return page, other
}

func postJSON(t *testing.T, u, body string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, u, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

// viewer is a test desk on a window's WebSocket.
type viewer struct {
	t  *testing.T
	ws *websocket.Conn
}

type viewerOut struct {
	T       string          `json:"t"`
	URL     string          `json:"url"`
	Title   string          `json:"title"`
	Loading bool            `json:"loading"`
	Driver  string          `json:"driver"`
	Data    string          `json:"data"`
	Meta    json.RawMessage `json:"meta"`
	Message string          `json:"message"`
	Asks    []askView       `json:"asks"`
	Gone    string          `json:"gone"`
}

func dialViewer(t *testing.T, base, path string) *viewer {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+path, http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatalf("viewer: %v", err)
	}
	t.Cleanup(func() { ws.Close() })
	return &viewer{t, ws}
}

func (v *viewer) send(m map[string]any) {
	if err := v.ws.WriteJSON(m); err != nil {
		v.t.Fatal(err)
	}
}

func (v *viewer) until(what string, f func(viewerOut) bool) viewerOut {
	v.t.Helper()
	for {
		_ = v.ws.SetReadDeadline(testwait.Deadline(v.t))
		var m viewerOut
		if err := v.ws.ReadJSON(&m); err != nil {
			v.t.Fatalf("waiting for %s: %v", what, err)
		}
		if f(m) {
			return m
		}
	}
}

// poll waits for the page's expression to be want.
func poll(t *testing.T, w *bwin, expr, want string) {
	t.Helper()
	var last string
	if !testwait.Eventually(t, func() bool {
		ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
		defer cancel()
		v, err := w.eval(ctx, expr)
		if err == nil {
			last = jsonString(v)
		}
		return err == nil && last == want
	}) {
		t.Fatalf("%s: %q, want %q", expr, last, want)
	}
}

func TestBrowserWindow(t *testing.T) {
	t.Parallel()
	s, hs := browserGateway(t)
	page, _ := testPages(t)
	code, b := postJSON(t, hs.URL+"/browser/windows", "{}")
	if code != http.StatusOK {
		t.Fatalf("new window: %d %s", code, b)
	}
	var info winInfo
	_ = json.Unmarshal(b, &info)
	if info.Driver != "person" || info.Agent != "" {
		t.Errorf("a person's window: %+v", info)
	}
	v := dialViewer(t, hs.URL, "/browser/windows/"+info.ID+"/ws")
	v.send(map[string]any{"t": "resize", "w": 800, "h": 600, "dpr": 1})
	v.send(map[string]any{"t": "nav", "url": strings.TrimPrefix(page.URL, "http://")}) // as typed in the URL bar
	// The page's state and a frame of it at the tile's size, in either order.
	var f viewerOut
	loaded := false
	v.until("the page loaded and a frame of it", func(m viewerOut) bool {
		if m.T == "frame" && strings.Contains(string(m.Meta), `"deviceWidth":800`) {
			f = m
		}
		loaded = loaded || (m.T == "state" && m.URL == page.URL+"/" && m.Title == "Test page" && !m.Loading)
		return loaded && f.Data != ""
	})
	if jpg, err := base64.StdEncoding.DecodeString(f.Data); err != nil || !bytes.HasPrefix(jpg, []byte{0xff, 0xd8}) {
		t.Fatalf("frame: not a JPEG (%v)", err)
	}
	var meta struct {
		W float64 `json:"deviceWidth"`
		H float64 `json:"deviceHeight"`
	}
	_ = json.Unmarshal(f.Meta, &meta)
	if meta.W != 800 || meta.H != 600 {
		t.Errorf("frame at %gx%g, want the tile's 800x600", meta.W, meta.H)
	}

	w := s.browsers.window(info.ID)
	ctx := context.Background()
	p, err := w.locate(ctx, "#go", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"mousePressed", "mouseReleased"} {
		v.send(map[string]any{"t": "mouse", "type": typ, "x": p.X, "y": p.Y, "button": "left", "clickCount": 1})
	}
	poll(t, w, "document.getElementById('out').textContent", "clicked")
	p, _ = w.locate(ctx, "#name", "")
	for _, typ := range []string{"mousePressed", "mouseReleased"} {
		v.send(map[string]any{"t": "mouse", "type": typ, "x": p.X, "y": p.Y, "button": "left", "clickCount": 1})
	}
	v.send(map[string]any{"t": "text", "text": "Ada"})
	v.send(map[string]any{"t": "key", "type": "keyDown", "key": "!", "code": "Digit1", "text": "!", "keyCode": 49})
	v.send(map[string]any{"t": "key", "type": "keyUp", "key": "!", "code": "Digit1", "keyCode": 49})
	poll(t, w, "document.getElementById('name').value", "Ada!")

	// The URL bar's history.
	v.send(map[string]any{"t": "nav", "url": page.URL + "/two"})
	v.until("page two", func(m viewerOut) bool { return m.T == "state" && m.Title == "Two" })
	v.send(map[string]any{"t": "back"})
	v.until("back", func(m viewerOut) bool { return m.T == "state" && m.URL == page.URL+"/" })
	v.send(map[string]any{"t": "nav", "url": "file:///etc/passwd"})
	v.until("file: refused", func(m viewerOut) bool { return m.T == "error" && strings.Contains(m.Message, "only http and https") })

	// Closing a window closes its page only.
	_, b = postJSON(t, hs.URL+"/browser/windows", "{}")
	var second winInfo
	_ = json.Unmarshal(b, &second)
	proc := s.browsers.procByKey("e:shell")
	req, _ := http.NewRequest(http.MethodDelete, hs.URL+"/browser/windows/"+info.ID, nil)
	req.Header.Set("Authorization", "Bearer tok")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("close: %v %v", err, resp)
	}
	v.until("closed", func(m viewerOut) bool { return m.T == "state" && m.Gone != "" })
	w2 := s.browsers.window(second.ID)
	if w2 == nil || s.browsers.procByKey("e:shell") != proc {
		t.Fatal("closing one window took the other, or the browser")
	}
	if err := w2.navigate(ctx, page.URL+"/two"); err != nil {
		t.Fatalf("the other window: %v", err)
	}
	poll(t, w2, "document.title", "Two")
	if s.browsers.launches != 1 {
		t.Errorf("%d browsers started, want 1 for every window", s.browsers.launches)
	}

	// Nothing outlives the gateway.
	pid := proc.cmd.Process.Pid
	s.browsers.closeAll()
	select {
	case <-proc.exited:
	case <-testwait.After(t):
		t.Fatal("the browser outlived the gateway")
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Errorf("browser pid %d still there", pid)
	}
}

// mcpCall posts one JSON-RPC request to an MCP endpoint.
func mcpCall(endpoint, auth, method string, params any) (int, json.RawMessage, error) {
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body, nil
}

type toolResult struct {
	Content []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Data     string `json:"data"`
		MimeType string `json:"mimeType"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

func (r toolResult) text() string {
	var out []string
	for _, c := range r.Content {
		if c.Type == "text" {
			out = append(out, c.Text)
		}
	}
	return strings.Join(out, "\n")
}

// callTool is tools/call on an MCP endpoint.
func callTool(endpoint, auth, name string, args map[string]any) (toolResult, error) {
	code, body, err := mcpCall(endpoint, auth, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return toolResult{}, err
	}
	var r struct {
		Result toolResult `json:"result"`
		Error  *mcpError  `json:"error"`
	}
	if err := json.Unmarshal(body, &r); err != nil || code != http.StatusOK {
		return toolResult{}, fmt.Errorf("%d %s", code, body)
	}
	if r.Error != nil {
		return toolResult{}, fmt.Errorf("%s", r.Error.Message)
	}
	return r.Result, nil
}

// httpServer is the Streamable HTTP server in an mcpServers list.
func httpServer(servers json.RawMessage) (endpoint, auth string) {
	var ss []struct {
		Type    string `json:"type"`
		Name    string `json:"name"`
		URL     string `json:"url"`
		Headers []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"headers"`
	}
	_ = json.Unmarshal(servers, &ss)
	for _, s := range ss {
		if s.Type == "http" && s.Name == mcpServerName {
			for _, h := range s.Headers {
				if h.Name == "Authorization" {
					auth = h.Value
				}
			}
			return s.URL, auth
		}
	}
	return "", ""
}

// fakeMCPPrompt is the fake agent's browser prompts, through the MCP
// server session/new gave it: "mcp" answers the mcpServers it got;
// "browse URL" navigates and reads; "bclick TEXT" clicks; "beval SCRIPT"
// runs script (the person is asked); "bshot" takes a screenshot.
func fakeMCPPrompt(text string, servers json.RawMessage) (string, bool) {
	cmd, arg, _ := strings.Cut(text, " ")
	tools := map[string]func() (string, map[string]any){
		"browse": func() (string, map[string]any) { return "browser_navigate", map[string]any{"url": arg} },
		"bclick": func() (string, map[string]any) { return "browser_click", map[string]any{"text": arg} },
		"beval":  func() (string, map[string]any) { return "browser_eval", map[string]any{"script": arg} },
		"bshot":  func() (string, map[string]any) { return "browser_screenshot", map[string]any{} },
		"bread":  func() (string, map[string]any) { return "browser_read", map[string]any{} },
		// "pbrowse BROWSER URL": navigate in a window of that named browser.
		"pbrowse": func() (string, map[string]any) {
			p, u, _ := strings.Cut(arg, " ")
			return "browser_navigate", map[string]any{"url": u, "browser": p}
		},
		// "btype SELECTOR TEXT": type into a field.
		"btype": func() (string, map[string]any) {
			sel, txt, _ := strings.Cut(arg, " ")
			return "browser_type", map[string]any{"selector": sel, "text": txt}
		},
	}
	if cmd == "mcp" {
		return "mcp:" + string(servers), true
	}
	tool := tools[cmd]
	if tool == nil {
		return "", false
	}
	endpoint, auth := httpServer(servers)
	if endpoint == "" {
		return "error:no browser MCP server offered", true
	}
	if _, _, err := mcpCall(endpoint, auth, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "fake"}}); err != nil {
		return "error:" + err.Error(), true
	}
	name, args := tool()
	r, err := callTool(endpoint, auth, name, args)
	if err != nil {
		return "error:" + err.Error(), true
	}
	if (cmd == "browse" || cmd == "pbrowse") && !r.IsError {
		if r2, err := callTool(endpoint, auth, "browser_read", map[string]any{"max_chars": 400}); err == nil {
			r = r2
		}
	}
	out := r.text()
	for _, c := range r.Content {
		if c.Type == "image" {
			out += fmt.Sprintf(" [%s image, %d base64 characters]", c.MimeType, len(c.Data))
		}
	}
	if r.IsError {
		return "tool error: " + out, true
	}
	return "tool: " + out, true
}

// waitAsk waits for a question in w and answers it.
type askView struct{ ID, Kind, Origin, Detail string }

func waitAsk(t *testing.T, w *bwin, kind, choice string) askView {
	t.Helper()
	var a *bask
	testwait.Until(t, "a "+kind+" question", 0, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		if len(w.asks) > 0 {
			a = w.asks[0]
		}
		return a != nil
	})
	if a.Kind != kind {
		t.Fatalf("asked %s, want %s", a.Kind, kind)
	}
	w.answer(a.ID, choice)
	return askView{ID: a.ID, Kind: a.Kind, Origin: a.Origin, Detail: a.Detail}
}

func TestBrowserMCP(t *testing.T) {
	t.Parallel()
	s, hs := browserGateway(t)
	page, other := testPages(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	d.request("session/prompt", prompt(sid, "mcp"))
	g, _ := d.until("the agent's mcpServers", func(g got) bool { return strings.HasPrefix(chunkText(g), "agent_message_chunk:mcp:") })
	servers := json.RawMessage(strings.TrimPrefix(chunkText(g), "agent_message_chunk:mcp:"))
	endpoint, auth := httpServer(servers)
	if endpoint != hs.URL+"/browser/mcp" || !strings.HasPrefix(auth, "Bearer ") || len(auth) < 40 {
		t.Fatalf("offered %s", servers)
	}

	// The secret, and nothing else, opens it.
	for _, a := range []string{"", "Bearer tok", "Bearer nope"} {
		if code, _, _ := mcpCall(endpoint, a, "tools/list", nil); code != http.StatusUnauthorized {
			t.Errorf("with %q: %d, want 401", a, code)
		}
	}
	code, body, _ := mcpCall(endpoint, auth, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if code != http.StatusOK || !strings.Contains(string(body), `"protocolVersion":"2025-06-18"`) {
		t.Fatalf("initialize: %d %s", code, body)
	}
	_, body, _ = mcpCall(endpoint, auth, "tools/list", nil)
	for _, n := range []string{"browser_navigate", "browser_back", "browser_click", "browser_type", "browser_press", "browser_scroll", "browser_read", "browser_screenshot", "browser_eval", "browser_wait"} {
		if !strings.Contains(string(body), `"`+n+`"`) {
			t.Errorf("tools/list has no %s", n)
		}
	}

	r, err := callTool(endpoint, auth, "browser_navigate", map[string]any{"url": page.URL})
	if err != nil || r.IsError || !strings.Contains(r.text(), "Test page") {
		t.Fatalf("navigate: %v %+v", err, r)
	}
	// The desk is told, so the window opens beside the session.
	g, _ = d.until("the browser note", isMethod(noteBrowser))
	w := s.browsers.sessionWindow("fake", sid)
	if w == nil || !strings.Contains(string(g.Params), w.ID) || !strings.Contains(string(g.Params), `"opened"`) {
		t.Fatalf("note %s for window %v", g.Params, w)
	}
	if w.info().Driver != "agent" {
		t.Error("the agent's window is not driven by the agent")
	}

	r, _ = callTool(endpoint, auth, "browser_read", nil)
	for _, want := range []string{"Cobrowse test", "not yet", `button "Go"  [#go]`, `[#name]`, "POST " + other.URL + "/submit", "→ /two"} {
		if !strings.Contains(r.text(), want) {
			t.Errorf("read has no %q:\n%s", want, r.text())
		}
	}
	if r, _ = callTool(endpoint, auth, "browser_click", map[string]any{"selector": "#go"}); r.IsError {
		t.Fatalf("click: %s", r.text())
	}
	poll(t, w, "document.getElementById('out').textContent", "clicked")
	if r, _ = callTool(endpoint, auth, "browser_type", map[string]any{"selector": "#name", "text": "Grace"}); r.IsError {
		t.Fatalf("type: %s", r.text())
	}
	if r, _ = callTool(endpoint, auth, "browser_press", map[string]any{"key": "Shift+A"}); r.IsError {
		t.Fatalf("press: %s", r.text())
	}
	poll(t, w, "document.getElementById('name').value", "GraceA")
	r, _ = callTool(endpoint, auth, "browser_click", map[string]any{"text": "Two"})
	if !strings.Contains(r.text(), "/two") {
		t.Errorf("click by text: %s", r.text())
	}
	if r, _ = callTool(endpoint, auth, "browser_back", nil); !strings.Contains(r.text(), "Test page") {
		t.Errorf("back: %s", r.text())
	}
	r, _ = callTool(endpoint, auth, "browser_screenshot", nil)
	if len(r.Content) == 0 || r.Content[0].Type != "image" || r.Content[0].MimeType != "image/png" {
		t.Fatalf("screenshot: %+v", r)
	}
	if png, _ := base64.StdEncoding.DecodeString(r.Content[0].Data); !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Error("screenshot: not a PNG")
	}
	if r, _ = callTool(endpoint, auth, "browser_wait", map[string]any{"selector": "#send", "timeout_ms": 2000}); r.IsError {
		t.Errorf("wait: %s", r.text())
	}
	if r, _ = callTool(endpoint, auth, "browser_wait", map[string]any{"selector": "#nothing", "timeout_ms": 300}); !r.IsError {
		t.Error("wait for nothing did not fail")
	}

	// Script asks first on a site that is not loopback: refused, then
	// allowed for the site, then not asked.
	site := siteURL(page.URL, "page.test")
	if r, _ = callTool(endpoint, auth, "browser_navigate", map[string]any{"url": site}); r.IsError {
		t.Fatalf("navigate to %s: %s", site, r.text())
	}
	evalAsync := func(script string) chan toolResult {
		ch := make(chan toolResult, 1)
		go func() { r, _ := callTool(endpoint, auth, "browser_eval", map[string]any{"script": script}); ch <- r }()
		return ch
	}
	ch := evalAsync("document.title")
	a := waitAsk(t, w, "script", "refuse")
	if a.Origin != site || a.Detail != "document.title" {
		t.Errorf("asked %+v", a)
	}
	if r = <-ch; !r.IsError || !strings.Contains(r.text(), "refused") {
		t.Errorf("refused eval: %+v", r)
	}
	ch = evalAsync("1 + 1")
	waitAsk(t, w, "script", "site")
	if r = <-ch; r.IsError || r.text() != "2" {
		t.Errorf("allowed eval: %+v", r)
	}
	if r, _ = callTool(endpoint, auth, "browser_eval", map[string]any{"script": "Promise.resolve({a: [1, 'x']})"}); r.text() != `{"a":[1,"x"]}` {
		t.Errorf("eval once allowed for the site: %+v", r)
	}
	_, _ = callTool(endpoint, auth, "browser_navigate", map[string]any{"url": page.URL})

	// A form posted to a site the window has not been to asks; refused, it
	// does not go.
	clickAsync := func() chan toolResult {
		ch := make(chan toolResult, 1)
		go func() {
			r, _ := callTool(endpoint, auth, "browser_click", map[string]any{"selector": "#send"})
			ch <- r
		}()
		return ch
	}
	ch = clickAsync()
	a = waitAsk(t, w, "post", "refuse")
	if a.Origin != other.URL || !strings.HasPrefix(a.Detail, "POST "+other.URL+"/submit") {
		t.Errorf("asked %+v", a)
	}
	if r = <-ch; !strings.Contains(r.text(), "refused") {
		t.Errorf("refused post: %+v", r)
	}
	if inf := w.info(); inf.URL != page.URL+"/" {
		t.Errorf("after a refused post the window is at %s, want the page it was on", inf.URL)
	}
	_, _ = callTool(endpoint, auth, "browser_navigate", map[string]any{"url": page.URL})
	ch = clickAsync()
	waitAsk(t, w, "post", "once")
	if r = <-ch; !strings.Contains(r.text(), "Posted") {
		t.Errorf("allowed post: %+v", r)
	}
	poll(t, w, "document.getElementById('got').textContent", "posted POST q=hello")

	// Taken over: actions are refused, reading is not.
	_ = w.personInput(context.Background(), viewerMsg{T: "take"})
	if r, _ = callTool(endpoint, auth, "browser_navigate", map[string]any{"url": page.URL}); !r.IsError || !strings.Contains(r.text(), "taken over") {
		t.Errorf("navigate while taken over: %+v", r)
	}
	if r, _ = callTool(endpoint, auth, "browser_read", nil); r.IsError {
		t.Errorf("read while taken over: %+v", r)
	}
	_ = w.personInput(context.Background(), viewerMsg{T: "give"})
	if r, _ = callTool(endpoint, auth, "browser_navigate", map[string]any{"url": page.URL}); r.IsError {
		t.Errorf("navigate once given back: %+v", r)
	}

	// The desk's "Browser" for the session is the same window.
	_, b := postJSON(t, hs.URL+"/browser/windows", `{"agent":"fake","sessionId":"`+sid+`"}`)
	var info winInfo
	_ = json.Unmarshal(b, &info)
	if info.ID != w.ID {
		t.Errorf("the session's window again: %s, want %s", info.ID, w.ID)
	}
}

// The fake agent drives the browser through the MCP server it was given,
// as any ACP agent would.
func TestBrowserFakeAgent(t *testing.T) {
	t.Parallel()
	_, hs := browserGateway(t)
	page, _ := testPages(t)
	// The browser starts first: the desk's reads below allow 10 s each,
	// and a cold start (a snap Chromium on a loaded CI runner) may take
	// longer; how long a start may take is TestBrowserWindow's matter.
	if code, b := postJSON(t, hs.URL+"/browser/windows", "{}"); code != http.StatusOK {
		t.Fatalf("starting the browser: %d %s", code, b)
	}
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	id := d.request("session/prompt", prompt(sid, "browse "+page.URL))
	g, seen := d.until("the reply", func(g got) bool { return strings.HasPrefix(chunkText(g), "agent_message_chunk:tool") })
	if !strings.Contains(chunkText(g), "Cobrowse test") {
		t.Errorf("browse: %s", chunkText(g))
	}
	noted := false
	for _, x := range seen {
		noted = noted || x.Method == noteBrowser
	}
	if !noted {
		t.Error("no browser note before the reply")
	}
	d.until("the turn's end", isResponse(id))
}

func TestOfferBrowser(t *testing.T) {
	t.Parallel()
	h := &browserHub{mcp: map[string]*mcpBinding{}, selfURL: "http://127.0.0.1:7477", shimExe: "/bin/dun-acp"}
	a := &Agent{Name: "x", browser: h}
	m := msg{f: fields{"jsonrpc": rawString("2.0"), "id": rawString("1"), "method": rawString("session/new"),
		"params": json.RawMessage(`{"cwd":"/tmp","mcpServers":[{"name":"mine","command":"m","args":[],"env":[]}]}`)}}

	// No mcpCapabilities.http: the stdio shim, which every agent takes.
	a.initRes = json.RawMessage(`{"agentCapabilities":{}}`)
	out, secret := a.offerBrowser(m, "")
	var p struct {
		MCPServers []map[string]any `json:"mcpServers"`
	}
	_ = json.Unmarshal(out.get("params"), &p)
	// Three: the desk's, the browser's and the messages' (msg.go), which
	// has the same secret at /msg/mcp.
	if secret == "" || len(p.MCPServers) != 3 || p.MCPServers[0]["name"] != "mine" || p.MCPServers[2]["name"] != msgServerName ||
		!strings.Contains(string(mustJSON(p.MCPServers[2]["env"])), "http://127.0.0.1:7477/msg/mcp") || !strings.Contains(string(mustJSON(p.MCPServers[2]["env"])), secret) {
		t.Fatalf("offer: %s", out.get("params"))
	}
	shim := p.MCPServers[1]
	if shim["command"] != "/bin/dun-acp" || fmt.Sprint(shim["args"]) != "[mcp-shim]" || shim["type"] != nil ||
		!strings.Contains(string(mustJSON(shim["env"])), secret) || !strings.Contains(string(mustJSON(shim["env"])), "http://127.0.0.1:7477/browser/mcp") {
		t.Errorf("stdio offer: %v", shim)
	}
	if b, ok := h.binding(secret); !ok || b.sid != "" {
		t.Errorf("binding before the answer: %+v %v", b, ok)
	}
	h.bindMCP(secret, "x", "", "s9", false)
	if b, _ := h.binding(secret); b.sid != "s9" || b.agent != "x" {
		t.Errorf("bound to %+v", b)
	}
	if again, s2 := a.offerBrowser(out, ""); s2 != "" || string(again.get("params")) != string(out.get("params")) {
		t.Error("offered twice")
	}

	// HTTP when the agent says it takes it.
	a.initRes = json.RawMessage(`{"agentCapabilities":{"mcpCapabilities":{"http":true}}}`)
	out, secret = a.offerBrowser(m, "s1")
	_ = json.Unmarshal(out.get("params"), &p)
	srv := p.MCPServers[1]
	if srv["type"] != "http" || srv["url"] != "http://127.0.0.1:7477/browser/mcp" || !strings.Contains(string(mustJSON(srv["headers"])), "Bearer "+secret) {
		t.Errorf("http offer: %v", srv)
	}
	h.bindMCP(secret, "x", "s1", "", true)
	if _, ok := h.binding(secret); ok {
		t.Error("a refused session's secret is kept")
	}

	// A gateway that does not know its URL offers nothing.
	h.selfURL = ""
	if out, s := a.offerBrowser(m, ""); s != "" || string(out.get("params")) != string(m.get("params")) {
		t.Error("offered with no URL")
	}
}

func TestMCPShim(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var auths, sessions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		auths = append(auths, r.Header.Get("Authorization"))
		sessions = append(sessions, r.Header.Get("Mcp-Session-Id"))
		mu.Unlock()
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&m)
		if len(m.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if m.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "sess1")
		}
		if m.Method == "boom" {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"m":%q}}`+"\n", m.ID, m.Method)
	}))
	defer srv.Close()
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n")
	var out bytes.Buffer
	if err := RunMCPShim(in, &out, srv.URL, "sec"); err != nil {
		t.Fatal(err)
	}
	in = strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"boom"}` + "\n")
	if err := RunMCPShim(in, &out, srv.URL, "sec"); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"m":"initialize"`) || !strings.Contains(lines[1], `"id":2`) || !strings.Contains(lines[1], `"error"`) {
		t.Errorf("shim wrote:\n%s", out.String())
	}
	for _, a := range auths {
		if a != "Bearer sec" {
			t.Errorf("auth %q", a)
		}
	}
	if err := RunMCPShim(strings.NewReader(""), &out, "", ""); err == nil {
		t.Error("no URL: no error")
	}
}

func TestBrowserRelay(t *testing.T) {
	t.Parallel()
	bin := needBrowser(t)
	desk, deskHS, remote, _, logs := twoHosts(t)
	remote.SetBrowserConfig(BrowserConfig{Command: bin, NoSandbox: true})
	page, _ := testPages(t)
	code, b := postJSON(t, deskHS.URL+"/h/remote/browser/windows", "{}")
	if code != http.StatusOK {
		t.Fatalf("a window on remote: %d %s", code, b)
	}
	var info winInfo
	_ = json.Unmarshal(b, &info)
	if remote.browsers.window(info.ID) == nil || desk.browsers.window(info.ID) != nil || desk.browsers.procByKey("e:shell") != nil {
		t.Fatal("the window is not on the remote host's browser")
	}
	v := dialViewer(t, deskHS.URL, "/h/remote/browser/windows/"+info.ID+"/ws")
	v.send(map[string]any{"t": "resize", "w": 640, "h": 480, "dpr": 1})
	v.send(map[string]any{"t": "nav", "url": page.URL})
	loaded, framed := false, false
	v.until("the page and a frame, through the relay", func(m viewerOut) bool {
		loaded = loaded || (m.T == "state" && m.Title == "Test page")
		framed = framed || (m.T == "frame" && len(m.Data) > 100)
		return loaded && framed
	})
	if code, _ := postJSON(t, deskHS.URL+"/h/nowhere/browser/windows", "{}"); code != http.StatusNotFound {
		t.Errorf("an unknown host: %d", code)
	}
	noToken(t, "logs", logs.String())
}

func TestNormalizeURL(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"example.com":            "https://example.com",
		"localhost:5173/x":       "http://localhost:5173/x",
		"127.0.0.1:8080":         "http://127.0.0.1:8080",
		"http://a.b/c?d#e":       "http://a.b/c?d#e",
		"about:blank":            "about:blank",
		"file:///etc/passwd":     "",
		"javascript:alert(1)":    "",
		"  https://x.example/  ": "https://x.example/",
	} {
		got, err := normalizeURL(in)
		if (want == "") != (err != nil) || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
}

// The screencast's identity gate (castFrame, browsercast.go) over a fake
// browser: canned CDP answers, and Page.screencastFrame events pushed
// from the test, so the handler, the gate, the ack bookkeeping and the
// viewer writer all run as they do on a real page, with no Chrome
// needed (needBrowser skips in this environment).

// fakeCDP is the browser's end of the CDP connection: it answers the
// window's calls with canned results and records the screencast acks.
type fakeCDP struct {
	t    *testing.T
	mu   sync.Mutex
	wmu  sync.Mutex // gorilla allows one writer at a time
	conn *websocket.Conn
	acks []int64
}

func newFakeCDP(t *testing.T) (*fakeCDP, string) {
	t.Helper()
	f := &fakeCDP{t: t}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conn = ws
		f.mu.Unlock()
		go f.loop(ws)
	}))
	t.Cleanup(srv.Close)
	return f, "ws" + strings.TrimPrefix(srv.URL, "http")
}

func (f *fakeCDP) loop(ws *websocket.Conn) {
	defer ws.Close()
	for {
		_, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var m struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal(b, &m) != nil || m.ID == 0 {
			continue
		}
		var result any = map[string]any{}
		switch m.Method {
		case "Target.createTarget":
			result = map[string]any{"targetId": "fake-target"}
		case "Target.attachToTarget":
			result = map[string]any{"sessionId": "fake-session"}
		case "Page.screencastFrameAck":
			var p struct {
				SessionID int64 `json:"sessionId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			f.mu.Lock()
			f.acks = append(f.acks, p.SessionID)
			f.mu.Unlock()
		case "Runtime.evaluate":
			result = map[string]any{"result": map[string]any{"value": "Fake page"}}
		case "Page.getNavigationHistory":
			result = map[string]any{"currentIndex": 0, "entries": []any{map[string]any{"id": 0}}}
		}
		f.wmu.Lock()
		err = ws.WriteJSON(map[string]any{"id": m.ID, "result": result})
		f.wmu.Unlock()
		if err != nil {
			return
		}
	}
}

// push sends the page's event to the gateway, on the connection it made.
func (f *fakeCDP) push(method string, params map[string]any) {
	f.mu.Lock()
	ws := f.conn
	f.mu.Unlock()
	if ws == nil {
		f.t.Fatal("the gateway has not connected to the fake browser")
	}
	f.wmu.Lock()
	defer f.wmu.Unlock()
	if err := ws.WriteJSON(map[string]any{"method": method, "sessionId": "fake-session", "params": params}); err != nil {
		f.t.Fatalf("pushing %s: %v", method, err)
	}
}

func (f *fakeCDP) acksSoFar() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.acks)
}

// fakeBrowserGateway is a gateway whose browser is the fake CDP, with
// the sharp frame's timer out of the way: the gate is then the only
// thing that can change the picture a desk holds.
func fakeBrowserGateway(t *testing.T) (*Server, *httptest.Server, *fakeCDP) {
	t.Helper()
	s, hs := newTestServer(t)
	f, url := newFakeCDP(t)
	s.SetBrowserConfig(BrowserConfig{CDPURL: url})
	sa := sharpAfter
	sharpAfter = time.Hour
	t.Cleanup(func() { sharpAfter = sa })
	return s, hs, f
}

// castEvent is a Page.screencastFrame event's params: a JPEG and its metadata.
func castEvent(jpg []byte, meta map[string]any) map[string]any {
	return map[string]any{"data": base64.StdEncoding.EncodeToString(jpg), "metadata": meta, "sessionId": 7}
}

func stillMeta() map[string]any {
	return map[string]any{"offsetTop": 0, "deviceWidth": 800, "deviceHeight": 600, "pageScaleFactor": 1}
}

// jsonFrame is the desk's next screencast frame.
func jsonFrame(t *testing.T, v *rawViewer) viewerOut {
	t.Helper()
	for {
		m, ok := v.next(0)
		if !ok {
			t.Fatalf("no screencast frame")
		}
		var out viewerOut
		if err := json.Unmarshal(m.b, &out); err != nil || out.T != "frame" {
			continue // the state and the like
		}
		return out
	}
}

// frameCount is how many screencast frames the desk took within d, and
// whether the socket went quiet for the whole of it.
func frameCount(t *testing.T, v *rawViewer, d time.Duration) (int, bool) {
	t.Helper()
	n := 0
	deadline := time.Now().Add(d)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return n, true
		}
		m, ok := v.next(left)
		if !ok {
			return n, true
		}
		var out viewerOut
		if err := json.Unmarshal(m.b, &out); err == nil && out.T == "frame" {
			n++
		}
	}
}

// A still page sends one picture: identical frames are dropped and acked
// at once, the desk keeps the picture it has, and a desk joining late
// still gets it.
func TestScreencastStillPageSendsOnePicture(t *testing.T) {
	s, hs, f := fakeBrowserGateway(t)
	info := openWin(t, hs.URL, `{}`)
	v := dialRaw(t, hs.URL, info.ID, "json") // a desk from before binary frames: JSON frames
	data := []byte{0xff, 0xd8, 0x01, 0x02, 0x03, 0xff, 0xd9}
	f.push("Page.screencastFrame", castEvent(data, stillMeta()))
	got := jsonFrame(t, v)
	if got.Data != base64.StdEncoding.EncodeToString(data) {
		t.Fatalf("the first picture: %q", got.Data)
	}
	for range 5 {
		f.push("Page.screencastFrame", castEvent(data, stillMeta()))
	}
	// The browser's pipe is not stalled: every frame, dropped or sent,
	// is acked.
	waitUntil(t, "an ack for every frame", func() bool { return f.acksSoFar() >= 6 })
	// The desk gets no later picture, and keeps holding the first.
	if n, quiet := frameCount(t, v, 700*time.Millisecond); n != 0 || !quiet {
		t.Errorf("%d more pictures on a still page (quiet: %v)", n, quiet)
	}
	// A dropped frame does not move the frame sequence the desks'
	// cursors read.
	w := s.browsers.window(info.ID)
	w.mu.Lock()
	seq, frames, dupes := w.frameSeq, w.stats.CastFrames, w.stats.CastDupes
	w.mu.Unlock()
	if seq != 1 || frames != 6 || dupes != 5 {
		t.Errorf("frameSeq %d, castFrames %d, castDupes %d; want 1, 6, 5", seq, frames, dupes)
	}
	// A desk joining late still gets a real picture: the last accepted
	// one.
	late := dialRaw(t, hs.URL, info.ID, "json")
	got2 := jsonFrame(t, late)
	if got2.Data != got.Data {
		t.Errorf("the late desk's picture: %q, want the one the first desk holds", got2.Data)
	}
	if n, _ := frameCount(t, v, 300*time.Millisecond); n != 0 {
		t.Errorf("%d more pictures on the still page after the late desk joined", n)
	}
}

// A real change is never suppressed: one byte of data, or one field of
// the metadata, goes out at once — no timer holds it back — and the gate
// re-arms on the picture it accepted.
func TestScreencastChangedPictureIsNeverHeld(t *testing.T) {
	s, hs, f := fakeBrowserGateway(t)
	info := openWin(t, hs.URL, `{}`)
	v := dialRaw(t, hs.URL, info.ID, "json")
	data := []byte{0xff, 0xd8, 0x01, 0x02, 0x03, 0xff, 0xd9}
	f.push("Page.screencastFrame", castEvent(data, stillMeta()))
	jsonFrame(t, v)
	for range 3 {
		f.push("Page.screencastFrame", castEvent(data, stillMeta()))
	}
	if n, _ := frameCount(t, v, 300*time.Millisecond); n != 0 {
		t.Fatalf("%d pictures for identical frames, want none past the first", n)
	}
	// One byte of data different: out at once.
	changed := append([]byte(nil), data...)
	changed[3] = 0x99
	f.push("Page.screencastFrame", castEvent(changed, stillMeta()))
	got := jsonFrame(t, v)
	if got.Data != base64.StdEncoding.EncodeToString(changed) {
		t.Errorf("the changed picture: %q, want %q", got.Data, base64.StdEncoding.EncodeToString(changed))
	}
	// The same data, one metadata field different: out at once too.
	meta := stillMeta()
	meta["offsetTop"] = 4
	f.push("Page.screencastFrame", castEvent(data, meta))
	got = jsonFrame(t, v)
	if got.Data != base64.StdEncoding.EncodeToString(data) {
		t.Errorf("the metadata change's picture: %q, want %q", got.Data, base64.StdEncoding.EncodeToString(data))
	}
	if m, _ := json.Marshal(got.Meta); !strings.Contains(string(m), `"offsetTop":4`) {
		t.Errorf("the metadata change: %s", m)
	}
	// The gate re-arms on what it accepted: the picture now held is the
	// last changed one, and identical frames to it are dropped again.
	f.push("Page.screencastFrame", castEvent(data, meta))
	f.push("Page.screencastFrame", castEvent(data, meta))
	if n, _ := frameCount(t, v, 300*time.Millisecond); n != 0 {
		t.Errorf("%d more pictures for frames identical to the last accepted one", n)
	}
	waitUntil(t, "an ack for every frame", func() bool { return f.acksSoFar() >= 7 })
	w := s.browsers.window(info.ID)
	w.mu.Lock()
	seq := w.frameSeq
	w.mu.Unlock()
	if seq != 3 {
		t.Errorf("frameSeq %d, want 3: the first picture and the two changes", seq)
	}
}

// ── the browser hand-test checklist (D10: Browser checklist over CDP) ──

// checklistDesk is the desk the browser hand-test checklist drives: the
// tools/e2e-web.cjs steps as one page the suite serves — sign in with the
// dund's token, open a session, the "/" palette lists commands, a slash
// command answers and a panel chip runs one, an unknown command is refused
// locally. It stands in for the built desk the way loginPages and testPages
// stand in for real sites in these tests: the desk's own behaviour is
// desk/'s tests. What this check exercises is that the checklist is
// drivable over CDP by the Chrome the suite launches, with no Playwright.
const checklistDesk = `<!doctype html>
<html><head><meta charset="utf-8"><title>dun desk</title></head>
<body>
<div id="signin">
<h1>Sign in</h1>
<input id="token" placeholder="token">
<button id="signinBtn">Sign in</button>
<p id="signinErr"></p>
</div>
<div id="desk" style="display:none">
<p id="session">opening session</p>
<div id="palette" style="display:none"></div>
<input id="cmd" placeholder="command">
<button id="chip">Run</button>
<p id="answer"></p>
<p id="refused"></p>
</div>
<script>
var commands = ['/help', '/clear', '/model'];
var answers = {'/help': 'help: /help, /clear, /model', '/clear': 'cleared', '/model': 'model: stub'};
function $(id) { return document.getElementById(id); }
$('signinBtn').onclick = function () {
  fetch('/login', {method: 'POST', headers: {'Content-Type': 'application/x-www-form-urlencoded'}, body: 'token=' + encodeURIComponent($('token').value)})
    .then(function (r) {
      if (r.status !== 204) { $('signinErr').textContent = 'sign-in failed'; return; }
      $('signin').style.display = 'none';
      $('desk').style.display = 'block';
      fetch('/agents').then(function (g) { $('session').textContent = g.ok ? 'session ready' : 'session failed'; });
    });
};
$('cmd').addEventListener('input', function () {
  var v = $('cmd').value;
  if (v.charAt(0) === '/') {
    var m = commands.filter(function (c) { return c.indexOf(v) === 0; });
    $('palette').style.display = 'block';
    $('palette').textContent = m.join(' ');
  } else {
    $('palette').style.display = 'none';
    $('palette').textContent = '';
  }
});
function run(v) {
  v = v.replace(/^\s+|\s+$/g, '');
  if (answers[v]) { $('answer').textContent = answers[v]; $('refused').textContent = ''; }
  else if (v.charAt(0) === '/') { $('refused').textContent = 'unknown command: ' + v; $('answer').textContent = ''; }
  else { $('refused').textContent = ''; $('answer').textContent = ''; }
  $('cmd').value = '';
  $('palette').style.display = 'none';
  $('palette').textContent = '';
}
$('cmd').addEventListener('keydown', function (e) {
  if (e.key === 'Enter') { run($('cmd').value); }
});
$('chip').onclick = function () { run('/model'); };
</script>
</body></html>`

// setField types val into the field sel, the way a person's keystrokes
// reach it: focus it, set its value through the prototype setter (so a
// framework's value tracker sees the change), and fire the input event.
func setField(t *testing.T, w *bwin, sel, val string) {
	t.Helper()
	selJSON, _ := json.Marshal(sel)
	valJSON, _ := json.Marshal(val)
	script := `((sel, val) => {
		var el = document.querySelector(sel);
		if (!el) return 'no field ' + sel;
		el.focus();
		var proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
		Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, val);
		el.dispatchEvent(new Event('input', { bubbles: true }));
		return 'ok';
	})(` + string(selJSON) + `, ` + string(valJSON) + `)`
	out, err := w.eval(context.Background(), script)
	if err != nil {
		t.Fatalf("set %s: %v", sel, err)
	}
	if got := jsonString(out); got != "ok" {
		t.Fatalf("set %s: %s", sel, got)
	}
}

// clickEl clicks the element sel, by its centre, as the co-browsing tests
// click.
func clickEl(t *testing.T, w *bwin, sel string) {
	t.Helper()
	ctx := context.Background()
	p, err := w.locate(ctx, sel, "")
	if err != nil {
		t.Fatalf("locate %s: %v", sel, err)
	}
	if err := w.click(ctx, p.X, p.Y); err != nil {
		t.Fatalf("click %s: %v", sel, err)
	}
}

// runBrowserChecklist drives the checklist against the scratch dund s over
// CDP, in the browser the suite launched: every step is a real CDP call
// (navigate, Runtime.evaluate, Input events), and each wait is on the page,
// never on a timer.
func runBrowserChecklist(t *testing.T, s *Server, hs *httptest.Server) {
	t.Helper()
	s.Desk = fstest.MapFS{"index.html": {Data: []byte(checklistDesk)}}
	info := openWin(t, hs.URL, `{}`)
	w := s.browsers.window(info.ID)
	ctx := context.Background()
	if err := w.navigate(ctx, hs.URL+"/"); err != nil {
		t.Fatal(err)
	}
	// Sign in with the dund's seeded token.
	poll(t, w, `!!document.getElementById('token')`, "true")
	setField(t, w, "#token", "tok")
	clickEl(t, w, "#signinBtn")
	// The session opens: the cookie signs a gated call to the dund.
	poll(t, w, `document.getElementById('session').textContent`, "session ready")
	// The "/" palette lists the commands.
	setField(t, w, "#cmd", "/")
	poll(t, w, `document.getElementById('palette').textContent`, "/help /clear /model")
	// A slash command answers.
	setField(t, w, "#cmd", "/help")
	if err := w.press(ctx, "Enter"); err != nil {
		t.Fatal(err)
	}
	poll(t, w, `document.getElementById('answer').textContent`, "help: /help, /clear, /model")
	// A panel chip runs one.
	clickEl(t, w, "#chip")
	poll(t, w, `document.getElementById('answer').textContent`, "model: stub")
	// An unknown command is refused locally.
	setField(t, w, "#cmd", "/bogus")
	if err := w.press(ctx, "Enter"); err != nil {
		t.Fatal(err)
	}
	poll(t, w, `document.getElementById('refused').textContent`, "unknown command: /bogus")
}

// TestBrowserChecklistSkipsNamingBrowserWhenAbsent is the browser
// hand-test checklist's check (D10, sp_1m9ccm3hj6rnt4zg606psy): the
// checklist is drivable over CDP by the Chrome the suite launches, with no
// Playwright — and where there is no browser it skips naming the browser
// (D10 skip-with-name), so the suite stays green.
func TestBrowserChecklistSkipsNamingBrowserWhenAbsent(t *testing.T) {
	t.Parallel()
	// The absence case, wherever the host stands: with no browser to find,
	// the lookup the checklist skips on reports it, naming a browser. A
	// config whose engines point at nothing finds none on any host, so this
	// holds even where a real Chrome sits in /opt.
	if _, err := FindBrowser(BrowserConfig{Engines: map[string]EngineConfig{
		"shell":  {Command: "/nonexistent/chrome-headless-shell"},
		"chrome": {Command: "/nonexistent/chrome"},
	}}); err == nil {
		t.Error("a config naming no browser found one; the skip would name none")
	} else if !strings.Contains(err.Error(), "chrome") {
		t.Errorf("the skip names %q, want the browser named", err)
	}

	// The positive case, where the host has a browser: drive the checklist
	// over CDP against the scratch dund. browserGateway skips, naming the
	// browser, where there is none.
	s, hs := browserGateway(t)
	runBrowserChecklist(t, s, hs)
}
