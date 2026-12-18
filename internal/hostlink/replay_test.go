package hostlink

import (
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/internal/tunnel"
)

// firstWrite keeps the first message the device writes: its handshake's
// msg1, as the relay sees it.
type firstWrite struct {
	tunnel.Conn
	mu    sync.Mutex
	first []byte
}

func (c *firstWrite) WriteMessage(b []byte) error {
	c.mu.Lock()
	if c.first == nil {
		c.first = append([]byte(nil), b...)
	}
	c.mu.Unlock()
	return c.Conn.WriteMessage(b)
}

func (w *world) devWS(t *testing.T) *websocket.Conn {
	t.Helper()
	u := "ws" + strings.TrimPrefix(w.relay.URL, "http") + "/relay/dev/" + w.host.Keys.Mailbox()
	ws, _, err := websocket.DefaultDialer.Dial(u, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	return ws
}

// Whoever can record the device's traffic (the relay, anyone on its path)
// replays a handshake it saw: a resume hello naming the live session, or
// the first hello. The device's session through the relay stays on its
// transport and carries on (aw4 i_1m9q69nxy75j9jefkgsxg7: the tunnel used
// to detach the live transport as soon as a resume hello decrypted).
func TestAReplayedHandshakeThroughTheRelayDoesNotCutTheDeviceOff(t *testing.T) {
	w := setup(t)
	cl := &tunnel.Client{Static: w.phone.kp, HostStatic: w.host.Keys.DHPub()}
	ws := w.devWS(t)
	first := &firstWrite{Conn: tunnel.NewWSConn(ws)}
	if err := cl.Connect(first); err != nil {
		t.Fatal(err)
	}
	st, err := cl.M.OpenStream(tunnel.OpenMsg{Kind: "ws", Path: "/echo"})
	if err != nil {
		t.Fatal(err)
	}
	if in := next(t, st); in.Op != tunnel.OpHead {
		t.Fatalf("ws head: %+v", in)
	}
	echo := func(msg string) {
		t.Helper()
		_ = st.Data(false, []byte(msg))
		if in := next(t, st); string(in.Body) != msg {
			t.Fatalf("echo: %q, want %q", in.Body, msg)
		}
	}
	echo("first")

	// A reconnect, so there is a resume hello to replay.
	_ = ws.Close()
	testwait.Until(t, "the device's session to lose its transport", 0, func() bool { return !cl.S.Attached() })
	second := &firstWrite{Conn: tunnel.NewWSConn(w.devWS(t))}
	if err := cl.Connect(second); err != nil {
		t.Fatal(err)
	}
	echo("resumed")

	for _, msg1 := range [][]byte{second.first, first.first, second.first} {
		c := tunnel.NewWSConn(w.devWS(t))
		if err := c.WriteMessage(msg1); err != nil {
			t.Fatal(err)
		}
		// The host answered: the handshake ran and decided on the replay.
		if _, err := c.ReadMessage(); err != nil {
			t.Fatalf("the host did not answer the replay: %v", err)
		}
	}
	echo("after the replays")
	if !cl.S.Attached() {
		t.Fatal("a replayed handshake cut the device's transport")
	}
}
