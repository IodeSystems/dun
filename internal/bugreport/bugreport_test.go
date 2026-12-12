package bugreport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const gwToken = "gw-token-0123456789abcdefABCDEF"
const sinkKey = "sink-ingest-key-0123456789abcdef"

type fakeSink struct {
	mu    sync.Mutex
	filed []Report
	shots bool
}

func (f *fakeSink) Name() string      { return "fake" }
func (f *fakeSink) Label() string     { return "the fake tracker" }
func (f *fakeSink) Screenshots() bool { return f.shots }
func (f *fakeSink) Secrets() []string { return []string{sinkKey} }
func (f *fakeSink) File(_ context.Context, r Report) (Ref, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.filed = append(f.filed, r)
	return Ref{Issue: fmt.Sprintf("I-%d", len(f.filed)), First: true}, nil
}

func byHeader(r *http.Request, _ []byte, _ *Auth) (Reporter, error) {
	d := r.Header.Get("X-Test-Device")
	if d == "" {
		return Reporter{}, &Refused{http.StatusUnauthorized, "a token is required"}
	}
	return Reporter{System: "gateway test", Device: d, Verified: "test"}, nil
}

type logBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuf) logf(f string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(&l.b, f+"\n", a...)
}

func post(t *testing.T, h http.Handler, path, device string, p any, auth *Auth) (int, string) {
	t.Helper()
	pj, _ := json.Marshal(p)
	b, _ := json.Marshal(wire{Payload: string(pj), Auth: auth})
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	if device != "" {
		req.Header.Set("X-Test-Device", device)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	out, _ := io.ReadAll(w.Result().Body)
	return w.Code, string(out)
}

func TestInfoWithoutATracker(t *testing.T) {
	h := &Handler{Identify: byHeader}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/debug/info", nil))
	var in Info
	_ = json.Unmarshal(w.Body.Bytes(), &in)
	if in.Available {
		t.Fatalf("no sink, yet available: %s", w.Body)
	}
	if st, _ := post(t, h, "/debug/report", "d1", map[string]any{"text": "x"}, nil); st != http.StatusNotImplemented {
		t.Fatalf("a report with no tracker: %d", st)
	}
}

func TestReportFiledWithReporterAndScrubbed(t *testing.T) {
	sink := &fakeSink{}
	var log logBuf
	h := &Handler{Sink: sink, Identify: byHeader, Version: "v0.1.0", Secrets: func() []string { return []string{gwToken} }, Logf: log.logf}
	if st, _ := post(t, h, "/debug/report", "", map[string]any{"text": "x"}, nil); st != http.StatusUnauthorized {
		t.Fatalf("unidentified: %d", st)
	}
	report := map[string]any{"network": "GET /h/x/preview/c/SECRETCAP123/ Authorization: Bearer " + gwToken, "cookie": "dun_acp_token=" + gwToken}
	st, body := post(t, h, "/debug/report", "dev1", map[string]any{
		"kind": "feature", "text": "the panel should\nshow more", "displayName": "Carl", "contact": "carl@example.org",
		"report": report, "route": "/?x=1", "build": "index-abc",
	}, nil)
	if st != 200 || !strings.Contains(body, `"issue":"I-1"`) {
		t.Fatalf("report: %d %s", st, body)
	}
	r := sink.filed[0]
	if r.Kind != Feature || r.Summary != "the panel should" || r.Reporter.Device != "dev1" || r.Reporter.DisplayName != "Carl" || r.Contact != "carl@example.org" || r.Version != "v0.1.0" {
		t.Fatalf("filed: %+v", r)
	}
	all, _ := json.Marshal(r)
	for _, s := range []string{gwToken, sinkKey, "SECRETCAP123"} {
		if strings.Contains(string(all), s) || strings.Contains(body, s) || strings.Contains(log.b.String(), s) {
			t.Fatalf("%q left in the filed report, the answer or the log", s)
		}
	}
	// An error: kind error whatever the desk says, and its stack scrubbed.
	st, _ = post(t, h, "/debug/error", "dev1", map[string]any{"kind": "bug", "message": "boom", "stack": "at f (/preview/c/SECRETCAP123/a.js:1:2)", "where": "error", "context": "Bearer " + gwToken}, nil)
	if st != 200 || sink.filed[1].Kind != Error || strings.Contains(sink.filed[1].Stack, "SECRETCAP123") || strings.Contains(sink.filed[1].Context["recent"], gwToken) {
		t.Fatalf("error: %d %+v", st, sink.filed[1])
	}
}

func TestScreenshotOnlyWhereTaken(t *testing.T) {
	sink := &fakeSink{}
	h := &Handler{Sink: sink, Identify: byHeader}
	shot := base64.StdEncoding.EncodeToString([]byte("\xff\xd8\xffjpeg"))
	if st, _ := post(t, h, "/debug/report", "d", map[string]any{"text": "x", "screenshot": shot}, nil); st != http.StatusBadRequest {
		t.Fatalf("a screenshot to a tracker that takes none: %d", st)
	}
	sink.shots = true
	if st, _ := post(t, h, "/debug/report", "d", map[string]any{"text": "x", "screenshot": shot}, nil); st != 200 || len(sink.filed[0].Screenshots) != 1 {
		t.Fatalf("a screenshot: %d", st)
	}
}

func TestRateLimitPerDevice(t *testing.T) {
	sink := &fakeSink{}
	now := time.Unix(1_800_000_000, 0)
	h := &Handler{Sink: sink, Identify: byHeader, Now: func() time.Time { return now }}
	for i := 0; i < ReportsPerHour; i++ {
		if st, b := post(t, h, "/debug/report", "busy", map[string]any{"text": "x"}, nil); st != 200 {
			t.Fatalf("report %d: %d %s", i, st, b)
		}
	}
	if st, _ := post(t, h, "/debug/report", "busy", map[string]any{"text": "x"}, nil); st != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %d", st)
	}
	if st, _ := post(t, h, "/debug/report", "quiet", map[string]any{"text": "x"}, nil); st != 200 {
		t.Fatalf("another device is limited too: %d", st)
	}
	if st, _ := post(t, h, "/debug/error", "busy", map[string]any{"message": "m"}, nil); st != 200 {
		t.Fatalf("an error has its own limit: %d", st)
	}
	now = now.Add(time.Hour)
	if st, _ := post(t, h, "/debug/report", "busy", map[string]any{"text": "x"}, nil); st != 200 {
		t.Fatalf("an hour later: %d", st)
	}
}

