package acpgw

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/std/testwait"
)

func TestLoopbackOrigin(t *testing.T) {
	t.Parallel()
	for origin, want := range map[string]bool{
		"http://localhost:5173":     true,
		"http://app.localhost":      true,
		"https://127.0.0.1":         true,
		"http://127.1.2.3:8080":     true,
		"http://[::1]:3000":         true,
		"http://0.0.0.0:3000":       false,
		"https://example.com":       false,
		"http://localhost.evil.com": false,
		"null":                      false,
	} {
		if got := loopbackOrigin(origin); got != want {
			t.Errorf("loopbackOrigin(%q) = %v, want %v", origin, got, want)
		}
	}
}

// evalUnasked runs script through the MCP endpoint and fails if the
// person in w is asked before it answers.
func evalUnasked(t *testing.T, w *bwin, endpoint, auth, script string) toolResult {
	t.Helper()
	ch := make(chan toolResult, 1)
	go func() { r, _ := callTool(endpoint, auth, "browser_eval", map[string]any{"script": script}); ch <- r }()
	var r toolResult
	got, asked := false, false
	testwait.Until(t, "the eval's answer, or a question", 0, func() bool {
		select {
		case r = <-ch:
			got = true
			return true
		default:
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		asked = len(w.asks) > 0
		return asked
	})
	if asked {
		a := w.asks[0]
		w.answer(a.ID, "refuse")
		<-ch
		t.Fatalf("asked (%s on %s) for a script that should run unasked", a.Kind, a.Origin)
	}
	if !got || r.IsError {
		t.Fatalf("eval: %+v", r)
	}
	return r
}

// evalAsked runs script and answers its question with choice.
func evalAsked(t *testing.T, w *bwin, endpoint, auth, script, choice string) (askView, toolResult) {
	t.Helper()
	ch := make(chan toolResult, 1)
	go func() { r, _ := callTool(endpoint, auth, "browser_eval", map[string]any{"script": script}); ch <- r }()
	a := waitAsk(t, w, "script", choice)
	return a, testwait.Recv(t, "the eval's answer", 0, ch)
}

// Script runs unasked on loopback; "Allow all sites in this window" covers
// every origin in that window for the session asking, not another
// window; the setting on runs script unasked everywhere, off asks again;
// a post to a new origin is asked under all of them.
func TestBrowserScriptGrants(t *testing.T) {
	t.Parallel()
	s, hs := browserGateway(t)
	log, hostKey := scriptsLog(s)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/pw":
			fmt.Fprint(w, `<!doctype html><title>Sign in</title><input id=pw type=password value=hunter2>`)
		case "/form":
			fmt.Fprintf(w, `<!doctype html><title>Form</title><form method=post action="%s/submit"><button id=send>Send</button></form>`, siteURL(r.URL.Query().Get("to"), "post.test"))
		default:
			fmt.Fprint(w, `<!doctype html><title>Plain</title><p>plain`)
		}
	}))
	t.Cleanup(srv.Close)
	d := dial(t, hs)
	d.init()
	sid1, sid2 := d.newSession(), d.newSession()
	e1, a1 := mcpOf(t, d, sid1)
	e2, a2 := mcpOf(t, d, sid2)
	nav := func(e, a, u string) {
		t.Helper()
		if r, _ := callTool(e, a, "browser_navigate", map[string]any{"url": u}); r.IsError {
			t.Fatalf("navigate to %s: %s", u, r.text())
		}
	}

	// Loopback: the agent's own dev server is not asked.
	nav(e1, a1, srv.URL)
	w1 := s.browsers.sessionWindow("fake", sid1)
	if r := evalUnasked(t, w1, e1, a1, "1+1"); r.text() != "2" {
		t.Errorf("loopback eval: %s", r.text())
	}
	nav(e1, a1, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1))
	evalUnasked(t, w1, e1, a1, "1+1")

	// Another origin is asked; "window" covers every later origin in it.
	nav(e1, a1, siteURL(srv.URL, "a.test"))
	if q, r := evalAsked(t, w1, e1, a1, "2+2", "window"); q.Origin != siteURL(srv.URL, "a.test") || r.text() != "4" {
		t.Errorf("asked %+v, answered %s", q, r.text())
	}
	nav(e1, a1, siteURL(srv.URL, "b.test"))
	evalUnasked(t, w1, e1, a1, "1")
	if n := w1.info().ScriptNote; n != "" {
		t.Errorf("a note with no password field on the page: %q", n)
	}
	// With a filled password field on the page, the strip says so.
	nav(e1, a1, siteURL(srv.URL, "c.test")+"/pw")
	evalUnasked(t, w1, e1, a1, "1")
	if n := w1.info().ScriptNote; n != "Script ran on "+siteURL(srv.URL, "c.test")+" with a filled password field on the page" {
		t.Errorf("the strip's note: %q", n)
	}

	// Another window (session 2's) on an origin window 1 allowed: asked.
	nav(e2, a2, siteURL(srv.URL, "b.test"))
	w2 := s.browsers.sessionWindow("fake", sid2)
	if w2 == nil || w2 == w1 {
		t.Fatalf("session 2's window %v", w2)
	}
	if _, r := evalAsked(t, w2, e2, a2, "1", "refuse"); !r.IsError {
		t.Errorf("refused in window 2: %+v", r)
	}
	// The grant names the session: another session's ask in window 1 is
	// asked (the grant is not inherited).
	w1.mu.Lock()
	w1.scriptAll = ownerKey("fake", sid2)
	w1.mu.Unlock()
	nav(e1, a1, siteURL(srv.URL, "d.test"))
	if _, r := evalAsked(t, w1, e1, a1, "1", "once"); r.IsError {
		t.Errorf("allowed once: %+v", r)
	}

	// The setting: the token cannot turn it on; the person's approved
	// change does, never asked; off, asked again.
	if code, b := doJSON(t, http.MethodPatch, hs.URL+"/browser/settings", `{"scriptsAnySite":true}`); code != http.StatusForbidden {
		t.Fatalf("the token turning it on: %d %s", code, b)
	}
	log.set(scriptsSubject(acpsys.HostID(hostKey)), scriptsGrant{On: true, Request: "r1"})
	if code, b := doJSON(t, http.MethodGet, hs.URL+"/browser/settings", ""); code != http.StatusOK || !strings.Contains(string(b), `"scriptsAnySite":true`) {
		t.Errorf("setting read: %d %s", code, b)
	}
	evalUnasked(t, w2, e2, a2, "1")

	// A post to a new origin is asked, even with the window's grant and
	// the setting on.
	w2.mu.Lock()
	w2.scriptAll = ownerKey("fake", sid2)
	w2.mu.Unlock()
	nav(e2, a2, siteURL(srv.URL, "e.test")+"/form?to="+srv.URL)
	clicked := make(chan toolResult, 1)
	go func() { r, _ := callTool(e2, a2, "browser_click", map[string]any{"selector": "#send"}); clicked <- r }()
	if q := waitAsk(t, w2, "post", "refuse"); q.Origin != siteURL(srv.URL, "post.test") {
		t.Errorf("post asked for %s", q.Origin)
	}
	if r := testwait.Recv(t, "the click's answer", 0, clicked); !strings.Contains(r.text(), "refused") {
		t.Errorf("refused post: %+v", r)
	}

	if code, b := doJSON(t, http.MethodPatch, hs.URL+"/browser/settings", `{"scriptsAnySite":false}`); code != http.StatusOK {
		t.Fatalf("setting off: %d %s", code, b)
	}
	w2.mu.Lock()
	w2.scriptAll = ""
	w2.mu.Unlock()
	nav(e2, a2, siteURL(srv.URL, "f.test"))
	if _, r := evalAsked(t, w2, e2, a2, "1", "refuse"); !r.IsError {
		t.Errorf("setting off, refused: %+v", r)
	}
}

