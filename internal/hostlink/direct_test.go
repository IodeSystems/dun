package hostlink

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/tunnel"
)

const (
	appOrigin   = "https://app.example.test"
	extraOrigin = "https://desk.example.test"
)

// directURL is the loopback address the host announced, with its path.
func (w *world) directURL(t *testing.T, host string) string {
	t.Helper()
	lb := w.link.DirectAddr()
	if lb == nil {
		t.Fatal("no direct path")
	}
	return "ws://" + host + ":" + strconv.Itoa(lb.Port) + "/tunnel/" + lb.Nonce
}

func dialDirect(t *testing.T, u, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	h := http.Header{}
	if origin != "" {
		h.Set("Origin", origin)
	}
	return websocket.DefaultDialer.Dial(u, h)
}

// waitPublic waits until the host has learnt the relay's public URL.
func (w *world) waitPublic(t *testing.T) {
	t.Helper()
	testwait.Until(t, "the host to learn the relay's public URL", 5*time.Second, func() bool {
		d := w.link.directPath()
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.public == appOrigin
	})
}

func TestDirectMembersOnly(t *testing.T) {
	w := setup(t)
	w.waitPublic(t)
	u := w.directURL(t, "127.0.0.1")

	// A member gets in, from the app's page, on both loopback addresses.
	for _, host := range []string{"127.0.0.1", "[::1]"} {
		if host == "[::1]" && len(w.link.DirectAddr().Hosts) < 2 {
			t.Log("no ::1 on this machine")
			continue
		}
		ws, _, err := dialDirect(t, w.directURL(t, host), appOrigin)
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
		if err := cl.Connect(tunnel.NewWSConn(ws)); err != nil {
			t.Fatalf("%s: a member was refused: %v", host, err)
		}
		if status, body := httpCall(t, cl, "GET", "/agents", nil); status != 200 || !strings.Contains(string(body), secretMarker) {
			t.Fatalf("%s: /agents over the direct path: %d %s", host, status, body)
		}
		cl.S.Close(nil)
	}

	// A key not on the list: being local earns nothing.
	stranger := newDevice(t)
	ws, _, err := dialDirect(t, u, appOrigin)
	if err != nil {
		t.Fatal(err)
	}
	cl := &tunnel.Client{Static: stranger.kp, HostStatic: w.host.Keys.DHPub()}
	if err := cl.Connect(tunnel.NewWSConn(ws)); err == nil {
		t.Fatal("a device outside the system got in on loopback")
	}

	// Garbage instead of a handshake: the connection closes.
	ws, _, err = dialDirect(t, u, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = ws.WriteMessage(websocket.BinaryMessage, bytes.Repeat([]byte{0x42}, 200))
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("garbage got an answer")
	} else if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
		t.Fatal("garbage: the host kept the connection open")
	}
	// Text instead of a handshake, likewise.
	ws, _, _ = dialDirect(t, u, "")
	_ = ws.WriteMessage(websocket.TextMessage, []byte(`{"hello":1}`))
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("text got an answer")
	}

	// A stale nonce (an earlier run's address) is a 404, before any handshake.
	if _, resp, err := dialDirect(t, strings.Replace(u, "/tunnel/", "/tunnel/x", 1), appOrigin); err == nil || resp == nil || resp.StatusCode != 404 {
		t.Fatalf("a stale nonce: %v %v", err, resp)
	}
	// Plain HTTP on the tunnel's path: an upgrade is required.
	resp, err := http.Get("http" + strings.TrimPrefix(u, "ws"))
	if err != nil || resp.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("plain GET: %v %v", err, resp)
	}
	resp.Body.Close()
	if !strings.Contains(w.hlog.all(), "direct (loopback) tunnel handshake failed") {
		t.Fatalf("the host's log does not say the handshakes failed:\n%s", w.hlog.all())
	}
}

func TestDirectOrigins(t *testing.T) {
	w := setup(t)
	w.waitPublic(t)
	u := w.directURL(t, "127.0.0.1")
	for _, tc := range []struct {
		origin string
		ok     bool
	}{
		{appOrigin, true},                    // the relay's public URL
		{strings.ToUpper(appOrigin), true},   // origins are case-insensitive
		{w.relay.URL, true},                  // the address the host dials
		{extraOrigin, true},                  // serve --origin
		{"https://evil.example", false},      // any other page
		{"null", false},                      // a sandboxed page
		{appOrigin + ".evil.example", false}, // a lookalike
		{"http://app.example.test", false},   // the app's host on another scheme
		{"https://app.example.test:8443", false},
	} {
		ws, resp, err := dialDirect(t, u, tc.origin)
		if tc.ok {
			if err != nil {
				t.Errorf("%s: refused: %v", tc.origin, err)
				continue
			}
			if got := resp.Header.Get("Access-Control-Allow-Origin"); got != tc.origin {
				t.Errorf("%s: Access-Control-Allow-Origin %q", tc.origin, got)
			}
			ws.Close()
		} else if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: not refused: %v %v", tc.origin, err, resp)
		}
	}

	// A page whose name rebinds to 127.0.0.1: refused by its Host.
	req, _ := http.NewRequest(http.MethodGet, "http"+strings.TrimPrefix(u, "ws"), nil)
	req.Host = "rebind.example:" + strconv.Itoa(w.link.DirectAddr().Port)
	req.Header.Set("Origin", appOrigin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a rebound name: %v %v", err, resp)
	}
	resp.Body.Close()
}

