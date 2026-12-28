package dundpeer

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Hub forwarding (docs/multi-host.md). A dund linked to both A and C
// carries an A↔C connection as an opaque stream: A's frames to C go on the
// sealed A–hub link as fwd.data, and on the sealed hub–C link the same
// way. What the stream carries is A and C's own handshake, then frames
// sealed with their own keys: the hub sees the handshake's public values
// (names, keys, nonces), never a link's plaintext, and a pairing through
// it still needs the code typed (the code commits to both ends' keys, so a
// hub that swaps one shows two codes).
//
// The framing is the relay's too: a relay is a hub that holds no sessions.
//
//	A → hub  fwd.open {to: C's key, s}          a request; s is A's stream id on the A–hub link
//	hub → C  fwd.open {from: A's key, s}        a request; C answers it once it takes the stream
//	either   fwd.data {s, own, d}               a notice: d is one message of the stream
//	either   fwd.close {s, own, error}          a notice: the stream is over
//
// A stream id is chosen by the side that opened the stream on that link;
// own says the sender of the frame chose it, so the two sides' ids never
// meet. Policy: the hub forwards only between two peers it is paired with
// and linked to, only when the opener names the other by key, and only
// when the other takes the stream (its answer to fwd.open: it takes one
// from a peer, or for pairing, which its person must approve). Each peer
// may open fwdOpensMax streams a minute and hold fwdStreamsMax at once;
// the far end holds each hub to the same (fwdTake), whatever opener the
// hub names. A message on a stream is at most maxFwdData.

// The hub's requests (registry.go): fwd.open opens a forwarded stream;
// peer.list is the hub's linked peers, for pairing through it.
var (
	ReqFwdOpen  = NewRequest[fwdOpenBody, struct{}]("fwd.open", ClassControl, ReplyCached)
	ReqPeerList = NewRequest[struct{}, []HubPeer]("peer.list", ClassControl, RunsAgain)
)

const (
	fwdData  = "fwd.data"
	fwdClose = "fwd.close"

	fwdOpensMax   = 30
	fwdStreamsMax = 16
	fwdQueue      = 256
)

type fwdOpenBody struct {
	To   string `json:"to,omitempty"`
	From string `json:"from,omitempty"`
	S    uint64 `json:"s"`
}

type fwdDataBody struct {
	S     uint64 `json:"s"`
	Own   bool   `json:"own,omitempty"`
	D     []byte `json:"d,omitempty"`
	Error string `json:"error,omitempty"`
}

// fwdKey is one stream on one link: ours, this side chose s.
type fwdKey struct {
	l    *Link
	s    uint64
	ours bool
}

// fwdEnd is a stream's end here: an endpoint's queue (this side is A or
// C), or the other leg (this side is the hub).
type fwdEnd struct {
	q     *msgQueue
	other *fwdKey
	// opener is whom the stream counts against (fwdAllow): on a hub the
	// peer that opened it, on the far end the hub that brought it
	// ("far "+its key). counted marks the one entry of a stream that
	// counts (a hub's stream is two).
	opener  string
	counted bool
}

func (m *Manager) fwdPut(k fwdKey, e *fwdEnd) {
	m.fwdMu.Lock()
	m.fwd[k] = e
	m.fwdMu.Unlock()
}

func (m *Manager) fwdDrop(k fwdKey) *fwdEnd {
	m.fwdMu.Lock()
	defer m.fwdMu.Unlock()
	e := m.fwd[k]
	delete(m.fwd, k)
	if e != nil && e.other != nil {
		delete(m.fwd, *e.other)
	}
	return e
}

func sendClose(k fwdKey, why string) {
	_ = k.l.notify(fwdClose, fwdDataBody{S: k.s, Own: k.ours, Error: why})
}

