package tunnel

import (
	"errors"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/securelink"
)

// Server is a host's side: it answers handshakes from devices Allow
// accepts, keeps their sessions across reconnects (securelink's
// ResumeServer), and hands each stream a device opens to Handle.
//
// What securelink brings over the tunnel's own session code (aw4
// i_1m9q69nxy75j9jefkgsxg7): a replayed first handshake message no longer
// detaches a live session (the new transport replaces it only once it has
// sent a frame under its keys), a key keeps at most one session that has
// not yet proven itself, so replays cannot fill the table, a session
// detached for a newer transport still ends after Linger, and payloads are
// delivered one at a time, in order, across a reconnect.
type Server struct {
	Static Keypair
	// Allow says whether a device (its static key) may connect: a device
	// of the system. It is asked again when a new session is registered,
	// so it must answer from current state.
	Allow func(peer []byte) bool
	// Handle serves a stream; peer is the device's static key.
	Handle func(st *Stream, peer []byte)
	// Linger: how long a session waits for its device to come back (0: 2m).
	Linger time.Duration
	Logf   func(string, ...any)

	once sync.Once
	rs   *securelink.ResumeServer
}

// maxSessions bounds the sessions a host keeps.
const maxSessions = 1024

var errNotDevice = errors.New("tunnel: not a device of this system")

func (sv *Server) resume() *securelink.ResumeServer {
	sv.once.Do(func() {
		sv.rs = &securelink.ResumeServer{
			Prologue: Prologue, Static: sv.Static, Linger: sv.Linger, MaxSessions: maxSessions,
			Verify: func(h securelink.Hello) (securelink.Accepted, error) {
				if sv.Allow == nil || !sv.Allow(h.Static) {
					return securelink.Accepted{}, errNotDevice
				}
				return securelink.Accepted{}, nil
			},
			OnSession: func(s *Session, a securelink.Accepted) {
				peer := append([]byte(nil), a.Static...)
				NewMux(s, func(st *Stream) { sv.Handle(st, peer) })
			},
		}
	})
	return sv.rs
}

// Serve runs the handshake on c and attaches it to its session. It
// returns once the session has the transport, or, when it resumes a
// session that still has a live one, once the new transport is waiting to
// prove itself (the handshake failed: c closed).
func (sv *Server) Serve(c Conn) error {
	ctx, cancel := handshakeCtx()
	defer cancel()
	_, _, err := sv.resume().Serve(ctx, c)
	return err
}

// ServeAs is Serve for a transport set up on a device's behalf (a WebRTC
// data channel it asked for inside its tunnel): only that device (its
// static key, want) may complete the handshake on it, on top of Allow.
// Another key is refused inside the handshake, with nothing sent back.
func (sv *Server) ServeAs(c Conn, want []byte) error {
	if len(want) == 0 {
		return errors.New("tunnel: ServeAs with no device")
	}
	ctx, cancel := handshakeCtx()
	defer cancel()
	_, _, err := sv.resume().ServeWith(ctx, c, securelink.OnlyKey(want))
	return err
}

// CloseWhere ends every session whose device f picks (a removed device).
func (sv *Server) CloseWhere(f func(peer []byte) bool, reason error) {
	sv.resume().CloseWhere(func(s *Session) bool { return f(s.Peer) }, reason)
}

// CloseAll ends every session.
func (sv *Server) CloseAll() { sv.CloseWhere(func([]byte) bool { return true }, ErrClosed) }
