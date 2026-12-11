// Package relay is dun-acp's hostless mode's relay (docs/relay.md): WebSocket
// mailboxes. A host dials out and claims its mailbox by signing a fresh
// challenge with its Ed25519 key; devices connect to the mailbox by its id;
// the relay forwards opaque frames between them. It also matches the two
// sides of a pairing by a short code's nameplate (pair.go). It holds no
// keys and sees no content: every frame it forwards is a Noise message (or
// a pairing message under a PAKE key), and it logs connections, never
// frames.
package relay

import (
	"crypto/ed25519"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
)

// Host link frames, binary: op (1 byte), channel (4, big-endian), payload.
const (
	OpOpen  = 1 // relay → host: a device connected on this channel
	OpData  = 2 // either way: a frame for the channel's other end
	OpClose = 3 // either way: the channel is gone
)

const linkHeader = 5

// MaxFrame bounds one forwarded frame: a Noise message is at most 65535
// bytes.
const MaxFrame = 65535

// ClaimLabel is what a host signs, before the relay's nonce, to claim its
// mailbox.
const ClaimLabel = "dun-relay-claim-v1\n"

var (
	pingEvery = 25 * time.Second
	readWait  = 60 * time.Second
	// deviceQueue: frames a device may fall behind before it is dropped (it
	// reconnects and its session resumes).
	deviceQueue = 512
	// hostQueue: frames the host may fall behind.
	hostQueue = 4096
	// maxChannels: devices on one mailbox at once.
	maxChannels = 256
	// maxMailboxes: hosts on the relay at once.
	maxMailboxes = 10000
)

//go:embed install.sh
var installScript []byte

// Server is the relay.
type Server struct {
	// Logf logs connections (never frames).
	Logf func(string, ...any)
	// Origins a browser page may connect from, beside the relay's own.
	Origins []string

	mu    sync.Mutex
	hosts map[string]*hostLink
	pairs *plates
}

// New makes a relay.
func New(logf func(string, ...any)) *Server {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Server{Logf: logf, hosts: map[string]*hostLink{}, pairs: newPlates()}
}

// ServeHTTP serves /relay/info, /relay/host, /relay/dev/<mailbox>,
// /relay/pair and /install.sh.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/relay/info":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"relay": 1, "hostless": true})
	case r.URL.Path == "/relay/host":
		s.serveHost(w, r)
	case strings.HasPrefix(r.URL.Path, "/relay/dev/"):
		s.serveDevice(w, r, strings.TrimPrefix(r.URL.Path, "/relay/dev/"))
	case r.URL.Path == "/relay/pair":
		s.servePair(w, r)
	case r.URL.Path == "/install.sh":
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(installScript)
	default:
		http.NotFound(w, r)
	}
}

// Handles reports whether path is the relay's.
func Handles(path string) bool {
	return strings.HasPrefix(path, "/relay/") || path == "/install.sh"
}

// InstallScript is install.sh.
func InstallScript() []byte { return installScript }

// originOK refuses a page from another site (a page anywhere could
// otherwise use a visitor's browser to take nameplates); a client that is
// not a browser sends no Origin.
func (s *Server) originOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, a := range s.Origins {
		if strings.EqualFold(strings.TrimRight(a, "/"), o) {
			return true
		}
	}
	return false
}

func (s *Server) upgrade(w http.ResponseWriter, r *http.Request) (*websocket.Conn, bool) {
	if !s.originOK(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return nil, false
	}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }} // checked above
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return nil, false
	}
	return ws, true
}

// keepAlive pings ws and extends its read deadline on each pong; it
// returns when done closes.
func keepAlive(ws *websocket.Conn, wmu *sync.Mutex, done <-chan struct{}) {
	_ = ws.SetReadDeadline(time.Now().Add(readWait))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(readWait)) })
	go func() {
		t := time.NewTicker(pingEvery)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				wmu.Lock()
				err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
				wmu.Unlock()
				if err != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()
}