// fwdNotice is fwd.data or fwd.close on l, in the order they came.
func (m *Manager) fwdNotice(l *Link, e Envelope) {
	var b fwdDataBody
	if json.Unmarshal(e.Body, &b) != nil {
		return
	}
	k := fwdKey{l: l, s: b.S, ours: !b.Own}
	m.fwdMu.Lock()
	end := m.fwd[k]
	m.fwdMu.Unlock()
	if end == nil {
		if e.Type == fwdData {
			sendClose(k, "no such stream")
		}
		return
	}
	if len(b.D) > maxFwdData {
		m.fwdDrop(k)
		if end.q != nil {
			end.q.close(errors.New("a forwarded message over the size limit"))
		} else {
			sendClose(*end.other, "a message over the size limit")
		}
		sendClose(k, "a message over the size limit")
		return
	}
	if e.Type == fwdClose {
		m.fwdDrop(k)
		if end.q != nil {
			end.q.close(fmt.Errorf("the forwarded stream closed: %s", b.Error))
		} else {
			sendClose(*end.other, b.Error)
		}
		return
	}
	// The bandwidth and quota seams (docs/multi-host.md "Relay", Limits): on the legs a
	// hub holds, every frame between two linked peers passes here. The
	// policy answers without this manager's locks held.
	if m.streamBytes != nil && end.other != nil && !m.streamBytes(l.key, end.other.l.key, end.opener == l.key, b.S, len(b.D)) {
		m.fwdDrop(k)
		sendClose(k, "the stream's byte limit")
		sendClose(*end.other, "the stream's byte limit")
		return
	}
	if end.q != nil {
		if !end.q.put(b.D) {
			m.fwdDrop(k)
			end.q.close(errors.New("the forwarded stream's reader fell behind"))
			sendClose(k, "the reader fell behind")
		}
		return
	}
	o := *end.other
	if err := o.l.notify(fwdData, fwdDataBody{S: o.s, Own: o.ours, D: b.D}); err != nil {
		m.fwdDrop(k)
		sendClose(k, "the other end's link dropped")
	}
}

// fwdLinkDown ends every stream l carried.
func (m *Manager) fwdLinkDown(l *Link) {
	m.fwdMu.Lock()
	var ends []*fwdEnd
	for k, e := range m.fwd {
		if k.l == l {
			delete(m.fwd, k)
			if e.other != nil {
				delete(m.fwd, *e.other)
			}
			ends = append(ends, e)
		}
	}
	m.fwdMu.Unlock()
	for _, e := range ends {
		if e.q != nil {
			e.q.close(ErrLinkClosed)
		} else {
			sendClose(*e.other, "the other end's link dropped")
		}
	}
}

// fwdAllow counts an open from the peer key: false past its share.
func (m *Manager) fwdAllow(key string) error {
	m.fwdMu.Lock()
	defer m.fwdMu.Unlock()
	now := m.now()
	ts := m.fwdOpens[key][:0]
	for _, t := range m.fwdOpens[key] {
		if now.Sub(t) < time.Minute {
			ts = append(ts, t)
		}
	}
	m.fwdOpens[key] = ts
	if len(ts) >= fwdOpensMax {
		return errors.New("too many forwarded streams opened this minute")
	}
	n := 0
	for _, e := range m.fwd {
		if e.counted && e.opener == key {
			n++
		}
	}
	if n >= fwdStreamsMax {
		return errors.New("too many forwarded streams open")
	}
	m.fwdOpens[key] = append(ts, now)
	return nil
}

// fwdOpenHandler is fwd.open on l: from the opener (to), on the hub; or
// from the hub (from), on the far end.
func (m *Manager) fwdOpenHandler(ctx context.Context, l *Link, b fwdOpenBody) (struct{}, error) {
	if b.From != "" {
		return m.fwdTake(l, b)
	}
	if err := m.fwdAllow(l.key); err != nil {
		return struct{}{}, err
	}
	if b.To == l.key {
		return struct{}{}, errors.New("fwd.open: to yourself")
	}
	if _, ok := m.peerByKey(b.To); !ok {
		return struct{}{}, errors.New("fwd.open: no peer with that key here")
	}
	m.mu.Lock()
	tl := m.links[b.To]
	m.mu.Unlock()
	if tl == nil || !tl.Up() {
		return struct{}{}, errors.New("fwd.open: that peer is not linked here now")
	}
	if !tl.Serves(ReqFwdOpen) {
		return struct{}{}, errors.New("fwd.open: that peer takes no forwarded streams")
	}
	in := fwdKey{l: l, s: b.S, ours: false}
	out := fwdKey{l: tl, s: m.fwdNext.Add(1), ours: true}
	m.fwdMu.Lock()
	if m.fwd[in] != nil {
		m.fwdMu.Unlock()
		return struct{}{}, errors.New("fwd.open: that stream id is open")
	}
	m.fwd[in] = &fwdEnd{other: &out, opener: l.key, counted: true}
	m.fwd[out] = &fwdEnd{other: &in, opener: l.key}
	m.fwdMu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, hsWait)
	defer cancel()
	if _, err := ReqFwdOpen.Call(cctx, tl, fwdOpenBody{From: l.key, S: out.s}); err != nil {
		m.fwdDrop(in)
		return struct{}{}, fmt.Errorf("%s: %w", tl.Peer().Name, err)
	}
	return struct{}{}, nil
}

