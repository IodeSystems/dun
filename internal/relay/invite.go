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
	"unicode"
	"unicode/utf8"
)

// Invites (docs/relay.md "Invite-only relays"). The operator mints them
// offline with an Ed25519 key the relay never holds: the relay has only
// the public half (serve --hostless --invite-key), so nothing on the
// server can make one, and the operator needs no access to the server to
// make one.
//
// An invite is written in lowercase base32 (case, spaces and dashes are
// ignored when it is read back, so a phone that capitalises it or a chat
// that wraps it does no harm). Version 1, 79 bytes (127 characters), is an
// invite with no user; version 2 carries the user the operator mints it
// for, so the system it admits is bound to that user (docs/relay.md
// "Users"). An invite with no user is still minted as version 1.
//
//	version (1) = 1 or 2
//	id      (8)  random: the relay counts redemptions by it
//	expires (4)  unix seconds, big-endian; 0 never
//	uses    (2)  how many systems it may admit, big-endian
//	version 2 only, each a 1-byte length and its bytes:
//	  user  (1-64)  the user's id: [A-Za-z0-9._-], no @
//	  email (0-254)
//	  name  (0-64)  UTF-8
//	sig     (64) Ed25519 over InviteLabel + every byte before it (the
//	             version byte included, so neither version passes for
//	             the other)
//
// A revocation is the same shape with its own label, so one cannot be
// passed off as the other:
//
//	version (1) = 1
//	kind    (1) 's' a system, 'i' an invite, 'u' a user
//	id      (16 for a system, 8 for an invite; for a user its length
//	        (1 byte) and its bytes)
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
	User    *User // the user it binds its systems to (version 2); nil none
}

// User is who a system belongs to, as the relay's operator says
// (docs/relay.md "Users"): an id the operator chooses (or one made for
// them, NewUserID), and optionally an email and a display name. It is the
// operator's assertion, carried in a signed invite or statement; nothing
// checks the email. The relay logs and counts only the id.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email,omitempty"`
	Name  string `json:"name,omitempty"`
	// EmailVerified: the email is the operator's (an invite or statement
	// they signed), or its owner confirmed a code mailed to it. It gates
	// nothing on the relay; reports carry it.
	EmailVerified bool `json:"emailVerified"`
}

// Bounds on a user's fields.
const (
	maxUserID    = 64
	maxUserEmail = 254
	maxUserName  = 64
)

