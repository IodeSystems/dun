package hostlink

// The direct path on the same machine (docs/relay.md "As built (direct:
// loopback)"): besides the relay, a host listens on loopback (127.0.0.1
// and ::1, one port) for the same tunnel a device speaks through the
// relay. A browser on this machine (the app, an https page) opens
// ws://127.0.0.1:<port>/tunnel/<nonce> and runs the same Noise_IK
// handshake; the host's tunnel.Server is the relay path's, so a session
// moves between the two by resuming. Being local earns nothing: only a
// device on the system's list gets past the handshake. The port and the
// nonce reach devices only inside the tunnel (/_sys/paths), never the
// relay in plaintext.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/dun/internal/tunnel"
)

// maxDirectPending bounds the direct handshakes in progress at once: a
// local process that floods the port cannot hold more.
const maxDirectPending = 32

// Paths is what /_sys/paths tells a device: this host's direct addresses,
// and its release.
type Paths struct {
	V        int       `json:"v"`
	Loopback *Loopback `json:"loopback,omitempty"`
	Version  string    `json:"version,omitempty"`
	Release  bool      `json:"release"`
	// OS is the host's (runtime.GOOS): the app keeps it, to show the
	// restart line for that OS when the host is down.
	OS string `json:"os,omitempty"`
	// WebRTC says the host answers offers at /_sys/rtc (rtc.go).
	WebRTC *WebRTC `json:"webrtc,omitempty"`
}

// WebRTC is the direct path over WebRTC, as /_sys/paths announces it.
type WebRTC struct {
	V int `json:"v"`
}

// Loopback is the direct listener's address on this machine.
type Loopback struct {
	Port int `json:"port"`
	// Nonce names this run of the host: the listener's path, so an
	// address kept from an earlier run gets a 404, not a handshake.
	Nonce string   `json:"nonce"`
	Hosts []string `json:"hosts"` // the loopback addresses it listens on
}

type direct struct {
	l     *Link
	nonce string
	port  int
	hosts []string
	lns   []net.Listener
	srvs  []*http.Server
	sem   chan struct{}

	mu     sync.Mutex
	public string // the relay's public origin (/relay/info), learnt when it answers
}

func randomNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// startDirect listens on loopback: port 0 picks one. It serves until close.
func (l *Link) startDirect(port int) (*direct, error) {
	d := &direct{l: l, nonce: randomNonce(), sem: make(chan struct{}, maxDirectPending)}
	ln4, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	d.port = ln4.Addr().(*net.TCPAddr).Port
	d.lns = append(d.lns, ln4)
	d.hosts = append(d.hosts, "127.0.0.1")
	if ln6, err := net.Listen("tcp6", net.JoinHostPort("::1", strconv.Itoa(d.port))); err == nil {
		d.lns = append(d.lns, ln6)
		d.hosts = append(d.hosts, "::1")
	}
	for _, ln := range d.lns {
		srv := &http.Server{Handler: d, ReadHeaderTimeout: 10 * time.Second}
		d.srvs = append(d.srvs, srv)
		go func() { _ = srv.Serve(ln) }()
	}
	return d, nil
}

func (d *direct) close() {
	for _, s := range d.srvs {
		_ = s.Close()
	}
}

func (d *direct) loopback() *Loopback {
	return &Loopback{Port: d.port, Nonce: d.nonce, Hosts: append([]string(nil), d.hosts...)}
}

// origin is u's origin, scheme://host[:port], lowercased; "" if u is not
// an http(s) URL.
func origin(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
		return ""
	}
	return strings.ToLower(p.Scheme + "://" + p.Host)
}

