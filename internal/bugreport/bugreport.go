// Package bugreport takes the desk's bug reports, feature requests and
// error logs and hands them to a tracker (docs/dun-acp.md "Bug reports and
// error logs"; Carl 2026-12-11: "We hide the error/issue report behind an
// interface, and our private configuration points to our aw4").
//
// The desk talks only to this package's generic routes:
//
//	GET  /debug/info    {available, label, screenshots, signed}
//	POST /debug/report  a bug or a feature request
//	POST /debug/error   an uncaught error
//
// A Sink is the tracker. None is the default for anyone running dun-acp:
// /debug/info says unavailable and the desk offers Copy and Download only.
// The trackers themselves (bugreport/aw4) live in their own packages, and
// nothing here names one, so another can be added without touching this.
//
// Who reported: an Identify function the server gives (the gateway's
// login; on the hostless app, the device's signature checked against the
// relay's admissions, VerifySigned). dun files reports and requests,
// never decisions: who may decide is the tracker's business.
//
// Never passed on: the gateway's token, cookies, Authorization, and the
// tracker's own credentials; the desk redacts the report before it sends
// it, and Scrub goes over every string again here.
package bugreport

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Kind is what a report is.
type Kind string

const (
	Bug     Kind = "bug"
	Feature Kind = "feature"
	Error   Kind = "error"
)

// Reporter is who filed it, as the forwarding server knows them. System
// and Device are checked (Verified says how); the names are labels the
// person typed and nobody checked.
type Reporter struct {
	System      string `json:"system,omitempty"`      // the system's relay id, or the gateway's host
	Device      string `json:"device,omitempty"`      // the device's id (its key's mailbox id), or the signed-in email
	DeviceName  string `json:"deviceName,omitempty"`  // unverified: the device's name in its system
	DisplayName string `json:"displayName,omitempty"` // unverified: a name the person gave
	Verified    string `json:"verified,omitempty"`    // how System and Device were established
	// User is the person the system belongs to, where the server knows one
	// (the app's invites will carry an operator-signed user; Signed.Users).
	User *User `json:"user,omitempty"`
}

// User is a person as the operator knows them.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
	// EmailVerified: the operator stated the email, or its owner
	// confirmed a code mailed to it.
	EmailVerified bool `json:"emailVerified"`
}

// Users looks up the person a system belongs to; nil where none is known.
type Users interface {
	UserOf(system string) *User
}

// Report is one report as a Sink files it.
type Report struct {
	Kind        Kind
	Summary     string // a bug's first line; an error's message
	Detail      string // the person's words as written
	Contact     string // how to reach them, if they gave it (unverified)
	Message     string // an error's message
	Stack       string // an error's stack
	Where       string // an error's source: error, unhandledrejection, boundary
	Route       string // the desk's page, redacted
	Build       string // the desk's build
	Version     string // the forwarding dun-acp's version
	Context     map[string]string
	Screenshots [][]byte
	Reporter    Reporter
	At          time.Time
}

// Ref is what the tracker made of it.
type Ref struct {
	Issue  string `json:"issue"`
	URL    string `json:"url,omitempty"`
	Status string `json:"status,omitempty"` // e.g. awaiting_approval
	First  bool   `json:"first"`
}

// Sink is a tracker.
type Sink interface {
	// Name is the tracker's kind, for logs ("aw4").
	Name() string
	// Label is what the desk calls it ("dun's tracker").
	Label() string
	// Screenshots says whether it takes a screenshot.
	Screenshots() bool
	// File files r.
	File(ctx context.Context, r Report) (Ref, error)
	// Secrets are strings that must never leave in a report or an answer
	// (its own credentials): Scrub takes them out.
	Secrets() []string
}

// Limits on what is taken.
const (
	MaxBody        = 6 << 20 // a report with a screenshot
	MaxText        = 20_000  // the person's words
	MaxDebug       = 256 << 10
	MaxScreenshot  = 4 << 20
	ReportsPerHour = 10  // per reporter (device)
	ErrorsPerHour  = 30  // per reporter (device)
	AllPerHour     = 300 // per server
)

// Identify says who sent r (payload is the signed body's bytes, when there
// is one); an error refuses it (Refused for a status other than 403).
type Identify func(r *http.Request, payload []byte, auth *Auth) (Reporter, error)

