package tunnel

import (
	"encoding/json"
	"errors"
	"sync"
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
}

// Connect runs a handshake on c and resumes the session, or starts one
// (the old one's streams are closed when the host no longer has it).
func (cl *Client) Connect(c Conn) error {
	cl.mu.Lock()
	old := cl.S
	cl.mu.Unlock()
	h := Hello{V: Version}
	if old != nil {
		if closed, _ := old.Closed(); !closed {
			old.Detach()
			h.Session = old.ID
			h.Recv = old.Recv()
		}
	}
	payload, _ := json.Marshal(h)
	t, reply, err := Initiate(c, InitConfig{Static: cl.Static, PeerStatic: cl.HostStatic, Payload: payload})
	if err != nil {
		return err
	}
	var w Welcome
	if err := json.Unmarshal(reply, &w); err != nil || w.V != Version || w.Session == "" {
		_ = t.Close()
		return errors.New("tunnel: a welcome of another version")
	}
	if old != nil && w.Resumed && w.Session == old.ID {
		return old.Attach(t, w.Recv)
	}
	if old != nil {
		old.Close(errors.New("tunnel: the host started a new session"))
	}
	s := NewSession(w.Session, t.Peer)
	m := NewMux(s, nil)
	m.nextID = 1
	cl.mu.Lock()
	cl.S, cl.M = s, m
	cl.mu.Unlock()
	return s.Attach(t, 0)
}
