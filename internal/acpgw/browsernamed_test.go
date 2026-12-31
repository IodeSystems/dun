package acpgw

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/iodesystems/std/testwait"
)

// googleChrome is full Chrome (the chrome engine), which these tests need
// for named browsers' extensions and video; its sandbox runs under Ubuntu's
// AppArmor profile for it.
const googleChrome = "/opt/google/chrome/chrome"

func needChrome(t *testing.T) {
	t.Helper()
	needBrowser(t)
	if _, err := os.Stat(googleChrome); err != nil {
		t.Skipf("no Google Chrome at %s for the chrome engine's tests", googleChrome)
	}
	if err := probeBrowser(googleChrome); err != nil {
		t.Skipf("the Google Chrome at %s cannot run here (%v): the chrome engine's tests run it sandboxed", googleChrome, err)
	}
}

// engineConfig is both engines, each with its sandbox where it can run.
func engineConfig(t *testing.T) BrowserConfig {
	shell := EngineConfig{Command: sandboxedShell}
	if probeBrowser(sandboxedShell) != nil {
		yes := true
		shell = EngineConfig{Command: needBrowser(t), NoSandbox: &yes}
	}
	return BrowserConfig{Engines: map[string]EngineConfig{"shell": shell, "chrome": {Command: googleChrome}}}
}

// homeGateway is a gateway with a home (named browsers live there) and both
// engines.
func homeGateway(t *testing.T, home string) (*Server, *httptest.Server) {
	t.Helper()
	needBrowser(t) // its slot before the server, so the browser closes first
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Env: map[string]string{fakeAgentEnv: "1"}}}}
	s := NewServer(cfg, "tok", t.Logf)
	s.Home = home
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	s.SetBrowserConfig(engineConfig(t))
	s.SetSelfURL(hs.URL)
	return s, hs
}

func doJSON(t *testing.T, method, u, body string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func openWin(t *testing.T, base, body string) winInfo {
	t.Helper()
	code, b := postJSON(t, base+"/browser/windows", body)
	if code != http.StatusOK {
		t.Fatalf("new window %s: %d %s", body, code, b)
	}
	var info winInfo
	_ = json.Unmarshal(b, &info)
	return info
}

// loginPages is a site with a login: /login sets a lasting cookie, /who
// says who is signed in.
func loginPages(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "who", Value: "ada", Path: "/", MaxAge: 86400})
			fmt.Fprint(w, `<!doctype html><title>In</title><p>signed in</p>`)
		default:
			who := "nobody"
			if c, err := r.Cookie("who"); err == nil {
				who = c.Value
			}
			fmt.Fprintf(w, `<!doctype html><title>Who</title><p id=who>%s</p>`, who)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestBrowserEngineConfig(t *testing.T) {
	t.Parallel()
	no := BrowserConfig{Engines: map[string]EngineConfig{"chrome": {Command: "/nonexistent/chrome"}, "shell": {Command: "/nonexistent/shell"}}}
	if _, err := no.resolveEngine("chrome"); err == nil || !strings.Contains(err.Error(), "engine chrome") {
		t.Errorf("a missing command: %v", err)
	}
	if _, _, err := no.engineFor("chrome"); err == nil {
		t.Error("no engine at all found one")
	}
	if _, err := no.resolveEngine("firefox"); err == nil || !strings.Contains(err.Error(), "no browser engine") {
		t.Errorf("an unknown engine: %v", err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Not found: the other built-in one, said so.
	half := BrowserConfig{Engines: map[string]EngineConfig{"chrome": {Command: "/nonexistent/chrome"}, "shell": {Command: bin}}}
	e, fell, err := half.engineFor("chrome")
	if err != nil || !fell || e.Name != "shell" || e.Bin != bin {
		t.Errorf("chrome missing: %+v %v %v, want the shell", e, fell, err)
	}
	// browser.json before engines: its command is the throwaway windows',
	// no_sandbox everyone's unless an engine says otherwise.
	no2 := false
	legacy := BrowserConfig{Command: bin, NoSandbox: true, Engines: map[string]EngineConfig{"chrome": {Command: bin, NoSandbox: &no2}}}
	if e, err := legacy.resolveEngine("shell"); err != nil || e.Bin != bin || !e.NoSandbox {
		t.Errorf("legacy shell: %+v %v", e, err)
	}
	if e, err := legacy.resolveEngine("chrome"); err != nil || e.NoSandbox {
		t.Errorf("chrome's own no_sandbox: %+v %v", e, err)
	}
	if p, err := FindBrowser(legacy); err != nil || p != bin {
		t.Errorf("FindBrowser: %s %v", p, err)
	}
	if c := (BrowserConfig{}); c.throwawayEngine() != "shell" || c.namedEngine() != "chrome" {
		t.Error("defaults: throwaway on the shell, profiles on chrome")
	}
	if c := (BrowserConfig{Default: "chrome", BrowserDefault: "shell"}); c.throwawayEngine() != "chrome" || c.namedEngine() != "shell" {
		t.Error("the defaults as configured")
	}
	// profile_default: browser_default's key before 2026-12-17, still read.
	odir := t.TempDir()
	_ = os.WriteFile(filepath.Join(odir, "browser.json"), []byte(`{"profile_default": "shell"}`), 0o600)
	if c, err := LoadBrowserConfig(filepath.Join(odir, "browser.json")); err != nil || c.namedEngine() != "shell" {
		t.Errorf("the old profile_default: %+v %v", c, err)
	}
	// browser.json round trip.
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "browser.json"), []byte(`{"no_sandbox": true, "engines": {"chrome": {"command": "/x/chrome"}}, "default": "chrome"}`), 0o600)
	c, err := LoadBrowserConfig(filepath.Join(dir, "browser.json"))
	if err != nil || !c.NoSandbox || c.Engines["chrome"].Command != "/x/chrome" || c.throwawayEngine() != "chrome" {
		t.Errorf("browser.json: %+v %v", c, err)
	}
}

