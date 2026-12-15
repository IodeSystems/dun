package tunnel

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// Version is the tunnel protocol's version, in the handshake's payloads.
const Version = 1

// Hello is the device's handshake payload: the session to resume (empty
// for a new one) and the last frame it received in it.
type Hello struct {
	V       int    `json:"v"`
	Session string `json:"session,omitempty"`
	Recv    uint64 `json:"recv"`
}

// Welcome is the host's answer: the session (resumed, or a new one when
// the old is gone) and the last frame the host received in it.
type Welcome struct {
	V       int    `json:"v"`
	Session string `json:"session"`
	Recv    uint64 `json:"recv"`
	Resumed bool   `json:"resumed"`
}

// DefaultLinger is how long a device's session outlives its transport.
// A phone's installed app is frozen when it is put away and comes back
// minutes later: inside the linger it reattaches and every stream (the
// desk's sessions) carries on; after it, everything reconnects and each
// open session loads again. It was 2 minutes, shorter than a phone is
// usually put away (2026-12-15). What a session holds meanwhile is bounded
// by MaxUnacked.
const DefaultLinger = 15 * time.Minute

// Server is a host's side: it answers handshakes from devices Allow
// accepts, keeps their sessions across reconnects, and hands each stream a
// device opens to Handle.
type Server struct {
	Static Keypair
	// Allow says whether a device (its static key) may connect: a device
	// of the system.
	Allow func(peer []byte) bool
	// Handle serves a stream; peer is the device's static key.
	Handle func(st *Stream, peer []byte)
	// Linger: how long a session waits for its device to come back
	// (default DefaultLinger).
	Linger time.Duration
	Logf   func(string, ...any)

	mu       sync.Mutex
	sessions map[string]*Mux
}

// maxSessions bounds the sessions a host keeps.
const maxSessions = 1024

func newSessionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Serve runs the handshake on c and attaches it to its session. It
// returns once the session has the transport (or the handshake failed, c
// closed).
func (sv *Server) Serve(c Conn) error { return sv.serve(c, nil) }

// ServeAs is Serve for a transport set up on a device's behalf (a WebRTC
// data channel it asked for inside its tunnel): only that device (its
// static key, want) may complete the handshake on it, on top of Allow.
func (sv *Server) ServeAs(c Conn, want []byte) error {
	if len(want) == 0 {
		return errors.New("tunnel: ServeAs with no device")
	}
	return sv.serve(c, want)
}

func (sv *Server) serve(c Conn, want []byte) error {
	var resume *Mux
	var welcome Welcome
	var peerRecv uint64
	t, err := Respond(c, RespConfig{Static: sv.Static, Accept: func(peer, payload []byte) ([]byte, error) {
		if sv.Allow == nil || !sv.Allow(peer) {
			return nil, errors.New("tunnel: not a device of this system")
		}
		if want != nil && subtle.ConstantTimeCompare(want, peer) != 1 {
			return nil, errors.New("tunnel: another device than the one this transport was set up for")
		}
		var h Hello
		if err := json.Unmarshal(payload, &h); err != nil || h.V != Version {
			return nil, errors.New("tunnel: a hello of another version")
		}
		sv.mu.Lock()
		m := sv.sessions[h.Session]
		sv.mu.Unlock()
		if m != nil && subtle.ConstantTimeCompare(m.S.Peer, peer) == 1 {
			if closed, _ := m.S.Closed(); !closed && h.Recv <= m.S.nextSeq() {
				m.S.Detach()
				resume = m
				peerRecv = h.Recv
				welcome = Welcome{V: Version, Session: m.S.ID, Recv: m.S.Recv(), Resumed: true}
				return json.Marshal(welcome)
			}
		}
		welcome = Welcome{V: Version, Session: newSessionID()}
		return json.Marshal(welcome)
	}})
	if err != nil {
		return err
	}
	if resume != nil {
		return resume.S.Attach(t, peerRecv)
	}
	s := NewSession(welcome.Session, t.Peer)
	s.Linger = sv.Linger
	if s.Linger == 0 {
		s.Linger = DefaultLinger
	}
	peer := append([]byte(nil), t.Peer...)
	m := NewMux(s, func(st *Stream) { sv.Handle(st, peer) })
	s.OnClose = chainClose(s.OnClose, func(error) {
		sv.mu.Lock()
		if sv.sessions[s.ID] == m {
			delete(sv.sessions, s.ID)
		}
		sv.mu.Unlock()
	})
	sv.mu.Lock()
	// Allowed at the handshake, but a removal (CloseWhere) may have run since,
	// before this session was in sv.sessions to be closed: ask again under the
	// lock CloseWhere takes, so a removed device never keeps a session.
	if sv.Allow == nil || !sv.Allow(peer) {
		sv.mu.Unlock()
		_ = t.Close()
		return errors.New("tunnel: not a device of this system")
	}
	if len(sv.sessions) >= maxSessions {
		sv.mu.Unlock()
		_ = t.Close()
		return errors.New("tunnel: too many sessions")
	}
	if sv.sessions == nil {
		sv.sessions = map[string]*Mux{}
	}
	sv.sessions[s.ID] = m
	sv.mu.Unlock()
	return s.Attach(t, 0)
}

func chainClose(a, b func(error)) func(error) {
	return func(err error) {
		if a != nil {
			a(err)
		}
		b(err)
	}
}

func (s *Session) nextSeq() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.next
}

// CloseWhere ends every session whose device f picks (a removed device).
func (sv *Server) CloseWhere(f func(peer []byte) bool, reason error) {
	sv.mu.Lock()
	var ms []*Mux
	for _, m := range sv.sessions {
		if f(m.S.Peer) {
			ms = append(ms, m)
		}
	}
	sv.mu.Unlock()
	for _, m := range ms {
		m.S.Close(reason)
	}
}

// CloseAll ends every session.
func (sv *Server) CloseAll() { sv.CloseWhere(func([]byte) bool { return true }, ErrClosed) }
