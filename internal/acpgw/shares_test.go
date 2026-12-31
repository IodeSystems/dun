package acpgw

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeShareDund is dund's share control API, as hostshare serves it.
func fakeShareDund(t *testing.T, s *Server) (*[]string, string) {
	t.Helper()
	var mu sync.Mutex
	calls := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer local-share-tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		*calls = append(*calls, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/share/state":
			io.WriteString(w, `{"host":"hz","system":true,"offers":[],"received":[{"host":"desktop","online":true,"path":"lan","latencyMs":3.2,
				"offers":[{"kind":"provider","name":"corrallm","capUSD":5,"today":{"usd":1.21,"calls":4},"id":"desktop:corrallm","used":true},
				{"kind":"mcp","name":"github","today":{"usd":0,"calls":2},"id":"desktop:github"}]}]}`)
		case r.URL.Path == "/share/offers" && r.Method == http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			w.Write(b)
		case r.URL.Path == "/share/offers/check" && r.Method == http.MethodPost:
			io.WriteString(w, `{"subject":"mcp:hz:bash","value":"e30=","offer":{"kind":"mcp","name":"bash","hosts":["mac"]}}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	_ = os.MkdirAll(filepath.Join(home, "dund"), 0o700)
	b, _ := json.Marshal(map[string]string{"addr": strings.TrimPrefix(srv.URL, "http://"), "token": "local-share-tok"})
	if err := os.WriteFile(filepath.Join(home, "dund", "share.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	s.mcpStore.dunHome = func() string { return home }
	return calls, strings.TrimPrefix(srv.URL, "http://")
}

func shareReq(t *testing.T, hs *httptest.Server, method, path string, v any) (int, string) {
	t.Helper()
	var body io.Reader
	if v != nil {
		b, _ := json.Marshal(v)
		body = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, hs.URL+path, body)
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b)
}

func TestSharesUseScopeAndMode(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	calls, addr := fakeShareDund(t, s)

	for _, u := range []shareUseReq{
		{Kind: "mcp", ID: "desktop:github", Scope: useHost}, // scripted, the default
		{Kind: "mcp", ID: "desktop:jira", Scope: useFolder, Path: "/src/horizon", Mode: modeInline},
		{Kind: "mcp", ID: "office:files", Scope: useSession, Agent: "fake", Session: "s1", Mode: modeInline},
	} {
		if st, body := shareReq(t, hs, http.MethodPut, "/shares/use", u); st != http.StatusOK {
			t.Fatalf("use %s: %d %s", u.ID, st, body)
		}
	}
	// A definition of a host-provided server is refused: it is defined on its host.
	g, _ := s.mcpStore.global()
	g.Servers = append(g.Servers, ServerEntry{ID: "desktop:x", Command: "x"})
	if err := g.check("global"); err == nil || !strings.Contains(err.Error(), "host-provided") {
		t.Fatalf("a defined host-provided server: %v", err)
	}

	// Each resolves to the share listener, in the mode its scope said.
	gl, _ := s.mcpStore.global()
	pr, _ := s.mcpStore.project("/src/horizon/sub")
	se, _ := s.mcpStore.session("fake", "s1")
	got := map[string]Resolved{}
	for _, r := range s.mcpStore.hosted(resolveServers(gl, pr, se)) {
		got[r.ID] = r
	}
	if r := got["desktop:github"]; r.URL != "http://"+addr+"/m/desktop/github" || r.Bearer != "local-share-tok" || r.Inline || !r.IsOn || r.DefScope != "host:desktop" {
		t.Errorf("github: %+v", r)
	}
	if r := got["desktop:jira"]; !r.Inline || r.URL != "http://"+addr+"/m/desktop/jira" {
		t.Errorf("jira: %+v", r)
	}
	if r := got["office:files"]; !r.Inline || r.URL != "http://"+addr+"/m/office/files" {
		t.Errorf("files: %+v", r)
	}
	// Outside the folder, its use does not apply.
	pr2, _ := s.mcpStore.project("/elsewhere")
	for _, r := range s.mcpStore.hosted(resolveServers(gl, pr2, nil)) {
		if r.ID == "desktop:jira" {
			t.Error("the folder's use applied outside it")
		}
	}

	// GET /shares: dund's state with the uses.
	st, body := shareReq(t, hs, http.MethodGet, "/shares", nil)
	var ans struct {
		Received []struct {
			Host      string   `json:"host"`
			LatencyMs *float64 `json:"latencyMs"`
		} `json:"received"`
		Uses  []shareUse `json:"uses"`
		Error string     `json:"error"`
	}
	_ = json.Unmarshal([]byte(body), &ans)
	if st != http.StatusOK || ans.Error != "" || len(ans.Received) != 1 || ans.Received[0].LatencyMs == nil {
		t.Fatalf("GET /shares: %d %s", st, body)
	}
	byID := map[string]shareUse{}
	for _, u := range ans.Uses {
		byID[u.ID+"@"+u.Scope] = u
	}
	if u := byID["desktop:github@host"]; u.Mode != modeScripted || !u.On || u.Kind != "mcp" {
		t.Errorf("github use: %+v", u)
	}
	if u := byID["desktop:jira@folder"]; u.Path != "/src/horizon" || u.Mode != modeInline {
		t.Errorf("jira use: %+v", u)
	}
	if u := byID["office:files@session"]; u.Agent != "fake" || u.Session != "s1" {
		t.Errorf("files use: %+v (%s)", u, body)
	}
	if u := byID["desktop:corrallm@host"]; u.Kind != "provider" {
		t.Errorf("the provider in use: %+v", u)
	}

	// Stop using one: its entry goes.
	if st, body := shareReq(t, hs, http.MethodDelete, "/shares/use", shareUseReq{Kind: "mcp", ID: "desktop:jira", Scope: useFolder, Path: "/src/horizon"}); st != http.StatusOK {
		t.Fatalf("stop: %d %s", st, body)
	}
	if pr, _ := s.mcpStore.project("/src/horizon"); pr != nil {
		t.Errorf("the folder's file is still there: %+v", pr)
	}

	// Providers and offers go to dund.
	if st, body := shareReq(t, hs, http.MethodPut, "/shares/use", shareUseReq{Kind: "provider", ID: "desktop:corrallm", Scope: useHost}); st != http.StatusOK {
		t.Fatalf("use a provider: %d %s", st, body)
	}
	if st, _ := shareReq(t, hs, http.MethodPut, "/shares/use", shareUseReq{Kind: "provider", ID: "desktop:corrallm", Scope: useFolder}); st != http.StatusBadRequest {
		t.Fatalf("a provider per folder: %d", st)
	}
	if st, body := shareReq(t, hs, http.MethodPut, "/shares/offers", map[string]any{"kind": "mcp", "name": "bash", "hosts": []string{"hz"}}); st != http.StatusOK || !strings.Contains(body, "bash") {
		t.Fatalf("offer: %d %s", st, body)
	}
	if st, _ := shareReq(t, hs, http.MethodDelete, "/shares/offers/mcp/bash", nil); st != http.StatusOK {
		t.Fatalf("withdraw: %d", st)
	}
	want := []string{"PUT /share/providers/desktop/corrallm", "PUT /share/offers", "DELETE /share/offers/mcp/bash"}
	joined := strings.Join(*calls, "\n")
	for _, w := range want {
		if !strings.Contains(joined, w) {
			t.Errorf("dund was not asked %q: %s", w, joined)
		}
	}
}

// TestSharesWithoutDund: a dund that is gone while a session runs. The
// share stays in the session's config as a placeholder that says so, and
// an offer is refused. A gateway that needs dund (serve) is in setup mode
// then (setup.go) and refuses /shares itself, which this test shows last;
// the handler's own no-dund answers are for a dund that goes between the
// gate and them, and for a gateway that does not require dund.
func TestSharesWithoutDund(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	home := t.TempDir()
	s.mcpStore.dunHome = func() string { return home }
	if st, body := shareReq(t, hs, http.MethodPut, "/shares/use", shareUseReq{Kind: "mcp", ID: "desktop:github", Scope: useHost}); st != http.StatusOK {
		t.Fatalf("use: %d %s", st, body)
	}
	st, body := shareReq(t, hs, http.MethodGet, "/shares", nil)
	if st != http.StatusOK || !strings.Contains(body, "dund is not running") || !strings.Contains(body, "desktop:github") {
		t.Fatalf("GET /shares with no dund: %d %s", st, body)
	}
	gl, _ := s.mcpStore.global()
	for _, r := range s.mcpStore.hosted(resolveServers(gl, nil, nil)) {
		if r.ID == "desktop:github" && !strings.Contains(r.URL, "dund-is-not-running") {
			t.Errorf("with no listener: %+v", r)
		}
	}
	if st, _ := shareReq(t, hs, http.MethodPut, "/shares/offers", map[string]any{}); st != http.StatusServiceUnavailable {
		t.Fatalf("an offer with no dund: %d", st)
	}
	s.msg.dund = func() string { return "" }
	s.requireDund()
	if st, body := shareReq(t, hs, http.MethodGet, "/shares", nil); st != http.StatusServiceUnavailable || !strings.Contains(body, "setup mode") {
		t.Fatalf("GET /shares in setup mode: %d %s", st, body)
	}
}

// TestSharesInASystem: GET /shares says the host is in a system; POST
// /shares/offers/check is dund's draft of the system's change; a change
// to the log tells dund (POST /share/system).
func TestSharesInASystem(t *testing.T) {
	t.Parallel()
	s, hs := mcpServer(t, nil)
	calls, _ := fakeShareDund(t, s)
	st, body := shareReq(t, hs, http.MethodGet, "/shares", nil)
	var ans sharesAnswer
	if json.Unmarshal([]byte(body), &ans) != nil || st != http.StatusOK || !ans.System {
		t.Fatalf("GET /shares: %d %s", st, body)
	}
	st, body = shareReq(t, hs, http.MethodPost, "/shares/offers/check", map[string]any{"kind": "mcp", "name": "bash", "hosts": []string{"mac"}})
	if st != http.StatusOK || !strings.Contains(body, `"subject":"mcp:hz:bash"`) {
		t.Fatalf("check: %d %s", st, body)
	}
	s.SystemChanged(t.Context())
	joined := strings.Join(*calls, "\n")
	for _, w := range []string{"POST /share/offers/check", "POST /share/system"} {
		if !strings.Contains(joined, w) {
			t.Errorf("dund was not asked %q: %s", w, joined)
		}
	}
}