// Throwaway windows in either engine: one browser per engine, each its
// own kind.
func TestBrowserEngines(t *testing.T) {
	t.Parallel()
	needChrome(t)
	s, hs := homeGateway(t, t.TempDir())
	a := openWin(t, hs.URL, `{}`)
	b := openWin(t, hs.URL, `{"engine":"chrome"}`)
	c := openWin(t, hs.URL, `{"engine":"shell"}`)
	if a.Engine != "shell" || b.Engine != "chrome" || c.Engine != "shell" || a.Browser != "" {
		t.Errorf("engines: %s %s %s", a.Engine, b.Engine, c.Engine)
	}
	sp, cp := s.browsers.procByKey("e:shell"), s.browsers.procByKey("e:chrome")
	if sp == nil || cp == nil || sp == cp || s.browsers.launches != 2 {
		t.Fatalf("want one browser per engine: %d started", s.browsers.launches)
	}
	if !sp.shell() || cp.shell() {
		t.Errorf("products: shell %q, chrome %q", sp.product, cp.product)
	}
	if b.Video || a.Video {
		t.Error("a throwaway window has no video")
	}
	if code, _ := postJSON(t, hs.URL+"/browser/windows", `{"engine":"firefox"}`); code != http.StatusServiceUnavailable {
		t.Errorf("an unknown engine: %d", code)
	}
}

