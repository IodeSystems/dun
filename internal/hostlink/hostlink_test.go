package hostlink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/relay"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/tunnel"
)

// secretMarker is plaintext that must never appear at the relay.
const secretMarker = "PLAINTEXT-NEVER-AT-THE-RELAY"

type logBuf struct {
	mu    sync.Mutex
	lines []string
}

func (l *logBuf) logf(f string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(f, a...))
}

func (l *logBuf) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// gateway is a stand-in for the host's gateway: it wants the token.
func gateway(t *testing.T, token string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "a token is required", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/agents":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"host":"box","agents":[{"name":"fake"}],"note":%q}`, secretMarker)
		case "/upload":
			b, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintf(w, "%s %d %s", r.Method, len(b), r.URL.RawQuery)
		case "/echo":
			up := websocket.Upgrader{}
			ws, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			for {
				typ, b, err := ws.ReadMessage()
				if err != nil {
					return
				}
				if ws.WriteMessage(typ, b) != nil {
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
}

type device struct {
	sign ed25519.PrivateKey
	kp   tunnel.Keypair
}

func newDevice(t *testing.T) device {
	_, s, _ := ed25519.GenerateKey(rand.Reader)
	kp, err := tunnel.GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	return device{s, kp}
}

func (d device) entry(prev []acpsys.Entry, op, kind string, key, dh []byte, name string) acpsys.Entry {
	last := prev[len(prev)-1]
	e := acpsys.Entry{System: last.System, Seq: uint64(len(prev)), Prev: last.Hash(), Op: op, Kind: kind, Key: key, DH: dh, Name: name, At: time.Now().UnixMilli()}
	e.Sign(d.sign)
	return e
}

var secret = []byte("an authenticator secret")

type world struct {
	relay  *httptest.Server
	rlog   *logBuf
	host   *acpsys.Host
	link   *Link
	hlog   *logBuf
	phone  device
	cancel context.CancelFunc
	now    time.Time
	sniff  *bytes.Buffer
	sniffM sync.Mutex
}

// setup starts a relay (an open one, or as rs makes it), a host in a
// system of one device (phone), and the host's link (as opts set it).
func setup(t *testing.T, opts ...func(*world, *Link)) *world {
	return setupRelay(t, nil, opts...)
}

func setupRelay(t *testing.T, mk func(logf func(string, ...any)) *relay.Server, opts ...func(*world, *Link)) *world {
	t.Helper()
	w := &world{rlog: &logBuf{}, hlog: &logBuf{}, sniff: &bytes.Buffer{}}
	if mk == nil {
		mk = relay.New
	}
	rs := mk(w.rlog.logf)
	rs.PublicURL = appOrigin // the app's address: not the one the host dials
	w.relay = httptest.NewServer(rs)
	t.Cleanup(w.relay.Close)
	gw := gateway(t, "tok")
	t.Cleanup(gw.Close)
	h, err := acpsys.OpenHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w.now = time.Now()
	h.SetClock(func() time.Time { return w.now })
	w.host = h
	w.phone = newDevice(t)
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	g := acpsys.Entry{System: id, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: w.phone.sign.Public().(ed25519.PublicKey), DH: w.phone.kp.Public, Name: "phone", SysName: "Personal", At: time.Now().UnixMilli()}
	g.Sign(w.phone.sign)
	add := w.phone.entry([]acpsys.Entry{g}, acpsys.OpAdd, acpsys.KindHost, h.Keys.SignPub(), h.Keys.DHPub(), "box")
	if _, err := h.Join([]acpsys.Entry{g, add}, secret, acpsys.HOTP(secret, acpsys.TOTPCounter(w.now)), w.relay.URL); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	t.Cleanup(cancel)
	l := &Link{Host: h, Relay: w.relay.URL, Gateway: gw.URL, Token: "tok", Origins: []string{extraOrigin}, Logf: w.hlog.logf}
	w.link = l
	for _, o := range opts {
		o(w, l)
	}
	go func() { _ = l.Run(ctx) }()
	testwait.Until(t, "the host to come up on the relay", 5*time.Second, l.Up)
	return w
}

// sniffConn records what the device receives from the relay, raw.
type sniffConn struct {
	*tunnel.WSConn
	w *world
}

func (c sniffConn) ReadMessage() ([]byte, error) {
	b, err := c.WSConn.ReadMessage()
	c.w.sniffM.Lock()
	c.w.sniff.Write(b)
	c.w.sniffM.Unlock()
	return b, err
}

func (c sniffConn) WriteMessage(b []byte) error {
	c.w.sniffM.Lock()
	c.w.sniff.Write(b)
	c.w.sniffM.Unlock()
	return c.WSConn.WriteMessage(b)
}

func (w *world) dial(t *testing.T, cl *tunnel.Client) *websocket.Conn {
	t.Helper()
	u := "ws" + strings.TrimPrefix(w.relay.URL, "http") + "/relay/dev/" + w.host.Keys.Mailbox()
	ws, _, err := websocket.DefaultDialer.Dial(u, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.Connect(sniffConn{tunnel.NewWSConn(ws), w}); err != nil {
		t.Fatal(err)
	}
	return ws
}

func next(t *testing.T, st *tunnel.Stream) tunnel.In {
	t.Helper()
	select {
	case in, ok := <-st.In:
		if !ok {
			t.Fatal("the stream closed")
		}
		return in
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
	return tunnel.In{}
}

func httpCall(t *testing.T, cl *tunnel.Client, method, path string, body []byte) (int, []byte) {
	t.Helper()
	st, err := cl.M.OpenStream(tunnel.OpenMsg{Kind: "http", Method: method, Path: path, Headers: map[string]string{"Content-Type": "application/json", "Cookie": "x=1"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) > 0 {
		_ = st.Data(true, body)
	}
	_ = st.End()
	in := next(t, st)
	if in.Op != tunnel.OpHead {
		t.Fatalf("got %+v, want head", in)
	}
	var h tunnel.HeadMsg
	_ = json.Unmarshal(in.Body, &h)
	var out []byte
	for {
		in := next(t, st)
		if in.Op == tunnel.OpEnd {
			st.Forget()
			return h.Status, out
		}
		if in.Op != tunnel.OpData {
			t.Fatalf("got %+v", in)
		}
		out = append(out, in.Body...)
	}
}

func TestThroughTheRelay(t *testing.T) {
	w := setup(t)
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	ws := w.dial(t, cl)

	status, body := httpCall(t, cl, "GET", "/agents", nil)
	if status != 200 || !strings.Contains(string(body), secretMarker) {
		t.Fatalf("/agents: %d %s", status, body)
	}
	big := bytes.Repeat([]byte(secretMarker), 20000)
	status, body = httpCall(t, cl, "POST", "/upload?x=1", big)
	if status != 200 || string(body) != fmt.Sprintf("POST %d x=1", len(big)) {
		t.Fatalf("/upload: %d %s", status, body)
	}
	// Not a path: refused.
	if status, _ := httpCall(t, cl, "GET", "http://elsewhere/x", nil); status != 400 {
		t.Fatalf("a full URL: %d, want 400", status)
	}

	st, err := cl.M.OpenStream(tunnel.OpenMsg{Kind: "ws", Path: "/echo"})
	if err != nil {
		t.Fatal(err)
	}
	if in := next(t, st); in.Op != tunnel.OpHead {
		t.Fatalf("ws head: %+v", in)
	}
	_ = st.Data(false, []byte(secretMarker+" 1"))
	if in := next(t, st); string(in.Body) != secretMarker+" 1" {
		t.Fatalf("echo: %q", in.Body)
	}

	// The device's connection drops; it reconnects and the session (and
	// the WebSocket inside it) carries on, frames sent meanwhile included.
	_ = ws.Close()
	testwait.Until(t, "the device's session to lose its transport", 0, func() bool { return !cl.S.Attached() })
	_ = st.Data(false, []byte(secretMarker+" 2"))
	id := cl.S.ID
	w.dial(t, cl)
	if cl.S.ID != id {
		t.Fatal("not resumed")
	}
	if in := next(t, st); string(in.Body) != secretMarker+" 2" {
		t.Fatalf("after reconnect: %q", in.Body)
	}

	// The relay never logged, nor carried, the plaintext.
	logs := w.rlog.all()
	if strings.Contains(logs, secretMarker) || strings.Contains(logs, "{") {
		t.Fatalf("the relay's log has content:\n%s", logs)
	}
	w.sniffM.Lock()
	raw := w.sniff.Bytes()
	w.sniffM.Unlock()
	if bytes.Contains(raw, []byte(secretMarker)) || bytes.Contains(raw, []byte("PLAINTEXT")) {
		t.Fatal("plaintext crossed the relay")
	}
	if len(raw) < len(big) {
		t.Fatalf("the sniffer saw %d bytes; it is not watching", len(raw))
	}
	t.Logf("the relay's log:\n%s", logs)
}

func TestStrangerRefused(t *testing.T) {
	w := setup(t)
	stranger := newDevice(t)
	cl := &tunnel.Client{Static: stranger.kp, HostStatic: w.host.Keys.DHPub()}
	u := "ws" + strings.TrimPrefix(w.relay.URL, "http") + "/relay/dev/" + w.host.Keys.Mailbox()
	ws, _, err := websocket.DefaultDialer.Dial(u, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.Connect(tunnel.NewWSConn(ws)); err == nil {
		t.Fatal("a device outside the system got in")
	}
}

func TestSystemChangeThroughTunnel(t *testing.T) {
	w := setup(t)
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl)
	status, body := httpCall(t, cl, "GET", "/_sys/list", nil)
	var list struct {
		Name    string         `json:"name"`
		Entries []acpsys.Entry `json:"entries"`
	}
	if status != 200 || json.Unmarshal(body, &list) != nil || list.Name != "Personal" || len(list.Entries) != 2 {
		t.Fatalf("/_sys/list: %d %s", status, body)
	}
	laptop := newDevice(t)
	e := w.phone.entry(list.Entries, acpsys.OpAdd, acpsys.KindDevice, laptop.sign.Public().(ed25519.PublicKey), laptop.kp.Public, "laptop")
	req := func(code string) (int, []byte) {
		b, _ := json.Marshal(map[string]any{"entry": e, "totp": code})
		return httpCall(t, cl, "POST", "/_sys/change", b)
	}
	if status, _ := req("000000"); status != 403 {
		t.Fatalf("a wrong code: %d", status)
	}
	w.now = w.now.Add(30 * time.Second)
	if status, body := req(acpsys.HOTP(secret, acpsys.TOTPCounter(w.now))); status != 200 {
		t.Fatalf("change: %d %s", status, body)
	}
	// The laptop now gets in.
	cl2 := &tunnel.Client{Static: laptop.kp, HostStatic: w.host.Keys.DHPub()}
	w.dial(t, cl2)
	if status, _ := httpCall(t, cl2, "GET", "/agents", nil); status != 200 {
		t.Fatal("the new device cannot reach the gateway")
	}
	// Removing it closes its session at once.
	_, body = httpCall(t, cl, "GET", "/_sys/list", nil)
	_ = json.Unmarshal(body, &list)
	rm := w.phone.entry(list.Entries, acpsys.OpRemove, acpsys.KindDevice, laptop.sign.Public().(ed25519.PublicKey), laptop.kp.Public, "laptop")
	e = rm
	w.now = w.now.Add(30 * time.Second)
	if status, body := req(acpsys.HOTP(secret, acpsys.TOTPCounter(w.now))); status != 200 {
		t.Fatalf("remove: %d %s", status, body)
	}
	testwait.Until(t, "the removed device's session to close", 3*time.Second, func() bool {
		closed, _ := cl2.S.Closed()
		return closed
	})
}