// Refused is an Identify refusal with its status.
type Refused struct {
	Status int
	Msg    string
}

func (e *Refused) Error() string { return e.Msg }

// Handler serves /debug/info, /debug/report and /debug/error.
type Handler struct {
	Sink     Sink // nil: none
	Identify Identify
	Version  string
	// Signed: the desk must sign (the hostless app); /debug/info says so.
	Signed bool
	// Secrets the server never lets out (its own token), beside the sink's.
	Secrets func() []string
	Logf    func(string, ...any)
	Now     func() time.Time

	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	start time.Time
	n     int
}

// Handles reports whether path is one of the handler's.
func Handles(path string) bool { return strings.HasPrefix(path, "/debug/") }

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *Handler) logf(f string, a ...any) {
	if h.Logf != nil {
		h.Logf(f, a...)
	}
}

// Info is /debug/info's answer.
type Info struct {
	Available   bool   `json:"available"`
	Label       string `json:"label,omitempty"`
	Screenshots bool   `json:"screenshots"`
	Signed      bool   `json:"signed"`
}

// Auth is a signed body's signature (the hostless app; VerifySigned).
type Auth struct {
	System     string `json:"system"`     // the system's relay id
	Key        string `json:"key"`        // the device's Ed25519 key, base64
	DeviceName string `json:"deviceName"` // unverified
	At         int64  `json:"at"`         // unix ms
	Nonce      string `json:"nonce"`      // base64, 16 bytes
	Sig        string `json:"sig"`        // base64 Ed25519 over SignedBytes
}

// wire is a POST's body: the payload as a JSON string (what is signed,
// byte for byte), and the signature when signed.
type wire struct {
	Payload string `json:"payload"`
	Auth    *Auth  `json:"auth,omitempty"`
}

// payload is what the desk sends.
type payload struct {
	Kind        Kind            `json:"kind"`
	Text        string          `json:"text"`
	Contact     string          `json:"contact"`
	DisplayName string          `json:"displayName"`
	Report      json.RawMessage `json:"report"` // the redacted debug report
	Screenshot  string          `json:"screenshot"`
	Route       string          `json:"route"`
	Build       string          `json:"build"`
	Message     string          `json:"message"`
	Stack       string          `json:"stack"`
	Where       string          `json:"where"`
	Context     string          `json:"context"` // an error's last few seconds, redacted
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/debug/info":
		in := Info{Signed: h.Signed}
		if h.Sink != nil {
			in.Available, in.Label, in.Screenshots = true, h.Sink.Label(), h.Sink.Screenshots()
		}
		writeJSON(w, http.StatusOK, in)
	case "/debug/report", "/debug/error":
		h.serveFile(w, r, r.URL.Path == "/debug/error")
	default:
		http.NotFound(w, r)
	}
}

func (h *Handler) serveFile(w http.ResponseWriter, r *http.Request, isErr bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	if h.Sink == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "bug reports are not set up here"})
		return
	}
	var in wire
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBody)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "a JSON body of at most 6 MB"})
		return
	}
	who, err := h.Identify(r, []byte(in.Payload), in.Auth)
	if err != nil {
		st := http.StatusForbidden
		var rf *Refused
		if errors.As(err, &rf) {
			st = rf.Status
		}
		writeJSON(w, st, map[string]string{"error": err.Error()})
		return
	}
	var p payload
	if err := json.Unmarshal([]byte(in.Payload), &p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "the payload is not JSON"})
		return
	}
	if isErr {
		p.Kind = Error
	} else if p.Kind != Feature {
		p.Kind = Bug
	}
	per := ReportsPerHour
	if isErr {
		per = ErrorsPerHour
	}
	if !h.allow("all", AllPerHour) || !h.allow(bucketKind(p.Kind == Error)+"|"+who.System+"|"+who.Device, per) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": fmt.Sprintf("too many reports: at most %d an hour from one device", per)})
		return
	}
	rep, err := h.build(p, who)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ref, err := h.Sink.File(r.Context(), rep)
	if err != nil {
		msg := h.scrub(err.Error())
		h.logf("debug: %s %s: %s", h.Sink.Name(), p.Kind, msg)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "the tracker did not take it: " + msg})
		return
	}
	h.logf("debug: filed %s %s as %s (system %s, device %s)", h.Sink.Name(), p.Kind, ref.Issue, who.System, who.Device)
	writeJSON(w, http.StatusOK, ref)
}

