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
	// RemovedByRelay: the relay refused the host's claim because a device
	// of its system removed it there (docs/relay.md "Removing a host or a
	// device"), before the host saw the removal entry itself. A new
	// pairing clears it.
	RemovedByRelay *RelayRemoval `json:"removed_by_relay,omitempty"`
}

// RelayRemoval is what a relay told the host: its system removed it.
type RelayRemoval struct {
	Relay string `json:"relay"`
	At    int64  `json:"at"` // unix ms, when the relay first said so
}

// Host is a host's system: its membership log (hostlog.go), the list it
// began as (if it did), the TOTP secret and the last code step used. Safe
// for concurrent use.
type Host struct {
	Keys *HostKeys
	path string
	now  func() time.Time

	// WebOrigin checks a passkey ceremony's origin for the system labelled
	// label and returns its relying party id: the host's link sets it
	// (sysorigin.WebOrigin with the app's hosts). nil: only the host's own
	// desk, <label>.localhost:<its port> (SetDesk).
	WebOrigin func(origin, label string) (string, error)
	// UnlockTTL is how long an unlock lasts (DefaultUnlockTTL); the desk
	// locks sooner, on idle or close.
	UnlockTTL time.Duration
	// CheckpointEvery is how many entries the log holds before the host
	// with the lowest id compacts it (DefaultCheckpointEvery).
	CheckpointEvery int

	mu    sync.Mutex
	f     hostFile
	state *State // the list's, while there is one
	subs  []func(*State)
	stamp fileStamp // system.json as last read or written (Reload)

	lg        *Log      // the membership log; nil before joining
	ls        *LogState // lg's fold
	lf        logFile
	lstamp    fileStamp
	lsubs     []func()
	props     map[string]*proposal  // changes waiting for approval, by hash
	chals     map[string]*challenge // WebAuthn challenges given, by value
	unlocked  map[string]int64      // device key → unlocked until (unix ms)
	fails     []time.Time           // wrong codes and passkeys, recent
	seenSaved time.Time
	desk      string // the gateway's base URL, whose port serves this host's own desk (SetDesk)
}

// SetDesk says where this host's gateway listens (its base URL, e.g.
// http://127.0.0.1:7477): its own desk is <label>.localhost on that port,
// the one loopback origin a passkey ceremony is checked against with no
// link, and the one an approval's origin class calls "own".
func (h *Host) SetDesk(gateway string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.desk = gateway
}

// Desk is SetDesk's URL ("" when unset).
func (h *Host) Desk() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.desk
}

// fileStamp is a file's size and modification time.
type fileStamp struct {
	size int64
	mod  time.Time
}

func stampOf(p string) fileStamp {
	fi, err := os.Stat(p)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{fi.Size(), fi.ModTime()}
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
	h := &Host{Keys: k, path: filepath.Join(home, SystemFile), now: time.Now,
		props: map[string]*proposal{}, chals: map[string]*challenge{}, unlocked: map[string]int64{}}
	if err := h.readLogLocked(); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(h.path)
	if os.IsNotExist(err) {
		h.refoldLocked()
		return h, nil
	}
	if err != nil {
		return nil, err
	}
	h.stamp = stampOf(h.path)
	f, st, err := parseHostFile(h.path, b)
	clear(b)
	if err != nil {
		return nil, err
	}
	h.f, h.state = f, st
	h.refoldLocked()
	if err := h.migrateLocked(); err != nil {
		return nil, err
	}
	return h, nil
}

func parseHostFile(p string, b []byte) (hostFile, *State, error) {
	var f hostFile
	if err := json.Unmarshal(b, &f); err != nil {
		return f, nil, fmt.Errorf("%s: %w", p, err)
	}
	if len(f.Entries) == 0 {
		return f, nil, nil
	}
	st, err := Verify(f.Entries, 0)
	if err != nil {
		return f, nil, fmt.Errorf("%s: %w", p, err)
	}
	return f, st, nil
}

// Reload reads system.json again when another process changed it (dun-acp
// pair while serve runs): true when it did; the change's subscribers are
// told. A file that does not parse is left alone (the error says why).
func (h *Host) Reload() (bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now, lnow := stampOf(h.path), stampOf(h.lpath())
	if now == h.stamp && lnow == h.lstamp {
		return false, nil
	}
	if lnow != h.lstamp {
		seen := h.lf.Seen
		if err := h.readLogLocked(); err != nil {
			return false, err
		}
		if h.lf.Seen == nil {
			h.lf.Seen = seen
		}
	}
	if now != h.stamp {
		b, err := os.ReadFile(h.path)
		if err != nil {
			return false, err
		}
		f, st, err := parseHostFile(h.path, b)
		clear(b)
		if err != nil {
			return false, err
		}
		h.stamp = now
		clear(h.f.TOTPSecret)
		h.f, h.state = f, st
	}
	h.refoldLocked()
	if err := h.migrateLocked(); err != nil {
		return false, err
	}
	h.notifyLocked(h.viewLocked())
	h.notifyLogLocked()
	return true, nil
}

