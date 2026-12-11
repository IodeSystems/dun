// Package oidclogin is a relying party for sign-in with an OpenID Connect
// provider (Zitadel), shared by dund (internal/dundapi) and dun-acp's
// gateway (internal/acpgw). It is the shape that suits a server with no
// safe place for a secret:
//
//   - a public client with PKCE (S256) and no secret: the client id goes in
//     the token request's body, as a client with no secret is refused Basic
//     auth;
//   - a state and a nonce per sign-in, the state good once and for ten
//     minutes;
//   - the ID token verified: signature, issuer, audience (the client id),
//     expiry, the nonce, and a verified email;
//   - who may sign in decided by the caller (Config.Admit).
//
// What a sign-in grants (a dund token, a gateway session) is the caller's.
package oidclogin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	// LoginPath and CallbackPath are where a server mounts Begin and
	// Finish; the callback is what the provider's app registers.
	LoginPath    = "/auth/login"
	CallbackPath = "/auth/callback"

	stateTTL = 10 * time.Minute
	// DiscoverTimeout bounds finding the provider (its discovery document).
	DiscoverTimeout = 10 * time.Second
)

// Config is the provider and the decision.
type Config struct {
	Issuer   string
	ClientID string
	// Redirect overrides the callback URL; "" asks RedirectFor.
	Redirect string
	// RedirectFor is the callback on the address the browser used; nil:
	// http(s)://<Host>/auth/callback, https when the request came over TLS.
	RedirectFor func(*http.Request) string
	// GroupsClaim names the ID token's claim that holds the person's
	// groups (a list of strings, or an object whose keys are the groups, as
	// Zitadel's role claims are); "" reads none.
	GroupsClaim string
	// Admit decides whether a person with a verified email may sign in; an
	// error says why not. nil admits nobody.
	Admit func(Claims) error
}

// Claims is who signed in, from a verified ID token.
type Claims struct {
	Subject string
	// Email is lower-cased and verified.
	Email  string
	Groups []string
}

type pending struct {
	verifier, nonce, ret, redirect string
	expires                        time.Time
}

// RP is one provider's relying party. Its zero value is not usable: New.
type RP struct {
	cfg Config

	mu       sync.Mutex
	provider *oidc.Provider
	states   map[string]pending
}

// New makes a relying party for cfg. It does not reach the provider until
// the first sign-in (or Preflight).
func New(cfg Config) *RP {
	return &RP{cfg: cfg, states: map[string]pending{}}
}

// Issuer is the configured issuer.
func (p *RP) Issuer() string { return p.cfg.Issuer }

