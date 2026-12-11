package acpgw

// Cobrowsing: headless browser windows on this gateway's host, driven over
// CDP (cdp.go), shown to desks as a screencast and used by agents through
// MCP tools (browsermcp.go, browsertools.go). One browser process per
// gateway, started on first use; one browser context (its own cookies)
// per window. Every desk watching a window sees the same page; the window
// says who is driving, the agent or the person, and the person can take
// over. Design: docs/dun-acp.md "Cobrowsing as built".

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// BrowserConfig is browser.json in the gateway's home. Every field is
// optional: with none, the gateway finds a browser itself.
type BrowserConfig struct {
	// Command is the browser's binary (Chromium, Chrome or
	// chrome-headless-shell); else the first of those on PATH, else
	// Playwright's.
	Command string `json:"command,omitempty"`
	// Args are more flags for it.
	Args []string `json:"args,omitempty"`
	// NoSandbox runs it with --no-sandbox. Only where its sandbox cannot
	// run (Ubuntu 23.10 and later restrict the unprivileged user
	// namespaces it needs, unless an AppArmor profile allows the binary):
	// a page then runs with the gateway's own rights.
	NoSandbox bool `json:"no_sandbox,omitempty"`
	// CDPURL attaches to a running browser instead of starting one:
	// http://127.0.0.1:9222 (a Chrome started with
	// --remote-debugging-port) or its ws:// URL. Windows then open in its
	// default context, with its logins; the gateway closes the tabs it
	// opened and leaves the browser running.
	CDPURL string `json:"cdp_url,omitempty"`
}

// LoadBrowserConfig reads path; a missing file is the defaults.
func LoadBrowserConfig(path string) (BrowserConfig, error) {
	var c BrowserConfig
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// browserCandidates are the names looked for on PATH, in order.
var browserCandidates = []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome", "chrome-headless-shell"}

// FindBrowser is the browser binary cfg names, else one on PATH, else
// Playwright's newest headless shell or Chromium.
func FindBrowser(cfg BrowserConfig) (string, error) {
	if cfg.Command != "" {
		p, err := exec.LookPath(cfg.Command)
		if err != nil {
			return "", fmt.Errorf("browser.json command %q: %w", cfg.Command, err)
		}
		return p, nil
	}
	for _, n := range browserCandidates {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	home, _ := os.UserHomeDir()
	var globs []string
	switch runtime.GOOS {
	case "darwin":
		globs = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			filepath.Join(home, "Library/Caches/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-mac*/chrome-headless-shell"),
			filepath.Join(home, "Library/Caches/ms-playwright/chromium-*/chrome-mac*/Chromium.app/Contents/MacOS/Chromium"),
		}
	default:
		globs = []string{
			filepath.Join(home, ".cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell"),
			filepath.Join(home, ".cache/ms-playwright/chromium-*/chrome-linux*/chrome"),
		}
	}
	for _, g := range globs {
		ms, _ := filepath.Glob(g)
		sort.Sort(sort.Reverse(sort.StringSlice(ms))) // the newest build first
		for _, m := range ms {
			if fi, err := os.Stat(m); err == nil && !fi.IsDir() {
				return m, nil
			}
		}
	}
	return "", errors.New("no browser found: install Chromium or Chrome, or set \"command\" in browser.json (or \"cdp_url\" for a running one)")
}

// browserProc is the running browser: one the gateway started, or one it
// attached to.
type browserProc struct {
	conn     *cdpConn
	cmd      *exec.Cmd // nil when attached
	attached bool
	exited   chan struct{} // closed when the process (or the connection) is gone
	tmpDir   string        // a user-data dir to remove, for a gateway with no home
}

// stderrTail keeps the end of the browser's stderr for an error message.
type stderrTail struct {
	mu sync.Mutex
	b  []byte
}

func (t *stderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = t.b[len(t.b)-4096:]
	}
	return len(p), nil
}

func (t *stderrTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}