// A named browser: made, used, its cookie kept across closing its last window
// (its browser closes) and across a gateway restart; one browser per
// named browser; renamed and deleted.
func TestNamedBrowsers(t *testing.T) {
	t.Parallel()
	needChrome(t)
	home := t.TempDir()
	s, hs := homeGateway(t, home)
	site := loginPages(t)

	if code, b := postJSON(t, hs.URL+"/browser/browsers", `{"name":"work"}`); code != http.StatusOK {
		t.Fatalf("new profile: %d %s", code, b)
	}
	if code, _ := postJSON(t, hs.URL+"/browser/browsers", `{"name":"work"}`); code != http.StatusBadRequest {
		t.Errorf("the same name again: %d", code)
	}
	if code, _ := postJSON(t, hs.URL+"/browser/browsers", `{"name":"../x"}`); code != http.StatusBadRequest {
		t.Errorf("a bad name: %d", code)
	}
	dir := filepath.Join(home, "browser", "profiles", "work")
	for _, d := range []string{filepath.Join(home, "browser", "profiles"), dir} {
		if fi, err := os.Stat(d); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v %v, want 0700", d, fi.Mode().Perm(), err)
		}
	}

	w1 := openWin(t, hs.URL, `{"browser":"work"}`)
	w2 := openWin(t, hs.URL, `{"browser":"work"}`)
	tw := openWin(t, hs.URL, `{}`)
	if w1.Browser != "work" || w1.Engine != "chrome" || tw.Browser != "" {
		t.Fatalf("windows: %+v %+v", w1, tw)
	}
	p := s.browsers.procByKey("p:work")
	if p == nil || s.browsers.window(w1.ID).b != p || s.browsers.window(w2.ID).b != p {
		t.Fatal("want one browser for the profile's windows")
	}
	if !strings.Contains(strings.Join(p.cmd.Args, " "), "--user-data-dir="+filepath.Join(dir, "chrome")) {
		t.Errorf("its user-data dir: %v", p.cmd.Args)
	}
	if slices.Contains(p.cmd.Args, "--disable-extensions") {
		t.Error("a profile takes extensions")
	}
	if !slices.Contains(s.browsers.procByKey("e:shell").cmd.Args, "--disable-extensions") {
		t.Error("a throwaway browser loads no extensions")
	}
	ctx := context.Background()
	bw1 := s.browsers.window(w1.ID)
	if err := bw1.navigate(ctx, site.URL+"/login"); err != nil {
		t.Fatal(err)
	}
	poll(t, bw1, "document.title", "In")
	bw2 := s.browsers.window(w2.ID)
	_ = bw2.navigate(ctx, site.URL+"/who")
	poll(t, bw2, "document.getElementById('who')?.textContent", "ada")
	btw := s.browsers.window(tw.ID)
	_ = btw.navigate(ctx, site.URL+"/who")
	poll(t, btw, "document.getElementById('who')?.textContent", "nobody")

	// Renaming an open named browser is refused.
	if code, _ := doJSON(t, http.MethodPatch, hs.URL+"/browser/browsers/work", `{"name":"job"}`); code != http.StatusBadRequest {
		t.Errorf("renamed while open: %d", code)
	}
	// Its last window closed, its browser closes; the cookie is on disk.
	pid := p.cmd.Process.Pid
	for _, id := range []string{w1.ID, w2.ID} {
		if code, _ := doJSON(t, http.MethodDelete, hs.URL+"/browser/windows/"+id, ""); code != http.StatusNoContent {
			t.Fatalf("close: %d", code)
		}
	}
	select {
	case <-p.exited:
	case <-testwait.After(t):
		t.Fatal("the profile's browser outlived its last window")
	}
	if syscall.Kill(pid, 0) == nil {
		t.Errorf("pid %d still there", pid)
	}
	w3 := openWin(t, hs.URL, `{"browser":"work"}`)
	bw3 := s.browsers.window(w3.ID)
	_ = bw3.navigate(ctx, site.URL+"/who")
	poll(t, bw3, "document.getElementById('who')?.textContent", "ada")

	// A new gateway on the same home: still signed in.
	s.Close()
	s2, hs2 := homeGateway(t, home)
	w4 := openWin(t, hs2.URL, `{"browser":"work"}`)
	bw4 := s2.browsers.window(w4.ID)
	_ = bw4.navigate(ctx, site.URL+"/who")
	poll(t, bw4, "document.getElementById('who')?.textContent", "ada")
	var list struct {
		Profiles []NamedBrowser `json:"browsers"`
		Engines  []struct {
			Name  string `json:"name"`
			Found bool   `json:"found"`
		} `json:"engines"`
	}
	_, b := doJSON(t, http.MethodGet, hs2.URL+"/browser/profiles", "") // its name before 2026-12-17, still served
	_ = json.Unmarshal(b, &list)
	if len(list.Profiles) != 1 || !list.Profiles[0].Open || list.Profiles[0].Windows != 1 || len(list.Engines) != 2 {
		t.Errorf("browsers: %s", b)
	}
	doJSON(t, http.MethodDelete, hs2.URL+"/browser/windows/"+w4.ID, "")
	waitUntil(t, "the profile closed", func() bool { return s2.browsers.procByKey("p:work") == nil })

	// Renamed, closed; then deleted, its directory gone.
	if code, b := doJSON(t, http.MethodPatch, hs2.URL+"/browser/browsers/work", `{"name":"job","agents":["fake"," fake ",""]}`); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, b)
	}
	pr, err := s2.browsers.named("job")
	if err != nil || !slices.Equal(pr.Agents, []string{"fake"}) {
		t.Errorf("renamed: %+v %v", pr, err)
	}
	w5 := openWin(t, hs2.URL, `{"browser":"job"}`)
	if code, _ := doJSON(t, http.MethodDelete, hs2.URL+"/browser/browsers/job", ""); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if s2.browsers.window(w5.ID) != nil {
		t.Error("deleting a profile leaves its window")
	}
	if _, err := os.Stat(filepath.Join(home, "browser", "profiles", "job")); !os.IsNotExist(err) {
		t.Errorf("deleted profile's directory: %v", err)
	}
}

