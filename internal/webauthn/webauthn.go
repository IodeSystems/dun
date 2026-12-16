// Package webauthn is the host's check of a system's passkeys
// (docs/relay.md "Every change is approved", "Locked until unlocked"):
// reading a registration (the credential's public key from its
// attestation object) and verifying an assertion (a passkey's signature
// over a host's challenge), for ES256 and EdDSA keys. Attestation
// statements are not checked: what makes a passkey the system's is the
// approved log entry that registers it (a TOTP code checked by a host),
// not the authenticator's maker.
//
// Pure: no state, no files, no clock.
package webauthn

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
)

// COSE algorithms supported.
const (
	AlgES256 = -7
	AlgEdDSA = -8
)

// Authenticator data flags.
const (
	FlagUP = 0x01 // user present
	FlagUV = 0x04 // user verified
	FlagAT = 0x40 // attested credential data included
	FlagED = 0x80 // extension data included
)

// Credential is a registered passkey: what a host needs to check its
// assertions. Its JSON is what the log keeps (acpsys, a "passkey.<id>"
// setting's value).
type Credential struct {
	ID  []byte `json:"id"`  // the credential id
	Alg int    `json:"alg"` // AlgES256 or AlgEdDSA
	X   []byte `json:"x"`   // ES256: the P-256 point's x; EdDSA: the Ed25519 key
	Y   []byte `json:"y,omitempty"`
	RP  string `json:"rp"` // the relying party id it was made for: the system's origin's hostname
}

// ParseCredential reads a Credential from its JSON, checking its key.
func ParseCredential(b []byte) (*Credential, error) {
	var c Credential
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("webauthn: a credential: %w", err)
	}
	if len(c.ID) == 0 || len(c.ID) > 1023 || c.RP == "" {
		return nil, errors.New("webauthn: a credential has no id or relying party")
	}
	if _, err := c.verifier(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Encode is the credential's JSON.
func (c *Credential) Encode() []byte {
	b, _ := json.Marshal(c)
	return b
}

func (c *Credential) verifier() (func(msg, sig []byte) bool, error) {
	switch c.Alg {
	case AlgES256:
		if len(c.X) != 32 || len(c.Y) != 32 {
			return nil, errors.New("webauthn: an ES256 key's coordinates are 32 bytes")
		}
		x, y := new(big.Int).SetBytes(c.X), new(big.Int).SetBytes(c.Y)
		if !elliptic.P256().IsOnCurve(x, y) { //nolint:staticcheck // the check ecdsa.PublicKey needs
			return nil, errors.New("webauthn: the ES256 key is not on P-256")
		}
		pk := &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
		return func(msg, sig []byte) bool {
			h := sha256.Sum256(msg)
			return ecdsa.VerifyASN1(pk, h[:], sig)
		}, nil
	case AlgEdDSA:
		if len(c.X) != ed25519.PublicKeySize {
			return nil, errors.New("webauthn: an EdDSA key is 32 bytes")
		}
		pk := ed25519.PublicKey(c.X)
		return func(msg, sig []byte) bool { return ed25519.Verify(pk, msg, sig) }, nil
	}
	return nil, fmt.Errorf("webauthn: algorithm %d is not supported (ES256 or EdDSA)", c.Alg)
}

// ClientData is clientDataJSON's fields a host checks.
type ClientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

// OriginCheck says whether a ceremony's origin is the system's, and its
// relying party id (sysorigin.WebOrigin).
type OriginCheck func(origin string) (rpID string, err error)

// Errors of the checks.
var (
	ErrChallenge = errors.New("webauthn: the challenge is not the one this host gave")
	ErrSignature = errors.New("webauthn: the passkey's signature does not verify")
	ErrFlags     = errors.New("webauthn: the authenticator did not verify the person (user presence and verification are required)")
	ErrRP        = errors.New("webauthn: the passkey is for another relying party")
	ErrCounter   = errors.New("webauthn: the passkey's signature counter went back (a cloned authenticator?)")
)

func checkClient(raw []byte, typ string, challenge []byte, origin OriginCheck) (string, error) {
	var cd ClientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return "", fmt.Errorf("webauthn: clientDataJSON: %w", err)
	}
	if cd.Type != typ {
		return "", fmt.Errorf("webauthn: clientDataJSON is a %q, not a %q", cd.Type, typ)
	}
	got, err := base64.RawURLEncoding.DecodeString(cd.Challenge)
	if err != nil || len(challenge) == 0 || subtle.ConstantTimeCompare(got, challenge) != 1 {
		return "", ErrChallenge
	}
	if cd.CrossOrigin {
		return "", errors.New("webauthn: a cross-origin ceremony")
	}
	return origin(cd.Origin)
}

// authData is the authenticator data's fields.
type authData struct {
	rpIDHash []byte
	flags    byte
	count    uint32
	credID   []byte
	key      map[any]any // the COSE key, with FlagAT
}