// launchBrowser starts the browser with its CDP on a pipe
// (--remote-debugging-pipe): no port, so no other local user can drive it.
func launchBrowser(cfg BrowserConfig, dataDir string, logf func(string, ...any)) (*browserProc, error) {
	bin, err := FindBrowser(cfg)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	args := []string{
		"--headless", "--remote-debugging-pipe", "--user-data-dir=" + dataDir,
		"--no-first-run", "--no-default-browser-check", "--disable-background-networking",
		"--disable-sync", "--disable-features=Translate,MediaRouter", "--hide-scrollbars",
		"--mute-audio", "--password-store=basic", "--use-mock-keychain",
	}
	if cfg.NoSandbox {
		args = append(args, "--no-sandbox")
	}
	args = append(append(args, cfg.Args...), "about:blank")
	cmd := exec.Command(bin, args...)
	inR, inW, err := os.Pipe() // the browser reads fd 3
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe() // and writes fd 4
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{inR, outW}
	tail := &stderrTail{}
	cmd.Stderr = tail
	cmd.SysProcAttr = browserSysProcAttr()
	if err := cmd.Start(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, fmt.Errorf("browser %s: %w", bin, err)
	}
	inR.Close()
	outW.Close()
	p := &browserProc{cmd: cmd, exited: make(chan struct{})}
	p.conn = newCDPConn(&pipeTransport{r: bufio.NewReaderSize(outR, 1<<20), w: inW, rc: outR})
	go func() {
		_ = cmd.Wait()
		p.conn.close()
		close(p.exited)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var v struct {
		Product string `json:"product"`
	}
	if err := p.conn.call(ctx, "", "Browser.getVersion", nil, &v); err != nil {
		p.kill()
		msg := tail.String()
		hint := ""
		if !cfg.NoSandbox && strings.Contains(strings.ToLower(msg), "sandbox") {
			hint = "; its sandbox cannot run here: set \"no_sandbox\": true in browser.json if you accept pages running with the gateway's rights (docs/dun-acp.md \"Cobrowsing as built\")"
		}
		if msg != "" {
			msg = ": " + lastLines(msg, 3)
		}
		return nil, fmt.Errorf("browser %s did not start%s%s", bin, msg, hint)
	}
	logf("dun-acp: browser %s (%s), pid %d", v.Product, bin, cmd.Process.Pid)
	return p, nil
}

func lastLines(s string, n int) string {
	ls := strings.Split(s, "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, " / ")
}

// kill ends the browser and its children (its process group).
func (p *browserProc) kill() {
	if p.cmd == nil {
		p.conn.close()
		return
	}
	if p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		_ = p.cmd.Process.Kill()
	}
	select {
	case <-p.exited:
	case <-time.After(5 * time.Second):
	}
	if p.tmpDir != "" {
		_ = os.RemoveAll(p.tmpDir)
	}
}

// browserHub is the gateway's browser and its windows.
type browserHub struct {
	s    *Server
	logf func(string, ...any)

	openMu sync.Mutex // one window opened at a time (a session's is made once)

	mu       sync.Mutex
	cfg      *BrowserConfig // nil: browser.json, read on first use
	proc     *browserProc
	wins     map[string]*bwin
	mcp      map[string]*mcpBinding // by secret (browsermcp.go)
	selfURL  string                 // this gateway's own URL, for agents on this host
	shimExe  string                 // the stdio shim's binary; "" is this one
	closed   bool
	launches int // browsers started, for tests
	// Ownership (browserowner.go): what a session is told in its next
	// tool call, and a lock per session getting its window.
	notices   map[string]ownerNotice
	acquiring map[string]*sync.Mutex
}

func newBrowserHub(s *Server) *browserHub {
	return &browserHub{s: s, logf: s.Logf, wins: map[string]*bwin{}, mcp: map[string]*mcpBinding{}}
}

// SetSelfURL is where agents on this host reach this gateway (the MCP
// server it offers them): http://127.0.0.1:<port> for the address it
// listens on. Without it, agents are offered no browser.
func (s *Server) SetSelfURL(u string) {
	s.browsers.mu.Lock()
	s.browsers.selfURL = strings.TrimRight(u, "/")
	s.browsers.mu.Unlock()
}

// SetBrowserConfig sets the browser's config instead of browser.json.
func (s *Server) SetBrowserConfig(c BrowserConfig) {
	s.browsers.mu.Lock()
	s.browsers.cfg = &c
	s.browsers.mu.Unlock()
}

// browser is the running browser, started (or attached to) on first use.
func (h *browserHub) browser(ctx context.Context) (*browserProc, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, errors.New("the gateway is closing")
	}
	if p := h.proc; p != nil {
		select {
		case <-p.exited:
		default:
			h.mu.Unlock()
			return p, nil
		}
	}
	cfg := h.cfg
	h.mu.Unlock()
	if cfg == nil {
		c := BrowserConfig{}
		if h.s.Home != "" {
			var err error
			if c, err = LoadBrowserConfig(filepath.Join(h.s.Home, "browser.json")); err != nil {
				return nil, err
			}
		}
		cfg = &c
	}
	var p *browserProc
	var err error
	if cfg.CDPURL != "" {
		var conn *cdpConn
		if conn, err = dialCDP(ctx, cfg.CDPURL); err == nil {
			p = &browserProc{conn: conn, attached: true, exited: make(chan struct{})}
			go func() { <-conn.done; close(p.exited) }()
		}
	} else {
		dir, tmp := "", ""
		if h.s.Home != "" {
			dir = filepath.Join(h.s.Home, "browser", "profile")
		} else if tmp, err = os.MkdirTemp("", "dun-acp-browser-"); err == nil {
			dir = tmp
		}
		if err == nil {
			p, err = launchBrowser(*cfg, dir, h.logf)
		}
		if p != nil {
			p.tmpDir = tmp
		} else if tmp != "" {
			_ = os.RemoveAll(tmp)
		}
	}
	if err != nil {
		return nil, err
	}
	p.conn.handle("", h.browserEvent)
	_ = p.conn.call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		p.kill()
		return nil, errors.New("the gateway is closing")
	}
	h.proc = p
	h.launches++
	h.mu.Unlock()
	go func() {
		<-p.exited
		h.gone(p)
	}()
	return p, nil
}

