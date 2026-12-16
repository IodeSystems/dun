package tunnel

import (
	"encoding/binary"
	"errors"
	"sync"
	"time"
)

// A session outlives its transports (docs/relay.md "Falling back and back
// again"): every data frame is numbered, each side acknowledges what it has
// received, and keeps what the other has not acknowledged; when a new
// transport attaches (a reconnect, a new handshake with fresh keys), the
// two exchange what they have received and the rest is sent again. Frames
// arrive in order on one transport, so a gap is a protocol error.
//
// A frame's plaintext: type (1 byte), seq (8, big-endian), ack (8), then
// the payload. seq is 0 on anything but data.

// Frame types.
const (
	frameData  = 1
	frameAck   = 2
	frameClose = 3
)

const frameHeader = 17

// MaxData is the largest payload one data frame carries.
const MaxData = maxPlain - frameHeader

// MaxUnacked is how many bytes a side keeps unacknowledged before Send
// waits: the resend buffer's bound (Session.MaxUnacked sets another).
const MaxUnacked = 16 << 20

// ackAfter and ackEvery: an acknowledgement goes after this many frames, or
// this long after the first unacknowledged one.
const (
	ackAfter = 50 * time.Millisecond
	ackEvery = uint64(16)
)

// Session errors.
var (
	ErrClosed   = errors.New("tunnel: the session is closed")
	ErrProtocol = errors.New("tunnel: protocol error")
)

type pending struct {
	seq  uint64
	data []byte
}

func (s *Session) maxUnacked() int {
	if s.MaxUnacked > 0 {
		return s.MaxUnacked
	}
	return MaxUnacked
}

// Session is one side of a resumable session.
type Session struct {
	ID   string
	Peer []byte // the peer's static key, fixed at the first handshake
	// MaxUnacked bounds this session's resend buffer (0: MaxUnacked).
	MaxUnacked int

	// OnData gets each payload once, in order, on the transport's reader
	// goroutine: it must not block (mux.go queues).
	OnData func([]byte)
	// OnDetach is called when a transport fails (not on Close).
	OnDetach func(error)
	// OnClose is called once when the session ends.
	OnClose func(error)
	// Linger is how long a detached session waits for a transport before
	// it closes; 0 waits until Close.
	Linger time.Duration

	wmu sync.Mutex // seq order is write order

	mu           sync.Mutex
	cond         *sync.Cond
	next         uint64 // the last seq sent
	unacked      []pending
	unackedBytes int
	recv         uint64 // the last seq received in order
	ackSent      uint64
	t            *Transport
	gen          uint64
	closed       bool
	err          error
	lingerT      *time.Timer
	ackT         *time.Timer
}

// NewSession makes a session with no transport.
func NewSession(id string, peer []byte) *Session {
	s := &Session{ID: id, Peer: append([]byte(nil), peer...)}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func frame(typ byte, seq, ack uint64, p []byte) []byte {
	b := make([]byte, frameHeader+len(p))
	b[0] = typ
	binary.BigEndian.PutUint64(b[1:], seq)
	binary.BigEndian.PutUint64(b[9:], ack)
	copy(b[frameHeader:], p)
	return b
}

// Recv is the last seq received in order: what a handshake tells the peer.
func (s *Session) Recv() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recv
}

// Closed reports whether the session has ended, and why.
func (s *Session) Closed() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed, s.err
}

// Attached reports whether a transport is attached.
func (s *Session) Attached() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.t != nil
}

// Send queues p (at most MaxData) and sends it on the transport if one is
// attached. It waits while MaxUnacked bytes are unacknowledged.
func (s *Session) Send(p []byte) error {
	if len(p) > MaxData {
		return ErrTooLarge
	}
	s.mu.Lock()
	for !s.closed && len(s.unacked) > 0 && s.unackedBytes+len(p) > s.maxUnacked() {
		s.cond.Wait()
	}
	s.mu.Unlock()

	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	if s.closed {
		err := s.err
		s.mu.Unlock()
		return err
	}
	s.next++
	seq := s.next
	data := append([]byte(nil), p...)
	s.unacked = append(s.unacked, pending{seq, data})
	s.unackedBytes += len(data)
	t, ack := s.t, s.recv
	s.ackSent = ack
	s.mu.Unlock()
	if t != nil {
		if err := t.Write(frame(frameData, seq, ack, data)); err != nil {
			s.detach(t, err)
		}
	}
	return nil
}

// Detach drops the current transport (a newer one is coming). Frames
// read on it from now on are ignored.
func (s *Session) Detach() {
	s.mu.Lock()
	t := s.t
	s.t = nil
	s.gen++
	s.mu.Unlock()
	if t != nil {
		_ = t.Close()
	}
}

