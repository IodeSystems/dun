package dundpeer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
)

// Streams on a link (docs/multi-host.md "Streams"): a two-way run of
// messages between this dund and one peer, for what a request and its one
// reply cannot carry (a provider's streamed answer, an MCP session). They
// are this link's own, end to end: unlike a hub's fwd.* streams, nothing
// else is forwarded on them, and their frames are sealed like every other.
//
//	opener → st.open  {type, s, head}        a request; the far end answers once it takes it
//	either → st.data  {s, own, n, d}         a notice: one message, n counts them per direction
//	either → st.close {s, own, error}        a notice: the stream is over ("" a clean end)
//
// own says the sender of the frame opened the stream, so the two sides'
// ids never meet. n starts at 1 on each side: a frame lost with a path
// that dropped closes the stream with an error rather than handing the
// reader a hole. A stream's queue is bounded (fwdQueue messages,
// fwdQueueMax bytes): a reader that falls behind closes it.

const (
	ReqStreamOpen = "st.open"
	stData        = "st.data"
	stClose       = "st.close"

	// stStreamsMax streams a peer may hold open on one link at once.
	stStreamsMax = 64
	// maxStreamData is the most one message may hold.
	maxStreamData = 1 << 20
)

// ErrStreamsFull: the peer holds stStreamsMax streams here.
var ErrStreamsFull = errors.New("too many streams open on this link")

// StreamHandler takes a stream a peer opened, with the head it sent. The
// stream is closed when it returns: cleanly for nil, else with err said to
// the opener.
type StreamHandler func(ctx context.Context, l *Link, head json.RawMessage, s *Stream) error

type stOpenBody struct {
	Type string          `json:"type"`
	S    uint64          `json:"s"`
	Head json.RawMessage `json:"head,omitempty"`
}

type stDataBody struct {
	S     uint64 `json:"s"`
	Own   bool   `json:"own,omitempty"`
	N     uint64 `json:"n,omitempty"`
	D     []byte `json:"d,omitempty"`
	Error string `json:"error,omitempty"`
}

type stKey struct {
	l    *Link
	s    uint64
	ours bool
}

// Stream is this side's end of one stream.
type Stream struct {
	m   *Manager
	k   stKey
	q   *msgQueue
	typ string

	wmu  sync.Mutex
	sent uint64
	rmu  sync.Mutex
	got  uint64
	once sync.Once
}

// Link is the link the stream runs on.
func (s *Stream) Link() *Link { return s.k.l }

// Type is the stream's type, as HandleStream named it.
func (s *Stream) Type() string { return s.typ }

// Read is the next message; io.EOF once the other end closed cleanly.
func (s *Stream) Read() ([]byte, error) { return s.q.read() }

// Done is closed when the stream is over, either end.
func (s *Stream) Done() <-chan struct{} { return s.q.done }

