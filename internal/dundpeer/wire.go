package dundpeer

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"strings"
)

// Envelope is every frame on /peer, one JSON object per WebSocket text
// message, in the handshake and on the link.
//
//   - A request: id (the sender's, counting up from 1), type, body. Each side
//     numbers its own requests; the two never meet, since a reply names the
//     id it answers in re.
//   - A reply: re, and body or error. More marks an item of a stream (stage
//     2's session events): the reply without more ends it.
//   - A notice: type and body, no id; nothing answers it. The handshake is
//     notices (hs.*).
//
// The envelope is fixed across protocol versions: peer.hello is answered at
// any v, so a peer of another build can be told so.
type Envelope struct {
	ID    uint64          `json:"id,omitempty"`
	Re    uint64          `json:"re,omitempty"`
	Type  string          `json:"type,omitempty"`
	Body  json.RawMessage `json:"body,omitempty"`
	Error string          `json:"error,omitempty"`
	More  bool            `json:"more,omitempty"`
}

// Handshake notices, in order:
//
//	dialler → hs.open   {name, key, commit}       commit = SHA-256 of its nonce
//	dialled → hs.open   {name, key, nonce, known} known: the dialler's key is paired here
//	dialler → hs.reveal {nonce}
//	dialler → hs.auth {sig}                        when each knows the other, or
//	dialler → hs.pair                              to pair (connect only):
//	          dialled → hs.pending {expires}; the person types the code there;
//	          dialled → hs.paired; then hs.auth as above
//	dialled → hs.auth {sig}                        after checking the dialler's
//	either  → hs.error {error}, and closes
//
// The commitment makes the dialler choose its nonce before it sees the
// dialled side's, and the dialled side choose before it sees the
// dialler's, so neither can grind the pairing code (pairCode).
const (
	hsOpen    = "hs.open"
	hsReveal  = "hs.reveal"
	hsAuth    = "hs.auth"
	hsPair    = "hs.pair"
	hsPending = "hs.pending"
	hsPaired  = "hs.paired"
	hsError   = "hs.error"
)

type hsOpenBody struct {
	Name   string `json:"name"`
	Key    []byte `json:"key"`
	Commit []byte `json:"commit,omitempty"`
	Nonce  []byte `json:"nonce,omitempty"`
	Known  bool   `json:"known,omitempty"`
}

type hsNonce struct {
	Nonce []byte `json:"nonce"`
}

type hsSig struct {
	Sig []byte `json:"sig"`
}

type hsErr struct {
	Error string `json:"error"`
}

// transcript is what is signed, for role ("dialler", "dialled"): both names,
// both keys, both nonces, each length-prefixed. Each side's nonce is fresh,
// so a signature is good for one connection only; the role keeps a
// signature from being reflected back as the other side's.
type transcript struct {
	dName, sName   string
	dKey, sKey     ed25519.PublicKey
	dNonce, sNonce []byte
}

func (t transcript) bytes(role string) []byte {
	var b []byte
	put := func(p []byte) {
		b = binary.BigEndian.AppendUint32(b, uint32(len(p)))
		b = append(b, p...)
	}
	put([]byte("dun-peer/1"))
	put([]byte(role))
	put([]byte(t.dName))
	put(t.dKey)
	put([]byte(t.sName))
	put(t.sKey)
	put(t.dNonce)
	put(t.sNonce)
	return b
}

func (t transcript) sign(k ed25519.PrivateKey, role string) []byte {
	return ed25519.Sign(k, t.bytes(role))
}

func (t transcript) verify(pub ed25519.PublicKey, role string, sig []byte) bool {
	return len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, t.bytes(role), sig)
}

// codeAlphabet has no 0/O, 1/I/L: a code is read off one screen and typed
// on another.
const codeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

// pairCode is the code both sides derive from the transcript; it never
// crosses the wire. A man in the middle has one transcript with each side,
// so the code the dialler shows is not the one the dialled side expects.
func pairCode(t transcript) string {
	sum := sha256.Sum256(t.bytes("pair-code"))
	n := binary.BigEndian.Uint64(sum[:8])
	out := make([]byte, 6)
	for i := range out {
		out[i] = codeAlphabet[n%uint64(len(codeAlphabet))]
		n /= uint64(len(codeAlphabet))
	}
	return string(out)
}

// normCode reads a typed code: case and dashes or spaces do not matter.
func normCode(s string) string {
	s = strings.ToUpper(s)
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, s)
}

// ShowCode is a code as shown: ABC-DEF.
func ShowCode(c string) string {
	if len(c) != 6 {
		return c
	}
	return c[:3] + "-" + c[3:]
}