// gone closes the windows of a browser that went away.
func (h *browserHub) gone(p *browserProc) {
	h.mu.Lock()
	if h.proc == p {
		h.proc = nil
	}
	var ws []*bwin
	for _, w := range h.wins {
		if w.b == p {
			ws = append(ws, w)
		}
	}
	h.mu.Unlock()
	for _, w := range ws {
		h.drop(w, "the browser exited")
	}
}

// browserEvent is the browser's own events: titles and closed pages.
func (h *browserHub) browserEvent(method string, params json.RawMessage) {
	switch method {
	case "Target.targetInfoChanged":
		var p struct {
			Info struct {
				TargetID string `json:"targetId"`
				Title    string `json:"title"`
				URL      string `json:"url"`
			} `json:"targetInfo"`
		}
		_ = json.Unmarshal(params, &p)
		if w := h.byTarget(p.Info.TargetID); w != nil {
			w.mu.Lock()
			w.title = p.Info.Title
			if p.Info.URL != "" {
				w.url = p.Info.URL
			}
			w.mu.Unlock()
			w.changed()
		}
	case "Target.targetDestroyed", "Target.targetCrashed":
		var p struct {
			TargetID string `json:"targetId"`
		}
		_ = json.Unmarshal(params, &p)
		if w := h.byTarget(p.TargetID); w != nil {
			go h.drop(w, "the page closed")
		}
	}
}

func (h *browserHub) byTarget(id string) *bwin {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.wins {
		if w.targetID == id {
			return w
		}
	}
	return nil
}

func (h *browserHub) window(id string) *bwin {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.wins[id]
}

// sessionWindow is agent's session's window, if it has one.
func (h *browserHub) sessionWindow(agent, sid string) *bwin {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.wins {
		if w.agent == agent && w.sid == sid {
			return w
		}
	}
	return nil
}

// Default page size, until a desk watching says its tile's.
const (
	defaultViewW = 1280
	defaultViewH = 800
)