// Discover finds the provider, once, tolerating a trailing slash on the
// issuer (go-oidc matches it byte for byte; corrallm lost an afternoon to
// it). A failure is not kept: the next sign-in tries again.
func (p *RP) Discover(ctx context.Context) (*oidc.Provider, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.provider != nil {
		return p.provider, nil
	}
	ctx, cancel := context.WithTimeout(ctx, DiscoverTimeout)
	defer cancel()
	pr, err := oidc.NewProvider(ctx, p.cfg.Issuer)
	if err != nil {
		alt := strings.TrimSuffix(p.cfg.Issuer, "/")
		if alt == p.cfg.Issuer {
			alt += "/"
		}
		if p2, err2 := oidc.NewProvider(ctx, alt); err2 == nil {
			pr, err = p2, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("identity provider %s: %w", p.cfg.Issuer, err)
	}
	p.provider = pr
	return pr, nil
}

func (p *RP) oauth(pr *oidc.Provider, redirect string) *oauth2.Config {
	ep := pr.Endpoint()
	ep.AuthStyle = oauth2.AuthStyleInParams // no secret: client_id in the body
	return &oauth2.Config{ClientID: p.cfg.ClientID, Endpoint: ep, RedirectURL: redirect,
		Scopes: []string{oidc.ScopeOpenID, "email", "profile"}}
}

// RedirectURL is the callback for a sign-in started by r.
func (p *RP) RedirectURL(r *http.Request) string {
	if p.cfg.Redirect != "" {
		return p.cfg.Redirect
	}
	if p.cfg.RedirectFor != nil {
		return p.cfg.RedirectFor(r)
	}
	proto := "http"
	if r.TLS != nil {
		proto = "https"
	}
	return proto + "://" + r.Host + CallbackPath
}

// RandomString is 32 random bytes, base64url.
func RandomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Begin sends the browser to the provider for a sign-in that will come
// back to the callback and then, the caller decides, to ret. The caller
// checks ret: an open redirect is its to refuse.
func (p *RP) Begin(w http.ResponseWriter, r *http.Request, ret string) {
	pr, err := p.Discover(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	st := pending{verifier: oauth2.GenerateVerifier(), nonce: RandomString(), ret: ret,
		redirect: p.RedirectURL(r), expires: time.Now().Add(stateTTL)}
	state := RandomString()
	p.mu.Lock()
	for k, v := range p.states {
		if time.Now().After(v.expires) {
			delete(p.states, k)
		}
	}
	p.states[state] = st
	p.mu.Unlock()
	http.Redirect(w, r, p.oauth(pr, st.redirect).AuthCodeURL(state, oidc.Nonce(st.nonce),
		oauth2.S256ChallengeOption(st.verifier)), http.StatusFound)
}

// Finish ends a sign-in at the callback: the state is used up, the code
// exchanged, the ID token verified, and Admit asked. It returns the ret
// the sign-in began with ("" when the state is unknown), and who signed
// in, or why not, in words for the person.
func (p *RP) Finish(r *http.Request) (ret string, c Claims, err error) {
	q := r.URL.Query()
	p.mu.Lock()
	st, ok := p.states[q.Get("state")]
	delete(p.states, q.Get("state")) // one use
	p.mu.Unlock()
	if !ok || time.Now().After(st.expires) {
		return st.ret, c, errors.New("the sign-in expired or was already used — start again")
	}
	if e := q.Get("error"); e != "" {
		return st.ret, c, errors.New("the identity provider said: " + e + " " + q.Get("error_description"))
	}
	c, err = p.finish(r.Context(), st, q.Get("code"))
	return st.ret, c, err
}

func (p *RP) finish(ctx context.Context, st pending, code string) (Claims, error) {
	pr, err := p.Discover(ctx)
	if err != nil {
		return Claims{}, err
	}
	tok, err := p.oauth(pr, st.redirect).Exchange(ctx, code, oauth2.VerifierOption(st.verifier))
	if err != nil {
		return Claims{}, fmt.Errorf("could not exchange the sign-in code: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return Claims{}, errors.New("the identity provider sent no ID token")
	}
	idt, err := pr.Verifier(&oidc.Config{ClientID: p.cfg.ClientID}).Verify(ctx, raw)
	if err != nil {
		return Claims{}, fmt.Errorf("the ID token did not verify: %w", err)
	}
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
	}
	if err := idt.Claims(&claims); err != nil {
		return Claims{}, err
	}
	if idt.Nonce != st.nonce {
		return Claims{}, errors.New("the ID token is not for this sign-in (nonce)")
	}
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	if email == "" || !claims.Verified {
		return Claims{}, errors.New("the account has no verified email")
	}
	c := Claims{Subject: idt.Subject, Email: email}
	if p.cfg.GroupsClaim != "" {
		var all map[string]any
		if err := idt.Claims(&all); err == nil {
			c.Groups = groups(all[p.cfg.GroupsClaim])
		}
	}
	if p.cfg.Admit == nil {
		return Claims{}, fmt.Errorf("%s may not sign in here", email)
	}
	if err := p.cfg.Admit(c); err != nil {
		return Claims{}, err
	}
	return c, nil
}

// groups reads a groups claim: a list of strings, or an object whose keys
// are the groups (Zitadel's urn:zitadel:iam:org:project:roles).
func groups(v any) []string {
	var out []string
	switch g := v.(type) {
	case []any:
		for _, e := range g {
			if s, ok := e.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case map[string]any:
		for k := range g {
			out = append(out, k)
		}
		sort.Strings(out)
	case string:
		if g != "" {
			out = append(out, g)
		}
	}
	return out
}

// Preflight asks the provider's authorize endpoint whether it knows the
// client and the callback, before anyone tries to sign in: a request
// with the client id, the callback and PKCE, its redirect not followed.
// Zitadel answers 302 (to its login page) when both are registered and
// 400 when the app or the redirect URI is missing.
func (p *RP) Preflight(ctx context.Context, redirect string) error {
	pr, err := p.Discover(ctx)
	if err != nil {
		return err
	}
	u := p.oauth(pr, redirect).AuthCodeURL(RandomString(), oidc.Nonce(RandomString()),
		oauth2.S256ChallengeOption(oauth2.GenerateVerifier()))
	ctx, cancel := context.WithTimeout(ctx, DiscoverTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if c, ok := ctx.Value(oauth2.HTTPClient).(*http.Client); ok && c != nil {
		cc := *c
		cc.CheckRedirect = hc.CheckRedirect
		hc = &cc
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("identity provider %s: the authorize endpoint: %w", p.cfg.Issuer, err)
	}
	_ = resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 400:
		return nil
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return fmt.Errorf("identity provider %s refused a sign-in for client %s with callback %s (%s): "+
			"the app is missing, or that redirect URI is not registered on it",
			p.cfg.Issuer, p.cfg.ClientID, redirect, resp.Status)
	default:
		return fmt.Errorf("identity provider %s: the authorize endpoint answered %s", p.cfg.Issuer, resp.Status)
	}
}

// SafeReturn accepts where a sign-in may land: a path on this site, or a
// URL starting with one of schemes (dund's app: "dun://"). Anything else
// would make the server an open redirect.
//
// A control byte is refused anywhere: a browser drops a tab or a newline
// from a URL, so "/\t/evil.example" becomes "//evil.example", another
// host. A path must parse with no scheme and no host.
func SafeReturn(ret string, schemes ...string) (string, bool) {
	for i := 0; i < len(ret); i++ {
		if ret[i] < 0x20 || ret[i] == 0x7f {
			return "", false
		}
	}
	if ret == "" {
		return "/", true
	}
	for _, s := range schemes {
		if strings.HasPrefix(ret, s) {
			return ret, true
		}
	}
	if strings.HasPrefix(ret, "/") && !strings.HasPrefix(ret, "//") && !strings.Contains(ret, "\\") {
		if u, err := url.Parse(ret); err != nil || u.Scheme != "" || u.Host != "" {
			return "", false
		}
		return ret, true
	}
	return "", false
}
