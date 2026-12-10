// Package dundpeer links one dund to another (docs/multi-host.md): each
// dund has a name and an ed25519 key, pairs with another once by a short
// code, and from then on proves itself on every connection by signing a
// fresh transcript. A paired connection is a link that carries requests both
// ways (link.go). Stage 1 is connect and pair; addressing sessions on a peer
// and moving one to it are later stages, on the same link.
//
// Files, in dund's state dir (<home>/dund): name (this dund's name),
// peer-key.pem (its private key, 0600, never sent), peers.json (the paired
// dunds, 0600, written atomically).
package dundpeer

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iodesystems/dun/internal/fsutil"
)

// Identity is this dund: its name and key.
type Identity struct {
	Name string
	Key  ed25519.PrivateKey
}

// Pub is the public half of the key.
func (id Identity) Pub() ed25519.PublicKey { return id.Key.Public().(ed25519.PublicKey) }

func namePath(dir string) string { return filepath.Join(dir, "name") }
func keyPath(dir string) string  { return filepath.Join(dir, "peer-key.pem") }

// nameRE: a name is a host label. No ":" ever: stage 2 addresses a session
// as <dund>:<id>.
var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// CheckName refuses a name that is not a lowercase host label.
func CheckName(n string) error {
	if !nameRE.MatchString(n) {
		return fmt.Errorf("dund name %q: want lowercase letters, digits and -, up to 63, not starting with -", n)
	}
	return nil
}

// DefaultName is the host's name as a label: its first part, lowercased,
// anything else turned to -. "dund" when there is none.
func DefaultName() string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(strings.ToLower(h), ".")
	var b strings.Builder
	for _, r := range h {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	n := strings.Trim(b.String(), "-")
	if len(n) > 63 {
		n = n[:63]
	}
	if CheckName(n) != nil {
		return "dund"
	}
	return n
}

// ReadName is the name set with `dun dund name`, else DefaultName.
func ReadName(dir string) string {
	b, err := os.ReadFile(namePath(dir))
	if n := strings.TrimSpace(string(b)); err == nil && CheckName(n) == nil {
		return n
	}
	return DefaultName()
}

// WriteName saves n as this dund's name.
func WriteName(dir, n string) error {
	if err := CheckName(n); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomic(namePath(dir), []byte(n+"\n"), 0o600)
}

// LoadIdentity reads this dund's key, made on the first call (0600).
func LoadIdentity(dir string) (Identity, error) {
	k, err := readKey(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Identity{}, err
		}
		_, k, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return Identity{}, err
		}
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			return Identity{}, err
		}
		if err := fsutil.WriteAtomic(keyPath(dir), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
			return Identity{}, err
		}
	} else if err != nil {
		return Identity{}, err
	}
	return Identity{Name: ReadName(dir), Key: k}, nil
}

// PeekFingerprint is the key's fingerprint without making one: "" before
// dund's first start.
func PeekFingerprint(dir string) string {
	k, err := readKey(dir)
	if err != nil {
		return ""
	}
	return Fingerprint(k.Public().(ed25519.PublicKey))
}

func readKey(dir string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(keyPath(dir))
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, fmt.Errorf("%s: not PEM", keyPath(dir))
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", keyPath(dir), err)
	}
	ek, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%s: not an ed25519 key", keyPath(dir))
	}
	return ek, nil
}

// Fingerprint is a key as people compare it: the first 8 bytes of its
// SHA-256, in hex, by fours.
func Fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	h := hex.EncodeToString(sum[:8])
	return h[0:4] + ":" + h[4:8] + ":" + h[8:12] + ":" + h[12:16]
}
