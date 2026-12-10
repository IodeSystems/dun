package dundpeer

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"strings"
)

// Envelope is every frame on a peer connection: one JSON object per
// transport message. In the handshake it travels as it is; on the link
// (after the handshake) each one is sealed (seal.go), and an unsealed frame
// ends the connection.
//
//   - A request: id (the sender's, counting up from 1), type, body. Each side
//     numbers its own requests; the two never meet, since a reply names the
//     id it answers in re. An id is the link's, not the path's: a request
//     still unanswered when the link moves to another path is sent again on
//     it with the same id, and the other side answers an id once.
//   - A reply: re, and body or error. More marks an item of a stream (stage
//     2b's session events): the reply without more ends it.
//   - A notice: type and body, no id; nothing answers it. The handshake is
//     notices (hs.*), and so are the link's own (link.*) and a forwarded
//     stream's data (fwd.data, fwd.close).
//
// The envelope is fixed across protocol versions: peer.hello is answered at
// any version, so a peer of another build can be told so.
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
//	dialler → hs.open   {hs, name, key, commit}             commit = SHA-256(nonce, eph)
//	dialled → hs.open   {hs, name, key, nonce, eph, sid, known}
//	dialler → hs.reveal {nonce, eph, sid, path, seq, replaces}  must match the commit
//	dialler → hs.auth {sig}                                  when each knows the other, or
//	dialler → hs.pair                                        to pair (connect only):
//	          dialled → hs.pending {expires}; the person types the code there;
//	          dialled → hs.paired; then hs.auth as above
//	dialled → hs.auth {sig}                                  after checking the dialler's
//	either  → hs.error {error}, and closes
//
// eph is each side's fresh X25519 key; after hs.auth both derive the link's
// keys from the two (seal.go). The commitment makes the dialler choose its
// nonce and eph before it sees the dialled side's, and the dialled side
// choose before it sees the dialler's, so neither end of a middleman can
// grind the pairing code (pairCode). sid names the link each side means
// (Link); path is the kind of candidate the dialler used and seq counts its
// dials, for choosing between two paths of one link.
const (
	hsOpen    = "hs.open"
	hsReveal  = "hs.reveal"
	hsAuth    = "hs.auth"
	hsPair    = "hs.pair"
	hsPending = "hs.pending"
	hsPaired  = "hs.paired"
	hsError   = "hs.error"
)

// hsVersion is the handshake's own version. Stage 1's had none (1); a
// dund that speaks another is told which side to upgrade.
const hsVersion = 2

type hsOpenBody struct {
	HS     int    `json:"hs,omitempty"`
	Name   string `json:"name"`
	Key    []byte `json:"key"`
	Commit []byte `json:"commit,omitempty"`
	Nonce  []byte `json:"nonce,omitempty"`
	Eph    []byte `json:"eph,omitempty"`
	SID    []byte `json:"sid,omitempty"`
	Known  bool   `json:"known,omitempty"`
}

type hsRevealBody struct {
	Nonce []byte `json:"nonce"`
	Eph   []byte `json:"eph"`
	SID   []byte `json:"sid"`
	Path  string `json:"path"`
	Seq   uint64 `json:"seq"`
	// Replaces is the path the dialler had and lost (pathID), when it had
	// one: the other side may not have noticed yet, and must not keep it.
	Replaces []byte `json:"replaces,omitempty"`
}

type hsSig struct {
	Sig []byte `json:"sig"`
}

type hsErr struct {
	Error string `json:"error"`
}

// commitment is what the dialler's hs.open commits to: its nonce and its
// ephemeral key.
func commitment(nonce, eph []byte) []byte {
	h := sha256.New()
	h.Write([]byte("dun-peer/2 commit"))
	h.Write(nonce)
	h.Write(eph)
	return h.Sum(nil)
}

// transcript is what is signed, for role ("dialler", "dialled"): both names,
// identity keys, nonces, ephemeral keys and link ids, and the dialler's
// path and dial count, each length-prefixed. Each side's nonce and eph are
// fresh, so a signature is good for one connection only; the role keeps a
// signature from being reflected back as the other side's. Signing both
// ephemeral keys binds the link's keys to both identities (seal.go).
type transcript struct {
	dName, sName   string
	dKey, sKey     ed25519.PublicKey
	dNonce, sNonce []byte
	dEph, sEph     []byte
	dSID, sSID     []byte
	path           string
	seq            uint64
	replaces       []byte
}

func (t transcript) bytes(role string) []byte {
	var b []byte
	put := func(p []byte) {
		b = binary.BigEndian.AppendUint32(b, uint32(len(p)))
		b = append(b, p...)
	}
	put([]byte("dun-peer/2"))
	put([]byte(role))
	put([]byte(t.dName))
	put(t.dKey)
	put([]byte(t.sName))
	put(t.sKey)
	put(t.dNonce)
	put(t.sNonce)
	put(t.dEph)
	put(t.sEph)
	put(t.dSID)
	put(t.sSID)
	put([]byte(t.path))
	put(binary.BigEndian.AppendUint64(nil, t.seq))
	put(t.replaces)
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
// crosses the wire. It commits to both identity keys and both ephemeral
// keys (and the nonces): a middleman, or a hub that forwards a pairing and
// swaps any of them, has one transcript with each side, so the code the
// dialler shows is not the one the dialled side expects.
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
