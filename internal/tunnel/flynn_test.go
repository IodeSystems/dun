package tunnel

// The live cross-test: the tunnel's handshake and transport as they were
// before securelink (github.com/flynn/noise, kept as a test-only
// dependency), against securelink's, both ways, and a session that
// resumes across the two. A device or host still running the old code
// (a desk on an old build talks to the same wire through noise.ts) must
// not be able to tell.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/flynn/noise"
	"github.com/iodesystems/agentkit/securelink"
)

var flynnSuite = noise.NewCipherSuite(noise.DH25519, noise.CipherAESGCM, noise.HashSHA256)

// flynnT is the old tunnel's Transport, without the rekey (the vectors
// check rekey; a live test would need 2^16 messages).
type flynnT struct {
	c          Conn
	send, recv *noise.CipherState
	peer       []byte
}

func (t *flynnT) Write(p []byte) error {
	ct, err := t.send.Encrypt(nil, nil, p)
	if err != nil {
		return err
	}
	return t.c.WriteMessage(ct)
}

func (t *flynnT) Read() ([]byte, error) {
	ct, err := t.c.ReadMessage()
	if err != nil {
		return nil, err
	}
	return t.recv.Decrypt(nil, nil, ct)
}

func flynnKey(k Keypair) noise.DHKey { return noise.DHKey{Private: k.Private, Public: k.Public} }

// flynnInitiate is the old tunnel's Initiate.
func flynnInitiate(c Conn, static Keypair, peer, payload []byte) (*flynnT, []byte, error) {
	hs, err := noise.NewHandshakeState(noise.Config{CipherSuite: flynnSuite, Pattern: noise.HandshakeIK, Initiator: true,
		Prologue: []byte(Prologue), StaticKeypair: flynnKey(static), PeerStatic: peer})
	if err != nil {
		return nil, nil, err
	}
	m1, _, _, err := hs.WriteMessage(nil, payload)
	if err != nil {
		return nil, nil, err
	}
	if err := c.WriteMessage(m1); err != nil {
		return nil, nil, err
	}
	m2, err := c.ReadMessage()
	if err != nil {
		return nil, nil, err
	}
	p, cs1, cs2, err := hs.ReadMessage(nil, m2)
	if err != nil {
		return nil, nil, err
	}
	if cs1 == nil || cs2 == nil {
		return nil, nil, errors.New("the handshake did not complete")
	}
	return &flynnT{c: c, send: cs1, recv: cs2, peer: peer}, p, nil
}

// flynnRespond is the old tunnel's Respond.
func flynnRespond(c Conn, static Keypair, accept func(peer, payload []byte) []byte) (*flynnT, error) {
	hs, err := noise.NewHandshakeState(noise.Config{CipherSuite: flynnSuite, Pattern: noise.HandshakeIK,
		Prologue: []byte(Prologue), StaticKeypair: flynnKey(static)})
	if err != nil {
		return nil, err
	}
	m1, err := c.ReadMessage()
	if err != nil {
		return nil, err
	}
	p, _, _, err := hs.ReadMessage(nil, m1)
	if err != nil {
		return nil, err
	}
	peer := append([]byte(nil), hs.PeerStatic()...)
	m2, cs1, cs2, err := hs.WriteMessage(nil, accept(peer, p))
	if err != nil {
		return nil, err
	}
	if err := c.WriteMessage(m2); err != nil {
		return nil, err
	}
	return &flynnT{c: c, send: cs2, recv: cs1, peer: peer}, nil
}

type msgRW interface {
	Write([]byte) error
	Read() ([]byte, error)
}

func exchange(t *testing.T, dev, host msgRW) {
	t.Helper()
	for i := range 5 {
		msg := fmt.Appendf(nil, "frame %d", i)
		if err := dev.Write(msg); err != nil {
			t.Fatal(err)
		}
		if p, err := host.Read(); err != nil || !bytes.Equal(p, msg) {
			t.Fatalf("to the host %d: %q %v", i, p, err)
		}
		if err := host.Write(msg); err != nil {
			t.Fatal(err)
		}
		if p, err := dev.Read(); err != nil || !bytes.Equal(p, msg) {
			t.Fatalf("to the device %d: %q %v", i, p, err)
		}
	}
}

