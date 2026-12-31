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
	h := Guard(func() string { return la }, Apexes{"beta.example.org"}.With(), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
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
		{"x." + la + ".localhost:7477", "", 421},         // deeper than one label
		{"work.localhost:7477", "", 421},                 // no id
		{"localhost:7477", "", 204},                      // the apex: the landing page
		{la + ".beta.example.org", "", 204},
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
	none := Guard(func() string { return "" }, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = la + ".localhost"
	w := httptest.NewRecorder()
	none.ServeHTTP(w, r)
	if w.Code != 421 {
		t.Fatalf("a labelled request to a host in no system: %d", w.Code)
	}
}

func TestWebOrigin(t *testing.T) {
	bases := []string{"app.example.org", LocalBase("http://127.0.0.1:7477"), LocalBase("http://localhost:5173")}
	for _, c := range []struct {
		origin, rp string
		ok         bool
	}{
		{"http://" + la + ".localhost:7477", la + ".localhost", true},  // the host's own desk
		{"https://" + la + ".localhost:7477", la + ".localhost", true}, // the same port, behind TLS
		{"http://" + la + ".localhost:5173", la + ".localhost", true},  // an --origin on this machine
		// The same rpId on another local port: the passkey answers it, so
		// only the port refuses it (docs/desk-integrity.md).
		{"http://" + la + ".localhost:7478", "", false},
		{"http://" + la + ".localhost", "", false}, // port 80
		{"http://" + lb + ".localhost:7477", "", false},
		{"https://" + la + ".localhost", "", false}, // "localhost" is no app host here, whatever bases hold
		{"https://" + la + ".app.example.org", la + ".app.example.org", true},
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
	// With no local base, no loopback origin at all.
	if _, err := WebOrigin("http://"+la+".localhost:7477", la, []string{"localhost", "app.example.org"}); err == nil {
		t.Fatal("a loopback origin with no port to match")
	}
}

func TestLocalBase(t *testing.T) {
	for u, want := range map[string]string{
		"http://127.0.0.1:7477":     "localhost:7477",
		"http://[::1]:7477":         "localhost:7477",
		"http://localhost:5173/x":   "localhost:5173",
		"ws://localhost":            "localhost:80",
		"https://desk.localhost":    "localhost:443",
		"http://0.0.0.0:7477":       "localhost:7477",
		"https://app.example.org":   "",
		"http://192.168.1.160:7477": "",
		"":                          "",
	} {
		if got := LocalBase(u); got != want {
			t.Errorf("LocalBase(%q) = %q, want %q", u, got, want)
		}
	}
}

func TestOwnDesk(t *testing.T) {
	desk := "http://127.0.0.1:7477"
	for o, want := range map[string]bool{
		"http://" + la + ".localhost:7477":   true,
		"http://" + la + ".localhost:7477/":  true,
		"http://" + la + ".localhost:7478":   false, // another local port
		"https://" + la + ".localhost:7477":  false, // another scheme: another origin
		"http://" + lb + ".localhost:7477":   false,
		"https://" + la + ".app.example.org": false,
		"http://" + la + ".localhost":        false,
		"http://" + la + ".localhost:7477/x": false,
	} {
		if got := OwnDesk(o, la, desk); got != want {
			t.Errorf("OwnDesk(%q) = %v", o, got)
		}
	}
	if OwnDesk("http://"+la+".localhost:7477", la, "") || OwnDesk("http://"+la+".localhost:7477", "", desk) {
		t.Fatal("no desk, or no system: nothing is its own desk")
	}
}

func TestRoute(t *testing.T) {
	a := Apexes{"beta.dun.example.org", "app.dun.example.org"}.With()
	for _, c := range []struct {
		host, label        string
		landing, ok, isErr bool
	}{
		{"beta.dun.example.org", "", true, true, false},
		{la + ".beta.dun.example.org", la, false, true, false},
		{la + ".app.dun.example.org:443", la, false, true, false},
		{la + ".localhost:7477", la, false, true, false},
		{"a." + la + ".beta.dun.example.org", "", false, true, true},
		{"a.b.beta.dun.example.org", "", false, true, true},
		{"work.beta.dun.example.org", "", false, true, true},
		{"127.0.0.1:7600", "", false, false, false},
		{"evil.example", "", false, false, false},
		{"xbeta.dun.example.org", "", false, false, false},
	} {
		l, landing, ok, err := a.Route(c.host)
		if l != c.label || landing != c.landing || ok != c.ok || (err != nil) != c.isErr {
			t.Errorf("Route(%q) = %q %v %v %v", c.host, l, landing, ok, err)
		}
	}
}

func TestApp(t *testing.T) {
	// App asks no one about an id: an admitted system (la), one an
	// invite-only relay has not admitted, and a revoked one (lb, any id)
	// all get the same app, where the desk shows its fix.
	h := App(Apexes{"beta.dun.example.org"}.With(),
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200); _, _ = w.Write([]byte("app")) }))
	for _, c := range []struct {
		host, path string
		want       int
		body       string
	}{
		{"beta.dun.example.org", "/", 200, "app"},                  // the landing page
		{la + ".beta.dun.example.org", "/", 200, "app"},            // an admitted system
		{lb + ".beta.dun.example.org", "/", 200, "app"},            // not admitted, or revoked: the app, to redeem or forget
		{lb + ".beta.dun.example.org", "/assets/x.js", 200, "app"}, // and its files
		{"hzcheck.beta.dun.example.org", "/", 404, ""},             // no id
		{lb[:31] + "g.beta.dun.example.org", "/", 404, ""},         // not an id's shape
		{"hzcheck.beta.dun.example.org", "/healthz", 200, "ok\n"},  // the health check, any one label
		{lb + ".beta.dun.example.org", "/healthz", 200, "ok\n"},
		{"beta.dun.example.org", "/healthz", 200, "ok\n"},
		{"a.hzcheck.beta.dun.example.org", "/healthz", 421, ""}, // deeper: refused, health check or not
		{"a." + la + ".beta.dun.example.org", "/", 421, ""},
		{"127.0.0.1:7600", "/healthz", 200, "app"}, // under no apex: next decides
		{la + ".localhost:7600", "/", 200, "app"},
	} {
		r := httptest.NewRequest("GET", c.path, nil)
		r.Host = c.host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want || (c.body != "" && w.Body.String() != c.body) {
			t.Errorf("%s%s: %d %q, want %d", c.host, c.path, w.Code, w.Body.String(), c.want)
		}
		if c.path == "/healthz" && c.body == "ok\n" && w.Body.String() != "ok\n" {
			t.Errorf("/healthz says more than ok: %q", w.Body.String())
		}
	}
}
