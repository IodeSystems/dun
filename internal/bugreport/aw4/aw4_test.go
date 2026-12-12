package aw4

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/bugreport"
)

const ingestKey = "aw4i_ingest-0123456789abcdef"
const gwToken = "gw-token-0123456789abcdefABCDEF"

// fakeAW4 takes POST /api/v1/report as aw4's ingest does (internal/server/
// ingest.go): the ingest key in the header, the body's fields, and today's
// refusal of a field it does not know (huma's additionalProperties false)
// unless reporterOK.
type fakeAW4 struct {
	t          *testing.T
	reporterOK bool
	status     string
	got        []map[string]any
	raw        []string
	headers    []http.Header
}

var known = map[string]bool{"kind": true, "version": true, "summary": true, "detail": true, "contact": true, "class": true, "message": true, "stack": true, "doing": true, "context": true, "at": true, "screenshots": true}

func (f *fakeAW4) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/api/v1/report" {
		http.Error(w, "not found", 404)
		return
	}
	if r.Header.Get("X-Aw4-Key") != ingestKey || r.Header.Get("Authorization") != "Bearer "+ingestKey {
		http.Error(w, `{"title":"unknown ingest key"}`, 401)
		return
	}
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		http.Error(w, "not JSON", 400)
		return
	}
	for k := range m {
		if !known[k] && !(k == "reporter" && f.reporterOK) {
			http.Error(w, fmt.Sprintf(`{"detail":"unexpected property %s"}`, k), 422)
			return
		}
	}
	f.got = append(f.got, m)
	f.raw = append(f.raw, string(b))
	f.headers = append(f.headers, r.Header.Clone())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(202)
	_ = json.NewEncoder(w).Encode(map[string]any{"issue": "AW-7", "first": true, "token": "follow-up-token-SECRET", "status": f.status})
}

