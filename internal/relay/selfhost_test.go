package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicURLAndProxyHeaders(t *testing.T) {
	s := New(nil)
	r := httptest.NewRequest("GET", "http://10.0.0.1:7477/relay/info", nil)
	if got := s.Public(r); got != "http://10.0.0.1:7477" {
		t.Fatalf("plain: %s", got)
	}
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Host", "dun.example.org")
	if got := s.Public(r); got != "https://dun.example.org" {
		t.Fatalf("behind a proxy: %s", got)
	}
	r2 := httptest.NewRequest("GET", "http://10.0.0.1/", nil)
	r2.Header.Set("Forwarded", `for=1.2.3.4;proto=https;host="relay.example.net"`)
	if got := s.Public(r2); got != "https://relay.example.net" {
		t.Fatalf("Forwarded: %s", got)
	}
	s.PublicURL = "https://mine.example/"
	if got := s.Public(r); got != "https://mine.example" {
		t.Fatalf("configured: %s", got)
	}
	// A page from the public origin may connect even when the proxy
	// rewrote Host.
	r3 := httptest.NewRequest("GET", "http://127.0.0.1:7600/relay/pair", nil)
	r3.Header.Set("Origin", "https://mine.example")
	if !s.originOK(r3) {
		t.Fatal("the public origin was refused")
	}
	r3.Header.Set("Origin", "https://evil.example")
	if s.originOK(r3) {
		t.Fatal("another origin was allowed")
	}
}

func TestHealthAndMetrics(t *testing.T) {
	s := New(nil)
	srv := httptest.NewServer(s)
	defer srv.Close()
	get := func(path, tok string) (int, string) {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if c, b := get("/healthz", ""); c != 200 || b != "ok\n" {
		t.Fatalf("healthz: %d %q", c, b)
	}
	if c, _ := get("/metrics", ""); c != 404 {
		t.Fatalf("metrics with no token configured: %d", c)
	}
	s.MetricsToken = "a-long-enough-token"
	if c, _ := get("/metrics", "wrong"); c != 401 {
		t.Fatalf("metrics with a wrong token: %d", c)
	}
	c, b := get("/metrics", "a-long-enough-token")
	if c != 200 || !strings.Contains(b, "dun_relay_hosts_connected 0") {
		t.Fatalf("metrics: %d %s", c, b)
	}
}

// /relay/info names the STUN servers for the WebRTC path: none by default
// (never a public one), the relay's own responder on its public host with
// --stun-addr, or those configured.
func TestInfoReportsSTUN(t *testing.T) {
	info := func(s *Server) string {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest("GET", "http://10.0.0.1:7477/relay/info", nil))
		return rec.Body.String()
	}
	s := New(nil)
	if b := info(s); strings.Contains(b, "stun") {
		t.Fatalf("STUN with none configured: %s", b)
	}
	s.STUNPort = 3478
	if b := info(s); !strings.Contains(b, `"stun":["stun:10.0.0.1:3478"]`) {
		t.Fatalf("the responder from the request's host: %s", b)
	}
	s.PublicURL = "https://app.example.org"
	if b := info(s); !strings.Contains(b, `"stun":["stun:app.example.org:3478"]`) {
		t.Fatalf("the responder on the public host: %s", b)
	}
	s.STUN = []string{"stun:stun.example.org:3478"}
	if b := info(s); !strings.Contains(b, `"stun":["stun:stun.example.org:3478"]`) {
		t.Fatalf("configured: %s", b)
	}
}