// open makes a window: a person's (agent ""), or agent's session's, made
// once (the same window again after).
func (h *browserHub) open(ctx context.Context, agent, sid string) (w *bwin, created bool, err error) {
	h.openMu.Lock()
	defer h.openMu.Unlock()
	if agent != "" {
		if w := h.sessionWindow(agent, sid); w != nil {
			return w, false, nil
		}
	}
	p, err := h.browser(ctx)
	if err != nil {
		return nil, false, err
	}
	c := p.conn
	var bctx string
	if !p.attached {
		var r struct {
			ID string `json:"browserContextId"`
		}
		if err := c.call(ctx, "", "Target.createBrowserContext", map[string]any{"disposeOnDetach": true}, &r); err != nil {
			return nil, false, err
		}
		bctx = r.ID
	}
	params := map[string]any{"url": "about:blank", "background": true}
	if bctx != "" {
		params["browserContextId"] = bctx
	}
	var t struct {
		TargetID string `json:"targetId"`
	}
	if err := c.call(ctx, "", "Target.createTarget", params, &t); err != nil {
		h.disposeContext(p, bctx)
		return nil, false, err
	}
	var a struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": t.TargetID, "flatten": true}, &a); err != nil {
		_ = c.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": t.TargetID}, nil)
		h.disposeContext(p, bctx)
		return nil, false, err
	}
	w = &bwin{
		h: h, b: p, ID: newBrowserID(), ctxID: bctx, targetID: t.TargetID, sess: a.SessionID,
		url: "about:blank", driver: "person", agent: agent, sid: sid,
		visited: map[string]bool{}, scriptOK: map[string]bool{}, viewers: map[*bviewer]bool{}, declined: map[string]bool{}, born: time.Now(),
		vw: defaultViewW, vh: defaultViewH, dpr: 1,
		loadCh: make(chan struct{}), stopCh: make(chan struct{}), navCh: make(chan struct{}), goneCh: make(chan struct{}),
	}
	if agent != "" {
		w.driver = "agent"
	}
	c.handle(a.SessionID, w.event)
	setup := []struct {
		m string
		p any
	}{
		{"Page.enable", nil},
		{"Page.setLifecycleEventsEnabled", map[string]any{"enabled": true}},
		// Every document request pauses, so a form posted to a new site
		// can wait for the person; the rest go on at once.
		{"Fetch.enable", map[string]any{"patterns": []any{map[string]any{"urlPattern": "*", "resourceType": "Document", "requestStage": "Request"}}}},
		{"Emulation.setDeviceMetricsOverride", map[string]any{"width": w.vw, "height": w.vh, "deviceScaleFactor": 1, "mobile": false}},
	}
	for _, s := range setup {
		if err := c.call(ctx, a.SessionID, s.m, s.p, nil); err != nil {
			c.handle(a.SessionID, nil)
			_ = c.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": t.TargetID}, nil)
			h.disposeContext(p, bctx)
			return nil, false, err
		}
	}
	h.mu.Lock()
	h.wins[w.ID] = w
	h.mu.Unlock()
	return w, true, nil
}

func (h *browserHub) disposeContext(p *browserProc, bctx string) {
	if bctx == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.conn.call(ctx, "", "Target.disposeBrowserContext", map[string]any{"browserContextId": bctx}, nil)
}

// close closes a window: its page and its context, nothing else.
func (h *browserHub) close(w *bwin) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = w.b.conn.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": w.targetID}, nil)
	h.disposeContext(w.b, w.ctxID)
	h.drop(w, "closed")
}

// drop forgets a window and tells its watchers why.
func (h *browserHub) drop(w *bwin, why string) {
	h.mu.Lock()
	if h.wins[w.ID] != w {
		h.mu.Unlock()
		return
	}
	delete(h.wins, w.ID)
	h.mu.Unlock()
	w.b.conn.handle(w.sess, nil)
	w.mu.Lock()
	w.gone = why
	close(w.goneCh)
	asks := w.asks
	w.asks = nil
	w.mu.Unlock()
	for _, a := range asks {
		a.answer("refuse")
	}
	w.changed()
}

