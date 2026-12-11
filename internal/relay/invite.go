package relay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Invites (docs/relay.md "Invite-only relays"). The operator mints them
// offline with an Ed25519 key the relay never holds: the relay has only
// the public half (serve --hostless --invite-key), so nothing on the
// server can make one, and the operator needs no access to the server to
// make one.
//
// An invite is 79 bytes, written in lowercase base32 (127 characters;
// case, spaces and dashes are ignored when it is read back, so a phone
// that capitalises it or a chat that wraps it does no harm):
//
//	version (1) = 1
//	id      (8)  random: the relay counts redemptions by it
//	expires (4)  unix seconds, big-endian; 0 never
//	uses    (2)  how many systems it may admit, big-endian
//	sig     (64) Ed25519 over InviteLabel + the 15 bytes before it
//
// A revocation is the same shape with its own label, so one cannot be
// passed off as the other:
//
//	version (1) = 1
//	kind    (1) 's' a system, 'i' an invite
//	id      (16 for a system, 8 for an invite)
//	at      (4) unix seconds
//	sig     (64) over RevokeLabel + the bytes before it
const (
	InviteLabel = "dun-relay-invite-v1\n"
	RevokeLabel = "dun-relay-revoke-v1\n"
)

const (
	inviteBody = 1 + 8 + 4 + 2
	inviteLen  = inviteBody + ed25519.SignatureSize
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// Invite is a verified invite's contents.
type Invite struct {
	ID      string // hex of the 8 random bytes
	Expires time.Time
	Uses    int
}

// MintInvite makes an invite signed with the operator's key.
func MintInvite(key ed25519.PrivateKey, expires time.Time, uses int) (code string, inv Invite, err error) {
	if uses < 1 || uses > 65535 {
		return "", inv, errors.New("an invite's uses are 1 to 65535")
	}
	b := make([]byte, inviteBody, inviteLen)
	b[0] = 1
	if _, err := rand.Read(b[1:9]); err != nil {
		return "", inv, err
	}
	var exp uint32
	if !expires.IsZero() {
		exp = uint32(expires.Unix())
	}
	binary.BigEndian.PutUint32(b[9:], exp)
	binary.BigEndian.PutUint16(b[13:], uint16(uses))
	b = append(b, ed25519.Sign(key, append([]byte(InviteLabel), b...))...)
	inv = Invite{ID: hex.EncodeToString(b[1:9]), Uses: uses}
	if exp != 0 {
		inv.Expires = time.Unix(int64(exp), 0)
	}
	return strings.ToLower(b32.EncodeToString(b)), inv, nil
}

// NormalizeCode is an invite or revocation as typed, without case, spaces
// or dashes.
func NormalizeCode(s string) string {
	var out strings.Builder
	for _, r := range strings.ToUpper(s) {
		if (r >= 'A' && r <= 'Z') || (r >= '2' && r <= '7') {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func decodeCode(s string) ([]byte, error) {
	b, err := b32.DecodeString(NormalizeCode(s))
	if err != nil {
		return nil, errors.New("not a code this relay can read")
	}
	return b, nil
}

// errBadInvite: a code that is not an invite signed by one of the keys.
var errBadInvite = errors.New("that is not an invite for this relay")

// ParseInvite checks code's signature against keys (expiry and uses are
// the caller's).
func ParseInvite(code string, keys []ed25519.PublicKey) (Invite, error) {
	b, err := decodeCode(code)
	if err != nil || len(b) != inviteLen || b[0] != 1 {
		return Invite{}, errBadInvite
	}
	msg := append([]byte(InviteLabel), b[:inviteBody]...)
	ok := false
	for _, k := range keys {
		if ed25519.Verify(k, msg, b[inviteBody:]) {
			ok = true
			break
		}
	}
	if !ok {
		return Invite{}, errBadInvite
	}
	inv := Invite{ID: hex.EncodeToString(b[1:9]), Uses: int(binary.BigEndian.Uint16(b[13:]))}
	if exp := binary.BigEndian.Uint32(b[9:]); exp != 0 {
		inv.Expires = time.Unix(int64(exp), 0)
	}
	return inv, nil
}

// Revocation kinds.
const (
	RevokeSystem = 's'
	RevokeInvite = 'i'
)

// Revocation is a verified revocation.
type Revocation struct {
	Kind byte   // RevokeSystem or RevokeInvite
	ID   string // hex: a relay system id (16 bytes) or an invite id (8)
	At   time.Time
}

// MintRevocation signs a revocation of a system (its relay id, 32 hex) or
// an invite (its id, 16 hex).
func MintRevocation(key ed25519.PrivateKey, kind byte, id string) (string, error) {
	raw, err := hex.DecodeString(id)
	if err != nil || (kind == RevokeSystem && len(raw) != 16) || (kind == RevokeInvite && len(raw) != 8) || (kind != RevokeSystem && kind != RevokeInvite) {
		return "", fmt.Errorf("%q: a system's relay id is 32 hex digits, an invite's id 16", id)
	}
	b := []byte{1, kind}
	b = append(b, raw...)
	b = binary.BigEndian.AppendUint32(b, uint32(time.Now().Unix()))
	b = append(b, ed25519.Sign(key, append([]byte(RevokeLabel), b...))...)
	return strings.ToLower(b32.EncodeToString(b)), nil
}

// ParseRevocation checks a revocation's signature against keys.
func ParseRevocation(code string, keys []ed25519.PublicKey) (Revocation, error) {
	bad := errors.New("that is not a revocation signed for this relay")
	b, err := decodeCode(code)
	if err != nil || len(b) < 2 || b[0] != 1 {
		return Revocation{}, bad
	}
	n := map[byte]int{RevokeSystem: 16, RevokeInvite: 8}[b[1]]
	if n == 0 || len(b) != 2+n+4+ed25519.SignatureSize {
		return Revocation{}, bad
	}
	body := 2 + n + 4
	msg := append([]byte(RevokeLabel), b[:body]...)
	for _, k := range keys {
		if ed25519.Verify(k, msg, b[body:]) {
			return Revocation{Kind: b[1], ID: hex.EncodeToString(b[2 : 2+n]), At: time.Unix(int64(binary.BigEndian.Uint32(b[2+n:])), 0)}, nil
		}
	}
	return Revocation{}, bad
}

// ParsePublicKey reads an operator public key: base64 of its 32 bytes.
func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%q: an invite key is the base64 of an Ed25519 public key (dun-acp relay keygen prints it)", s)
	}
	return ed25519.PublicKey(b), nil
}

// ParsePublicKeys reads a keys file: one key a line; blank lines and #
// comments are skipped.
func ParsePublicKeys(text string) ([]ed25519.PublicKey, error) {
	var out []ed25519.PublicKey
	for _, l := range strings.Split(text, "\n") {
		if i := strings.IndexByte(l, '#'); i >= 0 {
			l = l[:i]
		}
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		k, err := ParsePublicKey(l)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, nil
}

// authBytes is what a member signs to the relay: a label, then each field
// as a 4-byte big-endian length and its bytes (as acpsys's entries;
// desk/src/relay/admit.ts makes the same).
func authBytes(label string, fields ...[]byte) []byte {
	var b bytes.Buffer
	b.WriteString(label)
	for _, f := range fields {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(f)))
		b.Write(n[:])
		b.Write(f)
	}
	return b.Bytes()
}

func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

// The labels of what members sign to the relay.
const (
	RedeemLabel   = "dun-relay-redeem-v1\n"
	VouchLabel    = "dun-relay-vouch-v1\n"
	PairAuthLabel = "dun-relay-pair-v1\n"
)

// RedeemBytes is what the redeeming device signs: the invite (normalized),
// the system's relay id, its own key, the time (unix ms), and the other
// members it vouches for.
func RedeemBytes(invite, sys string, key []byte, at int64, members [][]byte) []byte {
	f := [][]byte{[]byte(NormalizeCode(invite)), []byte(sys), key, u64(uint64(at))}
	return authBytes(RedeemLabel, append(f, members...)...)
}

// VouchBytes is what a member signs to admit new members of its system.
func VouchBytes(sys string, by []byte, at int64, members [][]byte) []byte {
	f := [][]byte{[]byte(sys), by, u64(uint64(at))}
	return authBytes(VouchLabel, append(f, members...)...)
}

// PairAuthBytes is what a member signs to open a pairing code: the
// relay's fresh nonce and its key.
func PairAuthBytes(nonce, key []byte) []byte {
	return authBytes(PairAuthLabel, nonce, key)
}
