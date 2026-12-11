package acpgw

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/oidclogin"
)

// Sign-in with an OpenID Connect provider (Zitadel), with the relying party
// dund uses (internal/oidclogin): PKCE, no client secret, state and nonce,
// a verified email. Who may sign in: an email on the list, or one of the
// groups in the groups claim, or an email domain.
//
//	GET  /auth/info                 → {"oidc":…, "issuer":…, "session":…, "email":…}, no token needed
//	GET  /auth/login?return=/path   → the provider
//	GET  /auth/callback             → back from it: a session cookie, then return
//	POST /auth/logout (or GET)      → the session ends
//
// A session is an opaque random cookie (SessionCookie); the gateway keeps
// only its SHA-256, in <home>/sessions, for SessionTTL. It opens what the
// token opens. The token keeps working beside it.

// SessionCookie carries a signed-in person's session.
const SessionCookie = "dun_acp_session"

// SessionTTL is how long a sign-in lasts.
const SessionTTL = 7 * 24 * time.Hour

const (
	authInfoPath   = "/auth/info"
	authLogoutPath = "/auth/logout"
)

// OIDCConfig is serve's --oidc-* flags.
type OIDCConfig struct {
	Issuer   string
	ClientID string
	// Allow, AllowGroups and AllowDomains admit a person whose verified
	// email is listed, or who is in a listed group, or whose email's
	// domain is listed.
	Allow        []string
	AllowGroups  []string
	AllowDomains []string
	// GroupsClaim is the ID token's claim holding the groups.
	GroupsClaim string
	// Redirect overrides the callback; "" is /auth/callback on the address
	// the browser used.
	Redirect string
}

// On reports whether any of it is set.
func (c OIDCConfig) On() bool {
	return c.Issuer != "" || c.ClientID != "" || len(c.Allow)+len(c.AllowGroups)+len(c.AllowDomains) > 0
}

// Check refuses half a configuration: sign-in that admits nobody is a
// mistake, and one that admits everybody would be an open gateway.
func (c OIDCConfig) Check() error {
	if !c.On() {
		return nil
	}
	if c.Issuer == "" || c.ClientID == "" {
		return errors.New("sign-in needs both --oidc-issuer and --oidc-client-id")
	}
	if len(c.Allow)+len(c.AllowGroups)+len(c.AllowDomains) == 0 {
		return errors.New("sign-in needs who may sign in: --oidc-allow EMAIL, --oidc-allow-group GROUP or --oidc-allow-domain DOMAIN")
	}
	if len(c.AllowGroups) > 0 && c.GroupsClaim == "" {
		return errors.New("--oidc-allow-group needs --oidc-groups-claim")
	}
	return nil
}

// admit: the email, a group, or the email's domain is allowed.
func (c OIDCConfig) admit(cl oidclogin.Claims) error {
	for _, a := range c.Allow {
		if strings.EqualFold(strings.TrimSpace(a), cl.Email) {
			return nil
		}
	}
	for _, g := range cl.Groups {
		for _, a := range c.AllowGroups {
			if strings.TrimSpace(a) == g {
				return nil
			}
		}
	}
	if at := strings.LastIndexByte(cl.Email, '@'); at >= 0 {
		dom := cl.Email[at+1:]
		for _, a := range c.AllowDomains {
			if strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(a), "@"), dom) {
				return nil
			}
		}
	}
	return fmt.Errorf("%s may not sign in to this gateway", cl.Email)
}

type signIn struct {
	rp  *oidclogin.RP
	dir string // <home>/sessions
	now func() time.Time
}

// EnableOIDC turns on sign-in. The sessions are kept in Home, which must be
// set.
func (s *Server) EnableOIDC(c OIDCConfig) error {
	if err := c.Check(); err != nil {
		return err
	}
	if !c.On() {
		return nil
	}
	if s.Home == "" {
		return errors.New("sign-in needs a home for its sessions")
	}
	s.oidc = &signIn{dir: filepath.Join(s.Home, "sessions"), now: time.Now,
		rp: oidclogin.New(oidclogin.Config{Issuer: c.Issuer, ClientID: c.ClientID, Redirect: c.Redirect,
			GroupsClaim: c.GroupsClaim, Admit: c.admit})}
	return nil
}

// PreflightOIDC asks the provider whether it knows the client and the
// callback redirect (oidclogin.RP.Preflight).
func (s *Server) PreflightOIDC(ctx context.Context, redirect string) error {
	if s.oidc == nil {
		return nil
	}
	return s.oidc.rp.Preflight(ctx, redirect)
}

