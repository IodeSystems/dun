package tunnel

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"

	"github.com/iodesystems/agentkit/securelink"
)

// Streams over a session carry the desk's calls to its gateway: an HTTP
// request and its answer, or a WebSocket and its messages. A stream frame
// (a session payload): op (1 byte), stream id (4, big-endian), flags (1),
// then the body. The device opens streams (odd ids); the host answers.
//
//	open  device → host: OpenMsg (JSON)
//	head  host → device: HeadMsg (JSON): the HTTP status, or the WebSocket accepted
//	data  either way: a request or response body chunk, or a WebSocket
//	      message's fragment (flagBinary; flagFin on its last)
//	end   either way: the body is done
//	close either way: CloseMsg (JSON); the stream is gone

// Stream ops.
const (
	OpOpen  = 1
	OpHead  = 2
	OpData  = 3
	OpEnd   = 4
	OpClose = 5
)

// Data flags.
const (
	FlagBinary = 1
	FlagFin    = 2
)

const muxHeader = 6

// MaxChunk is the most body one stream frame carries.
const MaxChunk = MaxData - muxHeader

// MaxStreams bounds a session's open streams.
const MaxStreams = 512

// MaxWSMessage bounds one WebSocket message reassembled from fragments
// (the gateway's own bound, maxMessage).
const MaxWSMessage = 32 << 20

// streamQueue is how many frames a stream may hold unread before it is
// reset.
const streamQueue = 1024

// OpenMsg opens a stream.
type OpenMsg struct {
	Kind      string            `json:"kind"` // http, ws
	Method    string            `json:"method,omitempty"`
	Path      string            `json:"path"`
	Headers   map[string]string `json:"headers,omitempty"`
	Protocols []string          `json:"protocols,omitempty"`
}

// HeadMsg answers an open.
type HeadMsg struct {
	Status   int               `json:"status"`
	Headers  map[string]string `json:"headers,omitempty"`
	Protocol string            `json:"protocol,omitempty"`
}

// CloseMsg ends a stream.
type CloseMsg struct {
	Code   int    `json:"code"`
	Reason string `json:"reason,omitempty"`
}

// In is one thing a stream received: OpHead, OpData (a whole WebSocket
// message, or an HTTP body chunk), OpEnd, OpClose.
type In struct {
	Op     byte
	Binary bool
	Body   []byte
}

// Stream is one call.
type Stream struct {
	ID   uint32
	Open OpenMsg
	In   chan In // closed after an OpClose is delivered

	m      *Mux
	frag   []byte // a WebSocket message's fragments so far
	fragOn bool
	once   sync.Once
	gone   bool // guarded by m.mu
}

// Mux runs streams over a session.
type Mux struct {
	S *Session
	// Handle is called (on its own goroutine) for each stream the peer
	// opens; nil refuses them.
	Handle func(*Stream)

	mu      sync.Mutex
	streams map[uint32]*Stream
	nextID  uint32
	closed  bool
}

// NewMux runs streams over s; it takes s's OnData and OnClose.
func NewMux(s *Session, handle func(*Stream)) *Mux {
	m := &Mux{S: s, Handle: handle, streams: map[uint32]*Stream{}, nextID: 1}
	s.OnData = m.onData
	prev := s.OnClose
	s.OnClose = func(err error) {
		m.closeAll(err)
		if prev != nil {
			prev(err)
		}
	}
	return m
}

func muxFrame(op byte, id uint32, flags byte, body []byte) []byte {
	b := make([]byte, muxHeader+len(body))
	b[0] = op
	binary.BigEndian.PutUint32(b[1:], id)
	b[5] = flags
	copy(b[muxHeader:], body)
	return b
}