func waitUntil(t *testing.T, what string, f func() bool) {
	t.Helper()
	testwait.Until(t, what, 0, f)
}

// An agent asking for a named browser it is not allowed in: the person is asked
// in a new window of it; refused, then allowed always (the agent joins its
// list), then not asked.
func TestNamedBrowserAsk(t *testing.T) {
	t.Parallel()
	needChrome(t)
	s, hs := homeGateway(t, t.TempDir())
	site := loginPages(t)
	postJSON(t, hs.URL+"/browser/browsers", `{"name":"work"}`)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	e, a := mcpOf(t, d, sid)

	// A throwaway window first.
	if r, _ := callTool(e, a, "browser_navigate", map[string]any{"url": site.URL + "/who"}); r.IsError {
		t.Fatal(r.text())
	}
	first := s.browsers.sessionWindow("fake", sid)

	type res struct {
		r   toolResult
		err error
	}
	ask := func(choice string) (toolResult, *bwin) {
		ch := make(chan res, 1)
		go func() {
			r, err := callTool(e, a, "browser_navigate", map[string]any{"url": site.URL + "/who", "browser": "work"})
			ch <- res{r, err}
		}()
		var w *bwin
		waitUntil(t, "a window of the profile asking", func() bool {
			s.browsers.mu.Lock()
			defer s.browsers.mu.Unlock()
			for _, x := range s.browsers.wins {
				x.mu.Lock()
				asking := x.named == "work" && len(x.asks) > 0
				x.mu.Unlock()
				if asking {
					w = x
					return true
				}
			}
			return false
		})
		w.mu.Lock()
		q := w.asks[0]
		w.mu.Unlock()
		if q.Kind != "browser" || q.Agent != "fake" || q.SessionID != sid {
			t.Fatalf("the question: %s %s %s", q.Kind, q.Agent, q.SessionID)
		}
		w.answer(q.ID, choice)
		r := <-ch
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.r, w
	}
	noteFor(t, d, sid, "opened")
	r, w := ask("refuse")
	if !r.IsError || !strings.Contains(r.text(), "refused") {
		t.Fatalf("refused: %s", r.text())
	}
	waitUntil(t, "the asking window closed", func() bool { return s.browsers.window(w.ID) == nil })
	if s.browsers.sessionWindow("fake", sid) != first {
		t.Fatal("refused, the session keeps its window")
	}
	r, w = ask("always")
	if r.IsError {
		t.Fatalf("allowed: %s", r.text())
	}
	if got := s.browsers.sessionWindow("fake", sid); got != w || w.info().Browser != "work" || w.info().Agent != "fake" {
		t.Fatalf("the session's window now: %+v", got)
	}
	if fi := first.info(); fi.Agent != "" || fi.Gone != "" {
		t.Errorf("its old window: let go to the person, not closed: %+v", fi)
	}
	if !s.browsers.namedAllows("work", "fake") {
		t.Error("always: the agent joins the profile's list")
	}
	// Allowed now: its next window there is not asked about.
	s.browsers.letGo(w)
	// named browser: the argument's name before 2026-12-17, still read.
	if r, _ := callTool(e, a, "browser_navigate", map[string]any{"url": site.URL + "/who", "profile": "work"}); r.IsError {
		t.Fatalf("allowed: %s", r.text())
	}
	if w2 := s.browsers.sessionWindow("fake", sid); w2 == nil || w2 == w || w2.named != "work" {
		t.Fatal("a new window in the profile")
	}
	r, _ = callTool(e, a, "browser_navigate", map[string]any{"url": site.URL, "browser": "nope"})
	if !r.IsError || !strings.Contains(r.text(), "browsers: work") {
		t.Errorf("no such profile: %s", r.text())
	}
	for _, tool := range []string{"browser_list", "browser_profiles"} { // browser_profiles: its name before 2026-12-17
		r, _ = callTool(e, a, tool, map[string]any{})
		if !strings.Contains(r.text(), "work") || !strings.Contains(r.text(), "allowed for fake") {
			t.Errorf("%s: %s", tool, r.text())
		}
	}

	// A window of the named browser the person watches, unowned: an agent not on
	// the named browser's list is asked about there, as the named browser, not as a
	// plain claim; allowed once, it uses that window.
	doJSON(t, http.MethodPatch, hs.URL+"/browser/browsers/work", `{"agents":[]}`)
	s.browsers.letGo(s.browsers.sessionWindow("fake", sid))
	pw := openWin(t, hs.URL, `{"browser":"work"}`)
	v := dialViewer(t, hs.URL, "/browser/windows/"+pw.ID+"/ws")
	v.until("the window's state", func(m viewerOut) bool { return m.T == "state" })
	pwin := s.browsers.window(pw.ID)
	ch := make(chan toolResult, 1)
	go func() {
		r, _ := callTool(e, a, "browser_navigate", map[string]any{"url": site.URL + "/who", "browser": "work"})
		ch <- r
	}()
	var q *bask
	waitUntil(t, "the watched profile window asks", func() bool {
		pwin.mu.Lock()
		defer pwin.mu.Unlock()
		if len(pwin.asks) > 0 {
			q = pwin.asks[0]
		}
		return q != nil
	})
	if q.Kind != "browser" {
		t.Fatalf("asked as %q, not as the profile", q.Kind)
	}
	pwin.answer(q.ID, "once")
	if r := <-ch; r.IsError {
		t.Fatalf("allowed once: %s", r.text())
	}
	if s.browsers.sessionWindow("fake", sid) != pwin {
		t.Error("the session uses the watched window")
	}
	if s.browsers.namedAllows("work", "fake") {
		t.Error("once: the agent does not join the profile's list")
	}
}