// bucketKind keeps errors' and reports' limits apart.
func bucketKind(isErr bool) string {
	if isErr {
		return "e"
	}
	return "r"
}

func (h *Handler) allow(key string, per int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.buckets == nil {
		h.buckets = map[string]*bucket{}
	}
	now := h.now()
	b := h.buckets[key]
	if b == nil || now.Sub(b.start) >= time.Hour {
		b = &bucket{start: now}
		h.buckets[key] = b
		if len(h.buckets) > 10_000 { // forget the oldest hour's
			for k, v := range h.buckets {
				if now.Sub(v.start) >= time.Hour {
					delete(h.buckets, k)
				}
			}
		}
	}
	if b.n >= per {
		return false
	}
	b.n++
	return true
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func (h *Handler) build(p payload, who Reporter) (Report, error) {
	who.DisplayName = clip(strings.TrimSpace(p.DisplayName), 80)
	who.DeviceName = clip(who.DeviceName, 80)
	rep := Report{
		Kind:     p.Kind,
		Detail:   clip(p.Text, MaxText), // the person's words as written
		Contact:  clip(strings.TrimSpace(p.Contact), 200),
		Route:    h.scrub(clip(p.Route, 300)),
		Build:    clip(p.Build, 100),
		Version:  h.Version,
		Reporter: who,
		At:       h.now(),
		Context:  map[string]string{},
	}
	if p.Kind == Error {
		rep.Message = h.scrub(clip(p.Message, 1000))
		rep.Stack = h.scrub(clip(p.Stack, 8000))
		rep.Where = clip(p.Where, 40)
		if strings.TrimSpace(rep.Message) == "" {
			return rep, errors.New("an error needs its message")
		}
		rep.Summary = firstLine(rep.Message, 120)
		if c := h.scrub(clip(p.Context, 8000)); c != "" {
			rep.Context["recent"] = c
		}
	} else {
		if strings.TrimSpace(p.Text) == "" {
			return rep, errors.New("say what happened")
		}
		rep.Summary = firstLine(p.Text, 120)
	}
	if len(p.Report) > 0 && string(p.Report) != "null" {
		if !json.Valid(p.Report) {
			return rep, errors.New("the debug report is not JSON")
		}
		rep.Context["debug_report"] = h.scrub(clip(string(p.Report), MaxDebug))
	}
	if p.Screenshot != "" {
		if !h.Sink.Screenshots() {
			return rep, errors.New("this tracker takes no screenshots")
		}
		b, err := base64.StdEncoding.DecodeString(p.Screenshot)
		if err != nil || len(b) > MaxScreenshot {
			return rep, errors.New("the screenshot: base64, at most 4 MB")
		}
		rep.Screenshots = [][]byte{b}
	}
	return rep, nil
}

func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return clip(s, n)
}

// What Scrub takes out besides the named secrets (the desk redacts first;
// this is the second look, on the server).
var scrubRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(authorization|proxy-authorization)\s*[:=]\s*(?:(?:bearer|basic|token)\s+)?[^\s,;"']+`),
	regexp.MustCompile(`(?i)\b(set-cookie|cookie)\s*[:=]\s*[^\n"]*`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`(/preview/c/)[^/\s"'?#]+`),
	regexp.MustCompile(`(/tunnel/)[^/\s"'?#]+`),
	regexp.MustCompile(`(?i)\b(dun_acp_token|dun-acp\.token\.)[=:]?[A-Za-z0-9._~+/=-]+`),
}

const redacted = "‹redacted›"

// Scrub is s with every secret the server knows of, and anything shaped
// like a credential, replaced.
func (h *Handler) scrub(s string) string {
	var secrets []string
	if h.Secrets != nil {
		secrets = append(secrets, h.Secrets()...)
	}
	if h.Sink != nil {
		secrets = append(secrets, h.Sink.Secrets()...)
	}
	return Scrub(s, secrets...)
}

// Scrub is s with secrets, and anything shaped like a credential, replaced.
func Scrub(s string, secrets ...string) string {
	for _, x := range secrets {
		if len(x) >= 8 {
			s = strings.ReplaceAll(s, x, redacted)
		}
	}
	for i, re := range scrubRes {
		if i >= 3 && i <= 4 {
			s = re.ReplaceAllString(s, "${1}"+redacted)
			continue
		}
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			if j := strings.IndexAny(m, ":= "); j > 0 && i < 2 {
				return m[:j] + ": " + redacted
			}
			return redacted
		})
	}
	return s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// ---- signed reports (the hostless app)

