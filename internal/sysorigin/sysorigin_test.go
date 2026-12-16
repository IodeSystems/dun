package sysorigin

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

const (
	la = "0123456789abcdef0123456789abcdef"
	lb = "fedcba9876543210fedcba9876543210"
)

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		host, label, base string
		ok                bool
	}{
		{la + ".localhost:7477", la, "localhost", true},
		{la + ".app.dun.example.org", la, "app.dun.example.org", true},
		{"localhost:7477", "", "", false},
		{"127.0.0.1:7477", "", "", false},
		{"work.localhost", "", "", false},
		{la, "", "", false},
		{"0123456789ABCDEF0123456789abcdef.localhost", la, "localhost", true}, // hosts are case-blind
	} {
		l, b, ok := Split(c.host)
		if l != c.label || b != c.base || ok != c.ok {
			t.Errorf("Split(%q) = %q %q %v", c.host, l, b, ok)
		}
	}
}

func TestLabel(t *testing.T) {
	id := []byte("0123456789abcdef")
	if l := Label(id); !IsLabel(l) || l == Label([]byte("0123456789abcdeX")) {
		t.Fatalf("label %q", l)
	}
}

func TestGuard(t *testing.T) {
	h := Guard(func() string { return la }, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	for _, c := range []struct {
		host, origin string
		want         int
	}{
		{"127.0.0.1:7477", "", 204},
		{la + ".localhost:7477", "", 204},
		{la + ".localhost:7477", "http://" + la + ".localhost:7477", 204},
		{lb + ".localhost:7477", "", 421},
		{la + ".localhost:7477", "http://" + lb + ".localhost:7478", 403},
		{"127.0.0.1:7477", "https://" + lb + ".app.example.org", 403},
		{"127.0.0.1:7477", "http://localhost:5173", 204}, // names no system: the gateway's own rule decides
	} {
		r := httptest.NewRequest("GET", "/agents", nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("host %s origin %s: %d, want %d", c.host, c.origin, w.Code, c.want)
		}
	}
	none := Guard(func() string { return "" }, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = la + ".localhost"
	w := httptest.NewRecorder()
	none.ServeHTTP(w, r)
	if w.Code != 421 {
		t.Fatalf("a labelled request to a host in no system: %d", w.Code)
	}
}

func TestWebOrigin(t *testing.T) {
	bases := []string{"app.example.org"}
	for _, c := range []struct {
		origin, rp string
		ok         bool
	}{
		{"http://" + la + ".localhost:7477", la + ".localhost", true},
		{"https://" + la + ".app.example.org", la + ".app.example.org", true},
		{"http://" + la + ".app.example.org", "", false}, // not a secure context
		{"https://" + lb + ".app.example.org", "", false},
		{"https://" + la + ".evil.example", "", false},
		{"https://app.example.org", "", false},
		{"https://" + la + ".app.example.org/x", "", false},
	} {
		rp, err := WebOrigin(c.origin, la, bases)
		if (err == nil) != c.ok || rp != c.rp {
			t.Errorf("WebOrigin(%q) = %q, %v", c.origin, rp, err)
		}
	}
	if Base("https://App.Example.org:443/x") != "app.example.org" {
		t.Fatal("Base")
	}
}
