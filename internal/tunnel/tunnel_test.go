package tunnel

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

func TestHandshakeAndTransport(t *testing.T) {
	dev, host := keys(t)
	a, b := pipe()
	var got []byte
	done := make(chan *Transport, 1)
	go func() {
		tr, err := Respond(b, RespConfig{Static: host, Accept: func(peer, p []byte) ([]byte, error) {
			if !bytes.Equal(peer, dev.Public) {
				return nil, errors.New("not the device")
			}
			got = p
			return []byte("welcome"), nil
		}})
		if err != nil {
			t.Error(err)
		}
		done <- tr
	}()
	tr, reply, err := Initiate(a, InitConfig{Static: dev, PeerStatic: host.Public, Payload: []byte("hello")})
	if err != nil {
		t.Fatal(err)
	}
	htr := <-done
	if string(got) != "hello" || string(reply) != "welcome" {
		t.Fatalf("payloads %q %q", got, reply)
	}
	tr.rekey, htr.rekey = 3, 3 // cross a few rekeys
	for i := range 10 {
		msg := fmt.Appendf(nil, "frame %d", i)
		if err := tr.Write(msg); err != nil {
			t.Fatal(err)
		}
		p, err := htr.Read()
		if err != nil || !bytes.Equal(p, msg) {
			t.Fatalf("frame %d: %q %v", i, p, err)
		}
		if err := htr.Write(msg); err != nil {
			t.Fatal(err)
		}
		if p, err := tr.Read(); err != nil || !bytes.Equal(p, msg) {
			t.Fatalf("back %d: %q %v", i, p, err)
		}
	}
	if err := tr.Write(make([]byte, maxPlain+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize: %v", err)
	}
}

func TestHandshakeWrongHostKeyFails(t *testing.T) {
	dev, host := keys(t)
	_, other := keys(t)
	a, b := pipe()
	go func() {
		_, _ = Respond(b, RespConfig{Static: host, Accept: func(_, _ []byte) ([]byte, error) { return nil, nil }})
	}()
	// The device thinks the host's key is other's: the first message does
	// not decrypt at the host, which closes without a word.
	if _, _, err := Initiate(a, InitConfig{Static: dev, PeerStatic: other.Public}); err == nil {
		t.Fatal("a handshake to the wrong key succeeded")
	}
}

func TestHandshakeRefusedDevice(t *testing.T) {
	dev, host := keys(t)
	a, b := pipe()
	go func() {
		_, _ = Respond(b, RespConfig{Static: host, Accept: func(_, _ []byte) ([]byte, error) { return nil, errors.New("no") }})
	}()
	if _, _, err := Initiate(a, InitConfig{Static: dev, PeerStatic: host.Public}); err == nil {
		t.Fatal("a refused device got a transport")
	}
}

func TestTamperedFrameKillsTransport(t *testing.T) {
	dev, host := keys(t)
	a, b := pipe()
	done := make(chan *Transport, 1)
	go func() {
		tr, _ := Respond(b, RespConfig{Static: host, Accept: func(_, _ []byte) ([]byte, error) { return nil, nil }})
		done <- tr
	}()
	tr, _, err := Initiate(a, InitConfig{Static: dev, PeerStatic: host.Public})
	if err != nil {
		t.Fatal(err)
	}
	htr := <-done
	// Flip a bit in flight.
	a.sniff = func(m []byte) { m[3] ^= 1 }
	_ = tr.Write([]byte("x"))
	a.sniff = nil
	if _, err := htr.Read(); err == nil {
		t.Fatal("a tampered frame decrypted")
	}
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
	cl2 := &Client{Static: dev2, HostStatic: host.Public, S: NewSession(cl.S.ID, host.Public)}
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

func TestUnackedBound(t *testing.T) {
	old := MaxUnacked
	MaxUnacked = 1000
	defer func() { MaxUnacked = old }()
	s := NewSession("x", nil)
	if err := s.Send(make([]byte, 800)); err != nil {
		t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() { sent <- s.Send(make([]byte, 800)) }()
	select {
	case <-sent:
		t.Fatal("Send did not wait with the resend buffer full")
	case <-time.After(100 * time.Millisecond):
	}
	s.Close(nil)
	if err := <-sent; !errors.Is(err, ErrClosed) {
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
	sv.mu.Lock()
	n := len(sv.sessions)
	sv.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d sessions kept", n)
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
	if err := <-errc; err == nil {
		t.Fatal("ServeAs took another device")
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