// guardPage is a login form, a one-time code, and a plain field.
func guardPage(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><title>Sign in</title>
<form id=login action="/session" method=post>
 <input id=user name=user value="ada@example.com">
 <input id=pw name=pw type=password style="width:300px;height:40px">
 <button>Sign in</button>
</form>
<input id=otp autocomplete="one-time-code" value="424242" style="width:300px;height:40px;font-size:30px">
<input id=note name=note value="hello note">
<p>Plain text</p>`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The agent never reads a password field's value: not in browser_read,
// not by clicking on its text, not in a screenshot; script is asked with
// a warning.
func TestBrowserPasswordGuard(t *testing.T) {
	t.Parallel()
	s, hs := browserGateway(t)
	page := guardPage(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	e, a := mcpOf(t, d, sid)
	if r, _ := callTool(e, a, "browser_navigate", map[string]any{"url": siteURL(page.URL, "login.test")}); r.IsError {
		t.Fatal(r.text())
	}
	const secret = "hunter2-Sekrit"
	if r, _ := callTool(e, a, "browser_type", map[string]any{"selector": "#pw", "text": secret}); r.IsError {
		t.Fatal(r.text())
	}
	w := s.browsers.sessionWindow("fake", sid)
	poll(t, w, "document.getElementById('pw').value", secret)

	r, _ := callTool(e, a, "browser_read", map[string]any{})
	txt := r.text()
	for _, leak := range []string{secret, "424242", "ada@example.com"} {
		if strings.Contains(txt, leak) {
			t.Errorf("browser_read shows %q:\n%s", leak, txt)
		}
	}
	if !strings.Contains(txt, `value="hello note"`) || !strings.Contains(txt, "its value is not shown") {
		t.Errorf("browser_read: the plain field's value, and the guarded ones said filled:\n%s", txt)
	}
	if r, _ := callTool(e, a, "browser_click", map[string]any{"text": secret}); !r.IsError || !strings.Contains(r.text(), "nothing visible says") {
		t.Errorf("found by its password: %s", r.text())
	}
	if r, _ := callTool(e, a, "browser_click", map[string]any{"selector": "#pw"}); r.IsError || strings.Contains(r.text(), secret) {
		t.Errorf("clicking the field names its value: %s", r.text())
	}

	// The screenshot: the one-time code and the password painted over.
	r, _ = callTool(e, a, "browser_screenshot", map[string]any{})
	if !strings.Contains(r.text(), "2 filled password field(s) painted over") && !strings.Contains(r.text(), "3 filled password field(s) painted over") {
		t.Errorf("screenshot: %s", r.text())
	}

	// Script: asked, with a warning.
	done := make(chan toolResult, 1)
	go func() {
		r, _ := callTool(e, a, "browser_eval", map[string]any{"script": "1+1"})
		done <- r
	}()
	q := waitAsk(t, w, "script", "refuse")
	if !strings.Contains(q.Detail, "filled password field") {
		t.Errorf("the script question: %q", q.Detail)
	}
	<-done
}

// rawViewer is a desk on a window's socket that says hello: binary frames,
// and video in the codecs given.
type rawViewer struct {
	t  *testing.T
	ws *websocket.Conn
	in chan rawMsg
}

func dialRaw(t *testing.T, base, id string, video ...string) *rawViewer {
	t.Helper()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/browser/windows/"+id+"/ws", http.Header{"Authorization": {"Bearer tok"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	v := &rawViewer{t, ws, make(chan rawMsg, 4096)}
	go func() {
		defer close(v.in)
		for {
			typ, b, err := ws.ReadMessage()
			if err != nil {
				return
			}
			v.in <- rawMsg{text: typ == websocket.TextMessage, b: b, at: time.Now()}
		}
	}()
	if video == nil {
		video = []string{}
	}
	if len(video) == 1 && video[0] == "json" {
		return v // a desk from before binary frames: no hello
	}
	v.send(map[string]any{"t": "hello", "binary": true, "video": video})
	return v
}

func (v *rawViewer) send(m map[string]any) {
	if err := v.ws.WriteJSON(m); err != nil {
		v.t.Fatal(err)
	}
}

type rawMsg struct {
	text bool
	b    []byte
	at   time.Time
}

func (m rawMsg) kind() byte {
	if m.text || len(m.b) == 0 {
		return 0
	}
	return m.b[0]
}

// next is the next message within d (a window), or by the test's deadline
// when d is 0.
func (v *rawViewer) next(d time.Duration) (rawMsg, bool) {
	var window <-chan time.Time
	if d > 0 {
		window = time.After(d) // testlint:timer a window: what comes within d
	}
	select {
	case m, ok := <-v.in:
		return m, ok
	case <-window:
		return rawMsg{}, false
	case <-testwait.After(v.t):
		return rawMsg{}, false
	}
}

func (v *rawViewer) until(what string, f func(rawMsg) bool) rawMsg {
	v.t.Helper()
	var seen []string // the last messages that did not match, for the failure
	for {
		m, ok := v.next(0)
		if !ok {
			break
		}
		if f(m) {
			return m
		}
		s := fmt.Sprintf("binary %d bytes", len(m.b))
		if m.text {
			s = string(m.b)
			if len(s) > 200 {
				s = s[:200] + "…"
			}
		}
		if seen = append(seen, s); len(seen) > 8 {
			seen = seen[1:]
		}
	}
	why := "the deadline passed"
	select {
	case _, open := <-v.in:
		if !open {
			why = "the socket closed"
		}
	default:
	}
	v.t.Fatalf("no %s (%s); the last %d other messages: %q", what, why, len(seen), seen)
	return rawMsg{}
}

// castFrameOf splits a binary screencast frame.
func castFrameOf(b []byte) (meta map[string]any, jpg []byte, ok bool) {
	if len(b) < 5 || b[0] != 1 {
		return nil, nil, false
	}
	n := int(binary.BigEndian.Uint32(b[1:]))
	if len(b) < 5+n {
		return nil, nil, false
	}
	_ = json.Unmarshal(b[5:5+n], &meta)
	return meta, b[5+n:], true
}

// Frames as binary messages to a desk that says hello; a sharp frame once
// the page is still.
func TestBrowserBinaryFrames(t *testing.T) {
	t.Parallel()
	s, hs := browserGateway(t)
	page, _ := testPages(t)
	info := openWin(t, hs.URL, `{}`)
	v := dialRaw(t, hs.URL, info.ID)
	v.send(map[string]any{"t": "resize", "w": 640, "h": 480, "dpr": 1})
	v.send(map[string]any{"t": "nav", "url": page.URL})
	var meta map[string]any
	var jpg []byte
	v.until("a binary frame at the tile's size", func(m rawMsg) bool {
		if mt, j, ok := castFrameOf(m.b); ok && mt["deviceWidth"] == float64(640) {
			meta, jpg = mt, j
			return true
		}
		if m.text && strings.Contains(string(m.b), `"t":"frame"`) {
			t.Fatal("a JSON frame to a desk that said binary")
		}
		return false
	})
	if !bytes.HasPrefix(jpg, []byte{0xff, 0xd8}) || meta["deviceHeight"] != float64(480) {
		t.Fatalf("frame: %v, %d bytes", meta, len(jpg))
	}
	bw := s.browsers.window(info.ID)
	waitUntil(t, "a sharp frame", func() bool {
		bw.mu.Lock()
		defer bw.mu.Unlock()
		return bw.stats.SharpFrames > 0
	})
	_, b := doJSON(t, http.MethodGet, hs.URL+"/browser/windows/"+info.ID+"/stats", "")
	var st winStats
	_ = json.Unmarshal(b, &st)
	if st.CastSent == 0 || st.CastBytes == 0 {
		t.Errorf("stats: %s", b)
	}
}

// Video in a named browser's Chrome: the desk gets the codec, then a keyframe
// and chunks, and a keyframe when it asks for one; a desk without video
// on the same window gets the screencast.
func TestBrowserVideo(t *testing.T) {
	t.Parallel()
	browserAlone(t) // a tab capture: no other Chrome beside it
	needChrome(t)
	s, hs := homeGateway(t, t.TempDir())
	page := animPage(t)
	postJSON(t, hs.URL+"/browser/browsers", `{"name":"vid"}`)
	info := openWin(t, hs.URL, `{"browser":"vid"}`)
	if !info.Video {
		t.Fatal("a profile window in Chrome has video")
	}
	bw := s.browsers.window(info.ID)
	if err := bw.navigate(context.Background(), page.URL); err != nil {
		t.Fatal(err)
	}
	// A capture that fails puts the desk on the screencast for good
	// (videoFailed): fail then, with its reason, not at the deadline
	// (i_1mb5kqr8w7v3h78gapfkgv: a tab capture failure waited 1054 s).
	videoOn := func() {
		t.Helper()
		bw.mu.Lock()
		failed := bw.vid.failed
		bw.mu.Unlock()
		if failed != "" {
			t.Fatalf("no video: the capture failed (%s); the window fell back to the screencast", failed)
		}
	}
	v := dialRaw(t, hs.URL, info.ID, "avc1", "vp8")
	v.send(map[string]any{"t": "resize", "w": 640, "h": 400, "dpr": 1})
	var cfg struct {
		T, Codec      string
		Width, Height int
	}
	v.until("the video's configuration", func(m rawMsg) bool {
		videoOn()
		if m.text && json.Unmarshal(m.b, &cfg) == nil && cfg.T == "video" && cfg.Width == 640 {
			return true
		}
		return false
	})
	if !strings.HasPrefix(cfg.Codec, "avc1") && cfg.Codec != "vp8" {
		t.Errorf("codec %q", cfg.Codec)
	}
	first := v.until("a chunk", func(m rawMsg) bool { videoOn(); return m.kind() == 2 })
	if first.b[1]&1 != 1 {
		t.Error("the first chunk is not a keyframe")
	}
	deltas := 0
	v.until("delta chunks", func(m rawMsg) bool {
		videoOn()
		if m.kind() == 2 && m.b[1]&1 == 0 {
			deltas++
		}
		return deltas >= 5
	})
	v.send(map[string]any{"t": "keyframe"})
	v.until("a keyframe asked for", func(m rawMsg) bool { videoOn(); return m.kind() == 2 && m.b[1]&1 == 1 })

	// Another desk, without a decoder: the screencast, beside the video.
	v2 := dialRaw(t, hs.URL, info.ID)
	v2.until("a screencast frame", func(m rawMsg) bool { return m.kind() == 1 })
	v.until("video still", func(m rawMsg) bool { videoOn(); return m.kind() == 2 })
	// A frame is counted sent after its write returns, so the desk can
	// hold it before the count moves: wait for the count, not a moment
	// (CastSent read 0 under load, 2026-12-11).
	var st winStats
	testwait.Eventually(t, func() bool {
		bw.mu.Lock()
		st = bw.stats
		bw.mu.Unlock()
		return st.VideoChunks != 0 && st.VideoKeys >= 2 && st.VideoBytes != 0 && st.CastSent != 0
	})
	if st.VideoChunks == 0 || st.VideoKeys < 2 || st.VideoBytes == 0 || st.CastSent == 0 {
		t.Errorf("stats: %+v", st)
	}
}

// animPage moves a box every frame.
func animPage(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><title>Anim</title><body style="margin:0">
<div id=d style="width:120px;height:120px;background:red;position:absolute;top:40px"></div>
<script>let t=0;function f(){t++;d.style.left=(t*4%500)+"px";d.style.background="hsl("+(t%360)+",80%,50%)";requestAnimationFrame(f)}f()</script>`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCaptureExtID(t *testing.T) {
	t.Parallel()
	b, err := captureExt.ReadFile("captureext/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Key string }
	_ = json.Unmarshal(b, &m)
	if id := extIDOf(t, m.Key); id != captureExtID {
		t.Fatalf("the manifest's key makes id %s, captureExtID is %s", id, captureExtID)
	}
}

// extIDOf is an extension's id from its manifest key: the SHA-256 of the
// public key, its first 32 hex digits written a to p.
func extIDOf(t *testing.T, key string) string {
	t.Helper()
	der, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	h := hex.EncodeToString(sum[:16])
	out := make([]byte, len(h))
	for i := range h {
		v, _ := strconv.ParseUint(h[i:i+1], 16, 8)
		out[i] = byte('a' + v)
	}
	return string(out)
}
