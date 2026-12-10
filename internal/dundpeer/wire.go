package dundpeer

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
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

// Handshake notices, in order (handshake version 3):
//
//	dialler → hs.open   {hs, offer, name, key, commit}      commit = H(hs, offer, name, key, nonce, eph)
//	dialled → hs.open   {hs, offer, name, key, nonce, eph}
//	dialler → hs.reveal {nonce, eph}                         must match the commit
//	dialler → hs.auth {sig}                                  it has the dialled side's key paired, or
//	dialler → hs.pair                                        to pair (connect only):
//	          dialled → hs.pending {expires}; the person types the code there;
//	          dialled → hs.paired {mac}; the dialler checks mac, then hs.auth as above
//	dialled → hs.auth {sig}                                  after checking the dialler's
//	either  → hs.error {error}, and closes
//	then, sealed (the first frame each way): hs.link {sid, path, seq, replaces}
//
// Every value either side puts into the transcript (and so into the pairing
// code) is fixed before that side sees the other's: the dialler's hs.open
// and its commitment come first, the dialled side's nonce and eph answer
// them, and the reveal can only be what was committed. After the reveal
// neither side adds anything to the transcript, so no one, a middleman
// included, can grind the code. What the dialler chooses later (pair or
// auth, its link id, path kind, dial count, the path it lost) is not in
// the transcript: the choice is the message it sends, and the link's
// values travel sealed in hs.link, after both sides are authenticated.
//
// The dialled side says nothing about the dialler before the dialler has
// authenticated: not whether its key is paired here, not its link id.
// An hs.auth that fails is answered with one error, msgNotAccepted, for
// an unknown key and a bad signature alike.
//
// eph is each side's fresh X25519 key; after hs.auth both derive the link's
// keys from the two (seal.go). sid names the link each side means (Link);
// path is the kind of candidate the dialler used and seq counts its dials,
// for choosing between two paths of one link.
const (
	hsOpen    = "hs.open"
	hsReveal  = "hs.reveal"
	hsAuth    = "hs.auth"
	hsPair    = "hs.pair"
	hsPending = "hs.pending"
	hsPaired  = "hs.paired"
	hsError   = "hs.error"
	hsLink    = "hs.link"
)

// hsVersion is the handshake's own version. Stage 1's had none (1); stage
// 2a's first build was 2 (its code could be ground: docs/decisions.md,
// "pairing fixes after the security review"). A dund that speaks another
// is told which side to upgrade.
const hsVersion = 3

// hsOffer is every handshake version this build speaks. Both sides' lists
// and the version chosen are in the transcript, so a later build that
// speaks two cannot be talked down to the older one by a middleman.
var hsOffer = []int{hsVersion}

// msgNotAccepted is the dialled side's one answer to an hs.auth it does
// not take: the dialler's key is not paired there, or its signature does
// not verify. One text for both, so a probe learns nothing.
const msgNotAccepted = "not accepted: this dund's key is not paired there, or its signature did not verify"

// Size limits. A handshake message is small; a sealed frame on a link has
// a fixed ceiling; a forwarded stream's message fits in a frame of the
// link that carries it (base64 in JSON: 4/3, and the envelope).
const (
	hsMaxMsg    = 64 << 10
	maxFrame    = 16 << 20
	maxFwdData  = 8 << 20
	fwdQueueMax = 32 << 20 // bytes waiting in one forwarded stream's queue
)

type hsOpenBody struct {
	HS     int    `json:"hs,omitempty"`
	Offer  []int  `json:"offer,omitempty"`
	Name   string `json:"name"`
	Key    []byte `json:"key"`
	Commit []byte `json:"commit,omitempty"`
	Nonce  []byte `json:"nonce,omitempty"`
	Eph    []byte `json:"eph,omitempty"`
}

type hsRevealBody struct {
	Nonce []byte `json:"nonce"`
	Eph   []byte `json:"eph"`
}

// hsLinkBody is each side's first sealed frame: its link id, and from the
// dialler the path's kind, its dial count and the path it lost.
type hsLinkBody struct {
	SID  []byte `json:"sid"`
	Path string `json:"path,omitempty"`
	Seq  uint64 `json:"seq,omitempty"`
	// Replaces is the path the dialler had and lost (pathID), when it had
	// one: the other side may not have noticed yet, and must not keep it.
	Replaces []byte `json:"replaces,omitempty"`
}

type hsSig struct {
	Sig []byte `json:"sig"`
}

type hsPairedBody struct {
	MAC []byte `json:"mac"`
}

type hsErr struct {
	Error string `json:"error"`
}

// lp appends p to b, length-prefixed.
func lp(b, p []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(p)))
	return append(b, p...)
}

