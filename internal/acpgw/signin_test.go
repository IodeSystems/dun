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

	"github.com/gorilla/websocket"

	"github.com/iodesystems/dun/internal/oidclogin"
	"github.com/iodesystems/dun/internal/oidclogin/oidctest"
)

// oidcServer is a gateway with sign-in against a fake provider.
func oidcServer(t *testing.T, idp *oidctest.Provider, c OIDCConfig) (*Server, *httptest.Server) {
	t.Helper()
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	c.Issuer, c.ClientID = idp.URL, idp.ClientID
	if c.GroupsClaim == "" {
		c.GroupsClaim = "groups"
	}
	if err := s.EnableOIDC(c); err != nil {
		t.Fatal(err)
	}
	return s, hs
}

func noRedirect() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// runSignIn runs a sign-in to the gateway's callback and returns its answer.
func runSignIn(t *testing.T, hs *httptest.Server, idp *oidctest.Provider, code string) *http.Response {
	t.Helper()
	c := noRedirect()
	resp, err := c.Get(hs.URL + "/auth/login?return=" + url.QueryEscape("/desk/x"))
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatalf("login: %v %v", resp.Status, err)
	}
	state := idp.Approve(t, resp.Header.Get("Location"), code)
	resp, err = c.Get(hs.URL + "/auth/callback?code=" + code + "&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}

func sessionCookie(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == SessionCookie {
			return c
		}
	}
	return nil
}

func getWith(t *testing.T, hs *httptest.Server, path string, c *http.Cookie) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, hs.URL+path, nil)
	if c != nil {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func authInfo(t *testing.T, hs *httptest.Server, c *http.Cookie) map[string]any {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, hs.URL+"/auth/info", nil)
	if c != nil {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}

func TestSignInSession(t *testing.T) {
	t.Parallel()
	idp := oidctest.New(t, "acp-client")
	s, hs := oidcServer(t, idp, OIDCConfig{Allow: []string{"Carl@Example.com"}})

	if info := authInfo(t, hs, nil); info["oidc"] != true || info["session"] != false || info["issuer"] != idp.URL {
		t.Fatalf("auth/info before: %v", info)
	}
	resp := runSignIn(t, hs, idp, "c1")
	sc := sessionCookie(resp)
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/desk/x" || sc == nil {
		t.Fatalf("callback: %d %s %v", resp.StatusCode, resp.Header.Get("Location"), resp.Cookies())
	}
	if !sc.HttpOnly || sc.SameSite != http.SameSiteLaxMode || sc.Secure || sc.MaxAge != int(SessionTTL/time.Second) {
		t.Errorf("cookie: %+v", sc)
	}
	// Only the hash is stored.
	ents, _ := os.ReadDir(filepath.Join(s.Home, "sessions"))
	if len(ents) != 1 || strings.Contains(ents[0].Name(), sc.Value) {
		t.Fatalf("store: %v", ents)
	}
	b, _ := os.ReadFile(filepath.Join(s.Home, "sessions", ents[0].Name()))
	if strings.Contains(string(b), sc.Value) || !strings.Contains(string(b), "carl@example.com") {
		t.Errorf("stored: %s", b)
	}

	// The session opens what the token opens: /agents, /desks, the ACP socket.
	if code := getWith(t, hs, "/agents", sc); code != 200 {
		t.Errorf("/agents with the session: %d", code)
	}
	if code := getWith(t, hs, "/desks", sc); code != 200 {
		t.Errorf("/desks with the session: %d", code)
	}
	if code := getWith(t, hs, "/agents", nil); code != 401 {
		t.Errorf("/agents without: %d", code)
	}
	if code := getWith(t, hs, "/agents", &http.Cookie{Name: SessionCookie, Value: "made-up"}); code != 401 {
		t.Errorf("/agents with a made-up session: %d", code)
	}
	h := http.Header{"Cookie": {sc.String()}}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(hs.URL, "http")+"/a/fake/acp", h)
	if err != nil {
		t.Fatalf("ACP with the session: %v", err)
	}
	ws.Close()
	// The token still works.
	req, _ := http.NewRequest(http.MethodGet, hs.URL+"/agents", nil)
	req.Header.Set("Authorization", "Bearer tok")
	if r, err := http.DefaultClient.Do(req); err != nil || r.StatusCode != 200 {
		t.Errorf("token beside sign-in: %v %v", r.Status, err)
	}

	if info := authInfo(t, hs, sc); info["session"] != true || info["email"] != "carl@example.com" {
		t.Errorf("auth/info signed in: %v", info)
	}

	// Logout: the session is gone and the cookie expired.
	req, _ = http.NewRequest(http.MethodPost, hs.URL+"/auth/logout", nil)
	req.AddCookie(sc)
	lr, err := http.DefaultClient.Do(req)
	if err != nil || lr.StatusCode != http.StatusNoContent {
		t.Fatalf("logout: %v %v", lr.Status, err)
	}
	if c := sessionCookie(lr); c == nil || c.MaxAge >= 0 {
		t.Errorf("logout cookie: %v", lr.Cookies())
	}
	if code := getWith(t, hs, "/agents", sc); code != 401 {
		t.Errorf("after logout: %d", code)
	}
	// From another site, logout is refused.
	req, _ = http.NewRequest(http.MethodPost, hs.URL+"/auth/logout", nil)
	req.Header.Set("Origin", "https://evil.example")
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site logout: %d", r.StatusCode)
	}
}

