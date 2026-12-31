package acpgw

// Cobrowsing: headless browser windows on this gateway's host, driven over
// CDP (cdp.go), shown to desks as a screencast or a video
// (browservideo.go) and used by agents through MCP tools (browsermcp.go,
// browsertools.go). A window is throwaway (its own browser context in its
// engine's browser, browserengine.go) or in a named browser (that named browser's own
// browser, browsernamed.go); each browser process starts on first use.
// Every desk watching a window sees the same page; the window says who is
// driving, the agent or the person, and the person can take over. Design:
// docs/dun-acp.md "Cobrowsing as built", "Browser engines and named browsers".

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// browserHub is the gateway's browsers and their windows.
type browserHub struct {
	s    *Server
	logf func(string, ...any)

	openMu     sync.Mutex // one window opened at a time (a session's is made once)
	namedMu    sync.Mutex // profile.json files (browsernamed.go)
	settingsMu sync.Mutex // off, offRead and browser-scripts.json (browserscript.go)
	off        string     // the script grant turned off (its request id)
	offRead    bool       // off was read from browser-scripts.json

	mu        sync.Mutex
	cfg       *BrowserConfig          // nil: browser.json, read when a browser starts
	procs     map[string]*browserProc // by key: "e:<engine>" (throwaway windows), "p:<profile>", "cdp"
	launching map[string]*sync.Mutex  // one start at a time per key
	wins      map[string]*bwin
	mcp       map[string]*mcpBinding // by secret (browsermcp.go)
	caps      map[string]*capturer   // tab capture connections, by secret (browservideo.go)
	selfURL   string                 // this gateway's own URL, for agents on this host
	shimExe   string                 // the stdio shim's binary; "" is this one
	closed    bool
	launches  int // browsers started, for tests
	// Ownership (browserowner.go): what a session is told in its next
	// tool call, and a lock per session getting its window.
	notices   map[string]ownerNotice
	acquiring map[string]*sync.Mutex
}

func newBrowserHub(s *Server) *browserHub {
	return &browserHub{s: s, logf: s.Logf, wins: map[string]*bwin{}, mcp: map[string]*mcpBinding{},
		procs: map[string]*browserProc{}, launching: map[string]*sync.Mutex{}, caps: map[string]*capturer{}}
}

// SetSelfURL is where agents on this host reach this gateway (the MCP
// server it offers them, and the capture extension's video): http://
// 127.0.0.1:<port> for the address it listens on. Without it, agents are
// offered no browser and windows have no video.
func (s *Server) SetSelfURL(u string) {
	s.browsers.mu.Lock()
	s.browsers.selfURL = strings.TrimRight(u, "/")
	s.browsers.mu.Unlock()
}

// SetBrowserConfig sets the browsers' config instead of browser.json.
func (s *Server) SetBrowserConfig(c BrowserConfig) {
	s.browsers.mu.Lock()
	s.browsers.cfg = &c
	s.browsers.mu.Unlock()
}

// config is the browsers' config: SetBrowserConfig's, else browser.json
// as it is now.
func (h *browserHub) config() (BrowserConfig, error) {
	h.mu.Lock()
	cfg := h.cfg
	h.mu.Unlock()
	if cfg != nil {
		return *cfg, nil
	}
	if h.s.Home == "" {
		return BrowserConfig{}, nil
	}
	return LoadBrowserConfig(filepath.Join(h.s.Home, "browser.json"))
}

// winSpec is where a window opens: in a named browser, or throwaway in an
// engine's browser ("" the default engine).
type winSpec struct {
	Browser string `json:"browser,omitempty"`
	// OldBrowser is Browser's key before 2026-12-17 ("profile"), read when
	// browser is unset (normal). Deprecated: send browser.
	OldBrowser string `json:"profile,omitempty"`
	Engine     string `json:"engine,omitempty"`
}

// normal is s with OldBrowser read into Browser.
func (s winSpec) normal() winSpec {
	if s.Browser == "" {
		s.Browser = s.OldBrowser
	}
	s.OldBrowser = ""
	return s
}

