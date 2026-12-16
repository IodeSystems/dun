package acpgw

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// A host's window: its start, its hidden agents (kept in its home, said
// in /agents, the default refused), its MCP servers with their health,
// and the model step's checks: a key the provider refuses, a local server.
func TestHostInfo(t *testing.T) {
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, strings.TrimSpace(string(b))
	}
	host := func() hostAnswer {
		t.Helper()
		c, b := do("GET", "/host", "")
		if c != 200 {
			t.Fatalf("/host: %d %s", c, b)
		}
		var a hostAnswer
		if err := json.Unmarshal([]byte(b), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}

	a := host()
	if a.Started.IsZero() || a.Started.After(time.Now()) || len(a.Hidden) != 0 || len(a.MCP) != 0 {
		t.Fatalf("a fresh host: %+v", a)
	}
	if c, b := do("POST", "/host/hide", `{"id":"fake","hidden":true}`); c != 200 || !strings.Contains(b, `"hidden":["fake"]`) {
		t.Fatalf("hide: %d %s", c, b)
	}
	c, b := do("GET", "/agents", "")
	if c != 200 || !strings.Contains(b, `"hidden":true`) {
		t.Fatalf("/agents says it is hidden: %d %s", c, b)
	}
	if got := HiddenAgents(s.Home); !got["fake"] {
		t.Fatalf("kept in the home: %v", got)
	}
	if c, b := do("POST", "/host/hide", `{"id":"fake","hidden":false}`); c != 200 || !strings.Contains(b, `"hidden":[]`) {
		t.Fatalf("show again: %d %s", c, b)
	}
	if c, _ := do("POST", "/host/hide", `{"id":"no/such","hidden":true}`); c != http.StatusBadRequest {
		t.Fatalf("a bad id: %d", c)
	}
	if c, _ := do("GET", "/host/hide", ""); c != http.StatusMethodNotAllowed {
		t.Fatalf("GET hide: %d", c)
	}
	// The default is refused: New session would start with what it hides.
	s.dmu.Lock()
	s.det = &detection{def: "fake", stamp: s.actionStamp()}
	s.dmu.Unlock()
	if err := s.SetHidden(context.Background(), "fake", true); err != ErrHideDefault {
		t.Fatalf("hiding the default: %v", err)
	}
	s.dmu.Lock()
	s.det = nil
	s.dmu.Unlock()

	// MCP: a command not installed, one switched off, a remote one not started yet.
	cfg := `{"servers":[
		{"id":"gone","command":"no-such-mcp-server-here"},
		{"id":"quiet","command":"true","on":false},
		{"id":"remote","url":"http://127.0.0.1:1/mcp","via":"inline"},
		{"id":"desktop:github","on":true}]}`
	if err := os.WriteFile(filepath.Join(s.Home, "mcp.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ms := map[string]HostMCP{}
	for _, m := range host().MCP {
		ms[m.ID] = m
	}
	if m := ms["gone"]; m.Transport != "stdio" || m.State != "missing" || m.Error == "" || !m.On {
		t.Errorf("not installed: %+v", m)
	}
	if m := ms["quiet"]; m.State != "off" || m.On {
		t.Errorf("off: %+v", m)
	}
	if m := ms["remote"]; m.Transport != "http" || m.Via != "inline" || m.State != "" {
		t.Errorf("an inline remote one: its state is each session's: %+v", m)
	}
	if m := ms["desktop:github"]; m.Transport != "host" || m.From != "desktop" || m.State != "" {
		t.Errorf("another host's, shared: %+v", m)
	}
	if err := os.WriteFile(filepath.Join(s.Home, "mcp.json"), []byte(`{"servers":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if a := host(); a.MCPError == "" {
		t.Error("a broken mcp.json is said")
	}

	// The model step: the provider's answer to the key.
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer right" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2"}]}`))
	}))
	defer prov.Close()
	check := func(key string) ModelCheck {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"url": prov.URL + "/v1", "key": key})
		c, b := do("POST", "/host/model-check", string(body))
		if c != 200 {
			t.Fatalf("model-check: %d %s", c, b)
		}
		var mc ModelCheck
		_ = json.Unmarshal([]byte(b), &mc)
		return mc
	}
	if mc := check("wrong"); mc.OK || !mc.Refused || mc.Error == "" {
		t.Errorf("a refused key: %+v", mc)
	}
	if mc := check("right"); !mc.OK || strings.Join(mc.Models, ",") != "m1,m2" {
		t.Errorf("a key it takes: %+v", mc)
	}
	if c, b := do("POST", "/host/model-check", `{"url":"ftp://x"}`); c != 200 || !strings.Contains(b, "http(s)") {
		t.Errorf("not http: %d %s", c, b)
	}

	// A local server, found on its port; one that wants a key, or nothing there, is not.
	open := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"qwen"}]}`))
	}))
	defer open.Close()
	portOf := func(u string) int {
		pu, _ := url.Parse(u)
		n, _ := strconv.Atoi(pu.Port())
		return n
	}
	got := localModels(context.Background(), []struct {
		Port int
		Name string
	}{{portOf(open.URL), "Open"}, {portOf(prov.URL), "Keyed"}, {1, "Nothing"}})
	if len(got) != 1 || got[0].Name != "Open" || got[0].Models[0] != "qwen" || !strings.HasSuffix(got[0].URL, "/v1") {
		t.Errorf("local servers: %+v", got)
	}
}

// Upgrade waits for the turn in flight: it starts dun-acp's update only
// once no session has a turn running, so the restart cuts none.
func TestHostUpgradeWaitsForTurns(t *testing.T) {
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	old := upgradeTick
	upgradeTick = 5 * time.Millisecond
	t.Cleanup(func() { upgradeTick = old })
	post := func() (int, string) {
		req, _ := http.NewRequest("POST", hs.URL+"/host/upgrade", nil)
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, string(b)
	}
	if c, _ := post(); c != http.StatusConflict {
		t.Fatalf("no update timer: %d", c)
	}
	ran := make(chan struct{}, 4)
	s.EnableUpdates(&Updates{RunSelf: func() error { ran <- struct{}{}; return nil }})
	a := s.agent("fake")
	ss := &session{id: "busy", prompting: true}
	a.mu.Lock()
	a.sessions["busy"] = ss
	a.mu.Unlock()
	c, b := post()
	if c != 200 || !strings.Contains(b, `"state":"waiting"`) || !strings.Contains(b, `"turns":1`) {
		t.Fatalf("waits: %d %s", c, b)
	}
	testwait.Never(t, "the upgrade starts while a turn runs", 100*time.Millisecond, func() bool { return len(ran) > 0 })
	a.mu.Lock()
	ss.prompting = false
	a.mu.Unlock()
	testwait.Recv(t, "the upgrade, once the turn ended", 5*time.Second, ran)
	testwait.Until(t, "it says it started", 5*time.Second, func() bool { return s.hostAnswer().Upgrade.State == "started" })
}
