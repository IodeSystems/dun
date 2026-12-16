// Package tunnel is the encrypted channel between a device and a host
// through the relay (docs/relay.md "The tunnel"): a Noise_IK handshake
// (X25519, AES-256-GCM, SHA-256; github.com/flynn/noise), then numbered
// frames that each side resends until the other acknowledges them, so a
// session continues across a reconnect (session.go), and streams over them
// that carry the desk's HTTP and WebSocket calls (mux.go).
//
// The desk's half is desk/src/relay/ (noise.ts, session.ts, mux.ts); the
// two are tested against each other with shared vectors
// (desk/src/relay/vectors.json) and a live handshake.
package tunnel

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/flynn/noise"
)

// Prologue is mixed into every handshake: both sides must speak this
// version of the tunnel.
const Prologue = "dun-tunnel-v1"

// MaxMessage is the largest Noise message, ciphertext and tag (the Noise
// spec's limit).
const MaxMessage = noise.MaxMsgLen

// maxPlain is the most plaintext one transport message carries.
const maxPlain = MaxMessage - 16

// RekeyEvery: each direction's key is replaced (Noise's Rekey) after this
// many messages, at the same message on both sides.
const RekeyEvery = 1 << 16

// HandshakeTimeout bounds a handshake.
const HandshakeTimeout = 15 * time.Second

// Suite is the tunnel's Noise cipher suite (a function: nothing of the
// package is a variable another system's code could reach or swap,
// docs/relay.md "Isolation").
func Suite() noise.CipherSuite {
	return noise.NewCipherSuite(noise.DH25519, noise.CipherAESGCM, noise.HashSHA256)
}

// Conn carries whole messages: a WebSocket, or a channel of the relay.
type Conn interface {
	ReadMessage() ([]byte, error)
	WriteMessage([]byte) error
	Close() error
}

// Keypair is an X25519 key pair.
type Keypair = noise.DHKey

// GenerateKeypair makes an X25519 key pair.
func GenerateKeypair() (Keypair, error) { return noise.DH25519.GenerateKeypair(rand.Reader) }

// KeypairFromPrivate is the key pair of an X25519 private key.
func KeypairFromPrivate(priv []byte) (Keypair, error) {
	return noise.DH25519.GenerateKeypair(fixedReader(priv))
}

type fixedReader []byte

func (f fixedReader) Read(p []byte) (int, error) { return copy(p, f), nil }

// Transport is an established Noise channel over a Conn.
type Transport struct {
	c    Conn
	Peer []byte // the peer's static X25519 key

	wmu   sync.Mutex
	send  *noise.CipherState
	sent  uint64
	rmu   sync.Mutex
	recv  *noise.CipherState
	recvd uint64
	once  sync.Once
	// rekey overrides RekeyEvery (tests).
	rekey uint64
}

func (t *Transport) rekeyEvery() uint64 {
	if t.rekey != 0 {
		return t.rekey
	}
	return RekeyEvery
}

// ErrTooLarge is a message over maxPlain.
var ErrTooLarge = errors.New("tunnel: message too large")

// Write encrypts and sends one message.
func (t *Transport) Write(p []byte) error {
	if len(p) > maxPlain {
		return ErrTooLarge
	}
	t.wmu.Lock()
	defer t.wmu.Unlock()
	ct, err := t.send.Encrypt(make([]byte, 0, len(p)+16), nil, p)
	if err != nil {
		return err
	}
	t.sent++
	if t.sent%t.rekeyEvery() == 0 {
		t.send.Rekey()
	}
	return t.c.WriteMessage(ct)
}

// Read receives and decrypts one message. Any failure is final: the
// caller closes the transport.
func (t *Transport) Read() ([]byte, error) {
	t.rmu.Lock()
	defer t.rmu.Unlock()
	ct, err := t.c.ReadMessage()
	if err != nil {
		return nil, err
	}
	if len(ct) > MaxMessage {
		return nil, ErrTooLarge
	}
	p, err := t.recv.Decrypt(nil, nil, ct)
	if err != nil {
		return nil, fmt.Errorf("tunnel: a message does not decrypt: %w", err)
	}
	t.recvd++
	if t.recvd%t.rekeyEvery() == 0 {
		t.recv.Rekey()
	}
	return p, nil
}

