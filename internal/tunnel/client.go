package tunnel

import (
	"sync"

	"github.com/iodesystems/agentkit/securelink"
)

// Client is a device's side in Go (tests, tools; the desk's is
// desk/src/relay/tunnel.ts): one session to a host, reconnected by
// Connect.
type Client struct {
	Static     Keypair
	HostStatic []byte

	mu sync.Mutex
	S  *Session
	M  *Mux

	once sync.Once
	rc   *securelink.ResumeClient
}

// Connect runs a handshake on c and resumes the session, or starts one
// (the old one's streams are closed when the host no longer has it).
func (cl *Client) Connect(c Conn) error {
	cl.init()
	ctx, cancel := handshakeCtx()
	defer cancel()
	_, _, err := cl.rc.Connect(ctx, c)
	return err
}

func (cl *Client) init() {
	cl.once.Do(func() {
		cl.rc = &securelink.ResumeClient{Prologue: Prologue, Static: cl.Static, PeerStatic: cl.HostStatic,
			OnSession: func(s *Session) {
				m := NewMux(s, nil)
				cl.mu.Lock()
				cl.S, cl.M = s, m
				cl.mu.Unlock()
			}}
	})
}