// scriptsLog gives s a system's log the test writes, as dun-acp gives
// it one (EnableSandboxes).
func scriptsLog(s *Server) (*fakeSysLog, []byte) {
	log := &fakeSysLog{st: &acpsys.LogState{Settings: map[string][]byte{},
		Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: []byte("device-key"), Name: "laptop"}}}}
	hostKey := []byte("0123456789abcdef0123456789abcdef")
	s.EnableSandboxes(log, hostKey)
	return log, hostKey
}

// settingsNow is GET /browser/settings.
func settingsNow(t *testing.T, base string) scriptSettings {
	t.Helper()
	code, b := doJSON(t, http.MethodGet, base+"/browser/settings", "")
	var out scriptSettings
	if code != http.StatusOK || json.Unmarshal(b, &out) != nil {
		t.Fatalf("GET /browser/settings: %d %s", code, b)
	}
	return out
}

// Only the person's approved system change turns the setting on: a
// PATCH with the token alone is refused, browser.json is ignored. Anyone
// turns it off; the off outlives a restart, and the person's next grant
// is on again. A host in no system cannot turn it on.
func TestScriptsAnySiteIsThePersons(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	log, hostKey := scriptsLog(s)
	subject := scriptsSubject(acpsys.HostID(hostKey))
	if g := settingsNow(t, hs.URL); g.ScriptsAnySite || g.Subject != subject || !g.System {
		t.Fatalf("at first: %+v, want off, subject %s", g, subject)
	}
	if err := os.WriteFile(filepath.Join(s.Home, "browser.json"), []byte(`{"scripts_any_site":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, b := doJSON(t, http.MethodPatch, hs.URL+"/browser/settings", `{"scriptsAnySite":true}`)
	if code != http.StatusForbidden || !strings.Contains(string(b), "the person turns this on") {
		t.Fatalf("the token turning it on: %d %s", code, b)
	}
	if on, _ := s.browsers.scriptsAnySite(); on || settingsNow(t, hs.URL).ScriptsAnySite {
		t.Fatal("on after a refused PATCH and browser.json's scripts_any_site")
	}
	// A grant naming no request: off.
	log.set(subject, map[string]any{"on": true})
	if settingsNow(t, hs.URL).ScriptsAnySite {
		t.Fatal("on with a grant naming no request")
	}

	log.set(subject, scriptsGrant{On: true, Request: "r1"})
	if !settingsNow(t, hs.URL).ScriptsAnySite {
		t.Fatal("the person's grant: off")
	}
	if code, _ := doJSON(t, http.MethodPatch, hs.URL+"/browser/settings", `{"scriptsAnySite":true}`); code != http.StatusOK {
		t.Errorf("on, a PATCH on: %d", code)
	}
	if code, b := doJSON(t, http.MethodPatch, hs.URL+"/browser/settings", `{"scriptsAnySite":false}`); code != http.StatusOK || strings.Contains(string(b), `"scriptsAnySite":true`) {
		t.Fatalf("off, by the token: %d %s", code, b)
	}
	if code, _ := doJSON(t, http.MethodPatch, hs.URL+"/browser/settings", `{"scriptsAnySite":true}`); code != http.StatusForbidden {
		t.Errorf("the token turning the same grant on again: %d", code)
	}
	b, _ = os.ReadFile(filepath.Join(s.Home, "browser-scripts.json"))
	if !strings.Contains(string(b), `"off": "r1"`) {
		t.Errorf("browser-scripts.json: %s", b)
	}

	// A restart reads the off record.
	s2, hs2 := newTestServer(t)
	s2.Home = s.Home
	s2.EnableSandboxes(log, hostKey)
	if settingsNow(t, hs2.URL).ScriptsAnySite {
		t.Fatal("on after a restart over an off grant")
	}
	log.set(subject, scriptsGrant{On: true, Request: "r2"})
	if !settingsNow(t, hs2.URL).ScriptsAnySite {
		t.Fatal("the person's next grant: off")
	}

	// No system: never on; off still answers.
	_, hs3 := newTestServer(t)
	if g := settingsNow(t, hs3.URL); g.ScriptsAnySite || g.System || g.Subject != "" {
		t.Errorf("no system: %+v", g)
	}
	if code, _ := doJSON(t, http.MethodPatch, hs3.URL+"/browser/settings", `{"scriptsAnySite":true}`); code != http.StatusForbidden {
		t.Errorf("no system, on: %d", code)
	}
	if code, _ := doJSON(t, http.MethodPatch, hs3.URL+"/browser/settings", `{"scriptsAnySite":false}`); code != http.StatusOK {
		t.Errorf("no system, off: %d", code)
	}
	if code, _ := doJSON(t, http.MethodPatch, hs.URL+"/browser/settings", `{}`); code != http.StatusBadRequest {
		t.Errorf("a patch naming nothing: %d", code)
	}
}