// ---- signed reports

type device struct {
	key ed25519.PrivateKey
	sys string
}

func (d device) sign(t *testing.T, payload []byte, at time.Time) *Auth {
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	pub := d.key.Public().(ed25519.PublicKey)
	sig := ed25519.Sign(d.key, SignedBytes(d.sys, pub, at.UnixMilli(), nonce, payload))
	return &Auth{System: d.sys, Key: base64.StdEncoding.EncodeToString(pub), DeviceName: "Carl's laptop", At: at.UnixMilli(), Nonce: base64.StdEncoding.EncodeToString(nonce), Sig: base64.StdEncoding.EncodeToString(sig)}
}

type users map[string]*User

func (u users) UserOf(sys string) *User { return u[sys] }

func TestSignedReports(t *testing.T) {
	_, k1, _ := ed25519.GenerateKey(rand.Reader)
	_, k2, _ := ed25519.GenerateKey(rand.Reader)
	member := device{k1, "sysA"}
	now := time.Unix(1_800_000_000, 0)
	invites := true
	v := &Signed{
		Now:      func() time.Time { return now },
		DeviceID: func(k []byte) string { return fmt.Sprintf("dev-%x", k[:4]) },
		Members: func(sys string, key []byte) (bool, bool) {
			return invites, invites && sys == "sysA" && bytes.Equal(key, k1.Public().(ed25519.PublicKey))
		},
		Users: users{"sysA": {ID: "u1", Email: "carl@example.org"}},
	}
	sink := &fakeSink{}
	h := &Handler{Sink: sink, Identify: v.Verify, Signed: true}
	send := func(p map[string]any, a func([]byte) *Auth) (int, string) {
		pj, _ := json.Marshal(p)
		b, _ := json.Marshal(wire{Payload: string(pj), Auth: a(pj)})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/debug/report", bytes.NewReader(b)))
		return w.Code, w.Body.String()
	}
	p := map[string]any{"text": "it flashes", "displayName": "Carl"}
	if st, b := send(p, func(pj []byte) *Auth { return member.sign(t, pj, now) }); st != 200 {
		t.Fatalf("a member's signed report: %d %s", st, b)
	}
	got := sink.filed[0].Reporter
	if got.System != "sysA" || got.Device != fmt.Sprintf("dev-%x", []byte(k1.Public().(ed25519.PublicKey))[:4]) || got.DeviceName != "Carl's laptop" || got.DisplayName != "Carl" || got.User == nil || got.User.ID != "u1" || !strings.Contains(got.Verified, "admitted") {
		t.Fatalf("reporter: %+v", got)
	}
	cases := []struct {
		name string
		auth func([]byte) *Auth
		want int
	}{
		{"unsigned", func([]byte) *Auth { return nil }, http.StatusUnauthorized},
		{"another system's id", func(pj []byte) *Auth { return device{k1, "sysB"}.sign(t, pj, now) }, http.StatusForbidden},
		{"a stranger's key", func(pj []byte) *Auth { return device{k2, "sysA"}.sign(t, pj, now) }, http.StatusForbidden},
		{"an old one", func(pj []byte) *Auth { return member.sign(t, pj, now.Add(-time.Hour)) }, http.StatusUnauthorized},
		{"a payload changed after signing", func(pj []byte) *Auth { return member.sign(t, append([]byte(" "), pj...), now) }, http.StatusUnauthorized},
	}
	for _, c := range cases {
		if st, b := send(p, c.auth); st != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, st, b, c.want)
		}
	}
	// The same signed body again is a replay.
	pj, _ := json.Marshal(p)
	a := member.sign(t, pj, now)
	b, _ := json.Marshal(wire{Payload: string(pj), Auth: a})
	for i, want := range []int{200, http.StatusConflict} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/debug/report", bytes.NewReader(b)))
		if w.Code != want {
			t.Fatalf("send %d: %d, want %d", i, w.Code, want)
		}
	}
	// An open relay checks no membership: taken, and says the system is as stated.
	invites = false
	if st, _ := send(p, func(pj []byte) *Auth { return device{k2, "sysZ"}.sign(t, pj, now) }); st != 200 {
		t.Fatalf("open relay: %d", st)
	}
	last := sink.filed[len(sink.filed)-1].Reporter
	if !strings.Contains(last.Verified, "as stated") || last.User != nil {
		t.Fatalf("open relay's reporter: %+v", last)
	}
}

// The desk signs the same bytes (desk/src/debug/reports.test.ts has this vector).
func TestSignedBytesVector(t *testing.T) {
	b := SignedBytes("sys1", bytes.Repeat([]byte{1}, 32), 1700000000000, bytes.Repeat([]byte{2}, 16), []byte(`{"text":"x"}`))
	if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != "7da6014a1dd9b78b53a03dac17612e0d0896d552f65d78d3da3fab21aed1fbbe" {
		t.Fatalf("SignedBytes changed: %s", got)
	}
}

func TestScrub(t *testing.T) {
	in := "Authorization: Bearer abcdefgh12345678 cookie: dun_acp_token=zzz\n/h/x/preview/c/CAPCAPCAP/a ws://127.0.0.1:1/tunnel/NONCE123 the-secret-value"
	out := Scrub(in, "the-secret-value")
	for _, s := range []string{"abcdefgh12345678", "zzz", "CAPCAPCAP", "NONCE123", "the-secret-value"} {
		if strings.Contains(out, s) {
			t.Errorf("%q left: %s", s, out)
		}
	}
	if !strings.Contains(out, "/preview/c/"+redacted) {
		t.Errorf("the path's shape went: %s", out)
	}
}