// Write sends one message (at most maxStreamData).
func (s *Stream) Write(b []byte) error {
	if len(b) > maxStreamData {
		return fmt.Errorf("a stream message of %d bytes: at most %d", len(b), maxStreamData)
	}
	select {
	case <-s.q.done:
		return s.q.err
	default:
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.sent++
	if err := s.k.l.notify(stData, stDataBody{S: s.k.s, Own: s.k.ours, N: s.sent, D: b}); err != nil {
		s.m.stDrop(s.k)
		s.q.close(err)
		return err
	}
	return nil
}

// Close ends the stream and tells the other end: err nil is a clean end
// (its reader gets io.EOF), else err's text.
func (s *Stream) Close(err error) {
	s.once.Do(func() {
		if s.m.stDrop(s.k) != nil {
			why := ""
			if err != nil {
				why = err.Error()
				if why == "" {
					why = "closed"
				}
			}
			_ = s.k.l.notify(stClose, stDataBody{S: s.k.s, Own: s.k.ours, Error: why})
		}
		if err == nil {
			err = io.EOF
		}
		s.q.close(err)
	})
}

// HandleStream takes streams of typ from peers. typ is said in hello's
// caps (from the next hello on), beside the request types.
func (m *Manager) HandleStream(typ string, h StreamHandler) {
	m.mu.Lock()
	if m.streams == nil {
		m.streams = map[string]StreamHandler{}
	}
	m.streams[typ] = h
	m.mu.Unlock()
}

func (m *Manager) streamHandler(typ string) StreamHandler {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.streams[typ]
}

// OpenStream opens a stream of typ to the peer, sending head; it returns
// once the peer took it (or refused: its error).
func (l *Link) OpenStream(ctx context.Context, typ string, head any) (*Stream, error) {
	if err := l.waitReady(ctx); err != nil {
		return nil, err
	}
	if h := l.Remote(); h != nil && !slices.Contains(h.Caps, typ) {
		return nil, fmt.Errorf("%w: %s does not take %s streams (build %s)", ErrNotServed, l.Peer().Name, typ, h.Build)
	}
	hb, err := json.Marshal(head)
	if err != nil {
		return nil, err
	}
	m := l.m
	s := &Stream{m: m, k: stKey{l: l, s: m.fwdNext.Add(1), ours: true}, q: newMsgQueue(fwdQueue), typ: typ}
	m.stMu.Lock()
	m.st[s.k] = s
	m.stMu.Unlock()
	if _, err := l.Call(ctx, ReqStreamOpen, stOpenBody{Type: typ, S: s.k.s, Head: hb}); err != nil {
		m.stDrop(s.k)
		s.q.close(err)
		return nil, err
	}
	return s, nil
}

func (m *Manager) stDrop(k stKey) *Stream {
	m.stMu.Lock()
	defer m.stMu.Unlock()
	s := m.st[k]
	delete(m.st, k)
	return s
}

// stOpenHandler is st.open from the peer: the stream is taken when a
// handler serves its type and the peer holds fewer than stStreamsMax.
func (m *Manager) stOpenHandler(_ context.Context, l *Link, body json.RawMessage) (any, error) {
	var b stOpenBody
	if err := json.Unmarshal(body, &b); err != nil {
		return nil, err
	}
	h := m.streamHandler(b.Type)
	if h == nil {
		return nil, fmt.Errorf("st.open: no %q streams here", b.Type)
	}
	s := &Stream{m: m, k: stKey{l: l, s: b.S, ours: false}, q: newMsgQueue(fwdQueue), typ: b.Type}
	m.stMu.Lock()
	n := 0
	for k := range m.st {
		if k.l == l && !k.ours {
			n++
		}
	}
	if n >= stStreamsMax {
		m.stMu.Unlock()
		return nil, ErrStreamsFull
	}
	if m.st[s.k] != nil {
		m.stMu.Unlock()
		return nil, errors.New("st.open: that stream id is open")
	}
	m.st[s.k] = s
	m.stMu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				s.Close(fmt.Errorf("the stream's handler failed: %v", r))
			}
		}()
		s.Close(h(l.ctx, l, b.Head, s))
	}()
	return struct{}{}, nil
}

// stNotice is st.data or st.close on l, in the order they came.
func (m *Manager) stNotice(l *Link, e Envelope) {
	var b stDataBody
	if json.Unmarshal(e.Body, &b) != nil {
		return
	}
	k := stKey{l: l, s: b.S, ours: !b.Own}
	m.stMu.Lock()
	s := m.st[k]
	m.stMu.Unlock()
	if s == nil {
		if e.Type == stData {
			_ = l.notify(stClose, stDataBody{S: b.S, Own: !b.Own, Error: "no such stream"})
		}
		return
	}
	if e.Type == stClose {
		m.stDrop(k)
		if b.Error == "" {
			s.q.close(io.EOF)
		} else {
			s.q.close(errors.New(b.Error))
		}
		return
	}
	s.rmu.Lock()
	s.got++
	want := s.got
	s.rmu.Unlock()
	switch {
	case b.N != want:
		s.Close(fmt.Errorf("stream message %d came after %d: one was lost on a path change", b.N, want-1))
	case len(b.D) > maxStreamData:
		s.Close(errors.New("a stream message over the size limit"))
	case !s.q.put(b.D):
		s.Close(errors.New("the stream's reader fell behind"))
	}
}

// stLinkDown ends every stream l carried.
func (m *Manager) stLinkDown(l *Link) {
	m.stMu.Lock()
	var ss []*Stream
	for k, s := range m.st {
		if k.l == l {
			delete(m.st, k)
			ss = append(ss, s)
		}
	}
	m.stMu.Unlock()
	for _, s := range ss {
		s.q.close(ErrLinkClosed)
	}
}

// SetTap has f see every frame this dund opens on its links, in the clear
// (tests: what crosses a link). nil stops it.
func (m *Manager) SetTap(f func([]byte)) {
	if f == nil {
		m.tap.Store(nil)
		return
	}
	m.tap.Store(&f)
}