// closeAll ends every window and the browser: nothing outlives the gateway.
func (h *browserHub) closeAll() {
	h.mu.Lock()
	h.closed = true
	p := h.proc
	h.proc = nil
	ws := make([]*bwin, 0, len(h.wins))
	for _, w := range h.wins {
		ws = append(ws, w)
	}
	h.mu.Unlock()
	if p == nil {
		return
	}
	if p.attached {
		for _, w := range ws {
			h.close(w)
		}
	} else {
		for _, w := range ws {
			h.drop(w, "the gateway stopped")
		}
	}
	p.kill()
}

func newBrowserID() string { return "b" + newConnID()[:10] }

// bwin is one browser window: a page in its own context.
type bwin struct {
	h        *browserHub
	b        *browserProc
	ID       string
	ctxID    string
	targetID string
	sess     string // its CDP session

	mu       sync.Mutex
	url      string
	title    string
	loading  bool
	canBack  bool
	canFwd   bool
	driver   string // "agent" or "person"
	agent    string // the session it belongs to, its owner (browserowner.go); "" for none
	sid      string
	acts     int64           // the owner's tool calls on it, for the desks' "driving"
	acting   int             // its tool calls running now
	declined map[string]bool // sessions the person would not let use it (ownerKey)
	born     time.Time
	visited  map[string]bool // origins its main frame has been at (or allowed to post to)
	scriptOK map[string]bool // origins the person let the agent run script on
	asks     []*bask
	refused  int // forms the person refused to let it post
	viewers  map[*bviewer]bool
	ver      int64 // its state's version, for the viewers
	frame    []byte
	meta     json.RawMessage
	frameSeq int64
	ackIDs   []int64 // screencast frames waiting for their acks (the browser keeps two in flight)
	casting  bool
	vw, vh   int
	dpr      float64
	mobile   bool
	loadCh   chan struct{} // closed at the next load
	stopCh   chan struct{} // closed when the main frame next stops loading (loaded, failed or aborted)
	navCh    chan struct{} // closed at the next main-frame navigation
	gone     string        // why it closed; "" while open
	goneCh   chan struct{}
}

