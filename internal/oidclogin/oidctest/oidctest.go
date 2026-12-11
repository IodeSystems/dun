// Package oidctest is a fake OpenID provider for tests of oidclogin's
// users: discovery, keys, an authorize endpoint that knows its registered
// callbacks, and a token endpoint that, like Zitadel for a client with no
// secret, refuses Basic auth and checks PKCE. ID tokens are signed with a
// test RSA key.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// Provider is the fake. Set its fields before the step that reads them.
type Provider struct {
	URL      string // the issuer
	ClientID string

	mu sync.Mutex
	// Email, Verified and Claims (extra claims, e.g. groups) go in the
	// next ID token.
	Email    string
	Verified bool
	Claims   map[string]any
	// Audience overrides the ID token's audience (default: ClientID);
	// Nonce overrides its nonce (default: the sign-in's).
	Audience string
	Nonce    string
	// Registered is the callbacks the app has; nil accepts any.
	Registered []string

	srv   *httptest.Server
	key   *rsa.PrivateKey
	codes map[string]grant // code → what the sign-in asked for
}

type grant struct{ nonce, challenge, redirect string }

// New starts a provider for clientID, closed when t ends.
func New(t testing.TB, clientID string) *Provider {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{ClientID: clientID, Email: "carl@example.com", Verified: true, key: k, codes: map[string]grant{}}
	mux := http.NewServeMux()
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	p.URL = p.srv.URL
	iss := p.URL
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": iss, "authorization_endpoint": iss + "/authorize",
			"token_endpoint": iss + "/token", "jwks_uri": iss + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
			"token_endpoint_auth_methods_supported": []string{"none"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &p.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != p.ClientID || !p.registered(q.Get("redirect_uri")) {
			http.Error(w, "invalid_request", http.StatusBadRequest)
			return
		}
		http.Redirect(w, r, "/ui/login", http.StatusFound)
	})
	mux.HandleFunc("/token", p.token)
	return p
}

func (p *Provider) registered(redirect string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Registered == nil || slices.Contains(p.Registered, redirect)
}

// Set changes the fake's fields under its lock.
func (p *Provider) Set(f func(p *Provider)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(p)
}

// Approve plays the provider's login page for authURL: it checks the
// request carries the client, PKCE (S256), a state and a nonce, grants
// code, and returns the state to come back with.
func (p *Provider) Approve(t testing.TB, authURL, code string) string {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil || !strings.HasPrefix(authURL, p.URL+"/authorize") {
		t.Fatalf("not sent to the provider: %s", authURL)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("client_id") != p.ClientID ||
		q.Get("state") == "" || q.Get("nonce") == "" || q.Get("response_type") != "code" {
		t.Fatalf("authorize request without PKCE, client, state or nonce: %s", authURL)
	}
	p.mu.Lock()
	p.codes[code] = grant{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri")}
	p.mu.Unlock()
	return q.Get("state")
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if _, _, basic := r.BasicAuth(); basic {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		return
	}
	_ = r.ParseForm()
	p.mu.Lock()
	defer p.mu.Unlock()
	g, ok := p.codes[r.Form.Get("code")]
	delete(p.codes, r.Form.Get("code"))
	sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
	if !ok || r.Form.Get("client_id") != p.ClientID || r.Form.Get("redirect_uri") != g.redirect ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		return
	}
	aud, nonce := p.ClientID, g.nonce
	if p.Audience != "" {
		aud = p.Audience
	}
	if p.Nonce != "" {
		nonce = p.Nonce
	}
	claims := map[string]any{"iss": p.URL, "aud": aud, "sub": "u1",
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "nonce": nonce,
		"email": p.Email, "email_verified": p.Verified}
	for k, v := range p.Claims {
		claims[k] = v
	}
	sig, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	idt, _ := jwt.Signed(sig).Claims(claims).Serialize()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "opaque", "token_type": "Bearer", "id_token": idt, "expires_in": 3600})
}