func intsBytes(vs []int) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.BigEndian.AppendUint32(b, uint32(v))
	}
	return b
}

// commitment is what the dialler's hs.open commits to: everything it puts
// into the transcript, domain-separated.
func commitment(hs int, offer []int, name string, key ed25519.PublicKey, nonce, eph []byte) []byte {
	var b []byte
	b = lp(b, []byte("dun-peer/3 commit"))
	b = lp(b, binary.BigEndian.AppendUint32(nil, uint32(hs)))
	b = lp(b, intsBytes(offer))
	b = lp(b, []byte(name))
	b = lp(b, key)
	b = lp(b, nonce)
	b = lp(b, eph)
	s := sha256.Sum256(b)
	return s[:]
}

// transcript is what is signed, for role ("dialler", "dialled"): the
// handshake version and both sides' offers, both names, identity keys,
// nonces and ephemeral keys, each length-prefixed. Each side's nonce and
// eph are fresh, so a signature is good for one connection only; the role
// keeps a signature from being reflected back as the other side's. Signing
// both ephemeral keys binds the link's keys to both identities (seal.go).
type transcript struct {
	hs             int
	dOffer, sOffer []int
	dName, sName   string
	dKey, sKey     ed25519.PublicKey
	dNonce, sNonce []byte
	dEph, sEph     []byte
}

func (t transcript) bytes(role string) []byte {
	var b []byte
	b = lp(b, []byte("dun-peer/3"))
	b = lp(b, []byte(role))
	b = lp(b, binary.BigEndian.AppendUint32(nil, uint32(t.hs)))
	b = lp(b, intsBytes(t.dOffer))
	b = lp(b, intsBytes(t.sOffer))
	b = lp(b, []byte(t.dName))
	b = lp(b, t.dKey)
	b = lp(b, []byte(t.sName))
	b = lp(b, t.sKey)
	b = lp(b, t.dNonce)
	b = lp(b, t.sNonce)
	b = lp(b, t.dEph)
	b = lp(b, t.sEph)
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

// The pairing code the dialler shows is two parts, typed together on the
// dialled side: ABC-DEF-GHJK.
//
//   - The first six (codeLen) are derived from the transcript (pairCode); they
//     never cross the wire. They commit to both identity keys and both
//     ephemeral keys: a middleman has one transcript with each side, and
//     cannot steer either (every input is fixed before it sees the other
//     side's), so the code the dialler shows is not the one the dialled
//     side waits for, but by a chance of 31^-6 per attempt. This is what
//     the dialled side checks: it authenticates the dialler.
//   - The last four (secretLen) are random, chosen by the dialler, and never
//     sent: they reach the dialled side only through the person. With them
//     the dialled side proves to the dialler that the code was typed there
//     (hs.paired's mac, confirmMAC): a middleman that answers the dialler
//     itself holds that handshake's keys, but not the secret.
const (
	codeLen   = 6
	secretLen = 4
)

func pairCode(t transcript) string {
	sum := sha256.Sum256(t.bytes("pair-code"))
	n := binary.BigEndian.Uint64(sum[:8])
	out := make([]byte, codeLen)
	for i := range out {
		out[i] = codeAlphabet[n%uint64(len(codeAlphabet))]
		n /= uint64(len(codeAlphabet))
	}
	return string(out)
}

// pairSecret is the dialler's random part of the code.
func pairSecret() string {
	out := make([]byte, secretLen)
	for i := range out {
		var b [1]byte
		for {
			_, _ = rand.Read(b[:])
			if int(b[0]) < 256-256%len(codeAlphabet) { // no modulo bias
				break
			}
		}
		out[i] = codeAlphabet[int(b[0])%len(codeAlphabet)]
	}
	return string(out)
}

// confirmMAC is hs.paired's proof: the dialled side had the code typed,
// secret part included, on this very transcript. Its key comes from the
// handshake's shared secret too, so even someone who saw the code (over
// a shoulder) cannot make one for a handshake it is not an end of.
func confirmMAC(shared []byte, t transcript, secret string) ([]byte, error) {
	salt := sha256.Sum256(t.bytes("keys"))
	k, err := hkdf.Key(sha256.New, shared, salt[:], "dun-peer/3 pair confirm", 32)
	if err != nil {
		return nil, err
	}
	h := hmac.New(sha256.New, k)
	h.Write(lp(nil, t.bytes("paired")))
	h.Write(lp(nil, []byte(secret)))
	return h.Sum(nil), nil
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

// ShowCode is a code as shown: ABC-DEF-GHJK.
func ShowCode(c string) string {
	if len(c) != codeLen+secretLen {
		return c
	}
	return c[:3] + "-" + c[3:6] + "-" + c[6:]
}