// allowed says whether a page at o may open the direct path: the app's
// origins, which are the relay the host dials, the public URL that relay
// reports, and any the host was given (serve --origin).
//
// A system's own origin (docs/relay.md "One origin per system") is one of
// those with this system's label in front, or <label>.localhost; another
// system's label is refused whatever follows it.
func (d *direct) allowed(o string) bool {
	o = origin(o)
	if o == "" {
		return false
	}
	if u, err := url.Parse(o); err == nil {
		if label, base, ok := sysorigin.Split(u.Host); ok {
			if label != d.l.Host.Label() {
				return false
			}
			if base == "localhost" {
				return true
			}
			_, err := sysorigin.WebOrigin(o, label, d.l.bases())
			return err == nil
		}
	}
	d.mu.Lock()
	pub := d.public
	d.mu.Unlock()
	if o == origin(d.l.Relay) || (pub != "" && o == pub) {
		return true
	}
	for _, a := range d.l.Origins {
		if o == origin(a) {
			return true
		}
	}
	return false
}

// loopbackHost says whether a request's Host names loopback: a page that
// rebinds its own name to 127.0.0.1 is refused before its Origin is read.
func loopbackHost(h string) bool {
	host, _, err := net.SplitHostPort(h)
	if err != nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// learnInfo asks the relay for its public URL (the app's origin when the
// host dials the relay by another address: a LAN address, a proxy) and its
// STUN servers (the WebRTC path's, when serve --stun names none).
func (l *Link) learnInfo(ctx context.Context) {
	u, err := url.JoinPath(l.Relay, "/relay/info")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var info struct {
		Public string   `json:"public"`
		STUN   []string `json:"stun"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info) != nil {
		return
	}
	if o := origin(info.Public); o != "" {
		l.mu.Lock()
		l.public = o
		l.mu.Unlock()
		if d := l.directPath(); d != nil {
			d.mu.Lock()
			d.public = o
			d.mu.Unlock()
		}
	}
	var stun []string
	for _, s := range info.STUN {
		if strings.HasPrefix(s, "stun:") && len(s) < 256 && len(stun) < 4 {
			stun = append(stun, s)
		}
	}
	l.mu.Lock()
	l.relaySTUN = stun
	l.mu.Unlock()
}

var errNotLoopback = errors.New("not a loopback host")

func (d *direct) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !loopbackHost(r.Host) {
		http.Error(w, errNotLoopback.Error(), http.StatusForbidden)
		return
	}
	o := r.Header.Get("Origin")
	h := w.Header()
	h.Add("Vary", "Origin")
	if r.Method == http.MethodOptions {
		// A preflight: Chrome's Private Network Access asked for one before
		// Local Network Access replaced it; answering costs nothing.
		h.Add("Vary", "Access-Control-Request-Private-Network")
		if o == "" || !d.allowed(o) {
			http.Error(w, "this origin may not use the direct path", http.StatusForbidden)
			return
		}
		h.Set("Access-Control-Allow-Origin", o)
		h.Set("Access-Control-Allow-Methods", "GET")
		if rh := r.Header.Get("Access-Control-Request-Headers"); rh != "" {
			h.Set("Access-Control-Allow-Headers", rh)
		}
		if strings.EqualFold(r.Header.Get("Access-Control-Request-Private-Network"), "true") {
			h.Set("Access-Control-Allow-Private-Network", "true")
		}
		h.Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// A browser always sends Origin; a page's must be the app's. A client
	// with none (a tool, a test) is not a page, and meets the handshake.
	if o != "" && !d.allowed(o) {
		http.Error(w, "this origin may not use the direct path", http.StatusForbidden)
		return
	}
	if o != "" {
		h.Set("Access-Control-Allow-Origin", o)
	}
	if r.URL.Path != "/tunnel/"+d.nonce {
		http.NotFound(w, r)
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		http.Error(w, "a WebSocket upgrade is required", http.StatusUpgradeRequired)
		return
	}
	select {
	case d.sem <- struct{}{}:
	default:
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}
	defer func() { <-d.sem }()
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }} // checked above
	var rh http.Header
	if o != "" {
		rh = http.Header{"Access-Control-Allow-Origin": {o}}
	}
	ws, err := up.Upgrade(w, r, rh)
	if err != nil {
		return
	}
	c := tunnel.NewWSConn(ws)
	if err := d.l.srv.Serve(c); err != nil {
		_ = c.Close()
		d.l.Logf("dun-acp: a direct (loopback) tunnel handshake failed: %v", err)
	}
}