// Attach makes t the session's transport. peerRecv is the last seq the
// peer has received (from the handshake): what follows it is sent again.
func (s *Session) Attach(t *Transport, peerRecv uint64) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.Lock()
	if s.closed {
		err := s.err
		s.mu.Unlock()
		_ = t.Close()
		return err
	}
	if peerRecv > s.next {
		s.mu.Unlock()
		_ = t.Close()
		s.Close(ErrProtocol)
		return ErrProtocol
	}
	s.dropAckedLocked(peerRecv)
	old := s.t
	s.t = t
	s.gen++
	gen := s.gen
	if s.lingerT != nil {
		s.lingerT.Stop()
		s.lingerT = nil
	}
	resend := append([]pending(nil), s.unacked...)
	ack := s.recv
	s.ackSent = ack
	s.mu.Unlock()
	if old != nil && old != t {
		_ = old.Close()
	}
	// Read before resending: the peer may be resending too, and two sides
	// that only write would wait on each other forever.
	go s.read(t, gen)
	for _, f := range resend {
		if err := t.Write(frame(frameData, f.seq, ack, f.data)); err != nil {
			s.detach(t, err)
			return nil
		}
	}
	return nil
}

func (s *Session) dropAckedLocked(ack uint64) {
	i := 0
	for i < len(s.unacked) && s.unacked[i].seq <= ack {
		s.unackedBytes -= len(s.unacked[i].data)
		i++
	}
	if i > 0 {
		s.unacked = append([]pending(nil), s.unacked[i:]...)
		s.cond.Broadcast()
	}
}

func (s *Session) read(t *Transport, gen uint64) {
	for {
		b, err := t.Read()
		if err != nil {
			s.detach(t, err)
			return
		}
		if len(b) < frameHeader {
			s.detach(t, ErrProtocol)
			return
		}
		typ := b[0]
		seq := binary.BigEndian.Uint64(b[1:])
		ack := binary.BigEndian.Uint64(b[9:])
		s.mu.Lock()
		if gen != s.gen || s.closed {
			s.mu.Unlock()
			return
		}
		if ack > s.next {
			s.mu.Unlock()
			s.Close(ErrProtocol)
			return
		}
		s.dropAckedLocked(ack)
		deliver := false
		switch typ {
		case frameData:
			switch {
			case seq == s.recv+1:
				s.recv = seq
				deliver = true
			case seq <= s.recv: // sent again across a reconnect: had it
			default:
				s.mu.Unlock()
				s.Close(ErrProtocol)
				return
			}
			if s.recv-s.ackSent >= ackEvery {
				s.scheduleAckLocked(0)
			} else {
				s.scheduleAckLocked(ackAfter)
			}
		case frameAck:
		case frameClose:
			s.mu.Unlock()
			s.Close(errors.New("tunnel: the peer closed the session: " + string(b[frameHeader:])))
			return
		default:
			s.mu.Unlock()
			s.Close(ErrProtocol)
			return
		}
		s.mu.Unlock()
		if deliver && s.OnData != nil {
			s.OnData(b[frameHeader:])
		}
	}
}

func (s *Session) scheduleAckLocked(d time.Duration) {
	if s.ackT != nil {
		if d > 0 {
			return
		}
		s.ackT.Stop()
	}
	s.ackT = time.AfterFunc(d, s.sendAck)
}

func (s *Session) sendAck() {
	s.mu.Lock()
	s.ackT = nil
	t, ack := s.t, s.recv
	if t == nil || s.closed || ack == s.ackSent {
		s.mu.Unlock()
		return
	}
	s.ackSent = ack
	s.mu.Unlock()
	if err := t.Write(frame(frameAck, 0, ack, nil)); err != nil {
		s.detach(t, err)
	}
}

func (s *Session) detach(t *Transport, err error) {
	s.mu.Lock()
	if s.t != t {
		s.mu.Unlock()
		_ = t.Close()
		return
	}
	s.t = nil
	s.gen++
	if s.Linger > 0 && !s.closed && s.lingerT == nil {
		s.lingerT = time.AfterFunc(s.Linger, func() { s.Close(errors.New("tunnel: no transport came back")) })
	}
	closed := s.closed
	s.mu.Unlock()
	_ = t.Close()
	if !closed && s.OnDetach != nil {
		s.OnDetach(err)
	}
}

// Close ends the session: the peer is told (when a transport is
// attached), waiting senders return, and OnClose is called.
func (s *Session) Close(reason error) {
	if reason == nil {
		reason = ErrClosed
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.err = reason
	s.cond.Broadcast()
	if s.lingerT != nil {
		s.lingerT.Stop()
	}
	if s.ackT != nil {
		s.ackT.Stop()
	}
	t := s.t
	s.t = nil
	s.gen++
	s.unacked = nil
	s.unackedBytes = 0
	s.mu.Unlock()
	if t != nil {
		go func() {
			msg := reason.Error()
			if len(msg) > 200 {
				msg = msg[:200]
			}
			_ = t.Write(frame(frameClose, 0, 0, []byte(msg)))
			_ = t.Close()
		}()
	}
	if s.OnClose != nil {
		s.OnClose(reason)
	}
}
