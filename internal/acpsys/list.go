// Package acpsys is dun-acp's account system (docs/relay.md "The app,
// hostless, and adding hosts"): a person's system is a hash-chained list of
// signed entries naming its devices and hosts. Each entry is signed
// (Ed25519) by a device already in the list, the first by itself; a host
// that checked the entry's TOTP code attests it. Hosts keep the list and
// the TOTP secret; the relay never sees either.
//
// The signed bytes are a fixed, length-prefixed encoding (signedBytes), the
// same in the desk (desk/src/relay/system.ts); never JSON, whose encoders
// differ between languages.
package acpsys

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
)

// Ops and kinds of an entry.
const (
	OpCreate = "create" // the first entry: the system and its first device, self-signed
	OpAdd    = "add"
	OpRemove = "remove"

	KindDevice = "device"
	KindHost   = "host"
)

const (
	entryLabel  = "dun-system-entry-v1\n"
	attestLabel = "dun-system-attest-v1\n"
)

// Entry is one change to a system. Every field but Sig and Att is signed.
type Entry struct {
	System  []byte        `json:"system"`            // the system's id: 16 random bytes, made with it
	Seq     uint64        `json:"seq"`               // 0 for the first entry
	Prev    []byte        `json:"prev,omitempty"`    // Hash of the entry before; empty for the first
	Op      string        `json:"op"`                // create, add, remove
	Kind    string        `json:"kind"`              // device, host
	Key     []byte        `json:"key"`               // the member's Ed25519 public key
	DH      []byte        `json:"dh"`                // the member's X25519 public key (its Noise static)
	Name    string        `json:"name"`              // the member's name ("Carl's phone", a host's name)
	SysName string        `json:"sysname,omitempty"` // the system's name, in the first entry only
	At      int64         `json:"at"`                // unix milliseconds, as the signer's clock said
	By      []byte        `json:"by"`                // the signing device's Ed25519 public key
	Sig     []byte        `json:"sig"`
	Att     []Attestation `json:"att,omitempty"`
}

// Attestation is a host's signature over an entry's Hash: the host checked
// the entry's TOTP code (or, for the host's own addition, the code it was
// given at pairing) and applied it.
type Attestation struct {
	Host []byte `json:"host"` // the host's Ed25519 public key
	Sig  []byte `json:"sig"`
}

