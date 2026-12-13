// Package tunnel is the encrypted channel between a device and a host
// through the relay (docs/relay.md "The tunnel"). The channel is
// agentkit's securelink: a Noise_IK handshake (X25519, AES-256-GCM,
// SHA-256), numbered frames that each side resends until the other
// acknowledges them, so a session continues across a reconnect
// (securelink.Session), and the resume handshake in the Noise payloads
// (securelink.ResumeServer, ResumeClient). This package adds the device's
// and the host's sides of it (client.go, server.go) and the streams over a
// session that carry the desk's HTTP and WebSocket calls (mux.go).
//
// The desk's half is desk/src/relay/ (noise.ts, session.ts, mux.ts); the
// two are tested against each other with shared vectors
// (desk/src/relay/vectors.json) and a live handshake, and this package's
// tests run the old flynn/noise handshake against securelink's.
package tunnel

import (
	"context"
	"time"

	"github.com/iodesystems/agentkit/securelink"
)

// Prologue is mixed into every handshake: both sides must speak this
// version of the tunnel.
const Prologue = "dun-tunnel-v1"

// MaxMessage is the largest Noise message, ciphertext and tag (the Noise
// spec's limit).
const MaxMessage = securelink.MaxMessage

// MaxData is the largest payload one session frame carries.
const MaxData = securelink.MaxData

// HandshakeTimeout bounds a handshake.
var HandshakeTimeout = 15 * time.Second

// Conn carries whole messages: a WebSocket, or a channel of the relay.
type Conn = securelink.Conn

// Keypair is an X25519 key pair.
type Keypair = securelink.Keypair

// Session is one side of a resumable session.
type Session = securelink.Session

// Errors.
var (
	ErrClosed   = securelink.ErrClosed
	ErrProtocol = securelink.ErrProtocol
	ErrTooLarge = securelink.ErrTooLarge
)

// GenerateKeypair makes an X25519 key pair.
func GenerateKeypair() (Keypair, error) { return securelink.GenerateKeypair() }

// KeypairFromPrivate is the key pair of an X25519 private key.
func KeypairFromPrivate(priv []byte) (Keypair, error) { return securelink.KeypairFromPrivate(priv) }

func handshakeCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), HandshakeTimeout)
}
