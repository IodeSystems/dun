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
	ErrOtherHost   = errors.New("this request is for another system's origin")
	ErrOtherOrigin = errors.New("a page of another system's origin may not call this one")
	ErrNoSystem    = errors.New("this host is in no system; a system's origin names one")
)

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

// Guard serves next only for requests Check passes; own is read on each
// request (a host may join a system while it runs). A wrong Host is 421
// (Misdirected Request), a wrong Origin 403.
func Guard(own func() string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
// `<own>.localhost[:port]` (http or https), or `https://<own>.<base>`
// with base one of bases (the app's hosts: the relay's, its public URL's,
// serve --origin's).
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
	case base == "localhost" && (u.Scheme == "http" || u.Scheme == "https"):
	case u.Scheme == "https" && contains(bases, base):
	default:
		return "", fmt.Errorf("origin %q: not this system's app (%s.localhost, or https://%s.<app host>)", origin, own, own)
	}
	return hostname(u.Host), nil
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