// bask is a question for the person in the window: running the agent's
// script, or posting to a site the window has not been to.
type bask struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // "script", "post" or "claim" (a session asks to use the window)
	Origin string `json:"origin"`
	Detail string `json:"detail"`
	// Agent and SessionID are the session asking.
	Agent     string `json:"agent,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	once      sync.Once
	ch        chan string
}

func (a *bask) answer(choice string) {
	a.once.Do(func() { a.ch <- choice })
}

// winInfo is a window as desks see it.
type winInfo struct {
	ID        string  `json:"id"`
	URL       string  `json:"url"`
	Title     string  `json:"title"`
	Loading   bool    `json:"loading"`
	CanBack   bool    `json:"canGoBack"`
	CanFwd    bool    `json:"canGoForward"`
	Driver    string  `json:"driver"`
	Agent     string  `json:"agent,omitempty"`
	SessionID string  `json:"sessionId,omitempty"`
	Asks      []*bask `json:"asks"`
	Acts      int64   `json:"acts"`   // the owner's tool calls so far
	Acting    bool    `json:"acting"` // one is running now
	Width     int     `json:"width"`
	Height    int     `json:"height"`
	Gone      string  `json:"gone,omitempty"`
}

func (w *bwin) infoLocked() winInfo {
	asks := w.asks
	if asks == nil {
		asks = []*bask{}
	}
	return winInfo{ID: w.ID, URL: w.url, Title: w.title, Loading: w.loading, CanBack: w.canBack, CanFwd: w.canFwd,
		Driver: w.driver, Agent: w.agent, SessionID: w.sid, Asks: asks, Acts: w.acts, Acting: w.acting > 0, Width: w.vw, Height: w.vh, Gone: w.gone}
}

func (w *bwin) info() winInfo {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.infoLocked()
}

// changed bumps the state's version and wakes the viewers.
func (w *bwin) changed() {
	w.mu.Lock()
	w.ver++
	vs := make([]*bviewer, 0, len(w.viewers))
	for v := range w.viewers {
		vs = append(vs, v)
	}
	w.mu.Unlock()
	for _, v := range vs {
		v.poke()
	}
}

// originOf is u's origin ("null" for about:, data: and the like).
func originOf(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" || (p.Scheme != "http" && p.Scheme != "https") {
		return "null"
	}
	return p.Scheme + "://" + strings.ToLower(p.Host)
}

// call is a CDP call to the window's page.
func (w *bwin) call(ctx context.Context, method string, params any, out any) error {
	return w.b.conn.call(ctx, w.sess, method, params, out)
}

// event is the page's CDP events. It runs on the connection's read loop:
// anything that calls the browser goes to a goroutine.
func (w *bwin) event(method string, params json.RawMessage) {
	switch method {
	case "Page.screencastFrame":
		var p struct {
			Data      string          `json:"data"`
			Metadata  json.RawMessage `json:"metadata"`
			SessionID int64           `json:"sessionId"`
		}
		_ = json.Unmarshal(params, &p)
		w.mu.Lock()
		w.frame, w.meta = []byte(p.Data), p.Metadata
		w.frameSeq++
		w.ackIDs = append(w.ackIDs, p.SessionID)
		none := len(w.viewers) == 0
		vs := make([]*bviewer, 0, len(w.viewers))
		for v := range w.viewers {
			vs = append(vs, v)
		}
		w.mu.Unlock()
		if none {
			w.ackFrame()
		}
		for _, v := range vs {
			v.poke()
		}
	case "Page.frameNavigated":
		var p struct {
			Frame struct {
				ID       string `json:"id"`
				ParentID string `json:"parentId"`
				URL      string `json:"url"`
				Fragment string `json:"urlFragment"`
			} `json:"frame"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Frame.ParentID != "" {
			return
		}
		w.mu.Lock()
		w.url = p.Frame.URL + p.Frame.Fragment
		if o := originOf(w.url); o != "null" {
			w.visited[o] = true
		}
		w.mu.Unlock()
		w.changed()
		go w.history()
	case "Page.navigatedWithinDocument":
		var p struct {
			FrameID string `json:"frameId"`
			URL     string `json:"url"`
		}
		_ = json.Unmarshal(params, &p)
		if p.FrameID == w.targetID {
			w.mu.Lock()
			w.url = p.URL
			w.mu.Unlock()
			w.changed()
			go w.history()
		}
	case "Page.frameRequestedNavigation", "Page.frameStartedLoading":
		var p struct {
			FrameID string `json:"frameId"`
		}
		_ = json.Unmarshal(params, &p)
		if p.FrameID != w.targetID {
			return
		}
		w.mu.Lock()
		if method == "Page.frameStartedLoading" {
			w.loading = true
		}
		close(w.navCh)
		w.navCh = make(chan struct{})
		w.mu.Unlock()
		w.changed()
	case "Page.frameStoppedLoading":
		var p struct {
			FrameID string `json:"frameId"`
		}
		_ = json.Unmarshal(params, &p)
		if p.FrameID == w.targetID {
			w.mu.Lock()
			w.loading = false
			close(w.stopCh)
			w.stopCh = make(chan struct{})
			w.mu.Unlock()
			w.changed()
		}
	case "Page.loadEventFired":
		w.mu.Lock()
		w.loading = false
		close(w.loadCh)
		w.loadCh = make(chan struct{})
		w.mu.Unlock()
		w.changed()
		go w.history()
	case "Page.javascriptDialogOpening":
		// A headless page has no one to answer alert() or confirm():
		// accepted, so the page does not hang.
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = w.call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": true}, nil)
		}()
	case "Fetch.requestPaused":
		go w.paused(params)
	}
}

// history refreshes the title, and whether Back and Forward can go
// anywhere.
func (w *bwin) history() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	w.refresh(ctx)
}

func (w *bwin) refresh(ctx context.Context) {
	var t struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if w.call(ctx, "Runtime.evaluate", map[string]any{"expression": "document.title", "returnByValue": true}, &t) == nil {
		w.mu.Lock()
		w.title = t.Result.Value
		w.mu.Unlock()
	}
	var h struct {
		Current int `json:"currentIndex"`
		Entries []struct {
			ID int `json:"id"`
		} `json:"entries"`
	}
	if w.call(ctx, "Page.getNavigationHistory", nil, &h) != nil {
		return
	}
	w.mu.Lock()
	w.canBack, w.canFwd = h.Current > 0, h.Current < len(h.Entries)-1
	w.mu.Unlock()
	w.changed()
}