func newSink(t *testing.T, url string, c Config) *Sink {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ingest-key")
	if err := os.WriteFile(p, []byte(ingestKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.URL, c.IngestKeyFile = url, p
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The whole way: the desk's report through the generic handler to aw4.
func TestForwardedToAW4(t *testing.T) {
	f := &fakeAW4{t: t, status: "/api/v1/reports/follow-up-token-SECRET"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	sink := newSink(t, srv.URL, Config{Label: "dun's tracker", IssueURL: "https://aw4.example/p/dun/issues/{issue}"})
	var logs strings.Builder
	h := &bugreport.Handler{
		Sink:    sink,
		Version: "v0.21.0",
		Secrets: func() []string { return []string{gwToken} },
		Logf:    func(f string, a ...any) { fmt.Fprintf(&logs, f+"\n", a...) },
		Identify: func(*http.Request, []byte, *bugreport.Auth) (bugreport.Reporter, error) {
			return bugreport.Reporter{System: "3f2a…sys", Device: "9c1d…dev", DeviceName: "Carl's laptop", Verified: "signed"}, nil
		},
	}
	shot := base64.StdEncoding.EncodeToString([]byte("\xff\xd8\xff\xe0jpeg"))
	payload, _ := json.Marshal(map[string]any{
		"kind": "bug", "text": "The session view flashes.\nEvery second.", "displayName": "Carl", "contact": "carl@example.org",
		"report": map[string]any{"flags": []string{"Render loop"}, "leak": "Bearer " + gwToken}, "screenshot": shot, "route": "/", "build": "index-AbC",
	})
	body, _ := json.Marshal(map[string]string{"payload": string(payload)})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/debug/report", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("report: %d %s", w.Code, w.Body)
	}
	var ref bugreport.Ref
	_ = json.Unmarshal(w.Body.Bytes(), &ref)
	if ref.Issue != "AW-7" || ref.URL != "https://aw4.example/p/dun/issues/AW-7" || ref.Status != "" {
		t.Fatalf("ref: %+v (today's status is a follow-up path with a token: never passed on)", ref)
	}
	m := f.got[0]
	ctx := m["context"].(map[string]any)
	if m["kind"] != "bug" || m["summary"] != "The session view flashes." || m["detail"] != "The session view flashes.\nEvery second." || m["contact"] != "carl@example.org" || !strings.Contains(m["version"].(string), "index-AbC") || !strings.Contains(m["version"].(string), "v0.21.0") {
		t.Fatalf("fields: %v", m)
	}
	if ctx["reporter.system"] != "3f2a…sys" || ctx["reporter.device"] != "9c1d…dev" || ctx["reporter.kind"] != "bug" || !strings.Contains(ctx["reporter.displayName"].(string), "Carl") || !strings.Contains(ctx["reporter.deviceName"].(string), "unverified") {
		t.Fatalf("reporter in context: %v", ctx)
	}
	if _, ok := m["reporter"]; ok {
		t.Fatal("the reporter field went to an aw4 that refuses it")
	}
	if ss := m["screenshots"].([]any); len(ss) != 1 || ss[0].(map[string]any)["data"] != shot {
		t.Fatalf("screenshots: %v", m["screenshots"])
	}
	if !strings.Contains(ctx["debug_report"].(string), "Render loop") {
		t.Fatalf("debug report: %v", ctx["debug_report"])
	}
	// Secrets: the gateway's token never leaves; the ingest key only in
	// aw4's headers; aw4's follow-up token never comes back.
	for _, s := range []string{gwToken, ingestKey} {
		if strings.Contains(f.raw[0], s) {
			t.Errorf("%q in the body sent to aw4", s)
		}
	}
	for _, s := range []string{gwToken, ingestKey, "follow-up-token-SECRET"} {
		if strings.Contains(w.Body.String(), s) || strings.Contains(logs.String(), s) {
			t.Errorf("%q in the answer or the log", s)
		}
	}
	if fmt.Sprintf("%v %+v %s", sink, sink, sink) != strings.Repeat("aw4 at "+srv.URL+" ", 2)+"aw4 at "+srv.URL {
		t.Errorf("a sink prints as %q", fmt.Sprintf("%v", sink))
	}
}

func TestReporterFieldWhenAW4TakesIt(t *testing.T) {
	f := &fakeAW4{t: t, reporterOK: true, status: "awaiting_approval"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	sink := newSink(t, srv.URL, Config{ReporterField: true})
	who := bugreport.Reporter{System: "sys", Device: "dev", DeviceName: "laptop", DisplayName: "Carl", User: &bugreport.User{ID: "u1", Email: "c@example.org", EmailVerified: true}}
	ref, err := sink.File(context.Background(), bugreport.Report{Kind: bugreport.Feature, Summary: "s", Detail: "d", Reporter: who, At: time.Now()})
	if err != nil || ref.Status != "awaiting_approval" {
		t.Fatalf("file: %+v %v", ref, err)
	}
	r := f.got[0]["reporter"].(map[string]any)
	if f.got[0]["kind"] != "feature" || r["system"] != "sys" || r["device"] != "dev" || r["deviceName"] != "laptop" || r["displayName"] != "Carl" || r["user"].(map[string]any)["id"] != "u1" {
		t.Fatalf("reporter: %v", f.got[0])
	}
	// Off (the default), the same reporter rides in context, and an aw4
	// that refuses unknown fields takes it.
	f.reporterOK = false
	if _, err := newSink(t, srv.URL, Config{}).File(context.Background(), bugreport.Report{Kind: bugreport.Bug, Summary: "s", Reporter: who}); err != nil {
		t.Fatalf("default mode against a strict aw4: %v", err)
	}
	c := f.got[1]["context"].(map[string]any)
	if _, ok := f.got[1]["reporter"]; ok || c["reporter.user.id"] != "u1" || c["reporter.user.email"] != "c@example.org" || c["reporter.user.emailVerified"] != "true" || c["reporter.system"] != "sys" {
		t.Fatalf("default mode: %v", f.got[1])
	}
}

func TestErrorKinds(t *testing.T) {
	f := &fakeAW4{t: t}
	srv := httptest.NewServer(f)
	defer srv.Close()
	sink := newSink(t, srv.URL, Config{})
	for _, c := range []struct{ where, want string }{{"error", "crash"}, {"unhandledrejection", "crash"}, {"boundary", "handled"}} {
		if _, err := sink.File(context.Background(), bugreport.Report{Kind: bugreport.Error, Message: "m", Where: c.where, Route: "/"}); err != nil {
			t.Fatal(err)
		}
		g := f.got[len(f.got)-1]
		if g["kind"] != c.want || g["stack"] == "" {
			t.Errorf("%s: kind %v stack %q", c.where, g["kind"], g["stack"])
		}
	}
}

// Only the ingest key: the config has no write token or person's token,
// and nothing else is sent as a credential.
func TestOnlyTheIngestKey(t *testing.T) {
	ty := reflect.TypeOf(Config{})
	for i := 0; i < ty.NumField(); i++ {
		n := strings.ToLower(ty.Field(i).Name + " " + ty.Field(i).Tag.Get("json"))
		if strings.Contains(n, "token") || strings.Contains(n, "password") || strings.Contains(n, "secret") {
			t.Errorf("Config.%s: a credential other than the ingest key", ty.Field(i).Name)
		}
	}
	if _, err := New(Config{URL: "https://aw4.example"}); err == nil {
		t.Error("no ingest key, yet a sink")
	}
	f := &fakeAW4{t: t}
	srv := httptest.NewServer(f)
	defer srv.Close()
	sink := newSink(t, srv.URL, Config{})
	if _, err := sink.File(context.Background(), bugreport.Report{Kind: bugreport.Bug, Summary: "s", Detail: "d"}); err != nil {
		t.Fatal(err)
	}
	for k, v := range f.headers[0] {
		for _, x := range v {
			if strings.Contains(x, "aw4t_") || (strings.Contains(strings.ToLower(k), "auth") || strings.Contains(strings.ToLower(k), "key")) && !strings.Contains(x, ingestKey) {
				t.Errorf("header %s: %q", k, x)
			}
		}
	}
	// aw4 refusing: the error names the status, never the key.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "key "+ingestKey+" unknown", 401)
	}))
	defer bad.Close()
	_, err := newSink(t, bad.URL, Config{}).File(context.Background(), bugreport.Report{Kind: bugreport.Bug, Summary: "s"})
	if err == nil || strings.Contains(err.Error(), ingestKey) || !strings.Contains(err.Error(), "401") {
		t.Fatalf("refusal: %v", err)
	}
}
