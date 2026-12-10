package dundpeer

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Hello is what each side says first on a link, and answers at any v.
type Hello struct {
	Name  string `json:"name"`
	Build string `json:"build"`
	V     int    `json:"v"`
}

// Requests on a link. Stage 1 has only these two; stage 2 adds session
// commands and event streams (Manager.Handle).
const (
	ReqHello = "peer.hello"
	ReqPing  = "peer.ping"
)

// Handler answers one request type from a peer. Its result is the reply's
// body.
type Handler func(ctx context.Context, l *Link, body json.RawMessage) (any, error)

// ErrNeedsUpgrade: the peer speaks another protocol; only hello passes.
var ErrNeedsUpgrade = errors.New("linked, needs upgrade: the two dunds speak different protocol versions")

// ErrLinkClosed: the link went down before the reply came.
var ErrLinkClosed = errors.New("the link to the peer closed")

// Link is one authenticated connection to a paired dund. Either side sends
// requests on it.
type Link struct {
	m       *Manager
	key     string // the peer's key, base64: its identity in peers.json
	pub     ed25519.PublicKey
	conn    *websocket.Conn
	dialled bool // this side dialled
	addr    string

	wmu sync.Mutex

	mu    sync.Mutex
	next  uint64
	calls map[uint64]chan Envelope
	hello *Hello // the peer's, once said
	err   error  // why it closed

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

func newLink(m *Manager, conn *websocket.Conn, pub ed25519.PublicKey, dialled bool, addr string) *Link {
	ctx, cancel := context.WithCancel(m.ctx)
	return &Link{m: m, key: keyString(pub), pub: pub, conn: conn, dialled: dialled, addr: addr,
		calls: map[uint64]chan Envelope{}, ctx: ctx, cancel: cancel, done: make(chan struct{})}
}

// Done is closed when the link goes down.
func (l *Link) Done() <-chan struct{} { return l.done }

// Peer is the peer's record as it is now (its local name).
func (l *Link) Peer() Peer {
	p, _ := l.m.peerByKey(l.key)
	return p
}

// Remote is the peer's hello; nil before it has said one.
func (l *Link) Remote() *Hello {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.hello
}

// NeedsUpgrade: the peer said hello with another protocol version.
func (l *Link) NeedsUpgrade() bool {
	h := l.Remote()
	return h != nil && h.V != l.m.v
}

func (l *Link) setHello(h Hello) {
	l.mu.Lock()
	l.hello = &h
	l.mu.Unlock()
}

func (l *Link) write(e Envelope) error {
	l.wmu.Lock()
	defer l.wmu.Unlock()
	_ = l.conn.SetWriteDeadline(time.Now().Add(writeWait))
	return l.conn.WriteJSON(e)
}

// Call sends a request and waits for its reply's body. Only hello goes to
// a peer that needs an upgrade.
func (l *Link) Call(ctx context.Context, typ string, body any) (json.RawMessage, error) {
	if typ != ReqHello && l.NeedsUpgrade() {
		return nil, ErrNeedsUpgrade
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	ch := make(chan Envelope, 1)
	l.mu.Lock()
	l.next++
	id := l.next
	l.calls[id] = ch
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.calls, id)
		l.mu.Unlock()
	}()
	if err := l.write(Envelope{ID: id, Type: typ, Body: b}); err != nil {
		l.close(err)
		return nil, err
	}
	select {
	case r := <-ch:
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Body, nil
	case <-l.done:
		return nil, ErrLinkClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// run reads the link until it closes, and keeps it alive with pings. It
// says hello first.
func (l *Link) run() {
	defer l.close(nil)
	deadline := 2*l.m.pingEvery + writeWait
	_ = l.conn.SetReadDeadline(time.Now().Add(deadline))
	l.conn.SetPongHandler(func(string) error { return l.conn.SetReadDeadline(time.Now().Add(deadline)) })
	go l.pinger()
	go l.sayHello()
	for {
		var e Envelope
		if err := l.conn.ReadJSON(&e); err != nil {
			l.close(err)
			return
		}
		_ = l.conn.SetReadDeadline(time.Now().Add(deadline))
		switch {
		case e.Re != 0:
			l.mu.Lock()
			ch := l.calls[e.Re]
			l.mu.Unlock()
			if ch != nil {
				select {
				case ch <- e:
				default:
				}
			}
		case e.ID != 0:
			go l.answer(e)
		default:
			// A notice: none in stage 1.
		}
	}
}

func (l *Link) sayHello() {
	b, err := l.Call(l.ctx, ReqHello, l.m.hello())
	if err != nil {
		return
	}
	var h Hello
	if json.Unmarshal(b, &h) == nil {
		l.setHello(h)
		l.m.changed()
	}
}

func (l *Link) pinger() {
	t := time.NewTicker(l.m.pingEvery)
	defer t.Stop()
	for {
		select {
		case <-l.done:
			return
		case <-t.C:
			if err := l.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeWait)); err != nil {
				l.close(err)
				return
			}
		}
	}
}

// answer runs a request's handler and replies. Until the peer has said
// hello, and while it needs an upgrade, only hello is answered.
func (l *Link) answer(e Envelope) {
	r := Envelope{Re: e.ID}
	res, err := l.handle(e)
	if err == nil {
		r.Body, err = json.Marshal(res)
	}
	if err != nil {
		r.Body, r.Error = nil, err.Error()
	}
	if werr := l.write(r); werr != nil {
		l.close(werr)
	}
}

func (l *Link) handle(e Envelope) (any, error) {
	if e.Type == ReqHello {
		var h Hello
		if err := json.Unmarshal(e.Body, &h); err != nil {
			return nil, fmt.Errorf("hello: %w", err)
		}
		l.setHello(h)
		l.m.changed()
		return l.m.hello(), nil
	}
	if l.Remote() == nil {
		return nil, errors.New("say peer.hello first")
	}
	if l.NeedsUpgrade() {
		return nil, ErrNeedsUpgrade
	}
	h := l.m.handler(e.Type)
	if h == nil {
		return nil, fmt.Errorf("unknown request %q", e.Type)
	}
	return h(l.ctx, l, e.Body)
}

// close ends the link once; err is why (nil: asked to).
func (l *Link) close(err error) {
	l.once.Do(func() {
		l.mu.Lock()
		l.err = err
		l.mu.Unlock()
		l.cancel()
		l.wmu.Lock()
		_ = l.conn.SetWriteDeadline(time.Now().Add(time.Second))
		_ = l.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		l.wmu.Unlock()
		_ = l.conn.Close()
		close(l.done)
		l.m.linkDown(l)
	})
}

// Close takes the link down.
func (l *Link) Close() { l.close(nil) }