// hostLink is a host's connection: its devices are channels on it.
type hostLink struct {
	s       *Server
	mailbox string
	ws      *websocket.Conn
	wmu     sync.Mutex
	out     chan []byte
	done    chan struct{}
	once    sync.Once

	mu    sync.Mutex
	chans map[uint32]*devLink
	next  uint32
}

func (h *hostLink) shut() {
	h.once.Do(func() {
		close(h.done)
		_ = h.ws.Close()
	})
}

func linkFrame(op byte, ch uint32, p []byte) []byte {
	b := make([]byte, linkHeader+len(p))
	b[0] = op
	binary.BigEndian.PutUint32(b[1:], ch)
	copy(b[linkHeader:], p)
	return b
}

// send queues a frame to the host; a host that falls hostQueue behind is
// dropped (it reconnects).
func (h *hostLink) send(b []byte) bool {
	select {
	case <-h.done:
		return false
	case h.out <- b:
		return true
	default:
		h.s.Logf("relay: host %s fell behind; dropping it", short(h.mailbox))
		h.shut()
		return false
	}
}

func (h *hostLink) writer() {
	for {
		select {
		case <-h.done:
			return
		case b := <-h.out:
			h.wmu.Lock()
			_ = h.ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
			err := h.ws.WriteMessage(websocket.BinaryMessage, b)
			h.wmu.Unlock()
			if err != nil {
				h.shut()
				return
			}
		}
	}
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// claim is the host's answer to the challenge.
type claim struct {
	T   string `json:"t"`
	Key string `json:"key"` // base64 Ed25519 public key
	Sig string `json:"sig"` // base64 signature over ClaimLabel + nonce
}

func (s *Server) serveHost(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.upgrade(w, r)
	if !ok {
		return
	}
	ws.SetReadLimit(MaxFrame + linkHeader)
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		_ = ws.Close()
		return
	}
	_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := ws.WriteJSON(map[string]string{"t": "challenge", "nonce": base64.StdEncoding.EncodeToString(nonce)}); err != nil {
		_ = ws.Close()
		return
	}
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	var c claim
	if err := ws.ReadJSON(&c); err != nil || c.T != "claim" {
		_ = ws.Close()
		return
	}
	key, err1 := base64.StdEncoding.DecodeString(c.Key)
	sig, err2 := base64.StdEncoding.DecodeString(c.Sig)
	if err1 != nil || err2 != nil || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize ||
		!ed25519.Verify(ed25519.PublicKey(key), append([]byte(ClaimLabel), nonce...), sig) {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4401, "bad claim"), time.Now().Add(time.Second))
		_ = ws.Close()
		s.Logf("relay: a host's claim did not verify")
		return
	}
	mb := acpsys.MailboxID(key)
	h := &hostLink{s: s, mailbox: mb, ws: ws, out: make(chan []byte, hostQueue), done: make(chan struct{}), chans: map[uint32]*devLink{}}
	s.mu.Lock()
	old := s.hosts[mb]
	if old == nil && len(s.hosts) >= maxMailboxes {
		s.mu.Unlock()
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4503, "relay full"), time.Now().Add(time.Second))
		_ = ws.Close()
		return
	}
	s.hosts[mb] = h
	s.mu.Unlock()
	if old != nil {
		old.shut() // the host reconnected; its old link is gone
	}
	_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := ws.WriteJSON(map[string]string{"t": "ok", "mailbox": mb}); err != nil {
		h.shut()
	}
	s.Logf("relay: host %s connected", short(mb))
	go h.writer()
	keepAlive(ws, &h.wmu, h.done)
	defer func() {
		h.shut()
		s.mu.Lock()
		if s.hosts[mb] == h {
			delete(s.hosts, mb)
		}
		s.mu.Unlock()
		h.mu.Lock()
		chans := h.chans
		h.chans = map[uint32]*devLink{}
		h.mu.Unlock()
		for _, d := range chans {
			d.shut()
		}
		s.Logf("relay: host %s gone", short(mb))
	}()
	for {
		typ, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		if typ != websocket.BinaryMessage || len(b) < linkHeader {
			return
		}
		ch := binary.BigEndian.Uint32(b[1:])
		h.mu.Lock()
		d := h.chans[ch]
		h.mu.Unlock()
		switch b[0] {
		case OpData:
			if d != nil {
				d.send(b[linkHeader:])
			}
		case OpClose:
			if d != nil {
				d.closeAfterQueued()
			}
		default:
			return
		}
	}
}