// Close closes the underlying connection.
func (t *Transport) Close() error {
	var err error
	t.once.Do(func() { err = t.c.Close() })
	return err
}

// InitConfig is the initiator's (a device's) side of a handshake.
type InitConfig struct {
	Static     Keypair
	PeerStatic []byte // the host's X25519 key, from the system's list
	Payload    []byte // sent encrypted in the first message
	Random     io.Reader
}

// withTimeout runs f, closing c if it takes longer than HandshakeTimeout.
func withTimeout(c Conn, f func() error) error {
	t := time.AfterFunc(HandshakeTimeout, func() { _ = c.Close() })
	err := f()
	if !t.Stop() && err == nil {
		err = errors.New("tunnel: handshake timed out")
	}
	return err
}

// Initiate runs the initiator's handshake: -> e, es, s, ss (with
// payload); <- e, ee, se. It returns the transport and the responder's
// payload. On any error c is closed.
func Initiate(c Conn, cfg InitConfig) (*Transport, []byte, error) {
	var t *Transport
	var reply []byte
	err := withTimeout(c, func() error {
		hs, err := noise.NewHandshakeState(noise.Config{
			CipherSuite: Suite(), Random: cfg.Random, Pattern: noise.HandshakeIK, Initiator: true,
			Prologue: []byte(Prologue), StaticKeypair: cfg.Static, PeerStatic: cfg.PeerStatic,
		})
		if err != nil {
			return err
		}
		m1, _, _, err := hs.WriteMessage(nil, cfg.Payload)
		if err != nil {
			return err
		}
		if err := c.WriteMessage(m1); err != nil {
			return err
		}
		m2, err := c.ReadMessage()
		if err != nil {
			return err
		}
		if len(m2) > MaxMessage {
			return ErrTooLarge
		}
		p, cs1, cs2, err := hs.ReadMessage(nil, m2)
		if err != nil {
			return fmt.Errorf("tunnel: handshake: %w", err)
		}
		if cs1 == nil || cs2 == nil {
			return errors.New("tunnel: handshake did not complete")
		}
		reply = p
		t = &Transport{c: c, Peer: append([]byte(nil), cfg.PeerStatic...), send: cs1, recv: cs2}
		return nil
	})
	if err != nil {
		_ = c.Close()
		return nil, nil, err
	}
	return t, reply, nil
}

// RespConfig is the responder's (a host's) side of a handshake.
type RespConfig struct {
	Static Keypair
	Random io.Reader
	// Accept sees the initiator's static key and payload before anything
	// is sent back; an error refuses the handshake (the connection is
	// closed with nothing said). Its answer is sent encrypted.
	Accept func(peerStatic, payload []byte) ([]byte, error)
}

// Respond runs the responder's handshake. On any error c is closed.
func Respond(c Conn, cfg RespConfig) (*Transport, error) {
	var t *Transport
	err := withTimeout(c, func() error {
		hs, err := noise.NewHandshakeState(noise.Config{
			CipherSuite: Suite(), Random: cfg.Random, Pattern: noise.HandshakeIK, Initiator: false,
			Prologue: []byte(Prologue), StaticKeypair: cfg.Static,
		})
		if err != nil {
			return err
		}
		m1, err := c.ReadMessage()
		if err != nil {
			return err
		}
		if len(m1) > MaxMessage {
			return ErrTooLarge
		}
		p, _, _, err := hs.ReadMessage(nil, m1)
		if err != nil {
			return fmt.Errorf("tunnel: handshake: %w", err)
		}
		peer := append([]byte(nil), hs.PeerStatic()...)
		reply, err := cfg.Accept(peer, p)
		if err != nil {
			return err
		}
		m2, cs1, cs2, err := hs.WriteMessage(nil, reply)
		if err != nil {
			return err
		}
		if cs1 == nil || cs2 == nil {
			return errors.New("tunnel: handshake did not complete")
		}
		if err := c.WriteMessage(m2); err != nil {
			return err
		}
		t = &Transport{c: c, Peer: peer, send: cs2, recv: cs1}
		return nil
	})
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	return t, nil
}
