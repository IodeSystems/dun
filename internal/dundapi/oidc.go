package dundapi

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/oidclogin"
)

// Sign-in with an OpenID Connect provider (Zitadel), the way corrallm does
// it (USER 2026-10-21): dund runs the login itself, with the relying party
// it shares with dun-acp's gateway (internal/oidclogin).
//
//	GET /auth/login?return=/path | dun://auth   → the provider, with PKCE
//	GET /auth/callback?code&state               → back from it
//
// The callback exchanges the code (client id in the body — a client with no
// secret is refused Basic auth), verifies the ID token (audience = client
// id, nonce, a verified email on the allow-list), and mints a dund sign-in
// token for the owner: every allowed person sees the owner's sessions, so a
// phone sees what the TUI sees. The token goes back in the URL fragment —
// never a query, which servers and proxies log — to /web/signin for the web
// app, or to the dun:// link the app opened the login with. A browser also
// gets the session cookie (front.go); a return outside the web app (/, /tui)
// needs nothing else.

const (
	signInTTL  = 30 * 24 * time.Hour
	appScheme  = "dun://"
	loginPath  = oidclogin.LoginPath
	callbackRP = oidclogin.CallbackPath
)

// OIDC is the provider config. Empty Issuer: sign-in is off.
type OIDC struct {
	Issuer   string
	ClientID string
	// Allow is the emails that may sign in.
	Allow []string
	// Redirect overrides the callback URL; default: /auth/callback on the
	// address the browser used (X-Forwarded-Proto/-Host from a trusted proxy).
	Redirect string
}

func (o OIDC) on() bool { return o.Issuer != "" && o.ClientID != "" }

type sso struct {
	cfg   OIDC
	svc   *dund.Service
	owner string

	trust TrustFunc // proxy.go

	// session sets a browser's session cookie (Server.startSession).
	session func(w http.ResponseWriter, r *http.Request, principal, from string) error

	rp *oidclogin.RP
}

func newSSO(cfg OIDC, svc *dund.Service, owner string) *sso {
	s := &sso{cfg: cfg, svc: svc, owner: owner}
	s.rp = oidclogin.New(oidclogin.Config{Issuer: cfg.Issuer, ClientID: cfg.ClientID,
		Redirect: cfg.Redirect, RedirectFor: s.redirectFor, Admit: s.admit})
	return s
}

// admit: a verified email on the allow-list.
func (s *sso) admit(c oidclogin.Claims) error {
	if !slices.ContainsFunc(s.cfg.Allow, func(a string) bool { return strings.EqualFold(strings.TrimSpace(a), c.Email) }) {
		return fmt.Errorf("%s may not sign in to this dund", c.Email)
	}
	return nil
}

// redirectFor is the callback on the address the browser used.
func (s *sso) redirectFor(r *http.Request) string {
	proto := "http"
	if overTLS(r, s.trust) {
		proto = "https"
	}
	return proto + "://" + EffectiveHost(r, s.trust) + callbackRP
}

// safeReturn accepts where a sign-in may land: a path on this site or the
// app's own scheme (oidclogin.SafeReturn). Anything else would make dund an
// open redirect that hands out tokens.
func safeReturn(ret string) (string, bool) { return oidclogin.SafeReturn(ret, appScheme) }

func (s *sso) login(w http.ResponseWriter, r *http.Request) {
	ret, ok := safeReturn(r.URL.Query().Get("return"))
	if !ok {
		http.Error(w, "return must be a path on this site or dun://", http.StatusBadRequest)
		return
	}
	s.rp.Begin(w, r, ret)
}

func (s *sso) callback(w http.ResponseWriter, r *http.Request) {
	ret, c, err := s.rp.Finish(r)
	if err != nil {
		s.fail(w, r, ret, err.Error())
		return
	}
	tok, err := s.svc.MintSignIn(s.owner, c.Email, signInTTL)
	if err != nil {
		s.fail(w, r, ret, err.Error())
		return
	}
	if strings.HasPrefix(ret, appScheme) {
		http.Redirect(w, r, landing(ret, url.Values{"token": {tok}}), http.StatusFound)
		return
	}
	// A browser: a session cookie too (front.go), ending with this token.
	if s.session != nil {
		if err := s.session(w, r, s.owner, s.svc.TokenSource(tok)); err != nil {
			s.fail(w, r, ret, err.Error())
			return
		}
	}
	if !webReturn(ret) {
		hop(w, ret) // the chooser or the TUI: the cookie is all they need
		return
	}
	hop(w, landing(ret, url.Values{"token": {tok}}))
}

// webReturn: ret is in the web app, which keeps the token itself.
func webReturn(ret string) bool { return ret == "/web" || strings.HasPrefix(ret, "/web/") }

// fail lands back where the sign-in started, with why: in the fragment for
// the app and the web app, on the sign-in page for the rest.
func (s *sso) fail(w http.ResponseWriter, r *http.Request, ret, why string) {
	if ret == "" {
		ret = "/"
	}
	if strings.HasPrefix(ret, appScheme) || webReturn(ret) {
		http.Redirect(w, r, landing(ret, url.Values{"error": {why}}), http.StatusFound)
		return
	}
	http.Redirect(w, r, signinURL(ret, why), http.StatusFound)
}

// landing is where a sign-in returns: the app's dun:// link, or the web
// app's sign-in page (/web/signin, which keeps the token and goes on to
// ret), with the result in the fragment.
func landing(ret string, frag url.Values) string {
	if strings.HasPrefix(ret, appScheme) {
		return ret + "#" + frag.Encode()
	}
	frag.Set("return", ret)
	return "/web/signin#" + frag.Encode()
}
