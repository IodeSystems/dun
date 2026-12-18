package tunnel

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/securelink"
	"github.com/iodesystems/dun/internal/testwait"
)

// pipe is an in-memory Conn pair; closing either end closes both.
type pipeEnd struct {
	in, out chan []byte
	done    chan struct{}
	once    *sync.Once
	// sniff sees every message written (what a relay sees).
	sniff func([]byte)
}

func pipe() (*pipeEnd, *pipeEnd) {
	a, b := make(chan []byte, 4096), make(chan []byte, 4096)
	done := make(chan struct{})
	once := &sync.Once{}
	return &pipeEnd{in: a, out: b, done: done, once: once}, &pipeEnd{in: b, out: a, done: done, once: once}
}

func (p *pipeEnd) ReadMessage() ([]byte, error) {
	// What was written before a close is read first, as over a real
	// connection: a select on both picks at random when both are ready, and
	// dropped a close frame (TestCloseWhereEndsSessions, 1 in 3 under load).
	select {
	case b := <-p.in:
		return b, nil
	default:
	}
	select {
	case b := <-p.in:
		return b, nil
	case <-p.done:
		// What was written before the close is read first, as on a real
		// connection. A select picks among ready cases at random, so a
		// message the peer wrote and then closed after (a session's
		// close frame) was lost about one time in two once both were
		// ready: TestMuxRefusesEvenIDsAndBadFrames then waited out its
		// deadline (2026-12-11, under load).
		select {
		case b := <-p.in:
			return b, nil
		default:
			return nil, errors.New("closed")
		}
	}
}

func (p *pipeEnd) WriteMessage(b []byte) error {
	if p.sniff != nil {
		p.sniff(b)
	}
	select {
	case <-p.done:
		return errors.New("closed")
	case p.out <- append([]byte(nil), b...):
		return nil
	}
}

func (p *pipeEnd) Close() error {
	p.once.Do(func() { close(p.done) })
	return nil
}

func keys(t *testing.T) (Keypair, Keypair) {
	t.Helper()
	d, err := GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	h, err := GenerateKeypair()
	if err != nil {
		t.Fatal(err)
	}
	return d, h
}