// askTimeout bounds how long a question waits for the person.
var askTimeout = 5 * time.Minute

// paused decides on a document request: a POST (or any method but GET and
// HEAD) to an origin the window has not been to, while the agent drives,
// waits for the person; everything else goes on.
func (w *bwin) paused(params json.RawMessage) {
	var p struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL    string `json:"url"`
			Method string `json:"method"`
		} `json:"request"`
	}
	_ = json.Unmarshal(params, &p)
	origin := originOf(p.Request.URL)
	w.mu.Lock()
	ask := p.Request.Method != "GET" && p.Request.Method != "HEAD" && w.agent != "" && w.driver == "agent" && !w.visited[origin]
	w.mu.Unlock()
	choice := "once"
	if ask {
		ctx, cancel := context.WithTimeout(context.Background(), askTimeout)
		choice = w.ask(ctx, "post", origin, p.Request.Method+" "+p.Request.URL)
		cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	switch choice {
	case "site":
		w.mu.Lock()
		w.visited[origin] = true
		w.mu.Unlock()
		fallthrough
	case "once":
		_ = w.call(ctx, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID}, nil)
	default:
		w.mu.Lock()
		w.refused++
		w.mu.Unlock()
		_ = w.call(ctx, "Fetch.failRequest", map[string]any{"requestId": p.RequestID, "errorReason": "Aborted"}, nil)
	}
}

// ask puts a question to the person in the window and waits for the
// answer: "once", "site" or "refuse" ("refuse" too when ctx ends or the
// window closes). The session's desks are told, so a desk that does not
// show the window opens it.
func (w *bwin) ask(ctx context.Context, kind, origin, detail string) string {
	w.mu.Lock()
	agent, sid := w.agent, w.sid
	w.mu.Unlock()
	return w.askAs(ctx, kind, origin, detail, agent, sid)
}

// askAs is ask for agent's session sid, which need not own the window.
func (w *bwin) askAs(ctx context.Context, kind, origin, detail, agent, sid string) string {
	if len(detail) > 4000 {
		detail = detail[:4000] + "…"
	}
	a := &bask{ID: newConnID()[:8], Kind: kind, Origin: origin, Detail: detail, Agent: agent, SessionID: sid, ch: make(chan string, 1)}
	w.mu.Lock()
	if w.gone != "" {
		w.mu.Unlock()
		return "refuse"
	}
	w.asks = append(w.asks, a)
	w.mu.Unlock()
	w.changed()
	w.h.announce(w, "ask")
	var choice string
	select {
	case choice = <-a.ch:
	case <-ctx.Done():
		choice = "refuse"
	case <-w.goneCh:
		choice = "refuse"
	}
	w.mu.Lock()
	for i, x := range w.asks {
		if x == a {
			w.asks = append(w.asks[:i:i], w.asks[i+1:]...)
			break
		}
	}
	w.mu.Unlock()
	w.changed()
	return choice
}

// answer is the person's answer to a question.
func (w *bwin) answer(id, choice string) {
	if choice != "once" && choice != "site" {
		choice = "refuse"
	}
	w.mu.Lock()
	var a *bask
	for _, x := range w.asks {
		if x.ID == id {
			a = x
		}
	}
	if a != nil && choice == "site" && a.Kind == "script" {
		w.scriptOK[a.Origin] = true
	}
	w.mu.Unlock()
	if a != nil {
		a.answer(choice)
	}
}

// resize sets the page's size to a desk's tile's, and the screencast's.
func (w *bwin) resize(ctx context.Context, width, height int, dpr float64, mobile bool) error {
	width, height = clampInt(width, 100, 4096), clampInt(height, 100, 4096)
	if dpr < 1 || dpr != dpr {
		dpr = 1
	}
	dpr = min(dpr, 3)
	w.mu.Lock()
	same := w.vw == width && w.vh == height && w.dpr == dpr && w.mobile == mobile
	w.vw, w.vh, w.dpr, w.mobile = width, height, dpr, mobile
	casting := w.casting
	w.mu.Unlock()
	if same {
		return nil
	}
	if err := w.call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": dpr, "mobile": mobile}, nil); err != nil {
		return err
	}
	_ = w.call(ctx, "Emulation.setTouchEmulationEnabled", map[string]any{"enabled": mobile}, nil)
	w.changed()
	if casting {
		return w.startCast(ctx)
	}
	return nil
}