// viewLocked is the system as State: the log's fold (with the list's head
// and length while there is a list), else the list's.
func (h *Host) viewLocked() *State {
	if h.ls == nil {
		return h.state
	}
	st := &State{ID: h.ls.ID, Name: h.ls.Name, Members: append([]Member(nil), h.ls.Members...)}
	if h.state != nil {
		st.Head, st.Len = h.state.Head, h.state.Len
	}
	return st
}

// Removal is how this host learned it is no longer in its system.
type Removal struct {
	System string    // the system's name
	By     string    // the device that signed the removal; "" when only the relay said so
	At     time.Time // the entry's time, or when the relay first said so
	Relay  string    // set when only the relay said so (the host has not seen the entry)
}

// Removal reports how this host was removed from its system; nil while it
// is a member (or was never in one).
func (h *Host) Removal() *Removal {
	h.mu.Lock()
	defer h.mu.Unlock()
	v := h.viewLocked()
	if v == nil {
		return nil
	}
	if !h.memberLocked() {
		r := &Removal{System: v.Name}
		if h.lg != nil {
			fold := h.lg.Fold()
			for _, c := range h.lg.entries {
				if c.Op == OpRemove && bytes.Equal(c.Key, h.Keys.SignPub()) && fold.Fates[string(c.Hash())].Status == Applied {
					r.At = time.UnixMilli(c.At)
					r.By = h.nameOfLocked(c.By)
					return r
				}
			}
		}
		for i := len(h.f.Entries) - 1; i >= 0; i-- {
			e := &h.f.Entries[i]
			if e.Op == OpRemove && bytes.Equal(e.Key, h.Keys.SignPub()) {
				r.At = time.UnixMilli(e.At)
				r.By = nameOf(h.f.Entries, e.By)
				break
			}
		}
		return r
	}
	if rr := h.f.RemovedByRelay; rr != nil {
		return &Removal{System: v.Name, At: time.UnixMilli(rr.At), Relay: rr.Relay}
	}
	return nil
}

// nameOf is the name the list gave key when it was added.
func nameOf(entries []Entry, key []byte) string {
	for _, e := range entries {
		if (e.Op == OpAdd || e.Op == OpCreate) && bytes.Equal(e.Key, key) {
			return e.Name
		}
	}
	return ""
}

// MarkRemovedByRelay records that relay refused this host as removed from
// its system; kept, with the first time, until a new pairing.
func (h *Host) MarkRemovedByRelay(relay string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.f.RemovedByRelay != nil && h.f.RemovedByRelay.Relay == relay {
		return nil
	}
	h.f.RemovedByRelay = &RelayRemoval{Relay: relay, At: h.now().UnixMilli()}
	return h.saveLocked()
}

// Home is the gateway's home the host keeps its files in.
func (h *Host) Home() string { return filepath.Dir(h.path) }

// SetClock replaces the clock (tests).
func (h *Host) SetClock(now func() time.Time) { h.now = now }

// Joined reports whether the host is in a system and is still a member.
func (h *Host) Joined() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.memberLocked()
}

func (h *Host) memberLocked() bool {
	if h.ls != nil {
		m, ok := h.ls.Find(h.Keys.SignPub())
		return ok && m.Kind == KindHost
	}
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

// State is the system now (nil before joining): the log's fold.
func (h *Host) State() *State {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.viewLocked()
}

// LogState is the log's fold now (nil before joining).
func (h *Host) LogState() *LogState {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ls == nil {
		return nil
	}
	return h.ls.clone()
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
	if h.ls != nil {
		m, ok := h.ls.FindDH(dh)
		return ok && m.Kind == KindDevice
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
	if err := writeFile(h.path, b); err != nil {
		return err
	}
	h.stamp = stampOf(h.path)
	return nil
}

func (h *Host) setLocked(entries []Entry, st *State) error {
	h.f.Entries = entries
	h.state = st
	if err := h.saveLocked(); err != nil {
		return err
	}
	if err := h.migrateLocked(); err != nil {
		return err
	}
	h.notifyLocked(h.viewLocked())
	h.notifyLogLocked()
	return nil
}

func (h *Host) notifyLocked(st *State) {
	subs := append([]func(*State){}, h.subs...)
	go func() {
		for _, f := range subs {
			f(st)
		}
	}()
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
	if v := h.viewLocked(); h.memberLocked() && !bytes.Equal(v.ID, st.ID) {
		return nil, errors.New("this host is in another system already")
	}
	if h.memberLocked() && !h.legacyOKLocked() {
		return nil, ErrLogMoved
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
	h.f.RemovedByRelay = nil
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
	if h.state == nil || !h.legacyOKLocked() {
		return nil, ErrLogMoved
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
	if h.state == nil || !h.legacyOKLocked() {
		return nil, ErrLogMoved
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
	h.lg, h.ls, h.lf = nil, nil, logFile{}
	if err := h.saveLogLocked(); err != nil {
		return err
	}
	return h.saveLocked()
}
