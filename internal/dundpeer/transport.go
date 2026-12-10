package dundpeer

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Transports (docs/multi-host.md, ground rule 3). A transport carries
// messages between two dunds and nothing else: identity, the handshake,
// sealing and the envelope sit above it and are the same on every one.
//
//   - Dial: Transport.Dial opens a Conn to a candidate (candidates.go).
//   - Listen: whatever a transport accepts it hands to Manager.Accept, which
//     runs the dialled side's handshake on it. /peer on dund's HTTP
//     listener (ServeHTTP) is the WebSocket transport's listener; a stream
//     a hub forwards here is the hub transport's (forward.go).
//
// The transports: WebSocket over TCP (ws, and wss through a proxy that
// ends TLS) for the kinds lan, public, overlay and tunnel; hub, a stream
// forwarded by a peer both ends are linked to (forward.go); relay, the same
// forwarded framing through a dund that holds no sessions (planned: only
// its seam is here). QUIC over a punched UDP path would be one more
// Transport whose Conn is a QUIC stream.

// Conn is one connection as a transport carries it: whole messages, in
// order, both ways. Only one goroutine writes at a time (the caller
// serialises); one reads.
type Conn interface {
	ReadMsg() ([]byte, error)
	WriteMsg([]byte) error
	SetReadDeadline(time.Time) error
	Close() error
	// RemoteAddr is where it comes from, as shown and as the pairing rate
	// limit counts it: an address, or "via <hub>".
	RemoteAddr() string
}

// Transport dials one or more kinds of candidate. to is the peer's key:
// the WebSocket transport does not need it (the handshake checks it); a
// forwarded one asks the hub for it.
type Transport interface {
	Dial(ctx context.Context, c Candidate, to ed25519.PublicKey) (Conn, error)
}

// ── WebSocket over TCP ─────────────────────────────────────────────

type wsConn struct {
	c    *websocket.Conn
	addr string
}

// WSConn is c as a Conn (the WebSocket transport's, and tests'). Its read
// limit starts at hsMaxMsg: until the handshake is over a larger message
// is refused from its header, before it is read; finishHS raises it to
// maxFrame.
func WSConn(c *websocket.Conn, addr string) Conn {
	c.SetReadLimit(hsMaxMsg)
	return &wsConn{c: c, addr: addr}
}

// SetReadLimit is the largest message the next reads take.
func (w *wsConn) SetReadLimit(n int64) { w.c.SetReadLimit(n) }

func (w *wsConn) ReadMsg() ([]byte, error) {
	_, b, err := w.c.ReadMessage()
	return b, err
}

func (w *wsConn) WriteMsg(b []byte) error {
	_ = w.c.SetWriteDeadline(time.Now().Add(writeWait))
	return w.c.WriteMessage(websocket.BinaryMessage, b)
}

func (w *wsConn) SetReadDeadline(t time.Time) error { return w.c.SetReadDeadline(t) }
func (w *wsConn) RemoteAddr() string                { return w.addr }

func (w *wsConn) Close() error {
	// WriteControl, unlike WriteMessage, may run beside a writer.
	_ = w.c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	return w.c.Close()
}

// wsTransport dials ws(s)://addr/peer. Behind a reverse proxy on 443 (hz,
// cloudflared) the candidate is the https URL; the proxy ends TLS, which
// the link never relies on.
type wsTransport struct{}

func (wsTransport) Dial(ctx context.Context, c Candidate, _ ed25519.PublicKey) (Conn, error) {
	u, err := peerURL(c.Addr)
	if err != nil {
		return nil, err
	}
	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, u, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", u, err)
	}
	return WSConn(conn, c.Addr), nil
}

// peerURL is ws://addr/peer; addr may be host:port or a URL.
func peerURL(addr string) (string, error) {
	in := addr
	if !strings.Contains(addr, "://") {
		addr = "ws://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q: want host:port", in)
	}
	switch u.Scheme {
	case "http", "ws":
		u.Scheme = "ws"
	case "https", "wss":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("%q: want host:port, or an http(s) or ws(s) URL", in)
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/peer"
	return u.String(), nil
}

// ── relay: the seam ────────────────────────────────────────────────

// ErrRelayPlanned: the relay transport is a seam in stage 2a. A relay is
// a hub that holds no sessions: a dund-like process behind a reverse proxy
// on 443 (WebSocket, TLS ended by the proxy) that admits dunds by their
// ed25519 keys (an optional allowlist keeps it private), links to each one
// with the same handshake and sealing, and forwards only already-sealed
// streams with the hub's fwd.* framing (forward.go). Dialling one will be:
// link to the relay (its candidate's Addr and Via key), then fwd.open to
// the peer's key, exactly as through a hub.
var ErrRelayPlanned = errors.New("relay transport: planned, not built yet (docs/multi-host.md, Bridges)")

type relayTransport struct{}

func (relayTransport) Dial(context.Context, Candidate, ed25519.PublicKey) (Conn, error) {
	return nil, ErrRelayPlanned
}

// ── a Conn with its close said once ────────────────────────────────

// msgQueue is the read side of a Conn fed by someone else (a forwarded
// stream): bounded in messages and in bytes (fwdQueueMax), with a read
// deadline.
type msgQueue struct {
	mu       sync.Mutex
	in       chan []byte
	size     int // bytes queued
	done     chan struct{}
	err      error
	deadline time.Time
	once     sync.Once
}

func newMsgQueue(n int) *msgQueue {
	return &msgQueue{in: make(chan []byte, n), done: make(chan struct{})}
}

// put queues b; false when the queue is full (the reader is too slow) or
// closed.
func (q *msgQueue) put(b []byte) bool {
	select {
	case <-q.done:
		return false
	default:
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.size+len(b) > fwdQueueMax {
		return false
	}
	select {
	case q.in <- b:
		q.size += len(b)
		return true
	default:
		return false
	}
}

func (q *msgQueue) took(b []byte) []byte {
	q.mu.Lock()
	q.size -= len(b)
	q.mu.Unlock()
	return b
}

func (q *msgQueue) read() ([]byte, error) {
	q.mu.Lock()
	dl := q.deadline
	q.mu.Unlock()
	var tc <-chan time.Time
	if !dl.IsZero() {
		t := time.NewTimer(time.Until(dl))
		defer t.Stop()
		tc = t.C
	}
	select {
	case b := <-q.in:
		return q.took(b), nil
	case <-q.done:
		select {
		case b := <-q.in:
			return q.took(b), nil
		default:
		}
		return nil, q.err
	case <-tc:
		return nil, errors.New("read deadline passed")
	}
}

func (q *msgQueue) setDeadline(t time.Time) {
	q.mu.Lock()
	q.deadline = t
	q.mu.Unlock()
}

func (q *msgQueue) close(err error) {
	q.once.Do(func() {
		if err == nil {
			err = errors.New("closed")
		}
		q.err = err
		close(q.done)
	})
}