type sessionRec struct {
	Email   string    `json:"email"`
	Expires time.Time `json:"expires"`
}

func sessionFile(dir, tok string) string {
	h := sha256.Sum256([]byte(tok))
	return filepath.Join(dir, hex.EncodeToString(h[:])+".json")
}

// start makes a session for email and returns its cookie value. Expired
// sessions are swept on the way.
func (si *signIn) start(email string) (string, error) {
	if err := os.MkdirAll(si.dir, 0o700); err != nil {
		return "", err
	}
	si.sweep()
	tok := oidclogin.RandomString()
	b, _ := json.Marshal(sessionRec{Email: email, Expires: si.now().Add(SessionTTL)})
	p := sessionFile(si.dir, tok)
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return "", err
	}
	return tok, os.Rename(p+".tmp", p)
}

// session is tok's session, if it is one and has not expired.
func (si *signIn) session(tok string) (sessionRec, bool) {
	var rec sessionRec
	if tok == "" {
		return rec, false
	}
	p := sessionFile(si.dir, tok)
	b, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(b, &rec) != nil {
		return rec, false
	}
	if !si.now().Before(rec.Expires) {
		_ = os.Remove(p)
		return rec, false
	}
	return rec, true
}

func (si *signIn) end(tok string) {
	if tok != "" {
		_ = os.Remove(sessionFile(si.dir, tok))
	}
}

func (si *signIn) sweep() {
	ents, _ := os.ReadDir(si.dir)
	for _, e := range ents {
		p := filepath.Join(si.dir, e.Name())
		var rec sessionRec
		b, err := os.ReadFile(p)
		if err == nil && json.Unmarshal(b, &rec) == nil && si.now().Before(rec.Expires) {
			continue
		}
		if fi, err := e.Info(); err == nil && si.now().Sub(fi.ModTime()) < time.Minute {
			continue // a file being written
		}
		_ = os.Remove(p)
	}
}

// sessionOf is r's session, if it carries a live one.
func (s *Server) sessionOf(r *http.Request) (sessionRec, bool) {
	if s.oidc == nil {
		return sessionRec{}, false
	}
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return sessionRec{}, false
	}
	return s.oidc.session(c.Value)
}

func (s *Server) serveAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path == authInfoPath {
		s.serveAuthInfo(w, r)
		return
	}
	if s.oidc == nil {
		http.Error(w, "sign-in is off on this gateway (serve --oidc-issuer …)", http.StatusNotFound)
		return
	}
	switch r.URL.Path {
	case oidclogin.LoginPath:
		ret, ok := oidclogin.SafeReturn(r.URL.Query().Get("return"))
		if !ok {
			http.Error(w, "return must be a path on this site", http.StatusBadRequest)
			return
		}
		s.oidc.rp.Begin(w, r, ret)
	case oidclogin.CallbackPath:
		ret, c, err := s.oidc.rp.Finish(r)
		if err != nil {
			s.Logf("dun-acp: a sign-in failed: %v", err)
			signInFailed(w, err.Error())
			return
		}
		tok, err := s.oidc.start(c.Email)
		if err != nil {
			signInFailed(w, err.Error())
			return
		}
		s.Logf("dun-acp: %s signed in", c.Email)
		http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: tok, Path: "/", HttpOnly: true,
			SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil, MaxAge: int(SessionTTL / time.Second)})
		if ret == "" {
			ret = "/"
		}
		http.Redirect(w, r, ret, http.StatusFound)
	case authLogoutPath:
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
			return
		}
		if !s.originOK(r) {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
		if c, err := r.Cookie(SessionCookie); err == nil {
			s.oidc.end(c.Value)
		}
		http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", HttpOnly: true,
			SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil, MaxAge: -1})
		if r.Method == http.MethodGet {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// serveAuthInfo tells the desk whether sign-in is on, and whether this
// browser is signed in by a session; nothing secret.
func (s *Server) serveAuthInfo(w http.ResponseWriter, r *http.Request) {
	out := struct {
		OIDC    bool   `json:"oidc"`
		Issuer  string `json:"issuer,omitempty"`
		Session bool   `json:"session"`
		Email   string `json:"email,omitempty"`
	}{}
	if s.oidc != nil {
		out.OIDC, out.Issuer = true, s.oidc.rp.Issuer()
		if rec, ok := s.sessionOf(r); ok {
			out.Session, out.Email = true, rec.Email
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func signInFailed(w http.ResponseWriter, why string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>dun-acp</title>` +
		`<p>Sign-in failed: ` + html.EscapeString(why) + `</p><p><a href="/">Back to the desk</a></p>`))
}