var nameRE = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,64}$`)

// signedBytes is what Sig signs: a label, then each field as a 4-byte
// big-endian length and its bytes. desk/src/relay/system.ts makes the same.
func (e *Entry) signedBytes() []byte {
	var b bytes.Buffer
	b.WriteString(entryLabel)
	field := func(p []byte) {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(p)))
		b.Write(n[:])
		b.Write(p)
	}
	u64 := func(v uint64) []byte {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], v)
		return n[:]
	}
	field(e.System)
	field(u64(e.Seq))
	field(e.Prev)
	field([]byte(e.Op))
	field([]byte(e.Kind))
	field(e.Key)
	field(e.DH)
	field([]byte(e.Name))
	field([]byte(e.SysName))
	field(u64(uint64(e.At)))
	field(e.By)
	return b.Bytes()
}

// SignedBytes exposes signedBytes for the cross-language vectors.
func (e *Entry) SignedBytes() []byte { return e.signedBytes() }

// Hash names an entry: SHA-256 of its signed bytes and its signature. The
// next entry's Prev is it, and attestations sign it.
func (e *Entry) Hash() []byte {
	h := sha256.New()
	h.Write(e.signedBytes())
	h.Write(e.Sig)
	return h.Sum(nil)
}

// Sign signs e as the device whose private key is priv (By is set to it).
func (e *Entry) Sign(priv ed25519.PrivateKey) {
	e.By = append([]byte(nil), priv.Public().(ed25519.PublicKey)...)
	e.Sig = ed25519.Sign(priv, e.signedBytes())
}

func attestBytes(hash []byte) []byte {
	return append([]byte(attestLabel), hash...)
}

// Attest adds host's attestation to e (once).
func (e *Entry) Attest(host ed25519.PrivateKey) {
	pub := host.Public().(ed25519.PublicKey)
	for _, a := range e.Att {
		if bytes.Equal(a.Host, pub) {
			return
		}
	}
	e.Att = append(e.Att, Attestation{Host: append([]byte(nil), pub...), Sig: ed25519.Sign(host, attestBytes(e.Hash()))})
}

// Member is a device or host in a system.
type Member struct {
	Kind string `json:"kind"`
	Key  []byte `json:"key"`
	DH   []byte `json:"dh"`
	Name string `json:"name"`
}

// State is a system as its list says after some entries.
type State struct {
	ID      []byte
	Name    string
	Members []Member // in the order they were added
	Head    []byte   // the last entry's Hash
	Len     int
}

// Find returns the member with Ed25519 key k.
func (s *State) Find(k []byte) (Member, bool) {
	for _, m := range s.Members {
		if bytes.Equal(m.Key, k) {
			return m, true
		}
	}
	return Member{}, false
}

// FindDH returns the member whose X25519 key is dh.
func (s *State) FindDH(dh []byte) (Member, bool) {
	for _, m := range s.Members {
		if bytes.Equal(m.DH, dh) {
			return m, true
		}
	}
	return Member{}, false
}

// Of returns the members of a kind.
func (s *State) Of(kind string) []Member {
	var out []Member
	for _, m := range s.Members {
		if m.Kind == kind {
			out = append(out, m)
		}
	}
	return out
}

func (s *State) clone() *State {
	c := *s
	c.Members = append([]Member(nil), s.Members...)
	return &c
}

var (
	errBadSig  = errors.New("a signature does not verify")
	errNotYet  = errors.New("an entry is not attested by a host of the system")
	errChain   = errors.New("an entry does not follow the one before it")
	errMembers = errors.New("an entry's change does not fit the system")
)

// apply checks e as the next entry after s and returns the state after it.
// It checks the device signature and the change; not attestations.
func (s *State) apply(e *Entry) (*State, error) {
	if len(e.Key) != ed25519.PublicKeySize || len(e.DH) != 32 || len(e.By) != ed25519.PublicKeySize || len(e.Sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("entry %d: a key or signature has the wrong length", e.Seq)
	}
	if !nameRE.MatchString(e.Name) {
		return nil, fmt.Errorf("entry %d: a member's name is 1 to 64 printable characters", e.Seq)
	}
	if !ed25519.Verify(ed25519.PublicKey(e.By), e.signedBytes(), e.Sig) {
		return nil, fmt.Errorf("entry %d: %w", e.Seq, errBadSig)
	}
	if s == nil { // the first entry
		if e.Seq != 0 || len(e.Prev) != 0 || e.Op != OpCreate || e.Kind != KindDevice || !bytes.Equal(e.By, e.Key) || len(e.System) != 16 {
			return nil, fmt.Errorf("entry 0: the first entry creates the system with its first device, self-signed")
		}
		if !nameRE.MatchString(e.SysName) {
			return nil, fmt.Errorf("entry 0: a system's name is 1 to 64 printable characters")
		}
		return &State{ID: e.System, Name: e.SysName, Members: []Member{{KindDevice, e.Key, e.DH, e.Name}}, Head: e.Hash(), Len: 1}, nil
	}
	if e.Seq != uint64(s.Len) || !bytes.Equal(e.Prev, s.Head) || !bytes.Equal(e.System, s.ID) || e.SysName != "" {
		return nil, fmt.Errorf("entry %d: %w", e.Seq, errChain)
	}
	if by, ok := s.Find(e.By); !ok || by.Kind != KindDevice {
		return nil, fmt.Errorf("entry %d: signed by a key that is not a device of the system", e.Seq)
	}
	if e.Kind != KindDevice && e.Kind != KindHost {
		return nil, fmt.Errorf("entry %d: %w", e.Seq, errMembers)
	}
	n := s.clone()
	switch e.Op {
	case OpAdd:
		if _, ok := s.Find(e.Key); ok {
			return nil, fmt.Errorf("entry %d: %w: the key is a member already", e.Seq, errMembers)
		}
		if _, ok := s.FindDH(e.DH); ok {
			return nil, fmt.Errorf("entry %d: %w: the DH key is a member's already", e.Seq, errMembers)
		}
		n.Members = append(n.Members, Member{e.Kind, e.Key, e.DH, e.Name})
	case OpRemove:
		m, ok := s.Find(e.Key)
		if !ok || m.Kind != e.Kind || !bytes.Equal(m.DH, e.DH) {
			return nil, fmt.Errorf("entry %d: %w: no such member", e.Seq, errMembers)
		}
		out := n.Members[:0]
		for _, x := range n.Members {
			if !bytes.Equal(x.Key, e.Key) {
				out = append(out, x)
			}
		}
		n.Members = out
		if len(n.Of(KindDevice)) == 0 {
			return nil, fmt.Errorf("entry %d: %w: a system keeps at least one device", e.Seq, errMembers)
		}
	default:
		return nil, fmt.Errorf("entry %d: %w: op %q", e.Seq, errMembers, e.Op)
	}
	n.Head = e.Hash()
	n.Len++
	return n, nil
}

// attested reports whether one of e's attestations is by a host of before
// or after (a host attests its own addition; a removed host, its removal)
// and verifies.
func attested(e *Entry, before, after *State) bool {
	h := e.Hash()
	for _, a := range e.Att {
		m, ok := after.Find(a.Host)
		if !ok || m.Kind != KindHost {
			if m, ok = before.Find(a.Host); !ok || m.Kind != KindHost {
				continue
			}
		}
		if len(a.Sig) == ed25519.SignatureSize && ed25519.Verify(ed25519.PublicKey(a.Host), attestBytes(h), a.Sig) {
			return true
		}
	}
	return false
}

// Verify checks a whole list and returns the system it describes. Every
// entry but the first must be attested by a host of the system, except the
// last `unattested` entries (0 normally; 1 for a change a host is checking
// now).
func Verify(entries []Entry, unattested int) (*State, error) {
	if len(entries) == 0 {
		return nil, errors.New("an empty list")
	}
	var s *State
	for i := range entries {
		n, err := s.apply(&entries[i])
		if err != nil {
			return nil, err
		}
		if i > 0 && i < len(entries)-unattested && !attested(&entries[i], s, n) {
			return nil, fmt.Errorf("entry %d: %w", i, errNotYet)
		}
		s = n
	}
	return s, nil
}

// Next checks e as the next entry after the verified list entries,
// without requiring an attestation, and returns the state after it.
func Next(entries []Entry, e *Entry) (*State, error) {
	all := append(append([]Entry(nil), entries...), *e)
	return Verify(all, 1)
}