func TestOldInitiatorAgainstSecurelinkResponder(t *testing.T) {
	dev, host := keys(t)
	a, b := pipe()
	type res struct {
		tr  *securelink.Transport
		acc securelink.Accepted
		err error
	}
	done := make(chan res, 1)
	go func() {
		tr, acc, err := securelink.Respond(context.Background(), b, securelink.RespConfig{Prologue: Prologue, Static: host,
			Verify: func(h securelink.Hello) (securelink.Accepted, error) {
				if string(h.Payload) != "hello" {
					return securelink.Accepted{}, errors.New("payload")
				}
				return securelink.Accepted{Reply: []byte("welcome")}, nil
			}})
		done <- res{tr, acc, err}
	}()
	ft, reply, err := flynnInitiate(a, dev, host.Public, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if string(reply) != "welcome" || !bytes.Equal(r.acc.Static, dev.Public) {
		t.Fatalf("reply %q, peer %x", reply, r.acc.Static)
	}
	exchange(t, ft, r.tr)
}

func TestSecurelinkInitiatorAgainstOldResponder(t *testing.T) {
	dev, host := keys(t)
	a, b := pipe()
	type res struct {
		ft  *flynnT
		err error
	}
	done := make(chan res, 1)
	go func() {
		ft, err := flynnRespond(b, host, func(peer, p []byte) []byte {
			if !bytes.Equal(peer, dev.Public) || string(p) != "hello" {
				return []byte("wrong")
			}
			return []byte("welcome")
		})
		done <- res{ft, err}
	}()
	tr, reply, err := securelink.Initiate(context.Background(), a, securelink.InitConfig{Prologue: Prologue, Static: dev, PeerStatic: host.Public, Payload: []byte("hello")})
	if err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if string(reply) != "welcome" {
		t.Fatalf("reply %q", reply)
	}
	exchange(t, tr, r.ft)
}

// oldFrame is a session frame read back with the tunnel's layout.
type oldFrame struct {
	typ      byte
	seq, ack uint64
	body     []byte
}

func readFrame(t *testing.T, tr msgRW) oldFrame {
	t.Helper()
	b, err := tr.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 17 {
		t.Fatalf("a frame of %d bytes", len(b))
	}
	return oldFrame{b[0], binary.BigEndian.Uint64(b[1:]), binary.BigEndian.Uint64(b[9:]), b[17:]}
}

// readData reads frames to the next data frame (acks come and go).
func readData(t *testing.T, tr msgRW) oldFrame {
	t.Helper()
	for {
		f := readFrame(t, tr)
		if f.typ == 1 {
			return f
		}
		if f.typ != 2 {
			t.Fatalf("a frame of type %d", f.typ)
		}
	}
}

type welcome struct {
	V       int    `json:"v"`
	Session string `json:"session"`
	Recv    uint64 `json:"recv"`
	Resumed bool   `json:"resumed"`
}

// An old device (flynn handshake, frames by hand) against the host's
// Server: a session, a stream, a drop, a resume with what the device had
// received, and what the host had not got acknowledged sent again.
func TestOldDeviceResumesOnSecurelinkHost(t *testing.T) {
	dev, host := keys(t)
	sv := echoServer(host, dev.Public)

	dial := func(hello map[string]any) (*flynnT, welcome, *pipeEnd) {
		t.Helper()
		a, b := pipe()
		errc := make(chan error, 1)
		go func() { errc <- sv.Serve(b) }()
		p, _ := json.Marshal(hello)
		ft, reply, err := flynnInitiate(a, dev, host.Public, p)
		if err != nil {
			t.Fatal(err)
		}
		if err := <-errc; err != nil {
			t.Fatal(err)
		}
		var w welcome
		if err := json.Unmarshal(reply, &w); err != nil || w.V != 1 {
			t.Fatalf("welcome %q: %v", reply, err)
		}
		// An ack first, as the desk sends now: it proves this side to a
		// host that may still hold the old transport (a resume onto a
		// half-open session waits for it).
		if err := ft.Write(EncodeFrame(2, 0, uint64(hello["recv"].(int)), nil)); err != nil {
			t.Fatal(err)
		}
		return ft, w, a
	}
	ft, w, a := dial(map[string]any{"v": 1, "recv": 0})
	if w.Resumed || w.Session == "" {
		t.Fatalf("first welcome %+v", w)
	}
	// securelink's host acknowledges first, on every attach.
	if f := readFrame(t, ft); f.typ != 2 || f.seq != 0 || f.ack != 0 {
		t.Fatalf("the first frame %+v, want ack 0", f)
	}
	open := EncodeStreamFrame(OpOpen, 1, 0, mustJSON(OpenMsg{Kind: "ws", Path: "/echo"}))
	if err := ft.Write(EncodeFrame(1, 1, 0, open)); err != nil {
		t.Fatal(err)
	}
	if err := ft.Write(EncodeFrame(1, 2, 0, EncodeStreamFrame(OpData, 1, FlagFin, []byte("one")))); err != nil {
		t.Fatal(err)
	}
	f := readData(t, ft)
	if f.seq != 1 || !bytes.Equal(f.body, EncodeStreamFrame(OpData, 1, FlagFin, []byte("one"))) {
		t.Fatalf("echo %+v", f)
	}
	// The device drops, having received seq 1 and acknowledged nothing:
	// the host must send seq 1 again on the resume.
	_ = a.Close()
	ft, w2, _ := dial(map[string]any{"v": 1, "session": w.Session, "recv": 0})
	if !w2.Resumed || w2.Session != w.Session || w2.Recv != 2 {
		t.Fatalf("resume welcome %+v, want resumed with recv 2", w2)
	}
	if f := readFrame(t, ft); f.typ != 2 || f.ack != 2 {
		t.Fatalf("the first frame after the resume %+v, want ack 2", f)
	}
	if f := readData(t, ft); f.seq != 1 {
		t.Fatalf("resent %+v, want seq 1", f)
	}
	if err := ft.Write(EncodeFrame(1, 3, 1, EncodeStreamFrame(OpData, 1, FlagFin, []byte("two")))); err != nil {
		t.Fatal(err)
	}
	if f := readData(t, ft); f.seq != 2 || !bytes.Equal(f.body, EncodeStreamFrame(OpData, 1, FlagFin, []byte("two"))) {
		t.Fatalf("echo after the resume %+v", f)
	}
}

// The device's Client (securelink) against an old host (flynn handshake,
// frames by hand): the host resumes, saying what it had received, and the
// device sends the rest again, in order.
func TestSecurelinkDeviceResumesOnOldHost(t *testing.T) {
	dev, host := keys(t)
	cl := &Client{Static: dev, HostStatic: host.Public}

	serve := func(answer func(hello map[string]any) welcome) (*flynnT, *pipeEnd) {
		t.Helper()
		a, b := pipe()
		done := make(chan *flynnT, 1)
		go func() {
			ft, err := flynnRespond(b, host, func(peer, p []byte) []byte {
				var h map[string]any
				_ = json.Unmarshal(p, &h)
				r, _ := json.Marshal(answer(h))
				return r
			})
			if err != nil {
				t.Error(err)
			}
			done <- ft
		}()
		if err := cl.Connect(a); err != nil {
			t.Fatal(err)
		}
		return <-done, a
	}
	ft, a := serve(func(h map[string]any) welcome {
		if h["v"] != float64(1) || h["session"] != nil {
			t.Errorf("first hello %v", h)
		}
		return welcome{V: 1, Session: "S"}
	})
	if cl.S.ID != "S" {
		t.Fatalf("session %q", cl.S.ID)
	}
	st, err := cl.M.OpenStream(OpenMsg{Kind: "ws", Path: "/echo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"one", "two"} {
		if err := st.Data(false, []byte(m)); err != nil {
			t.Fatal(err)
		}
	}
	for want := uint64(1); want <= 3; want++ {
		if f := readData(t, ft); f.seq != want {
			t.Fatalf("seq %d, want %d", f.seq, want)
		}
	}
	// The host answers on the stream, then the transport drops.
	if err := ft.Write(EncodeFrame(1, 1, 1, EncodeStreamFrame(OpData, 1, FlagFin, []byte("one")))); err != nil {
		t.Fatal(err)
	}
	if got := recvData(t, st); string(got) != "one" {
		t.Fatalf("got %q", got)
	}
	_ = a.Close()
	if err := st.Data(false, []byte("three")); err != nil {
		t.Fatal(err)
	}
	// The host had received seq 1 (the open) only.
	ft, _ = serve(func(h map[string]any) welcome {
		if h["session"] != "S" || h["recv"] != float64(1) {
			t.Errorf("resume hello %v, want session S, recv 1", h)
		}
		return welcome{V: 1, Session: "S", Recv: 1, Resumed: true}
	})
	if f := readFrame(t, ft); f.typ != 2 || f.ack != 1 {
		t.Fatalf("the first frame after the resume %+v, want ack 1", f)
	}
	for want := uint64(2); want <= 4; want++ {
		f := readData(t, ft)
		if f.seq != want {
			t.Fatalf("resent seq %d, want %d", f.seq, want)
		}
		if want == 4 && !bytes.Equal(f.body, EncodeStreamFrame(OpData, 1, FlagFin, []byte("three"))) {
			t.Fatalf("seq 4: %q", f.body)
		}
	}
}
