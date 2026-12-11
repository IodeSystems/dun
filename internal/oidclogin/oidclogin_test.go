package oidclogin_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/oidclogin"
	"github.com/iodesystems/dun/internal/oidclogin/oidctest"
)

type result struct {
	Ret    string   `json:"ret"`
	Email  string   `json:"email"`
	Groups []string `json:"groups"`
	Err    string   `json:"err"`
}

// rpServer mounts an RP: /auth/login begins, /auth/callback answers with
// what Finish said, as JSON.
func rpServer(t *testing.T, cfg oidclogin.Config) *httptest.Server {
	t.Helper()
	rp := oidclogin.New(cfg)
	mux := http.NewServeMux()
	mux.HandleFunc(oidclogin.LoginPath, func(w http.ResponseWriter, r *http.Request) {
		rp.Begin(w, r, r.URL.Query().Get("return"))
	})
	mux.HandleFunc(oidclogin.CallbackPath, func(w http.ResponseWriter, r *http.Request) {
		ret, c, err := rp.Finish(r)
		out := result{Ret: ret, Email: c.Email, Groups: c.Groups}
		if err != nil {
			out.Err = err.Error()
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func noRedirect() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// begin starts a sign-in and has the provider approve it with code.
func begin(t *testing.T, srv *httptest.Server, idp *oidctest.Provider, code string) string {
	t.Helper()
	resp, err := noRedirect().Get(srv.URL + oidclogin.LoginPath + "?return=/x")
	if err != nil || resp.StatusCode != http.StatusFound {
		t.Fatalf("login: %v %v", resp.Status, err)
	}
	return idp.Approve(t, resp.Header.Get("Location"), code)
}

func callback(t *testing.T, srv *httptest.Server, code, state string) result {
	t.Helper()
	resp, err := noRedirect().Get(srv.URL + oidclogin.CallbackPath + "?code=" + code + "&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var r result
	b, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return r
}

func signIn(t *testing.T, srv *httptest.Server, idp *oidctest.Provider, code string) result {
	t.Helper()
	return callback(t, srv, code, begin(t, srv, idp, code))
}

func admitAll(oidclogin.Claims) error { return nil }

func TestBeginCarriesPKCEStateNonce(t *testing.T) {
	idp := oidctest.New(t, "client")
	srv := rpServer(t, oidclogin.Config{Issuer: idp.URL, ClientID: "client", Admit: admitAll})
	resp, err := noRedirect().Get(srv.URL + oidclogin.LoginPath + "?return=/x")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(resp.Header.Get("Location"))
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) < 43 || q.Get("state") == "" ||
		q.Get("nonce") == "" || q.Get("client_id") != "client" || q.Get("redirect_uri") != srv.URL+oidclogin.CallbackPath ||
		!strings.Contains(q.Get("scope"), "openid") || !strings.Contains(q.Get("scope"), "email") {
		t.Fatalf("authorize URL: %s", u)
	}
	// Two sign-ins: different state, nonce and challenge.
	resp2, _ := noRedirect().Get(srv.URL + oidclogin.LoginPath)
	u2, _ := url.Parse(resp2.Header.Get("Location"))
	for _, k := range []string{"state", "nonce", "code_challenge"} {
		if u2.Query().Get(k) == q.Get(k) {
			t.Errorf("%s repeated", k)
		}
	}
}

func TestFinish(t *testing.T) {
	idp := oidctest.New(t, "client")
	var admitted []oidclogin.Claims
	srv := rpServer(t, oidclogin.Config{Issuer: idp.URL + "/", ClientID: "client", GroupsClaim: "groups",
		Admit: func(c oidclogin.Claims) error {
			admitted = append(admitted, c)
			if c.Email == "stranger@example.com" {
				return errors.New("not you")
			}
			return nil
		}})

	idp.Set(func(p *oidctest.Provider) {
		p.Email = "Carl@Example.com"
		p.Claims = map[string]any{"groups": []any{"ops", "dev"}}
	})
	if r := signIn(t, srv, idp, "c1"); r.Err != "" || r.Email != "carl@example.com" || r.Ret != "/x" || !reflect.DeepEqual(r.Groups, []string{"ops", "dev"}) {
		t.Fatalf("sign-in: %+v", r)
	}
	// Zitadel's role claim: an object whose keys are the roles.
	idp.Set(func(p *oidctest.Provider) {
		p.Claims = map[string]any{"groups": map[string]any{"b": map[string]any{}, "a": map[string]any{}}}
	})
	if r := signIn(t, srv, idp, "c2"); !reflect.DeepEqual(r.Groups, []string{"a", "b"}) {
		t.Fatalf("role-object groups: %+v", r)
	}

	refused := func(name, code, want string, set func(p *oidctest.Provider)) {
		t.Helper()
		idp.Set(func(p *oidctest.Provider) {
			p.Email, p.Verified, p.Audience, p.Nonce, p.Claims = "carl@example.com", true, "", "", nil
			set(p)
		})
		n := len(admitted)
		r := signIn(t, srv, idp, code)
		if !strings.Contains(r.Err, want) || r.Email != "" {
			t.Errorf("%s: %+v, want %q", name, r, want)
		}
		if want != "not you" && len(admitted) != n {
			t.Errorf("%s: Admit was asked", name)
		}
	}
	refused("unverified", "c3", "verified email", func(p *oidctest.Provider) { p.Verified = false })
	refused("no email", "c4", "verified email", func(p *oidctest.Provider) { p.Email = "" })
	refused("wrong audience", "c5", "did not verify", func(p *oidctest.Provider) { p.Audience = "another-app" })
	refused("bad nonce", "c6", "nonce", func(p *oidctest.Provider) { p.Nonce = "not-the-one" })
	refused("not admitted", "c7", "not you", func(p *oidctest.Provider) { p.Email = "stranger@example.com" })

	// A state is good once.
	idp.Set(func(p *oidctest.Provider) {
		p.Email, p.Verified, p.Audience, p.Nonce = "carl@example.com", true, "", ""
	})
	state := begin(t, srv, idp, "c8")
	if r := callback(t, srv, "c8", state); r.Err != "" {
		t.Fatalf("first use: %+v", r)
	}
	if r := callback(t, srv, "c8", state); !strings.Contains(r.Err, "already used") {
		t.Errorf("replayed state: %+v", r)
	}
	if r := callback(t, srv, "c9", "made-up"); !strings.Contains(r.Err, "already used") || r.Ret != "" {
		t.Errorf("unknown state: %+v", r)
	}
	// The provider's own refusal.
	state = begin(t, srv, idp, "c10")
	resp, _ := noRedirect().Get(srv.URL + oidclogin.CallbackPath + "?error=access_denied&state=" + url.QueryEscape(state))
	var r result
	_ = json.NewDecoder(resp.Body).Decode(&r)
	resp.Body.Close()
	if !strings.Contains(r.Err, "access_denied") || r.Ret != "/x" {
		t.Errorf("provider error: %+v", r)
	}
}

func TestNoAdmitAdmitsNobody(t *testing.T) {
	idp := oidctest.New(t, "client")
	srv := rpServer(t, oidclogin.Config{Issuer: idp.URL, ClientID: "client"})
	if r := signIn(t, srv, idp, "c1"); !strings.Contains(r.Err, "may not sign in") {
		t.Fatalf("%+v", r)
	}
}

func TestPreflight(t *testing.T) {
	idp := oidctest.New(t, "client")
	idp.Set(func(p *oidctest.Provider) { p.Registered = []string{"http://127.0.0.1:7477/auth/callback"} })
	ctx := context.Background()
	rp := oidclogin.New(oidclogin.Config{Issuer: idp.URL, ClientID: "client"})
	if err := rp.Preflight(ctx, "http://127.0.0.1:7477/auth/callback"); err != nil {
		t.Errorf("registered callback (302): %v", err)
	}
	err := rp.Preflight(ctx, "http://127.0.0.1:9999/auth/callback")
	if err == nil || !strings.Contains(err.Error(), "redirect URI is not registered") || !strings.Contains(err.Error(), "400") {
		t.Errorf("unregistered callback (400): %v", err)
	}
	other := oidclogin.New(oidclogin.Config{Issuer: idp.URL, ClientID: "no-such-app"})
	if err := other.Preflight(ctx, "http://127.0.0.1:7477/auth/callback"); err == nil {
		t.Error("unknown client passed")
	}
	down := oidclogin.New(oidclogin.Config{Issuer: "http://127.0.0.1:1", ClientID: "client"})
	if err := down.Preflight(ctx, "http://127.0.0.1:7477/auth/callback"); err == nil {
		t.Error("an unreachable provider passed")
	}
}

func TestSafeReturn(t *testing.T) {
	for in, want := range map[string]string{"": "/", "/": "/", "/a?b=1": "/a?b=1", "dun://auth": "dun://auth"} {
		if got, ok := oidclogin.SafeReturn(in, "dun://"); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, bad := range []string{"https://evil.example/", "//evil.example", "/\t/evil.example", "/\\evil", "javascript:alert(1)", "x"} {
		if _, ok := oidclogin.SafeReturn(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, ok := oidclogin.SafeReturn("dun://auth"); ok {
		t.Error("a scheme not asked for was accepted")
	}
}
