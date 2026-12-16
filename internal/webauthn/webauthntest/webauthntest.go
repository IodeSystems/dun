// Package webauthntest is a software passkey for tests: it makes the
// registrations and assertions a browser's authenticator would, for an
// ES256 key, so the host's checks (internal/webauthn) run against real
// signatures.
package webauthntest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"

	"github.com/iodesystems/dun/internal/webauthn"
)

// Authenticator is one passkey: a P-256 key for one relying party.
type Authenticator struct {
	Key   *ecdsa.PrivateKey
	ID    []byte
	RP    string // the relying party id: the origin's hostname
	Count uint32 // the signature counter; 0 keeps none
	// Flags are the authenticator data's flags (default UP|UV).
	Flags byte
}

// New makes a passkey for rp.
func New(rp string) *Authenticator {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &Authenticator{Key: k, ID: id, RP: rp, Flags: webauthn.FlagUP | webauthn.FlagUV}
}

func clientData(typ string, challenge []byte, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": base64.RawURLEncoding.EncodeToString(challenge), "origin": origin, "crossOrigin": false})
	return b
}

func (a *Authenticator) authData(flags byte, cred []byte) []byte {
	h := sha256.Sum256([]byte(a.RP))
	out := append([]byte(nil), h[:]...)
	out = append(out, flags)
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], a.Count)
	out = append(out, n[:]...)
	return append(out, cred...)
}

// Create is navigator.credentials.create()'s answer for challenge at
// origin, attestation "none".
func (a *Authenticator) Create(challenge []byte, origin string) webauthn.Registration {
	x, y := a.Key.X.FillBytes(make([]byte, 32)), a.Key.Y.FillBytes(make([]byte, 32))
	cose := cborMap([][2][]byte{
		{cborInt(1), cborInt(2)},
		{cborInt(3), cborInt(-7)},
		{cborInt(-1), cborInt(1)},
		{cborInt(-2), cborBytes(x)},
		{cborInt(-3), cborBytes(y)},
	})
	cred := make([]byte, 16) // the AAGUID: none
	var l [2]byte
	binary.BigEndian.PutUint16(l[:], uint16(len(a.ID)))
	cred = append(append(append(cred, l[:]...), a.ID...), cose...)
	ad := a.authData(a.Flags|webauthn.FlagAT, cred)
	att := cborMap([][2][]byte{
		{cborText("fmt"), cborText("none")},
		{cborText("attStmt"), cborMap(nil)},
		{cborText("authData"), cborBytes(ad)},
	})
	return webauthn.Registration{ClientDataJSON: clientData("webauthn.create", challenge, origin), AttestationObject: att}
}

// Get is navigator.credentials.get()'s answer for challenge at origin. A
// non-zero Count goes up by one first.
func (a *Authenticator) Get(challenge []byte, origin string) webauthn.Assertion {
	if a.Count != 0 {
		a.Count++
	}
	ad := a.authData(a.Flags, nil)
	cd := clientData("webauthn.get", challenge, origin)
	ch := sha256.Sum256(cd)
	h := sha256.Sum256(append(append([]byte(nil), ad...), ch[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.Key, h[:])
	if err != nil {
		panic(err)
	}
	return webauthn.Assertion{CredentialID: a.ID, ClientDataJSON: cd, AuthenticatorData: ad, Signature: sig}
}

func cborHead(major byte, n uint64) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	case n < 65536:
		return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
	}
	b := []byte{major<<5 | 26, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(b[1:], uint32(n))
	return b
}

func cborInt(v int64) []byte {
	if v >= 0 {
		return cborHead(0, uint64(v))
	}
	return cborHead(1, uint64(-1-v))
}

func cborBytes(b []byte) []byte { return append(cborHead(2, uint64(len(b))), b...) }
func cborText(s string) []byte  { return append(cborHead(3, uint64(len(s))), s...) }

func cborMap(kv [][2][]byte) []byte {
	out := cborHead(5, uint64(len(kv)))
	for _, p := range kv {
		out = append(append(out, p[0]...), p[1]...)
	}
	return out
}