// fwdTake is the far end's side of fwd.open: hub l brings a stream from
// the dund with key b.From. It runs the dialled side's handshake on it,
// which links a paired peer and offers pairing (rate-limited, the code
// typed here) to any other.
//
// Everything here counts against the hub, never against b.From, which the
// hub chooses: the opens a minute and streams at once (fwdAllow), the
// handshakes under way (hsAcquire), and the pairing rate limit and
// pending pairings. The handshake must be from b.From's key.
func (m *Manager) fwdTake(hub *Link, b fwdOpenBody) (struct{}, error) {
	from := (Peer{Key: b.From}).PubKey()
	if from == nil {
		return struct{}{}, errors.New("fwd.open: a bad key")
	}
	if from.Equal(m.self().Pub()) {
		return struct{}{}, errors.New("fwd.open: that is this dund")
	}
	who := "far " + hub.key
	if err := m.fwdAllow(who); err != nil {
		return struct{}{}, err
	}
	host := "via " + hub.key
	if !m.hsAcquire(host) {
		return struct{}{}, errors.New("fwd.open: too many peer handshakes under way")
	}
	k := fwdKey{l: hub, s: b.S, ours: false}
	q := newMsgQueue(fwdQueue)
	m.fwdMu.Lock()
	if m.fwd[k] != nil {
		m.fwdMu.Unlock()
		m.hsRelease(host)
		return struct{}{}, errors.New("fwd.open: that stream id is open")
	}
	m.fwd[k] = &fwdEnd{q: q, opener: who, counted: true}
	m.fwdMu.Unlock()
	c := &fwdConn{m: m, k: k, q: q, addr: "via " + hub.Peer().Name}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer m.hsRelease(host)
		m.serve(c, host, from)
	}()
	return struct{}{}, nil
}

// peerListHandler is peer.list: this dund's linked peers but the asker,
// for pairing through it (connect <hub>/<peer>).
func (m *Manager) peerListHandler(_ context.Context, l *Link, _ struct{}) ([]HubPeer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []HubPeer{}
	for _, p := range m.peers {
		if ln := m.links[p.Key]; p.Key != l.key && ln != nil && ln.Up() {
			out = append(out, HubPeer{Name: p.Name, Key: p.Key})
		}
	}
	return out, nil
}

// fwdConn is one end of a forwarded stream, as a Conn.
type fwdConn struct {
	m    *Manager
	k    fwdKey
	q    *msgQueue
	addr string
	once sync.Once
}

func (c *fwdConn) ReadMsg() ([]byte, error) { return c.q.read() }

func (c *fwdConn) WriteMsg(b []byte) error {
	select {
	case <-c.q.done:
		return c.q.err
	default:
	}
	if len(b) > maxFwdData {
		return fmt.Errorf("a message of %d bytes: a forwarded stream carries at most %d", len(b), maxFwdData)
	}
	return c.k.l.notify(fwdData, fwdDataBody{S: c.k.s, Own: c.k.ours, D: b})
}

func (c *fwdConn) SetReadDeadline(t time.Time) error { c.q.setDeadline(t); return nil }
func (c *fwdConn) RemoteAddr() string                { return c.addr }

func (c *fwdConn) Close() error {
	c.once.Do(func() {
		if c.m.fwdDrop(c.k) != nil {
			sendClose(c.k, "closed")
		}
		c.q.close(errors.New("closed"))
	})
	return nil
}

// fwdTransport dials a hub candidate: the stream to the peer through the
// linked hub c.Via.
type fwdTransport struct{ m *Manager }

func (t fwdTransport) Dial(ctx context.Context, c Candidate, to ed25519.PublicKey) (Conn, error) {
	m := t.m
	if to == nil {
		return nil, errors.New("a hub needs the peer's key")
	}
	m.mu.Lock()
	hl := m.links[c.Via]
	m.mu.Unlock()
	if hl == nil || !hl.Up() {
		return nil, fmt.Errorf("the hub %s is not linked", m.nameOf(c.Via))
	}
	k := fwdKey{l: hl, s: m.fwdNext.Add(1), ours: true}
	q := newMsgQueue(fwdQueue)
	m.fwdPut(k, &fwdEnd{q: q})
	if _, err := ReqFwdOpen.Call(ctx, hl, fwdOpenBody{To: keyString(to), S: k.s}); err != nil {
		m.fwdDrop(k)
		return nil, fmt.Errorf("through %s: %w", hl.Peer().Name, err)
	}
	return &fwdConn{m: m, k: k, q: q, addr: "via " + hl.Peer().Name}, nil
}
