// Package sysorigin is the browser side of "one origin per system"
// (docs/relay.md "One origin per system"): every system is served on its
// own origin, `<label>.localhost:<port>` on one machine and
// `<label>.<app host>` on a hosted or self-hosted app, where the label is
// the system's relay id (acpsys.RelaySystemID: 32 hex, a hash of the
// system's random id, naming nothing). A request whose Host or Origin
// carries another system's label is refused, so one system's page can
// never reach another's gateway, host or mailbox.
//
// Pure: no state, no files.
package sysorigin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// LabelLen is a label's length: 16 bytes in hex.
const LabelLen = 32

// Label is the origin label of the system whose id (its create's 16 random
// bytes) is id: acpsys.RelaySystemID's value, recomputed here so this
// package imports nothing of the system's.
func Label(id []byte) string {
	h := sha256.Sum256(append([]byte("dun-relay-system-v1\n"), id...))
	return hex.EncodeToString(h[:16])
}

// IsLabel reports whether s has a label's shape: 32 lowercase hex.
func IsLabel(s string) bool {
	return len(s) == LabelLen && strings.Trim(s, "0123456789abcdef") == ""
}

// hostname is host without its port and brackets, lowercased.
func hostname(host string) string {
	h, _, err := net.SplitHostPort(host)
	if err != nil {
		h = host
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(h, "["), "]"))
}

// Split reads a system's origin host: host (a Host header or a URL's host,
// with or without a port) is `<label>.<base>`. ok is false when the first
// DNS label is not a label's shape: a host that names no system.
func Split(host string) (label, base string, ok bool) {
	h := hostname(host)
	first, rest, found := strings.Cut(h, ".")
	if !found || rest == "" || !IsLabel(first) {
		return "", "", false
	}
	return first, rest, true
}

// Errors of the checks.
var (
	ErrDeep        = errors.New("a system's origin is exactly <id>.<apex>: one label, no deeper names")
	ErrUnknownID   = errors.New("not a system's origin: the first name is a system's id, 32 hex")
	ErrOtherHost   = errors.New("this request is for another system's origin")
	ErrOtherOrigin = errors.New("a page of another system's origin may not call this one")
	ErrNoSystem    = errors.New("this host is in no system; a system's origin names one")
)

// LocalApex is the apex every gateway serves systems under on one
// machine: <id>.localhost:<port>.
const LocalApex = "localhost"

// Apexes are the names systems' origins hang off: each system is exactly
// <id>.<apex>, the apex itself the landing page (docs/relay.md "One
// origin per system"). A proxy may route every name ending in an apex
// here (hz matches *.beta.dun.iodesystems.com by suffix), but the
// wildcard certificate covers one label only, so a deeper name is
// refused, never served.
type Apexes []string

// Route reads host (a Host header, with or without a port) against the
// apexes: the apex itself is the landing page (landing true, no label);
// <id>.<apex> is the system id (id a label's shape); a deeper name, or a
// first label that is no id, is refused. A host under no apex (an
// address, another name) is not theirs: ok false, no error, and the other
// rules decide.
func (a Apexes) Route(host string) (label string, landing, ok bool, err error) {
	h := hostname(host)
	for _, apex := range a {
		apex = strings.ToLower(strings.TrimSpace(apex))
		if apex == "" {
			continue
		}
		if h == apex {
			return "", true, true, nil
		}
		sub, found := strings.CutSuffix(h, "."+apex)
		if !found {
			continue
		}
		if strings.Contains(sub, ".") {
			return "", false, true, ErrDeep
		}
		if !IsLabel(sub) {
			return "", false, true, ErrUnknownID
		}
		return sub, false, true, nil
	}
	return "", false, false, nil
}