// SignLabel begins what a device signs.
const SignLabel = "dun-report-v1\n"

// MaxSkew bounds a signed report's time from the server's.
const MaxSkew = 10 * time.Minute

// SignedBytes is what a device signs: the label, then each field as a
// 4-byte big-endian length and its bytes (as the relay's own signed
// requests): the system's relay id, the device's key, the time (unix ms,
// 8 bytes), the nonce, and the payload's SHA-256. desk/src/debug/reports.ts
// makes the same.
func SignedBytes(system string, key []byte, at int64, nonce []byte, payload []byte) []byte {
	sum := sha256.Sum256(payload)
	var b []byte
	b = append(b, SignLabel...)
	for _, f := range [][]byte{[]byte(system), key, binary.BigEndian.AppendUint64(nil, uint64(at)), nonce, sum[:]} {
		b = binary.BigEndian.AppendUint32(b, uint32(len(f)))
		b = append(b, f...)
	}
	return b
}

// Members checks a device's key against a system: checked is false where
// nothing can be checked (an open relay, which keeps no admissions); ok,
// that the key is a member of the admitted, unrevoked system.
type Members func(system string, key []byte) (checked, ok bool)

// Signed checks signed reports: the signature, its time, its nonce (each
// once), and the key's membership in the system it names.
type Signed struct {
	Members Members
	Now     func() time.Time
	// DeviceID is a key's id (acpsys.MailboxID).
	DeviceID func(key []byte) string
	// Users, when set, names the person a verified system belongs to.
	Users Users

	mu   sync.Mutex
	seen map[string]time.Time
}

// Verify is an Identify for signed reports.
func (v *Signed) Verify(_ *http.Request, payload []byte, a *Auth) (Reporter, error) {
	if a == nil {
		return Reporter{}, &Refused{http.StatusUnauthorized, "a report here is signed by its device"}
	}
	key, err := base64.StdEncoding.DecodeString(a.Key)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return Reporter{}, &Refused{http.StatusBadRequest, "the device key is not an Ed25519 key"}
	}
	nonce, err := base64.StdEncoding.DecodeString(a.Nonce)
	if err != nil || len(nonce) < 12 || len(nonce) > 64 {
		return Reporter{}, &Refused{http.StatusBadRequest, "the nonce: 12 to 64 bytes"}
	}
	sig, err := base64.StdEncoding.DecodeString(a.Sig)
	if err != nil || !ed25519.Verify(key, SignedBytes(a.System, key, a.At, nonce, payload), sig) {
		return Reporter{}, &Refused{http.StatusUnauthorized, "the signature does not match"}
	}
	now := time.Now()
	if v.Now != nil {
		now = v.Now()
	}
	if d := now.Sub(time.UnixMilli(a.At)); d > MaxSkew || d < -MaxSkew {
		return Reporter{}, &Refused{http.StatusUnauthorized, "the report's time is too far from the server's (check the clock)"}
	}
	v.mu.Lock()
	if v.seen == nil {
		v.seen = map[string]time.Time{}
	}
	for k, t := range v.seen {
		if now.Sub(t) > 2*MaxSkew {
			delete(v.seen, k)
		}
	}
	n := a.Nonce
	_, again := v.seen[n]
	if !again {
		v.seen[n] = now
	}
	v.mu.Unlock()
	if again {
		return Reporter{}, &Refused{http.StatusConflict, "this report was sent already"}
	}
	checked, ok := v.Members(a.System, key)
	if checked && !ok {
		return Reporter{}, &Refused{http.StatusForbidden, "this device is not a member of an admitted system on this relay"}
	}
	r := Reporter{System: clip(a.System, 64), Device: v.DeviceID(key), DeviceName: a.DeviceName}
	if checked && v.Users != nil {
		r.User = v.Users.UserOf(a.System)
	}
	if checked {
		r.Verified = "signed by the device; the key is a member of the system, which the relay admitted"
	} else {
		r.Verified = "signed by the device; the system id is as stated (an open relay keeps no admissions)"
	}
	return r, nil
}