func TestSignInExpiry(t *testing.T) {
	t.Parallel()
	idp := oidctest.New(t, "acp-client")
	s, hs := oidcServer(t, idp, OIDCConfig{Allow: []string{"carl@example.com"}})
	sc := sessionCookie(runSignIn(t, hs, idp, "c1"))
	if sc == nil {
		t.Fatal("no session")
	}
	now := time.Now()
	s.oidc.now = func() time.Time { return now.Add(SessionTTL - time.Minute) }
	if code := getWith(t, hs, "/agents", sc); code != 200 {
		t.Errorf("before expiry: %d", code)
	}
	s.oidc.now = func() time.Time { return now.Add(SessionTTL + time.Minute) }
	if code := getWith(t, hs, "/agents", sc); code != 401 {
		t.Errorf("after expiry: %d", code)
	}
	if ents, _ := os.ReadDir(filepath.Join(s.Home, "sessions")); len(ents) != 0 {
		t.Errorf("expired session kept: %v", ents)
	}
}

func TestSignInGates(t *testing.T) {
	t.Parallel()
	idp := oidctest.New(t, "acp-client")
	_, hs := oidcServer(t, idp, OIDCConfig{Allow: []string{"carl@example.com"},
		AllowGroups: []string{"desk-users"}, AllowDomains: []string{"@iodesystems.com"}})
	for i, tc := range []struct {
		name   string
		email  string
		claims map[string]any
		in     bool
	}{
		{"listed email", "carl@example.com", nil, true},
		{"stranger", "stranger@example.com", nil, false},
		{"allowed group", "ann@example.com", map[string]any{"groups": []any{"x", "desk-users"}}, true},
		{"other groups", "ann@example.com", map[string]any{"groups": []any{"x"}}, false},
		{"group as a role object", "ann@example.com", map[string]any{"groups": map[string]any{"desk-users": map[string]any{"1": "org"}}}, true},
		{"allowed domain", "bob@IodeSystems.com", nil, true},
		{"domain lookalike", "bob@eviliodesystems.com", nil, false},
		{"subdomain", "bob@mail.iodesystems.com", nil, false},
	} {
		idp.Set(func(p *oidctest.Provider) { p.Email, p.Claims = tc.email, tc.claims })
		resp := runSignIn(t, hs, idp, "c"+strconv.Itoa(i))
		got := resp.StatusCode == http.StatusFound && sessionCookie(resp) != nil
		if got != tc.in {
			t.Errorf("%s: admitted=%v (%d)", tc.name, got, resp.StatusCode)
		}
		if !tc.in && resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: refusal status %d", tc.name, resp.StatusCode)
		}
	}
}

