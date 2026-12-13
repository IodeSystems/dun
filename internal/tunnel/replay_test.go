package tunnel

import (
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/testwait"
)

// recorder keeps the first message a device writes on a Conn: its msg1,
// as anyone on the path (the relay) sees it.
type recorder struct {
	Conn
	mu    sync.Mutex
	first []byte
}

func (r *recorder) WriteMessage(b []byte) error {
	r.mu.Lock()
	if r.first == nil {
		r.first = append([]byte(nil), b...)
	}
	r.mu.Unlock()
	return r.Conn.WriteMessage(b)
}

// replay writes a recorded msg1 to sv on a fresh connection, reads the
// answer it cannot decrypt, and leaves the connection open, as an attacker
// on the path would.
func replay(t *testing.T, sv *Server, msg1 []byte) {
	t.Helper()
	a, b := pipe()
	go func() { _ = sv.Serve(b) }()
	if err := a.WriteMessage(msg1); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ReadMessage(); err != nil {
		t.Fatalf("the host did not answer the replayed handshake: %v", err)
	}
	t.Cleanup(func() { _ = a.Close() })
}

func echo(t *testing.T, st *Stream, msg string) {
	t.Helper()
	if err := st.Data(false, []byte(msg)); err != nil {
		t.Fatal(err)
	}
	if got := recvData(t, st); string(got) != msg {
		t.Fatalf("echo: got %q, want %q", got, msg)
	}
}

// A replayed handshake, a new-session hello or a resume hello naming the
// live session, does not cut the device's live session off (aw4
// i_1m9q69nxy75j9jefkgsxg7): the old tunnel detached the live transport as
// soon as a resume hello decrypted.
func TestAReplayedHandshakeDoesNotCutTheLiveSession(t *testing.T) {
	dev, host := keys(t)
	sv := echoServer(host, dev.Public)
	cl := &Client{Static: dev, HostStatic: host.Public}

	a, b := pipe()
	first := &recorder{Conn: a}
	errc := make(chan error, 1)
	go func() { errc <- sv.Serve(b) }()
	if err := cl.Connect(first); err != nil {
		t.Fatal(err)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	st, err := cl.M.OpenStream(OpenMsg{Kind: "ws", Path: "/echo"})
	if err != nil {
		t.Fatal(err)
	}
	echo(t, st, "before")

	// A reconnect: its msg1 is a resume hello naming the session.
	_ = a.Close()
	testwait.Until(t, "the client to see the drop", 0, func() bool { return !cl.S.Attached() })
	a, b = pipe()
	second := &recorder{Conn: a}
	go func() { errc <- sv.Serve(b) }()
	if err := cl.Connect(second); err != nil {
		t.Fatal(err)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	echo(t, st, "resumed")

	for range 3 {
		replay(t, sv, second.first) // the resume hello
		replay(t, sv, first.first)  // a new-session hello by the same key
	}
	echo(t, st, "after the replays")
	if !cl.S.Attached() {
		t.Fatal("the device lost its transport to a replay")
	}
	// The device itself still resumes.
	_ = a.Close()
	testwait.Until(t, "the client to see the drop", 0, func() bool { return !cl.S.Attached() })
	id := cl.S.ID
	connect(t, sv, cl)
	if cl.S.ID != id {
		t.Fatal("the device's own reconnect did not resume")
	}
	echo(t, st, "after a real reconnect")
}
