package dundpeer

import (
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/crypto/chacha20poly1305"
)

// Sealing (docs/multi-host.md, ground rule 1: no plain text). After the
// handshake every frame on a path is sealed with ChaCha20-Poly1305 under a
// key for its direction:
//
//	shared  = X25519(dialler's eph, dialled's eph)
//	salt    = SHA-256(the transcript, role "keys")
//	d2s     = HKDF-SHA256(shared, salt, "dun-peer/3 dialler to dialled")
//	s2d     = HKDF-SHA256(shared, salt, "dun-peer/3 dialled to dialler")
//
// The ephemeral keys are made for one handshake and dropped after it
// (forward secrecy: the ed25519 keys sign, they never encrypt, so a stolen
// identity key opens no recorded link). Both ephemeral keys are in the
// transcript each side signs, so the keys are bound to both identities: a
// middleman that swaps one cannot sign for it.
//
// A frame is the sender's counter (8 bytes, big-endian, from 0) and the
// AEAD's output, with the counter as the nonce and as associated data. The
// receiver takes only the next counter: a frame replayed, dropped or
// reordered, tampered with, sealed for the other direction, or not sealed
// at all fails, and the path closes.

const frameHeader = 8

// ephemeral is one side's fresh X25519 key for a handshake.
func ephemeral() (*ecdh.PrivateKey, error) { return ecdh.X25519().GenerateKey(rand.Reader) }

// sealer is one direction of a path.
type sealer struct {
	aead cipher.AEAD
	n    uint64
}

// sharedSecret is X25519 of this side's ephemeral key and the other's.
func sharedSecret(priv *ecdh.PrivateKey, peerEph []byte) ([]byte, error) {
	pub, err := ecdh.X25519().NewPublicKey(peerEph)
	if err != nil {
		return nil, fmt.Errorf("the other side's ephemeral key: %w", err)
	}
	return priv.ECDH(pub) // an all-zero result (a low-order key) is an error
}

// pathKeys derives a path's two sealers from the handshake: tx is this
// side's sending direction.
func pathKeys(shared []byte, t transcript, dialler bool) (tx, rx *sealer, err error) {
	d2s, s2d, err := deriveKeys(shared, t)
	if err != nil {
		return nil, nil, err
	}
	if dialler {
		return d2s, s2d, nil
	}
	return s2d, d2s, nil
}

func deriveKeys(shared []byte, t transcript) (d2s, s2d *sealer, err error) {
	salt := sha256.Sum256(t.bytes("keys"))
	mk := func(info string) (*sealer, error) {
		k, err := hkdf.Key(sha256.New, shared, salt[:], info, chacha20poly1305.KeySize)
		if err != nil {
			return nil, err
		}
		a, err := chacha20poly1305.New(k)
		if err != nil {
			return nil, err
		}
		return &sealer{aead: a}, nil
	}
	if d2s, err = mk("dun-peer/3 dialler to dialled"); err != nil {
		return nil, nil, err
	}
	s2d, err = mk("dun-peer/3 dialled to dialler")
	return d2s, s2d, err
}

func frameNonce(n uint64) []byte {
	var b [chacha20poly1305.NonceSize]byte
	binary.BigEndian.PutUint64(b[4:], n)
	return b[:]
}

// seal is the next frame for pt. The caller serialises.
func (s *sealer) seal(pt []byte) []byte {
	out := binary.BigEndian.AppendUint64(make([]byte, 0, frameHeader+len(pt)+s.aead.Overhead()), s.n)
	out = s.aead.Seal(out, frameNonce(s.n), pt, out[:frameHeader])
	s.n++
	return out
}

var errUnsealed = errors.New("a frame that is not sealed for this link: refused")

// open is the plaintext of the next frame; any frame but the next one
// sealed by the other side is an error.
func (s *sealer) open(f []byte) ([]byte, error) {
	if len(f) < frameHeader+s.aead.Overhead() || len(f) > maxFrame {
		return nil, errUnsealed
	}
	n := binary.BigEndian.Uint64(f[:frameHeader])
	if n != s.n {
		return nil, fmt.Errorf("frame %d where %d was due: replayed, dropped or reordered: refused", n, s.n)
	}
	pt, err := s.aead.Open(nil, frameNonce(n), f[frameHeader:], f[:frameHeader])
	if err != nil {
		return nil, errUnsealed
	}
	s.n++
	return pt, nil
}