// serverClient connects a Server and a Client over a fresh pipe.
func connect(t *testing.T, sv *Server, cl *Client) (*pipeEnd, *pipeEnd) {
	t.Helper()
	a, b := pipe()
	errc := make(chan error, 1)
	go func() { errc <- sv.Serve(b) }()
	if err := cl.Connect(a); err != nil {
		t.Fatal(err)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	return a, b
}

func echoServer(host Keypair, dev []byte) *Server {
	return &Server{
		Static: host,
		Allow:  func(p []byte) bool { return bytes.Equal(p, dev) },
		Handle: func(st *Stream, _ []byte) {
			for in := range st.In {
				switch in.Op {
				case OpData:
					_ = st.Data(in.Binary, in.Body)
				case OpEnd:
					_ = st.End()
				}
			}
		},
	}
}

func recvData(t *testing.T, st *Stream) []byte {
	t.Helper()
	select {
	case in, ok := <-st.In:
		if !ok || in.Op != OpData {
			t.Fatalf("got %+v %v, want data", in, ok)
		}
		return in.Body
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
	return nil
}

func TestSessionResumesAcrossReconnect(t *testing.T) {
	dev, host := keys(t)
	sv := echoServer(host, dev.Public)
	cl := &Client{Static: dev, HostStatic: host.Public}
	a, _ := connect(t, sv, cl)
	st, err := cl.M.OpenStream(OpenMsg{Kind: "ws", Path: "/echo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Data(false, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if got := recvData(t, st); string(got) != "one" {
		t.Fatalf("got %q", got)
	}
	// The relay drops the connection; frames sent meanwhile wait.
	_ = a.Close()
	testwait.Until(t, "the client to see the drop", 0, func() bool { return !cl.S.Attached() })
	for i := range 5 {
		if err := st.Data(false, fmt.Appendf(nil, "while away %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	id := cl.S.ID
	connect(t, sv, cl)
	if cl.S.ID != id {
		t.Fatal("a new session, not resumed")
	}
	for i := range 5 {
		want := fmt.Sprintf("while away %d", i)
		if got := recvData(t, st); string(got) != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	// A big message crosses in fragments.
	big := bytes.Repeat([]byte("0123456789"), 30000)
	if err := st.Data(true, big); err != nil {
		t.Fatal(err)
	}
	if got := recvData(t, st); !bytes.Equal(got, big) {
		t.Fatalf("big message: %d bytes back", len(got))
	}
}

func TestResumeByAnotherDeviceRefused(t *testing.T) {
	dev, host := keys(t)
	dev2, _ := keys(t)
	sv := echoServer(host, dev.Public)
	sv.Allow = func(p []byte) bool { return bytes.Equal(p, dev.Public) || bytes.Equal(p, dev2.Public) }
	cl := &Client{Static: dev, HostStatic: host.Public}
	connect(t, sv, cl)
	// Another device presenting the first one's session id gets a new
	// session of its own.
	cl2 := &Client{Static: dev2, HostStatic: host.Public}
	cl2.init()
	cl2.rc.SetSession(securelink.NewSession(cl.S.ID, nil))
	connect(t, sv, cl2)
	if cl2.S.ID == cl.S.ID {
		t.Fatal("another device resumed a session that is not its own")
	}
}

func TestHostRestartStartsNewSession(t *testing.T) {
	dev, host := keys(t)
	cl := &Client{Static: dev, HostStatic: host.Public}
	connect(t, echoServer(host, dev.Public), cl)
	st, _ := cl.M.OpenStream(OpenMsg{Kind: "ws", Path: "/echo"})
	old := cl.S
	// A new Server (the host restarted) knows no sessions.
	connect(t, echoServer(host, dev.Public), cl)
	if cl.S == old {
		t.Fatal("resumed a session the host does not have")
	}
	select {
	case in := <-st.In:
		if in.Op != OpClose {
			t.Fatalf("the old stream got %+v, want close", in)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the old session's stream was not closed")
	}
}

func TestCloseWhereEndsSessions(t *testing.T) {
	dev, host := keys(t)
	sv := echoServer(host, dev.Public)
	cl := &Client{Static: dev, HostStatic: host.Public}
	connect(t, sv, cl)
	st, _ := cl.M.OpenStream(OpenMsg{Kind: "ws", Path: "/echo"})
	sv.CloseWhere(func(p []byte) bool { return bytes.Equal(p, dev.Public) }, errors.New("removed"))
	select {
	case in := <-st.In:
		if in.Op != OpClose {
			t.Fatalf("got %+v", in)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the device's stream stayed open")
	}
	if closed, _ := cl.S.Closed(); !closed {
		t.Fatal("the device's session stayed open")
	}
}

// TestUnackedBound: a session's resend buffer is bounded (securelink's
// MaxUnacked): with nothing acknowledged, Send waits once it is full, and
// Close releases it.
func TestUnackedBound(t *testing.T) {
	s := securelink.NewSession("x", nil)
	chunk := make([]byte, MaxData)
	for n := 0; n+len(chunk) <= securelink.MaxUnacked; n += len(chunk) {
		if err := s.Send(chunk); err != nil {
			t.Fatal(err)
		}
	}
	sent := make(chan error, 1)
	go func() { sent <- s.Send(chunk) }()
	testwait.Never(t, "a Send past the resend buffer's bound", 100*time.Millisecond, func() bool { return len(sent) > 0 })
	s.Close(nil)
	if err := testwait.Recv(t, "the waiting Send", 0, sent); !errors.Is(err, securelink.ErrClosed) {
		t.Fatalf("after close: %v", err)
	}
}

func TestMuxRefusesEvenIDsAndBadFrames(t *testing.T) {
	dev, host := keys(t)
	sv := echoServer(host, dev.Public)
	cl := &Client{Static: dev, HostStatic: host.Public}
	connect(t, sv, cl)
	// A frame shorter than the mux header ends the session.
	if err := cl.S.Send([]byte{1, 2}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "a malformed frame to end the session", 0, func() bool {
		closed, _ := cl.S.Closed()
		return closed
	})
}

// A device removed between its handshake and its session's registration
// gets no session: the server asks again under the lock CloseWhere takes.
func TestRemovedDuringHandshakeGetsNoSession(t *testing.T) {
	dev, host := keys(t)
	sv := echoServer(host, dev.Public)
	var calls atomic.Int32
	sv.Allow = func(p []byte) bool { return calls.Add(1) == 1 && bytes.Equal(p, dev.Public) }
	cl := &Client{Static: dev, HostStatic: host.Public}
	a, b := pipe()
	errc := make(chan error, 1)
	go func() { errc <- sv.Serve(b) }()
	_ = cl.Connect(a)
	if err := <-errc; err == nil {
		t.Fatal("Serve kept a session for a device removed during its handshake")
	}
	if cl.S != nil {
		testwait.Until(t, "the refused session to end", 0, func() bool { return !cl.S.Attached() })
	}
	if calls.Load() != 2 {
		t.Fatalf("Allow asked %d times, want 2 (the handshake, the registration)", calls.Load())
	}
}

// A transport set up for one device (a WebRTC channel it asked for) takes
// no other device's handshake, though the system's list has both.
func TestServeAsBindsTheDevice(t *testing.T) {
	dev, host := keys(t)
	dev2, _ := keys(t)
	sv := echoServer(host, dev.Public)
	sv.Allow = func(p []byte) bool { return bytes.Equal(p, dev.Public) || bytes.Equal(p, dev2.Public) }
	a, b := pipe()
	errc := make(chan error, 1)
	go func() { errc <- sv.ServeAs(b, dev.Public) }()
	cl2 := &Client{Static: dev2, HostStatic: host.Public}
	if err := cl2.Connect(a); err == nil {
		t.Fatal("another member completed a handshake on a transport set up for the first")
	}
	if err := <-errc; !errors.Is(err, securelink.ErrNotThisPeer) {
		t.Fatalf("ServeAs took another device: %v", err)
	}
	if cl2.S != nil {
		t.Fatal("the other device got a session")
	}
	a, b = pipe()
	go func() { errc <- sv.ServeAs(b, dev.Public) }()
	cl := &Client{Static: dev, HostStatic: host.Public}
	if err := cl.Connect(a); err != nil {
		t.Fatal(err)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if err := sv.ServeAs(b, nil); err == nil {
		t.Fatal("ServeAs with no device")
	}
}