func TestSignInRefusals(t *testing.T) {
	t.Parallel()
	idp := oidctest.New(t, "acp-client")
	_, hs := oidcServer(t, idp, OIDCConfig{Allow: []string{"carl@example.com"}})
	for i, tc := range []struct {
		name string
		set  func(p *oidctest.Provider)
	}{
		{"unverified email", func(p *oidctest.Provider) { p.Verified = false }},
		{"wrong audience", func(p *oidctest.Provider) { p.Audience = "another-app" }},
		{"bad nonce", func(p *oidctest.Provider) { p.Nonce = "not-the-one" }},
		{"email not allowed", func(p *oidctest.Provider) { p.Email = "stranger@example.com" }},
	} {
		idp.Set(func(p *oidctest.Provider) {
			p.Email, p.Verified, p.Audience, p.Nonce = "carl@example.com", true, "", ""
			tc.set(p)
		})
		if resp := runSignIn(t, hs, idp, "c"+strconv.Itoa(i)); resp.StatusCode != http.StatusForbidden || sessionCookie(resp) != nil {
			t.Errorf("%s: %d %v", tc.name, resp.StatusCode, resp.Cookies())
		}
	}

	// A replayed state.
	idp.Set(func(p *oidctest.Provider) {
		p.Email, p.Verified, p.Audience, p.Nonce = "carl@example.com", true, "", ""
	})
	c := noRedirect()
	resp, _ := c.Get(hs.URL + "/auth/login")
	state := idp.Approve(t, resp.Header.Get("Location"), "r1")
	cb := hs.URL + "/auth/callback?code=r1&state=" + url.QueryEscape(state)
	if r, _ := c.Get(cb); r.StatusCode != http.StatusFound || sessionCookie(r) == nil {
		t.Fatalf("first use: %d", r.StatusCode)
	}
	if r, _ := c.Get(cb); r.StatusCode != http.StatusForbidden || sessionCookie(r) != nil {
		t.Errorf("replayed state: %d", r.StatusCode)
	}

	// Not an open redirect.
	for _, bad := range []string{"https://evil.example/", "//evil.example/x", "dun://auth"} {
		if r, _ := c.Get(hs.URL + "/auth/login?return=" + url.QueryEscape(bad)); r.StatusCode != http.StatusBadRequest {
			t.Errorf("return %q: %d", bad, r.StatusCode)
		}
	}
}

func TestSignInOff(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	if info := authInfo(t, hs, nil); info["oidc"] != false {
		t.Errorf("auth/info: %v", info)
	}
	if code := getWith(t, hs, "/auth/login", nil); code != 404 {
		t.Errorf("/auth/login with sign-in off: %d", code)
	}
}

func TestOIDCConfigCheck(t *testing.T) {
	t.Parallel()
	allow := []string{"carl@example.com"}
	for _, tc := range []struct {
		name string
		c    OIDCConfig
		ok   bool
	}{
		{"off", OIDCConfig{GroupsClaim: "groups"}, true},
		{"whole", OIDCConfig{Issuer: "https://id", ClientID: "c", Allow: allow, GroupsClaim: "groups"}, true},
		{"domain only", OIDCConfig{Issuer: "https://id", ClientID: "c", AllowDomains: []string{"example.com"}}, true},
		{"no allow rule", OIDCConfig{Issuer: "https://id", ClientID: "c", GroupsClaim: "groups"}, false},
		{"issuer only", OIDCConfig{Issuer: "https://id", Allow: allow}, false},
		{"client only", OIDCConfig{ClientID: "c", Allow: allow}, false},
		{"allow only", OIDCConfig{Allow: allow}, false},
		{"groups with no claim", OIDCConfig{Issuer: "https://id", ClientID: "c", AllowGroups: []string{"g"}}, false},
	} {
		if err := tc.c.Check(); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
		s := NewServer(Config{}, "tok", nil)
		s.Home = t.TempDir()
		if err := s.EnableOIDC(tc.c); (err == nil) != tc.ok {
			t.Errorf("%s: EnableOIDC: %v", tc.name, err)
		}
	}
	s := NewServer(Config{}, "tok", nil)
	if err := s.EnableOIDC(OIDCConfig{Issuer: "https://id", ClientID: "c", Allow: allow}); err == nil {
		t.Error("sign-in with no home for its sessions")
	}
}

func TestPreflightOIDC(t *testing.T) {
	t.Parallel()
	idp := oidctest.New(t, "acp-client")
	idp.Set(func(p *oidctest.Provider) { p.Registered = []string{"http://127.0.0.1:7477" + oidclogin.CallbackPath} })
	s, _ := oidcServer(t, idp, OIDCConfig{Allow: []string{"carl@example.com"}})
	if err := s.PreflightOIDC(context.Background(), "http://127.0.0.1:7477/auth/callback"); err != nil {
		t.Errorf("registered: %v", err)
	}
	if err := s.PreflightOIDC(context.Background(), "http://127.0.0.1:7491/auth/callback"); err == nil ||
		!strings.Contains(err.Error(), "not registered") {
		t.Errorf("unregistered: %v", err)
	}
}