// With is the apexes with LocalApex and extra (empty ones dropped,
// duplicates once).
func (a Apexes) With(extra ...string) Apexes {
	var out Apexes
	seen := map[string]bool{}
	for _, x := range append(append(Apexes{LocalApex}, a...), extra...) {
		x = strings.ToLower(strings.TrimSpace(x))
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// Check refuses r when its Host or its Origin names a system other than
// own (own is this gateway's label; "" when it is in no system, which
// refuses every labelled request). A request naming no system (a plain
// host, no Origin) passes: the other checks (the token, the gateway's own
// Origin rule) still apply to it.
func Check(r *http.Request, own string) error {
	if l, _, ok := Split(r.Host); ok {
		if own == "" {
			return ErrNoSystem
		}
		if l != own {
			return ErrOtherHost
		}
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		u, err := url.Parse(o)
		if err != nil {
			return ErrOtherOrigin
		}
		if l, _, ok := Split(u.Host); ok {
			if own == "" {
				return ErrNoSystem
			}
			if l != own {
				return ErrOtherOrigin
			}
		}
	}
	return nil
}

// Guard serves next only for requests Check passes, and whose Host, when
// it is under one of apexes, is the apex or exactly <own>.<apex> (a
// gateway serves one system); own is read on each request (a host may
// join a system while it runs). A wrong or deeper Host is 421 (Misdirected
// Request), a wrong Origin 403.
func Guard(own func() string, apexes Apexes, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, _, err := apexes.Route(r.Host); err != nil {
			http.Error(w, err.Error(), http.StatusMisdirectedRequest)
			return
		}
		if err := Check(r, own()); err != nil {
			status := http.StatusForbidden
			if errors.Is(err, ErrOtherHost) || errors.Is(err, ErrNoSystem) {
				status = http.StatusMisdirectedRequest
			}
			http.Error(w, err.Error(), status)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// WebOrigin checks a WebAuthn ceremony's origin (clientDataJSON.origin)
// for the system labelled own and returns its relying party id: the
// origin's hostname, whole (never a registrable suffix, which would let
// one system's passkey serve another's origin). The origin is
// `<own>.localhost:<port>` (http or https) with "localhost:<port>" one of
// bases (LocalBase: the host's own desk, a loopback relay or --origin), or
// `https://<own>.<base>` with base one of bases (the app's hosts: the
// relay's, its public URL's, serve --origin's).
//
// The port is checked on loopback because an rpId carries none: a page on
// another local port gets the same passkey to answer, and only the port in
// clientDataJSON.origin tells it from the host's desk
// (docs/desk-integrity.md).
func WebOrigin(origin, own string, bases []string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("origin %q is not an origin", origin)
	}
	l, base, ok := Split(u.Host)
	if !ok || l != own || own == "" {
		return "", ErrOtherOrigin
	}
	switch {
	case base == LocalApex && (u.Scheme == "http" || u.Scheme == "https"):
		if !contains(bases, LocalApex+":"+port(u)) {
			return "", fmt.Errorf("origin %q: not a port this system's desk is served on here", origin)
		}
	case u.Scheme == "https" && contains(bases, base):
	default:
		return "", fmt.Errorf("origin %q: not this system's app (%s.localhost:<the desk's port>, or https://%s.<app host>)", origin, own, own)
	}
	return hostname(u.Host), nil
}

// port is u's port, or its scheme's default.
func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch u.Scheme {
	case "https", "wss":
		return "443"
	}
	return "80"
}

// LocalBase is the base a URL on this machine (localhost, a name under
// it, a loopback address) serves systems' origins under, with its port:
// http://127.0.0.1:7477 serves <label>.localhost:7477, so it is
// "localhost:7477". "" for any other URL.
func LocalBase(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || p.Host == "" {
		return ""
	}
	h := hostname(p.Host)
	ip := net.ParseIP(h)
	if h != LocalApex && !strings.HasSuffix(h, "."+LocalApex) && (ip == nil || !ip.IsLoopback()) && (ip == nil || !ip.IsUnspecified()) {
		return ""
	}
	return LocalApex + ":" + port(p)
}

// OwnDesk says origin is exactly the desk a gateway at desk (its base URL,
// e.g. http://127.0.0.1:7477) serves for the system labelled own:
// `<own>.localhost:<desk's port>`, scheme and port included.
func OwnDesk(origin, own, desk string) bool {
	u, err := url.Parse(origin)
	d, derr := url.Parse(strings.TrimSpace(desk))
	if err != nil || derr != nil || own == "" || u.Host == "" || LocalBase(desk) == "" {
		return false
	}
	l, base, ok := Split(u.Host)
	return ok && l == own && base == LocalApex && strings.EqualFold(u.Scheme, d.Scheme) && port(u) == port(d) && (u.Path == "" || u.Path == "/")
}

// Base is the host a URL names, lowercased, without its port: what
// WebOrigin's bases hold (the app at https://app.example.org is
// "app.example.org").
func Base(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || p.Host == "" {
		return ""
	}
	return hostname(p.Host)
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y != "" && strings.EqualFold(y, x) {
			return true
		}
	}
	return false
}

// App routes the hostless app's requests by Host (docs/relay.md "One
// origin per system"): under an apex, the apex is the landing page and
// <id>.<apex> a system's origin, both served by next; a deeper name is
// 421, a first label that is no id 404. Any id of a label's shape is
// served, admitted by the relay or not (docs/relay.md "An id the relay
// does not admit gets the app"): its desk is where a not-admitted system
// redeems an invite and a revoked one is forgotten, and the page is the
// same for every id, so serving it says nothing of which ids exist. GET
// /healthz answers "ok" on the apex and on any one-label name under it
// (a proxy's health check exercises the wildcard certificate with a
// fixed name), and says nothing about any system. Hosts under no apex go
// to next as they come.
func App(apexes Apexes, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _, under, err := apexes.Route(r.Host)
		if !under {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/healthz" && !errors.Is(err, ErrDeep) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte("ok\n"))
			return
		}
		switch {
		case errors.Is(err, ErrDeep):
			http.Error(w, err.Error(), http.StatusMisdirectedRequest)
			return
		case err != nil:
			http.Error(w, ErrUnknownID.Error(), http.StatusNotFound)
			return
		}
		next.ServeHTTP(w, r)
	})
}