// validUserID: 1 to 64 of [A-Za-z0-9._-]. No @, so an email is never used
// as an id (ids are logged; emails never are).
func validUserID(id string) bool {
	if id == "" || len(id) > maxUserID {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// Check reports what is wrong with u's fields, if anything.
func (u User) Check() error {
	if !validUserID(u.ID) {
		return fmt.Errorf("user id %q: 1 to %d of letters, digits, '.', '_' and '-' (not an email: the relay logs the id)", u.ID, maxUserID)
	}
	if len(u.Email) > maxUserEmail || (u.Email != "" && (!strings.Contains(u.Email, "@") || strings.ContainsFunc(u.Email, func(r rune) bool { return r <= ' ' || r == 0x7f }))) {
		return fmt.Errorf("email %q: an address, at most %d bytes", u.Email, maxUserEmail)
	}
	if len(u.Name) > maxUserName || !utf8.ValidString(u.Name) || strings.ContainsFunc(u.Name, unicode.IsControl) {
		return fmt.Errorf("name %q: at most %d bytes of text", u.Name, maxUserName)
	}
	return nil
}

// NewUserID makes a user id: "u_" and 16 random base32 characters.
func NewUserID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "u_" + strings.ToLower(b32.EncodeToString(b))
}

// MintInvite makes an invite signed with the operator's key: version 1,
// or version 2 binding the systems it admits to user when one is given.
func MintInvite(key ed25519.PrivateKey, expires time.Time, uses int, user ...User) (code string, inv Invite, err error) {
	if uses < 1 || uses > 65535 {
		return "", inv, errors.New("an invite's uses are 1 to 65535")
	}
	if len(user) > 1 {
		return "", inv, errors.New("an invite has one user")
	}
	b := make([]byte, inviteBody, inviteLen+3+maxUserID+maxUserEmail+maxUserName)
	b[0] = 1
	if len(user) == 1 {
		if err := user[0].Check(); err != nil {
			return "", inv, err
		}
		b[0] = 2
		u := user[0]
		inv.User = &u
	}
	if _, err := rand.Read(b[1:9]); err != nil {
		return "", inv, err
	}
	var exp uint32
	if !expires.IsZero() {
		exp = uint32(expires.Unix())
	}
	binary.BigEndian.PutUint32(b[9:], exp)
	binary.BigEndian.PutUint16(b[13:], uint16(uses))
	if inv.User != nil {
		for _, f := range []string{inv.User.ID, inv.User.Email, inv.User.Name} {
			b = append(b, byte(len(f)))
			b = append(b, f...)
		}
	}
	b = append(b, ed25519.Sign(key, append([]byte(InviteLabel), b...))...)
	inv.ID, inv.Uses = hex.EncodeToString(b[1:9]), uses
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
	if err != nil || len(b) < inviteLen || (b[0] != 1 && b[0] != 2) || (b[0] == 1 && len(b) != inviteLen) {
		return Invite{}, errBadInvite
	}
	body := len(b) - ed25519.SignatureSize
	var user *User
	if b[0] == 2 {
		var f [3]string
		p := inviteBody
		for i := range f {
			if p >= body || p+1+int(b[p]) > body {
				return Invite{}, errBadInvite
			}
			f[i] = string(b[p+1 : p+1+int(b[p])])
			p += 1 + int(b[p])
		}
		if p != body {
			return Invite{}, errBadInvite
		}
		user = &User{ID: f[0], Email: f[1], Name: f[2]}
		if user.Check() != nil {
			return Invite{}, errBadInvite
		}
	}
	msg := append([]byte(InviteLabel), b[:body]...)
	ok := false
	for _, k := range keys {
		if ed25519.Verify(k, msg, b[body:]) {
			ok = true
			break
		}
	}
	if !ok {
		return Invite{}, errBadInvite
	}
	inv := Invite{ID: hex.EncodeToString(b[1:9]), Uses: int(binary.BigEndian.Uint16(b[13:])), User: user}
	if exp := binary.BigEndian.Uint32(b[9:]); exp != 0 {
		inv.Expires = time.Unix(int64(exp), 0)
	}
	return inv, nil
}

// Revocation kinds.
const (
	RevokeSystem = 's'
	RevokeInvite = 'i'
	RevokeUser   = 'u'
)

// Revocation is a verified revocation.
type Revocation struct {
	Kind byte   // RevokeSystem, RevokeInvite or RevokeUser
	ID   string // hex: a relay system id (16 bytes) or an invite id (8); or a user id
	At   time.Time
}

// MintRevocation signs a revocation of a system (its relay id, 32 hex),
// an invite (its id, 16 hex) or a user (its id: every system bound to it).
func MintRevocation(key ed25519.PrivateKey, kind byte, id string) (string, error) {
	b := []byte{1, kind}
	switch kind {
	case RevokeUser:
		if !validUserID(id) {
			return "", fmt.Errorf("%q: not a user id", id)
		}
		b = append(append(b, byte(len(id))), id...)
	case RevokeSystem, RevokeInvite:
		raw, err := hex.DecodeString(id)
		if err != nil || (kind == RevokeSystem && len(raw) != 16) || (kind == RevokeInvite && len(raw) != 8) {
			return "", fmt.Errorf("%q: a system's relay id is 32 hex digits, an invite's id 16", id)
		}
		b = append(b, raw...)
	default:
		return "", fmt.Errorf("no revocation kind %q", kind)
	}
	b = binary.BigEndian.AppendUint32(b, uint32(time.Now().Unix()))
	b = append(b, ed25519.Sign(key, append([]byte(RevokeLabel), b...))...)
	return strings.ToLower(b32.EncodeToString(b)), nil
}

// ParseRevocation checks a revocation's signature against keys.
func ParseRevocation(code string, keys []ed25519.PublicKey) (Revocation, error) {
	bad := errors.New("that is not a revocation signed for this relay")
	b, err := decodeCode(code)
	if err != nil || len(b) < 3 || b[0] != 1 {
		return Revocation{}, bad
	}
	start, n := 2, map[byte]int{RevokeSystem: 16, RevokeInvite: 8}[b[1]]
	if b[1] == RevokeUser {
		start, n = 3, int(b[2])
	}
	if n == 0 || len(b) != start+n+4+ed25519.SignatureSize {
		return Revocation{}, bad
	}
	body := start + n + 4
	msg := append([]byte(RevokeLabel), b[:body]...)
	for _, k := range keys {
		if ed25519.Verify(k, msg, b[body:]) {
			rv := Revocation{Kind: b[1], ID: hex.EncodeToString(b[start : start+n]), At: time.Unix(int64(binary.BigEndian.Uint32(b[start+n:])), 0)}
			if b[1] == RevokeUser {
				if rv.ID = string(b[start : start+n]); !validUserID(rv.ID) {
					return Revocation{}, bad
				}
			}
			return rv, nil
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