// proc is the running browser for spec, started (or attached to) on
// first use.
func (h *browserHub) proc(ctx context.Context, spec winSpec) (*browserProc, error) {
	cfg, err := h.config()
	if err != nil {
		return nil, err
	}
	var key string
	var prof NamedBrowser
	switch {
	case spec.Browser != "":
		if cfg.CDPURL != "" {
			return nil, errors.New("browser.json attaches to a running browser (cdp_url): named browsers are not offered")
		}
		if prof, err = h.named(spec.Browser); err != nil {
			return nil, err
		}
		key = "p:" + prof.Name
	case cfg.CDPURL != "":
		key = "cdp"
	default:
		if spec.Engine == "" {
			spec.Engine = cfg.throwawayEngine()
		}
		key = "e:" + spec.Engine
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, errors.New("the gateway is closing")
	}
	l := h.launching[key]
	if l == nil {
		l = &sync.Mutex{}
		h.launching[key] = l
	}
	h.mu.Unlock()
	l.Lock()
	defer l.Unlock()
	h.mu.Lock()
	if p := h.procs[key]; p != nil {
		select {
		case <-p.exited:
		default:
			h.mu.Unlock()
			return p, nil
		}
	}
	h.mu.Unlock()

	var p *browserProc
	switch {
	case key == "cdp":
		var conn *cdpConn
		if conn, err = dialCDP(ctx, cfg.CDPURL); err == nil {
			p = &browserProc{conn: conn, attached: true, exited: make(chan struct{})}
			go func() { <-conn.done; close(p.exited) }()
		}
	case prof.Name != "":
		name := prof.Engine
		if name == "" {
			name = cfg.namedEngine()
		}
		e, fell, eerr := cfg.engineFor(name)
		if eerr != nil {
			return nil, eerr
		}
		if fell {
			h.logf("dun-acp: browser %s: engine %s is not on this host; using %s", prof.Name, name, e.Name)
		}
		dir, _ := h.browserDir(prof.Name)
		if p, err = launchBrowser(e, filepath.Join(dir, "chrome"), true, h.logf); err == nil {
			p.named = prof.Name
			h.loadCapture(ctx, p)
			h.loadExtensions(ctx, p, prof)
		}
	default:
		e, fell, eerr := cfg.engineFor(spec.Engine)
		if eerr != nil {
			return nil, eerr
		}
		if fell {
			h.logf("dun-acp: engine %s is not on this host; throwaway windows use %s", spec.Engine, e.Name)
		}
		dir, tmp := "", ""
		if h.s.Home != "" {
			dir = filepath.Join(h.s.Home, "browser", "engines", e.Name)
		} else if tmp, err = os.MkdirTemp("", "dun-acp-browser-"); err == nil {
			dir = tmp
		}
		if err == nil {
			p, err = launchBrowser(e, dir, false, h.logf)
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
	p.key = key
	p.conn.handle("", func(m string, params json.RawMessage) { h.browserEvent(p, m, params) })
	_ = p.conn.call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		p.kill()
		return nil, errors.New("the gateway is closing")
	}
	h.procs[key] = p
	h.launches++
	h.mu.Unlock()
	go func() {
		<-p.exited
		h.gone(p)
	}()
	return p, nil
}

// procByKey is the running browser under key, if there is one.
func (h *browserHub) procByKey(key string) *browserProc {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.procs[key]
}

// gone closes the windows of a browser that went away.
func (h *browserHub) gone(p *browserProc) {
	h.mu.Lock()
	if h.procs[p.key] == p {
		delete(h.procs, p.key)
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
	p.stopCapture()
}

// retire closes a named browser's browser once it shows no window: Chrome locks
// its directory while it runs, and closing it cleanly writes out its
// cookies. Throwaway windows' browsers stay up for the next window.
func (h *browserHub) retire(p *browserProc) {
	if p.named == "" {
		return
	}
	l := h.launchLock(p.key)
	l.Lock() // a window opening meanwhile waits for it to be gone
	defer l.Unlock()
	h.mu.Lock()
	for _, w := range h.wins {
		if w.b == p {
			h.mu.Unlock()
			return
		}
	}
	if h.procs[p.key] == p {
		delete(h.procs, p.key)
	}
	h.mu.Unlock()
	p.stopCapture()
	p.shutdown(h.logf)
}

// retireNow closes key's browser whatever it shows.
func (h *browserHub) retireNow(key string) {
	h.mu.Lock()
	p := h.procs[key]
	delete(h.procs, key)
	h.mu.Unlock()
	if p != nil {
		p.stopCapture()
		p.shutdown(h.logf)
	}
}

func (h *browserHub) launchLock(key string) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.launching[key]
	if l == nil {
		l = &sync.Mutex{}
		h.launching[key] = l
	}
	return l
}

// browserEvent is a browser's own events: titles and closed pages.
func (h *browserHub) browserEvent(p *browserProc, method string, params json.RawMessage) {
	switch method {
	case "Target.targetInfoChanged":
		var x struct {
			Info struct {
				TargetID string `json:"targetId"`
				Title    string `json:"title"`
				URL      string `json:"url"`
			} `json:"targetInfo"`
		}
		_ = json.Unmarshal(params, &x)
		if w := h.byTarget(p, x.Info.TargetID); w != nil {
			w.mu.Lock()
			w.title = x.Info.Title
			if x.Info.URL != "" {
				w.url = x.Info.URL
			}
			w.mu.Unlock()
			w.changed()
		}
	case "Target.targetDestroyed", "Target.targetCrashed":
		var x struct {
			TargetID string `json:"targetId"`
		}
		_ = json.Unmarshal(params, &x)
		if w := h.byTarget(p, x.TargetID); w != nil {
			go func() {
				h.drop(w, "the page closed")
				h.retire(p)
			}()
		}
	}
}

func (h *browserHub) byTarget(p *browserProc, id string) *bwin {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.wins {
		if w.b == p && w.targetID == id {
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

// open makes a window in spec: a person's (agent ""), or agent's
// session's, made once (the same window again after).
func (h *browserHub) open(ctx context.Context, agent, sid string, spec winSpec) (w *bwin, created bool, err error) {
	h.openMu.Lock()
	defer h.openMu.Unlock()
	if agent != "" {
		if w := h.sessionWindow(agent, sid); w != nil {
			return w, false, nil
		}
	}
	return h.openLocked(ctx, agent, sid, spec)
}

// openLocked makes a window; openMu held.
func (h *browserHub) openLocked(ctx context.Context, agent, sid string, spec winSpec) (w *bwin, created bool, err error) {
	p, err := h.proc(ctx, spec)
	if err != nil {
		return nil, false, err
	}
	c := p.conn
	var bctx string
	if !p.attached && p.named == "" {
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
	if p.named != "" {
		// A window of its own, so its page is the one shown there (a
		// background tab would not be painted, nor captured).
		params["newWindow"] = true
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
		named: p.named, engine: p.engine,
		url: "about:blank", driver: "person", agent: agent, sid: sid,
		visited: map[string]bool{}, scriptOK: map[string]bool{}, viewers: map[*bviewer]bool{}, declined: map[string]bool{}, born: time.Now(),
		vw: defaultViewW, vh: defaultViewH, dpr: 1, pageScale: 1, cast: castState{q: castQuality},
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

// close closes a window: its page and its context, nothing else (and a
// named browser's browser when it was its last window).
func (h *browserHub) close(w *bwin) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = w.b.conn.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": w.targetID}, nil)
	h.disposeContext(w.b, w.ctxID)
	h.drop(w, "closed")
	h.retire(w.b)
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
	w.stopVideo()
	w.changed()
}

// closeAll ends every window and browser: nothing outlives the gateway. A
// named browser's browser is closed cleanly, so its cookies are written out.
func (h *browserHub) closeAll() {
	h.mu.Lock()
	h.closed = true
	ps := make([]*browserProc, 0, len(h.procs))
	for _, p := range h.procs {
		ps = append(ps, p)
	}
	h.procs = map[string]*browserProc{}
	ws := make([]*bwin, 0, len(h.wins))
	for _, w := range h.wins {
		ws = append(ws, w)
	}
	h.mu.Unlock()
	for _, w := range ws {
		if w.b.attached {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = w.b.conn.call(ctx, "", "Target.closeTarget", map[string]any{"targetId": w.targetID}, nil)
			cancel()
		}
		h.drop(w, "the gateway stopped")
	}
	var wg sync.WaitGroup
	for _, p := range ps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.stopCapture()
			if p.named != "" {
				p.shutdown(h.logf)
			} else {
				p.kill()
			}
		}()
	}
	wg.Wait()
}

func newBrowserID() string { return "b" + newConnID()[:10] }

// bwin is one browser window: a page in its own context (throwaway) or in
// a named browser's browser.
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
	reserved string          // a session being asked about this window's named browser (ownerKey): no other claims it
	born     time.Time
	visited  map[string]bool // origins its main frame has been at (or allowed to post to)
	scriptOK map[string]bool // origins the person let the agent run script on ("site")
	// scriptAll is the session (ownerKey) the person let run script on
	// any origin in this window ("window"); "" for none.
	scriptAll string
	// scriptNote is the strip's line for the latest script run unasked
	// (by scriptAll or the setting) with a filled guarded field on the
	// page; "" for none.
	scriptNote string
	asks       []*bask
	refused    int // forms the person refused to let it post
	viewers    map[*bviewer]bool
	ver        int64           // its state's version, for the viewers
	frame      []byte          // the newest screencast frame, a JPEG
	meta       json.RawMessage // its metadata
	frameSeq   int64
	ackIDs     []int64 // screencast frames waiting for their acks (the browser keeps two in flight)
	casting    bool
	vw, vh     int
	dpr        float64
	mobile     bool
	// pageScale is the page's zoom (a phone's page with no viewport meta
	// is shown zoomed out), for desks mapping a video's points.
	pageScale float64
	named     string     // the named browser it is in; "" throwaway
	engine    string     // the engine it runs in
	cast      castState  // the screencast's quality (browsercast.go)
	vid       videoState // its video (browservideo.go)
	stats     winStats
	loadCh    chan struct{} // closed at the next load
	stopCh    chan struct{} // closed when the main frame next stops loading (loaded, failed or aborted)
	navCh     chan struct{} // closed at the next main-frame navigation
	gone      string        // why it closed; "" while open
	goneCh    chan struct{}
}

// bask is a question for the person in the window: running the agent's
// script, or posting to a site the window has not been to.
type bask struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // "script", "post", "claim" (a session asks to use the window) or "browser" (to use a named browser; "profile" before 2026-12-17)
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
	Browser   string  `json:"browser,omitempty"` // the named browser it is in; "" throwaway
	Engine    string  `json:"engine,omitempty"`
	Video     bool    `json:"video"`     // it can be shown as video (a named browser in Chrome)
	PageScale float64 `json:"pageScale"` // the page's zoom
	// ScriptNote is the strip's line: the latest script run unasked with
	// a filled password field on the page (browserscript.go).
	ScriptNote string `json:"scriptNote,omitempty"`
}

func (w *bwin) infoLocked() winInfo {
	asks := w.asks
	if asks == nil {
		asks = []*bask{}
	}
	return winInfo{ID: w.ID, URL: w.url, Title: w.title, Loading: w.loading, CanBack: w.canBack, CanFwd: w.canFwd,
		Driver: w.driver, Agent: w.agent, SessionID: w.sid, Asks: asks, Acts: w.acts, Acting: w.acting > 0, Width: w.vw, Height: w.vh, Gone: w.gone,
		Browser: w.named, Engine: w.engine, Video: w.videoOKLocked(), PageScale: w.pageScale, ScriptNote: w.scriptNote}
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
		w.castFrame(params)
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
		go w.refreshScale()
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
	if kind == "browser" {
		w.h.announceTo(agent, sid, w.ID, "ask") // the window is not the session's yet
	} else {
		w.h.announce(w, "ask")
	}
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

// answer is the person's answer to a question: "once", "site" (script
// and posts: for this site), "window" (script: every origin, in this
// window, for the session asking), "always" (a named browser: for this
// agent) or anything else, refused.
func (w *bwin) answer(id, choice string) {
	if choice != "once" && choice != "site" && choice != "window" && choice != "always" {
		choice = "refuse"
	}
	w.mu.Lock()
	var a *bask
	for _, x := range w.asks {
		if x.ID == id {
			a = x
		}
	}
	if a != nil && a.Kind == "script" {
		switch choice {
		case "site":
			w.scriptOK[a.Origin] = true
		case "window":
			w.scriptAll = ownerKey(a.Agent, a.SessionID)
		}
	}
	if a != nil && choice == "window" && a.Kind != "script" {
		choice = "refuse" // only script has it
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
	go w.refreshScale()
	w.videoResize()
	if casting {
		return w.startCast(ctx)
	}
	return nil
}

func clampInt(v, lo, hi int) int { return max(lo, min(v, hi)) }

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