// onData runs on the session's reader, which must never wait on Send
// (Send waits for acknowledgements the reader processes): what it sends,
// it sends from another goroutine.
func (m *Mux) onData(p []byte) {
	if len(p) < muxHeader {
		go m.S.Close(securelink.ErrProtocol)
		return
	}
	op, id, flags, body := p[0], binary.BigEndian.Uint32(p[1:]), p[5], p[muxHeader:]
	m.mu.Lock()
	st := m.streams[id]
	if op == OpOpen {
		if st != nil || m.closed || m.Handle == nil || id%2 == 0 {
			m.mu.Unlock()
			if st == nil {
				go m.send(OpClose, id, 0, mustJSON(CloseMsg{Code: 1011, Reason: "refused"}))
			}
			return
		}
		if len(m.streams) >= MaxStreams {
			m.mu.Unlock()
			go m.send(OpClose, id, 0, mustJSON(CloseMsg{Code: 1013, Reason: "too many streams"}))
			return
		}
		var o OpenMsg
		if err := json.Unmarshal(body, &o); err != nil {
			m.mu.Unlock()
			go m.send(OpClose, id, 0, mustJSON(CloseMsg{Code: 1002, Reason: "bad open"}))
			return
		}
		st = &Stream{ID: id, Open: o, In: make(chan In, streamQueue), m: m}
		m.streams[id] = st
		m.mu.Unlock()
		go m.Handle(st)
		return
	}
	if st == nil {
		m.mu.Unlock()
		return // closed here already
	}
	in := In{Op: op, Body: append([]byte(nil), body...)}
	switch op {
	case OpData:
		if st.Open.Kind == "ws" {
			if len(st.frag)+len(body) > MaxWSMessage {
				m.mu.Unlock()
				go st.Reset(1009, "message too big")
				return
			}
			st.frag = append(st.frag, body...)
			st.fragOn = true
			if flags&FlagFin == 0 {
				m.mu.Unlock()
				return
			}
			in.Body, st.frag, st.fragOn = st.frag, nil, false
		}
		in.Binary = flags&FlagBinary != 0
	case OpHead, OpEnd:
	case OpClose:
		delete(m.streams, id)
		st.gone = true
	default:
		m.mu.Unlock()
		go m.S.Close(securelink.ErrProtocol)
		return
	}
	select {
	case st.In <- in:
		if op == OpClose {
			st.once.Do(func() { close(st.In) })
		}
		m.mu.Unlock()
	default:
		m.mu.Unlock()
		go st.Reset(1008, "the stream fell behind")
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func (m *Mux) send(op byte, id uint32, flags byte, body []byte) error {
	return m.S.Send(muxFrame(op, id, flags, body))
}

// OpenStream opens a stream to the peer (the device's side).
func (m *Mux) OpenStream(o OpenMsg) (*Stream, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, securelink.ErrClosed
	}
	if len(m.streams) >= MaxStreams {
		m.mu.Unlock()
		return nil, errors.New("tunnel: too many streams")
	}
	id := m.nextID
	m.nextID += 2
	st := &Stream{ID: id, Open: o, In: make(chan In, streamQueue), m: m}
	m.streams[id] = st
	m.mu.Unlock()
	if err := m.send(OpOpen, id, 0, mustJSON(o)); err != nil {
		return nil, err
	}
	return st, nil
}

func (m *Mux) closeAll(err error) {
	m.mu.Lock()
	m.closed = true
	ss := m.streams
	m.streams = map[uint32]*Stream{}
	m.mu.Unlock()
	reason := "the tunnel closed"
	for _, st := range ss {
		st.once.Do(func() {
			select {
			case st.In <- In{Op: OpClose, Body: mustJSON(CloseMsg{Code: 1006, Reason: reason})}:
			default:
			}
			close(st.In)
		})
	}
}

// Head answers the stream's open.
func (st *Stream) Head(h HeadMsg) error { return st.m.send(OpHead, st.ID, 0, mustJSON(h)) }

// Data sends a body chunk or a whole WebSocket message, in fragments.
func (st *Stream) Data(binary bool, p []byte) error {
	var flags byte
	if binary {
		flags |= FlagBinary
	}
	for {
		n := min(len(p), MaxChunk)
		f := flags
		if n == len(p) {
			f |= FlagFin
		}
		if err := st.m.send(OpData, st.ID, f, p[:n]); err != nil {
			return err
		}
		p = p[n:]
		if len(p) == 0 {
			return nil
		}
	}
}

// End says the body is done.
func (st *Stream) End() error { return st.m.send(OpEnd, st.ID, 0, nil) }

// Reset closes the stream from this side, telling the peer.
func (st *Stream) Reset(code int, reason string) {
	m := st.m
	m.mu.Lock()
	gone := st.gone
	st.gone = true
	if m.streams[st.ID] == st {
		delete(m.streams, st.ID)
	}
	m.mu.Unlock()
	st.once.Do(func() { close(st.In) })
	if !gone {
		_ = m.send(OpClose, st.ID, 0, mustJSON(CloseMsg{Code: code, Reason: reason}))
	}
}

// Forget drops the stream on this side without telling the peer: an HTTP
// stream once its answer has ended (the peer drops it at the end too).
func (st *Stream) Forget() {
	m := st.m
	m.mu.Lock()
	st.gone = true
	if m.streams[st.ID] == st {
		delete(m.streams, st.ID)
	}
	m.mu.Unlock()
	st.once.Do(func() { close(st.In) })
}