func parseAuthData(b []byte) (*authData, error) {
	if len(b) < 37 {
		return nil, errors.New("webauthn: authenticator data is short")
	}
	a := &authData{rpIDHash: b[:32], flags: b[32], count: binary.BigEndian.Uint32(b[33:37])}
	rest := b[37:]
	if a.flags&FlagAT != 0 {
		if len(rest) < 18 {
			return nil, errors.New("webauthn: attested credential data is short")
		}
		n := int(binary.BigEndian.Uint16(rest[16:18]))
		rest = rest[18:]
		if n == 0 || len(rest) < n {
			return nil, errors.New("webauthn: the credential id is short")
		}
		a.credID = append([]byte(nil), rest[:n]...)
		k, after, err := decodeCBOR(rest[n:])
		if err != nil {
			return nil, err
		}
		m, ok := k.(map[any]any)
		if !ok {
			return nil, errors.New("webauthn: the credential key is not a COSE map")
		}
		a.key = m
		rest = after
	}
	if a.flags&FlagED != 0 {
		if _, after, err := decodeCBOR(rest); err != nil {
			return nil, err
		} else {
			rest = after
		}
	}
	if len(rest) != 0 {
		return nil, errors.New("webauthn: authenticator data has trailing bytes")
	}
	return a, nil
}

func coseKey(m map[any]any) (alg int, x, y []byte, err error) {
	get := func(k int64) any { v, _ := intKey(m, k); return v }
	kty, _ := asInt(get(1))
	a, _ := asInt(get(3))
	crv, _ := asInt(get(-1))
	x, _ = get(-2).([]byte)
	y, _ = get(-3).([]byte)
	switch {
	case kty == 2 && a == AlgES256 && crv == 1:
		return AlgES256, x, y, nil
	case kty == 1 && a == AlgEdDSA && crv == 6:
		return AlgEdDSA, x, nil, nil
	}
	return 0, nil, nil, fmt.Errorf("webauthn: a COSE key of type %d, algorithm %d, curve %d: only ES256 (P-256) and EdDSA (Ed25519)", kty, a, crv)
}

// Registration is what navigator.credentials.create() gives the desk,
// in base64 in JSON.
type Registration struct {
	ClientDataJSON    []byte `json:"client_data_json"`
	AttestationObject []byte `json:"attestation_object"`
}

// VerifyRegistration reads the new credential: clientDataJSON must be a
// webauthn.create for challenge at an origin check accepts; the
// authenticator data's relying party must be that origin's, with the
// person present and verified.
func VerifyRegistration(r Registration, challenge []byte, check OriginCheck) (*Credential, error) {
	rp, err := checkClient(r.ClientDataJSON, "webauthn.create", challenge, check)
	if err != nil {
		return nil, err
	}
	v, _, err := decodeCBOR(r.AttestationObject)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, errors.New("webauthn: the attestation object is not a map")
	}
	ad, ok := m["authData"].([]byte)
	if !ok {
		return nil, errors.New("webauthn: the attestation object has no authData")
	}
	a, err := parseAuthData(ad)
	if err != nil {
		return nil, err
	}
	if want := sha256.Sum256([]byte(rp)); !bytes.Equal(a.rpIDHash, want[:]) {
		return nil, ErrRP
	}
	if a.flags&(FlagUP|FlagUV) != FlagUP|FlagUV {
		return nil, ErrFlags
	}
	if a.key == nil {
		return nil, errors.New("webauthn: the registration carries no credential")
	}
	alg, x, y, err := coseKey(a.key)
	if err != nil {
		return nil, err
	}
	c := &Credential{ID: a.credID, Alg: alg, X: x, Y: y, RP: rp}
	if _, err := c.verifier(); err != nil {
		return nil, err
	}
	return c, nil
}

// Assertion is what navigator.credentials.get() gives the desk, in
// base64 in JSON.
type Assertion struct {
	CredentialID      []byte `json:"credential_id"`
	ClientDataJSON    []byte `json:"client_data_json"`
	AuthenticatorData []byte `json:"authenticator_data"`
	Signature         []byte `json:"signature"`
}

// VerifyAssertion checks a against c: a webauthn.get for challenge at
// c's relying party's origin (check), the person present and verified, the
// signature over the authenticator data and clientDataJSON's hash. last is
// the counter last seen from c (0: none); it returns the new one. A
// counter that does not grow (when the authenticator keeps one) is
// refused.
func VerifyAssertion(c *Credential, a Assertion, challenge []byte, check OriginCheck, last uint32) (uint32, error) {
	if !bytes.Equal(a.CredentialID, c.ID) {
		return 0, errors.New("webauthn: another credential")
	}
	rp, err := checkClient(a.ClientDataJSON, "webauthn.get", challenge, check)
	if err != nil {
		return 0, err
	}
	if rp != c.RP {
		return 0, ErrRP
	}
	ad, err := parseAuthData(a.AuthenticatorData)
	if err != nil {
		return 0, err
	}
	if want := sha256.Sum256([]byte(rp)); !bytes.Equal(ad.rpIDHash, want[:]) {
		return 0, ErrRP
	}
	if ad.flags&(FlagUP|FlagUV) != FlagUP|FlagUV {
		return 0, ErrFlags
	}
	verify, err := c.verifier()
	if err != nil {
		return 0, err
	}
	ch := sha256.Sum256(a.ClientDataJSON)
	msg := append(append([]byte(nil), a.AuthenticatorData...), ch[:]...)
	if !verify(msg, a.Signature) {
		return 0, ErrSignature
	}
	if ad.count != 0 || last != 0 {
		if ad.count <= last {
			return 0, ErrCounter
		}
	}
	return ad.count, nil
}