// devLink is a device's connection: a channel on its host's link.
type devLink struct {
	h    *hostLink
	ch   uint32
	ws   *websocket.Conn
	wmu  sync.Mutex
	out  chan []byte
	done chan struct{}
	once sync.Once
	in   atomic.Int64 // bytes, both ways, for the close log line
	outN atomic.Int64
}

func (d *devLink) shut() {
	d.once.Do(func() {
		close(d.done)
		_ = d.ws.Close()
	})
}

// closeAfterQueued closes the device's connection once the frames queued
// before it are written: the host's last word (a session's close) arrives.
func (d *devLink) closeAfterQueued() {
	select {
	case <-d.done:
	case d.out <- nil:
	default:
		d.shut()
	}
}

func (d *devLink) send(p []byte) {
	b := append([]byte(nil), p...)
	select {
	case <-d.done:
	case d.out <- b:
	default:
		d.h.s.Logf("relay: a device on %s fell behind; dropping it", short(d.h.mailbox))
		d.shut()
	}
}

func (d *devLink) writer() {
	for {
		select {
		case <-d.done:
			return
		case b := <-d.out:
			if b == nil {
				d.wmu.Lock()
				_ = d.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
				d.wmu.Unlock()
				d.shut()
				return
			}
			d.wmu.Lock()
			_ = d.ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
			err := d.ws.WriteMessage(websocket.BinaryMessage, b)
			d.wmu.Unlock()
			if err != nil {
				d.shut()
				return
			}
			d.outN.Add(int64(len(b)))
		}
	}
}

// ErrNoHost: the mailbox's host is not connected.
var ErrNoHost = errors.New("relay: the host is not connected")

func (s *Server) serveDevice(w http.ResponseWriter, r *http.Request, mb string) {
	if len(mb) != 32 || strings.Trim(mb, "0123456789abcdef") != "" {
		http.NotFound(w, r)
		return
	}
	ws, ok := s.upgrade(w, r)
	if !ok {
		return
	}
	ws.SetReadLimit(MaxFrame)
	s.mu.Lock()
	h := s.hosts[mb]
	s.mu.Unlock()
	if h == nil {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4404, "host offline"), time.Now().Add(time.Second))
		_ = ws.Close()
		return
	}
	d := &devLink{h: h, ws: ws, out: make(chan []byte, deviceQueue), done: make(chan struct{})}
	h.mu.Lock()
	if len(h.chans) >= maxChannels {
		h.mu.Unlock()
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4429, "too many devices"), time.Now().Add(time.Second))
		_ = ws.Close()
		return
	}
	h.next++
	d.ch = h.next
	h.chans[d.ch] = d
	h.mu.Unlock()
	if !h.send(linkFrame(OpOpen, d.ch, nil)) {
		d.shut()
	}
	s.Logf("relay: device channel %d on %s opened", d.ch, short(mb))
	go d.writer()
	keepAlive(ws, &d.wmu, d.done)
	defer func() {
		d.shut()
		h.mu.Lock()
		if h.chans[d.ch] == d {
			delete(h.chans, d.ch)
		}
		h.mu.Unlock()
		h.send(linkFrame(OpClose, d.ch, nil))
		s.Logf("relay: device channel %d on %s closed (%d bytes in, %d out)", d.ch, short(mb), d.in.Load(), d.outN.Load())
	}()
	go func() {
		<-d.done
		_ = ws.Close()
	}()
	for {
		typ, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		if typ != websocket.BinaryMessage {
			return
		}
		d.in.Add(int64(len(b)))
		if !h.send(linkFrame(OpData, d.ch, b)) {
			return
		}
	}
}
