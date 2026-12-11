package acpsys

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Files in the gateway's home: the host's keys and its system.
const (
	KeyFile    = "host.key"
	SystemFile = "system.json"
)

// HostKeys are a host's two keys: Sign (Ed25519) claims its mailbox on the
// relay and attests entries; DH (X25519) is its Noise static key.
type HostKeys struct {
	Sign ed25519.PrivateKey
	DH   *ecdh.PrivateKey
}

// SignPub is the host's Ed25519 public key.
func (k *HostKeys) SignPub() []byte { return k.Sign.Public().(ed25519.PublicKey) }

// DHPub is the host's X25519 public key.
func (k *HostKeys) DHPub() []byte { return k.DH.PublicKey().Bytes() }

// Mailbox is the host's mailbox id on a relay.
func (k *HostKeys) Mailbox() string { return MailboxID(k.SignPub()) }

// MailboxID is a mailbox's id: the first 16 bytes of SHA-256 over a label
// and the host's Ed25519 public key, in hex. desk/src/relay/system.ts
// computes the same.
func MailboxID(signPub []byte) string {
	h := sha256.Sum256(append([]byte("dun-mailbox-v1\n"), signPub...))
	return hex.EncodeToString(h[:16])
}

// RelaySystemID is the id an invite-only relay knows a system by: the
// first 16 bytes of SHA-256 over a label and the system's id (its first
// entry's random 16 bytes), in hex. It names no member and nothing the
// list says; desk/src/relay/system.ts computes the same.
func RelaySystemID(system []byte) string {
	h := sha256.Sum256(append([]byte("dun-relay-system-v1\n"), system...))
	return hex.EncodeToString(h[:16])
}

type keyFile struct {
	Sign []byte `json:"sign"` // the Ed25519 seed
	DH   []byte `json:"dh"`   // the X25519 private key
}

// LoadOrCreateKeys reads home/host.key, making the keys (mode 0600) the
// first time.
func LoadOrCreateKeys(home string) (*HostKeys, error) {
	p := filepath.Join(home, KeyFile)
	if b, err := os.ReadFile(p); err == nil {
		var kf keyFile
		if err := json.Unmarshal(b, &kf); err != nil || len(kf.Sign) != ed25519.SeedSize || len(kf.DH) != 32 {
			return nil, fmt.Errorf("%s: not a host key file", p)
		}
		dh, err := ecdh.X25519().NewPrivateKey(kf.DH)
		clear(kf.DH)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		k := &HostKeys{Sign: ed25519.NewKeyFromSeed(kf.Sign), DH: dh}
		clear(kf.Sign)
		clear(b)
		return k, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	_, sign, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	dh, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(keyFile{Sign: sign.Seed(), DH: dh.Bytes()})
	defer clear(b)
	if err := writeFile(p, b); err != nil {
		return nil, err
	}
	return &HostKeys{Sign: sign, DH: dh}, nil
}

// writeFile writes b to p atomically, mode 0600, its directory 0700.
func writeFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// hostFile is system.json: the host's copy of its system.
type hostFile struct {
	Relay      string  `json:"relay"`
	Entries    []Entry `json:"entries"`
	TOTPSecret []byte  `json:"totp_secret"`
	TOTPLast   uint64  `json:"totp_last"` // the last step used (CheckTOTP)
}

// Host is a host's system: its list, the TOTP secret and the last code
// step used. Safe for concurrent use.
type Host struct {
	Keys *HostKeys
	path string
	now  func() time.Time

	mu    sync.Mutex
	f     hostFile
	state *State
	subs  []func(*State)
}

// ErrNotJoined: the host has no system yet (dun-acp pair).
var ErrNotJoined = errors.New("this host is in no system yet (dun-acp pair <code>)")

// OpenHost reads the host's keys and system from home (no system is not an
// error: Joined says so).
func OpenHost(home string) (*Host, error) {
	k, err := LoadOrCreateKeys(home)
	if err != nil {
		return nil, err
	}
	h := &Host{Keys: k, path: filepath.Join(home, SystemFile), now: time.Now}
	b, err := os.ReadFile(h.path)
	if os.IsNotExist(err) {
		return h, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &h.f); err != nil {
		return nil, fmt.Errorf("%s: %w", h.path, err)
	}
	if len(h.f.Entries) > 0 {
		st, err := Verify(h.f.Entries, 0)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", h.path, err)
		}
		h.state = st
	}
	return h, nil
}

// SetClock replaces the clock (tests).
func (h *Host) SetClock(now func() time.Time) { h.now = now }

// Joined reports whether the host is in a system and is still a member.
func (h *Host) Joined() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.memberLocked()
}

func (h *Host) memberLocked() bool {
	if h.state == nil {
		return false
	}
	m, ok := h.state.Find(h.Keys.SignPub())
	return ok && m.Kind == KindHost
}

// Relay is the relay the host dials.
func (h *Host) Relay() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.f.Relay
}

// SetRelay records the relay to dial.
func (h *Host) SetRelay(u string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.f.Relay = u
	return h.saveLocked()
}

// State is the system now (nil before joining).
func (h *Host) State() *State {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.state
}

// Entries is a copy of the list.
func (h *Host) Entries() []Entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Entry(nil), h.f.Entries...)
}

// OnChange calls f with the new state after every applied change.
func (h *Host) OnChange(f func(*State)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.subs = append(h.subs, f)
}

