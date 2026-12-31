package acpgw

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/oidclogin"
	"github.com/iodesystems/dun/internal/oidclogin/oidctest"
)

func TestCheckOIDCOffline(t *testing.T) {
	t.Parallel()
	allow := []string{"carl@example.com"}
	ok := OIDCConfig{Issuer: "https://id.example.com", ClientID: "c1", Allow: allow}
	for _, tc := range []struct {
		name, addr string
		c          OIDCConfig
		bad        string // "" passes; else in the error
		noted      string // in the notes
	}{
		{"off", "127.0.0.1:7477", OIDCConfig{}, "", "sign-in: off"},
		{"good", "127.0.0.1:7477", ok, "", "callback: http://127.0.0.1:7477/auth/callback"},
		{"half", "127.0.0.1:7477", OIDCConfig{Issuer: "https://id"}, "both --oidc-issuer and --oidc-client-id", ""},
		{"relative issuer", "127.0.0.1:7477", OIDCConfig{Issuer: "id.example.com", ClientID: "c1", Allow: allow}, "not an absolute http(s) URL", ""},
		{"http issuer", "127.0.0.1:7477", OIDCConfig{Issuer: "http://id.example.com", ClientID: "c1", Allow: allow}, "an issuer is https", ""},
		{"spaced client", "127.0.0.1:7477", OIDCConfig{Issuer: "https://id.example.com", ClientID: "c 1", Allow: allow}, "has spaces", ""},
		{"relative callback", "127.0.0.1:7477", withRedirect(ok, "/auth/callback"), "not an absolute", ""},
		{"wrong path", "127.0.0.1:7477", withRedirect(ok, "http://127.0.0.1:7477/cb"), "path must end in it", ""},
		{"wrong port", "127.0.0.1:7477", withRedirect(ok, "http://localhost:7491/auth/callback"), "listens on 127.0.0.1:7477", ""},
		{"behind a proxy", "127.0.0.1:7477", withRedirect(ok, "https://dun.example.com/auth/callback"), "", "something in front of it"},
		{"every address", ":7477", ok, "", "every such address must be registered"},
	} {
		notes, err := CheckOIDC(context.Background(), tc.c, tc.addr, false)
		if (err == nil) != (tc.bad == "") || (err != nil && !strings.Contains(err.Error(), tc.bad)) {
			t.Errorf("%s: err %v, want %q", tc.name, err, tc.bad)
		}
		if tc.noted != "" && !strings.Contains(strings.Join(notes, "\n"), tc.noted) {
			t.Errorf("%s: notes %q, want %q", tc.name, notes, tc.noted)
		}
		if tc.c.On() && err == nil && !strings.Contains(strings.Join(notes, "\n"), "not known from here") {
			t.Errorf("%s: notes do not say what --check cannot know: %q", tc.name, notes)
		}
	}
}

func withRedirect(c OIDCConfig, r string) OIDCConfig { c.Redirect = r; return c }

func TestCheckOIDCOnline(t *testing.T) {
	t.Parallel()
	idp := oidctest.New(t, "acp-client")
	cb := "http://127.0.0.1:7477" + oidclogin.CallbackPath
	idp.Set(func(p *oidctest.Provider) { p.Registered = []string{cb} })
	c := OIDCConfig{Issuer: idp.URL, ClientID: "acp-client", Allow: []string{"carl@example.com"}}
	notes, err := CheckOIDC(context.Background(), c, "127.0.0.1:7477", true)
	if err != nil {
		t.Fatalf("registered: %v", err)
	}
	if j := strings.Join(notes, "\n"); !strings.Contains(j, "authorize: the provider took client acp-client") ||
		!strings.Contains(j, "/auth/login") {
		t.Errorf("notes: %q", notes)
	}
	// An unregistered callback, and a wrong client id, fail at --check
	// now, not at the callback.
	if _, err := CheckOIDC(context.Background(), c, "127.0.0.1:7491", true); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Errorf("unregistered callback: %v", err)
	}
	c.ClientID = "other"
	if _, err := CheckOIDC(context.Background(), c, "127.0.0.1:7477", true); err == nil || !strings.Contains(err.Error(), "client other") {
		t.Errorf("wrong client: %v", err)
	}
}

func TestCheckOIDCDiscovery(t *testing.T) {
	t.Parallel()
	var doc map[string]any
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(doc)
	})
	base := func() map[string]any {
		return map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/authorize",
			"token_endpoint": srv.URL + "/token", "jwks_uri": srv.URL + "/keys"}
	}
	c := OIDCConfig{Issuer: srv.URL, ClientID: "c1", Allow: []string{"carl@example.com"}}
	for _, tc := range []struct {
		name string
		edit func(map[string]any)
		bad  string
	}{
		{"no PKCE", func(d map[string]any) { d["code_challenge_methods_supported"] = []string{"plain"} }, "PKCE S256"},
		{"no code flow", func(d map[string]any) { d["response_types_supported"] = []string{"id_token"} }, "code flow"},
		{"no token endpoint", func(d map[string]any) { delete(d, "token_endpoint") }, "no token_endpoint"},
		{"another issuer", func(d map[string]any) { d["issuer"] = "https://elsewhere.example.com" }, "discovery document"},
	} {
		doc = base()
		tc.edit(doc)
		if _, err := CheckOIDC(context.Background(), c, "127.0.0.1:7477", true); err == nil || !strings.Contains(err.Error(), tc.bad) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.bad)
		}
	}
	// Nothing listening: the fetch fails, said as the discovery document.
	srv.Close()
	if _, err := CheckOIDC(context.Background(), c, "127.0.0.1:7477", true); err == nil || !strings.Contains(err.Error(), "discovery document") {
		t.Errorf("provider down: %v", err)
	}
}

func TestCallbackFor(t *testing.T) {
	t.Parallel()
	for addr, want := range map[string]string{
		"127.0.0.1:7477": "http://127.0.0.1:7477/auth/callback",
		":7477":          "http://localhost:7477/auth/callback",
		"0.0.0.0:7477":   "http://localhost:7477/auth/callback",
	} {
		if got := CallbackFor(addr); got != want {
			t.Errorf("CallbackFor(%q) = %q, want %q", addr, got, want)
		}
	}
}