func TestDirectPreflight(t *testing.T) {
	w := setup(t)
	w.waitPublic(t)
	u := "http" + strings.TrimPrefix(w.directURL(t, "127.0.0.1"), "ws")
	preflight := func(origin string) *http.Response {
		req, _ := http.NewRequest(http.MethodOptions, u, nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", "GET")
		req.Header.Set("Access-Control-Request-Private-Network", "true")
		req.Header.Set("Access-Control-Request-Headers", "sec-websocket-protocol")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	resp := preflight(appOrigin)
	h := resp.Header
	if resp.StatusCode != http.StatusNoContent ||
		h.Get("Access-Control-Allow-Origin") != appOrigin ||
		h.Get("Access-Control-Allow-Private-Network") != "true" ||
		h.Get("Access-Control-Allow-Methods") != "GET" ||
		h.Get("Access-Control-Allow-Headers") != "sec-websocket-protocol" ||
		!strings.Contains(strings.Join(h.Values("Vary"), ","), "Origin") {
		t.Fatalf("the app's preflight: %d %v", resp.StatusCode, h)
	}
	resp = preflight("https://evil.example")
	if resp.StatusCode != http.StatusForbidden || resp.Header.Get("Access-Control-Allow-Origin") != "" || resp.Header.Get("Access-Control-Allow-Private-Network") != "" {
		t.Fatalf("another origin's preflight: %d %v", resp.StatusCode, resp.Header)
	}
}

// The address goes to devices inside the tunnel only: the relay neither
// carries it in plaintext nor logs it.
func TestDirectAnnouncedInsideTheTunnel(t *testing.T) {
	w := setup(t)
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	status, body := httpCall(t, cl, "GET", "/_sys/paths", nil)
	var p Paths
	if status != 200 || json.Unmarshal(body, &p) != nil || p.V != 1 || p.Loopback == nil {
		t.Fatalf("/_sys/paths: %d %s", status, body)
	}
	lb := w.link.DirectAddr()
	if p.Loopback.Port != lb.Port || p.Loopback.Nonce != lb.Nonce || p.Loopback.Hosts[0] != "127.0.0.1" {
		t.Fatalf("announced %+v, listening on %+v", p.Loopback, lb)
	}
	w.sniffM.Lock()
	raw := append([]byte(nil), w.sniff.Bytes()...)
	w.sniffM.Unlock()
	for _, s := range []string{lb.Nonce, `"port"`, "loopback", "127.0.0.1"} {
		if bytes.Contains(raw, []byte(s)) {
			t.Fatalf("%q crossed the relay in plaintext", s)
		}
	}
	if logs := w.rlog.all(); strings.Contains(logs, lb.Nonce) || strings.Contains(logs, strconv.Itoa(lb.Port)) {
		t.Fatalf("the relay's log names the direct address:\n%s", logs)
	}
	// Off: no address.
	w.link.mu.Lock()
	d := w.link.direct
	w.link.direct = nil
	w.link.mu.Unlock()
	_, body = httpCall(t, cl, "GET", "/_sys/paths", nil)
	w.link.mu.Lock()
	w.link.direct = d
	w.link.mu.Unlock()
	if strings.Contains(string(body), "loopback") {
		t.Fatalf("an off direct path announced: %s", body)
	}
}

// A session moves from the relay to the direct path and back, its
// WebSocket stream carrying on: the resume a reconnect uses.
func TestDirectMovesTheSession(t *testing.T) {
	w := setup(t)
	w.waitPublic(t) // the app's origin is allowed once the host has asked the relay
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	st, err := cl.M.OpenStream(tunnel.OpenMsg{Kind: "ws", Path: "/echo"})
	if err != nil {
		t.Fatal(err)
	}
	if in := next(t, st); in.Op != tunnel.OpHead {
		t.Fatalf("ws head: %+v", in)
	}
	echo := func(s string) {
		t.Helper()
		_ = st.Data(false, []byte(s))
		if in := next(t, st); string(in.Body) != s {
			t.Fatalf("echo %q: got %q", s, in.Body)
		}
	}
	echo("on the relay")
	id := cl.S.ID

	w.sniffM.Lock()
	before := w.sniff.Len()
	w.sniffM.Unlock()
	ws, _, err := dialDirect(t, w.directURL(t, "127.0.0.1"), appOrigin)
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.Connect(tunnel.NewWSConn(ws)); err != nil {
		t.Fatal(err)
	}
	if cl.S.ID != id {
		t.Fatal("the direct path started a new session")
	}
	echo("direct")
	_ = st.Data(false, bytes.Repeat([]byte("x"), 100000))
	if in := next(t, st); len(in.Body) != 100000 {
		t.Fatalf("a big message: %d", len(in.Body))
	}
	w.sniffM.Lock()
	after := w.sniff.Len()
	w.sniffM.Unlock()
	if after != before {
		t.Fatalf("%d bytes crossed the relay while the session was direct", after-before)
	}

	// The direct path drops; a frame is sent meanwhile; the session goes
	// back through the relay with the frame.
	_ = ws.Close()
	testwait.Until(t, "the session to lose the direct path", 0, func() bool { return !cl.S.Attached() })
	_ = st.Data(false, []byte("in between"))
	w.dial(t, cl)
	if cl.S.ID != id {
		t.Fatal("falling back started a new session")
	}
	if in := next(t, st); string(in.Body) != "in between" {
		t.Fatalf("after falling back: %q", in.Body)
	}
	echo("relayed again")
}