func clampInt(v, lo, hi int) int { return max(lo, min(v, hi)) }

// startCast (re)starts the screencast at the page's size.
func (w *bwin) startCast(ctx context.Context) error {
	w.mu.Lock()
	mw, mh := int(float64(w.vw)*w.dpr), int(float64(w.vh)*w.dpr)
	was := w.casting
	w.casting = true
	w.mu.Unlock()
	if was {
		_ = w.call(ctx, "Page.stopScreencast", nil, nil) // a running one is not restarted
	}
	return w.call(ctx, "Page.startScreencast", map[string]any{"format": "jpeg", "quality": 70, "maxWidth": mw, "maxHeight": mh, "everyNthFrame": 1}, nil)
}

func (w *bwin) stopCast() {
	w.mu.Lock()
	w.casting = false
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = w.call(ctx, "Page.stopScreencast", nil, nil)
}

// ackFrame acks the frame waiting for it, so the browser sends the next:
// the screencast goes at the pace of the slowest desk watching.
func (w *bwin) ackFrame() {
	w.mu.Lock()
	ids := w.ackIDs
	w.ackIDs = nil
	w.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, id := range ids {
			_ = w.call(ctx, "Page.screencastFrameAck", map[string]any{"sessionId": id}, nil)
		}
	}()
}

// frameSent notes that v has sent frame seq; once every viewer has, the
// browser gets its ack.
func (w *bwin) frameSent(v *bviewer, seq int64) {
	w.mu.Lock()
	if v != nil {
		v.sentFrame = seq
	}
	all := true
	for x := range w.viewers {
		if x.sentFrame < w.frameSeq {
			all = false
		}
	}
	w.mu.Unlock()
	if all {
		w.ackFrame()
	}
}

// navigate loads u in the main frame.
func (w *bwin) navigate(ctx context.Context, u string) error {
	var r struct {
		ErrorText string `json:"errorText"`
	}
	if err := w.call(ctx, "Page.navigate", map[string]any{"url": u}, &r); err != nil {
		return err
	}
	if r.ErrorText != "" && r.ErrorText != "net::ERR_ABORTED" {
		return fmt.Errorf("%s: %s", u, r.ErrorText)
	}
	return nil
}

// goHistory goes back (-1) or forward (1).
func (w *bwin) goHistory(ctx context.Context, delta int) error {
	var h struct {
		Current int `json:"currentIndex"`
		Entries []struct {
			ID int `json:"id"`
		} `json:"entries"`
	}
	if err := w.call(ctx, "Page.getNavigationHistory", nil, &h); err != nil {
		return err
	}
	i := h.Current + delta
	if i < 0 || i >= len(h.Entries) {
		if delta < 0 {
			return errors.New("there is nothing to go back to")
		}
		return errors.New("there is nothing to go forward to")
	}
	return w.call(ctx, "Page.navigateToHistoryEntry", map[string]any{"entryId": h.Entries[i].ID}, nil)
}

// normalizeURL is what a URL bar does with what was typed: a scheme added
// when there is none (http for localhost and addresses, else https). Only
// http, https and about:blank load: not file:, which would show the host's
// files outside the sessions' roots, nor javascript:.
func normalizeURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("no URL")
	}
	if s == "about:blank" {
		return s, nil
	}
	if !strings.Contains(s, "://") {
		host := strings.ToLower(s)
		if strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.") || strings.HasPrefix(host, "[::1]") || strings.HasPrefix(host, "0.0.0.0") {
			s = "http://" + s
		} else {
			s = "https://" + s
		}
	}
	u, err := url.Parse(s)
	if err == nil && u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%s: only http and https pages load in a browser window", u.Scheme)
	}
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not a URL", s)
	}
	return u.String(), nil
}