// IsDevice reports whether dh is the X25519 key of a device of the system.
func (h *Host) IsDevice(dh []byte) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.memberLocked() {
		return false
	}
	m, ok := h.state.FindDH(dh)
	return ok && m.Kind == KindDevice
}

func (h *Host) saveLocked() error {
	b, err := json.MarshalIndent(h.f, "", " ")
	if err != nil {
		return err
	}
	defer clear(b)
	return writeFile(h.path, b)
}

func (h *Host) setLocked(entries []Entry, st *State) error {
	h.f.Entries = entries
	h.state = st
	if err := h.saveLocked(); err != nil {
		return err
	}
	subs := append([]func(*State){}, h.subs...)
	go func() {
		for _, f := range subs {
			f(st)
		}
	}()
	return nil
}

func hasEntry(entries []Entry, e *Entry) (int, bool) {
	hash := e.Hash()
	for i := range entries {
		if bytes.Equal(entries[i].Hash(), hash) {
			return i, true
		}
	}
	return 0, false
}

// Join takes this host into a system at pairing: entries ends with the
// entry adding this host, signed by a device; code is checked against
// secret (which the host keeps from now on). The host attests its own
// addition and returns the list.
func (h *Host) Join(entries []Entry, secret []byte, code, relay string) ([]Entry, error) {
	if len(entries) < 2 {
		return nil, errors.New("the list has no entry adding this host")
	}
	if len(secret) < 16 {
		return nil, errors.New("no TOTP secret")
	}
	last := &entries[len(entries)-1]
	if last.Op != OpAdd || last.Kind != KindHost || !bytes.Equal(last.Key, h.Keys.SignPub()) || !bytes.Equal(last.DH, h.Keys.DHPub()) {
		return nil, errors.New("the list's last entry does not add this host")
	}
	st, err := Verify(entries, 1)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.memberLocked() && !bytes.Equal(h.state.ID, st.ID) {
		return nil, errors.New("this host is in another system already")
	}
	step, err := CheckTOTP(secret, code, h.now(), 0)
	if err != nil {
		return nil, err
	}
	out := append([]Entry(nil), entries...)
	out[len(out)-1].Att = append([]Attestation(nil), last.Att...)
	out[len(out)-1].Attest(h.Keys.Sign)
	h.f.TOTPSecret = append([]byte(nil), secret...)
	h.f.TOTPLast = step
	if relay != "" {
		h.f.Relay = relay
	}
	if err := h.setLocked(out, st); err != nil {
		return nil, err
	}
	return append([]Entry(nil), out...), nil
}

// ApplyResult is what Apply did.
type ApplyResult struct {
	Entries []Entry
	// TOTPSecret is given back when the change adds a host, for the device
	// to hand to the new host inside the pairing channel (docs/relay.md,
	// "As built").
	TOTPSecret []byte
}

// Apply applies a change a device sends through its tunnel: e must be the
// next entry, signed by that device (deviceDH is the tunnel's
// authenticated X25519 key), with a valid unused TOTP code. A change the
// list has already is answered as applied, without the code.
func (h *Host) Apply(e Entry, code string, deviceDH []byte) (*ApplyResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.memberLocked() {
		return nil, ErrNotJoined
	}
	res := &ApplyResult{}
	if _, ok := hasEntry(h.f.Entries, &e); ok {
		res.Entries = append([]Entry(nil), h.f.Entries...)
		if e.Op == OpAdd && e.Kind == KindHost {
			res.TOTPSecret = append([]byte(nil), h.f.TOTPSecret...)
		}
		return res, nil
	}
	by, ok := h.state.Find(e.By)
	if !ok || by.Kind != KindDevice || !bytes.Equal(by.DH, deviceDH) {
		return nil, errors.New("a change is signed by the device that sends it")
	}
	e.Att = nil
	st, err := Next(h.f.Entries, &e)
	if err != nil {
		return nil, err
	}
	step, err := CheckTOTP(h.f.TOTPSecret, code, h.now(), h.f.TOTPLast)
	if err != nil {
		return nil, err
	}
	h.f.TOTPLast = step
	e.Attest(h.Keys.Sign)
	out := append(append([]Entry(nil), h.f.Entries...), e)
	if err := h.setLocked(out, st); err != nil {
		return nil, err
	}
	res.Entries = append([]Entry(nil), out...)
	if e.Op == OpAdd && e.Kind == KindHost {
		res.TOTPSecret = append([]byte(nil), h.f.TOTPSecret...)
	}
	return res, nil
}

// Sync adopts entries when they extend this host's list and every new
// entry is attested by a host of the system (another host checked its
// code). It returns the host's list after.
func (h *Host) Sync(entries []Entry) ([]Entry, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.memberLocked() {
		return nil, ErrNotJoined
	}
	if len(entries) <= len(h.f.Entries) {
		return append([]Entry(nil), h.f.Entries...), nil
	}
	for i := range h.f.Entries {
		if !bytes.Equal(entries[i].Hash(), h.f.Entries[i].Hash()) {
			return nil, errors.New("the list differs from this host's")
		}
	}
	st, err := Verify(entries, 0)
	if err != nil {
		return nil, err
	}
	if err := h.setLocked(append([]Entry(nil), entries...), st); err != nil {
		return nil, err
	}
	return append([]Entry(nil), entries...), nil
}

// Leave forgets the system (the host was removed, or by hand).
func (h *Host) Leave() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.f.TOTPSecret)
	h.f = hostFile{Relay: h.f.Relay}
	h.state = nil
	return h.saveLocked()
}
