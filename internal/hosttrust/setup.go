package hosttrust

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/securelink"
	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/dun/internal/acpsys"
)

// Files in the gateway's home.
const (
	SetupFile = "trust.json"       // Setup
	LinkKey   = "trust-link.key"   // the Authority's securelink key (X25519, hex), 0600
	StoreFile = "trust-store.json" // the runs: trust.NewFileStore's file (and its .lock)
	AuditFile = "trust-audit.jsonl"
	Socket    = "trust.sock" // the Authority's link: trust exec dials it
	// LegacyStoreFile is the runs as dun kept them before trust's
	// FileStore (a JSON list of trust.Request): imported once, then
	// renamed to LegacyStoreFile+".imported".
	LegacyStoreFile = "trust-runs.json"
)

// GrantTTL is the longest a run's grant is valid: what the pin's scope
// allows (max_ttl) and exec-link.json's allow (max_grant_life).
const GrantTTL = 15 * time.Minute

// Setup is trust.json: what the one elevation linked, written by the
// separate user's dun-acp (dun-acp trust link) as that user.
type Setup struct {
	// Host is the name the grants name (exec-link.json's names).
	Host string `json:"host"`
	// User is the separate user (this gateway's), Person the account that
	// installed it and owns the folders it is granted.
	User       string `json:"user"`
	Person     string `json:"person"`
	PersonHome string `json:"person_home,omitempty"`
	Home       string `json:"home"`    // the user's home
	Gateway    string `json:"gateway"` // this gateway's home
	Unit       string `json:"unit"`
	Queue      string `json:"queue"` // the drain's queue
	// Devices are the keys root runs are pinned to: every device in the
	// system at the link (each its Ed25519 key). The approving device's
	// signature over a grant is the approval exec checks; it names its
	// own key (trust.Decision.Key), so any of them can approve.
	Devices [][]byte `json:"devices,omitempty"`
	// Device is the first of Devices, the one pinned before trust let
	// the approver name its key: a setup linked then has only this.
	Device []byte `json:"device"`
	// Split is the system's split key (its Ed25519 public key) when the
	// host was linked after one was set up (SettingSplit): then root runs
	// are pinned to it alone, and no device key signs one by itself.
	Split []byte `json:"split,omitempty"`
	// HostKey is trust exec's link key on this machine (hex, from trust
	// exec --init): the one host the Authority lets claim runs.
	HostKey string `json:"host_key,omitempty"`
	Linked  int64  `json:"linked"` // unix ms
}

// Pinned are the device keys root runs are pinned to (Devices, or Device
// for a setup linked before Devices).
func (s Setup) Pinned() [][]byte {
	if len(s.Devices) > 0 {
		return s.Devices
	}
	if len(s.Device) > 0 {
		return [][]byte{s.Device}
	}
	return nil
}

// IsPinned reports whether dev is one of the pinned device keys.
func (s Setup) IsPinned(dev []byte) bool {
	for _, d := range s.Pinned() {
		if bytes.Equal(d, dev) {
			return true
		}
	}
	return false
}

// ReadSetup is the gateway's trust.json (nil, nil: not set up: a host
// running as its person's own user, or one not linked yet).
func ReadSetup(home string) (*Setup, error) {
	b, err := os.ReadFile(filepath.Join(home, SetupFile))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s Setup
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", SetupFile, err)
	}
	return &s, nil
}

func writeJSON(p string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// linkIdentity reads (or makes, the first time) the Authority's link key.
func linkIdentity(home string) (securelink.Keypair, error) {
	p := filepath.Join(home, LinkKey)
	if b, err := os.ReadFile(p); err == nil {
		priv, err := hex.DecodeString(string(bytes.TrimSpace(b)))
		if err != nil || len(priv) != 32 {
			return securelink.Keypair{}, fmt.Errorf("%s: not a key", p)
		}
		return securelink.KeypairFromPrivate(priv)
	} else if !os.IsNotExist(err) {
		return securelink.Keypair{}, err
	}
	k, err := securelink.GenerateKeypair()
	if err != nil {
		return k, err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return k, err
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return k, err
	}
	_, err = f.WriteString(hex.EncodeToString(k.Private) + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return k, err
}

// RunScope is the one thing the pinned device key may sign for this host:
// root runs on host, no secrets, 15 minutes at most. exec checks a grant
// by this scope, not by anything the Authority says.
func RunScope(host string) trust.Scope {
	return trust.Scope{Allow: []trust.Rule{{Kind: trust.ScopeRun, RunAs: []string{"root"}, Hosts: []string{host}, Secrets: []string{}, MaxTTL: GrantTTL}}}
}

// ErrNoDevice: the system has no device to pin.
var ErrNoDevice = errors.New("the system has no device to approve root runs: pair this host into your system first")

// Link records the setup in the gateway's home and returns exec-link.json
// for root to write: the gateway's link, and every device in the system
// pinned to root runs on this host (the approving device names its own key
// in the Draft and in ApproveSigned, trust.Decision.Key). A device added
// to the system later is pinned when the host is linked again
// (trust-setup.sh --link-only): exec-link.json is root's.
func Link(s Setup, ls *acpsys.LogState) ([]byte, error) {
	if ls == nil {
		return nil, ErrNoDevice
	}
	s.Devices, s.Device = nil, nil
	for _, m := range ls.Of(acpsys.KindDevice) {
		if len(m.Key) == ed25519.PublicKeySize && !s.IsPinned(m.Key) {
			s.Devices = append(s.Devices, m.Key)
		}
	}
	if len(s.Devices) == 0 {
		return nil, ErrNoDevice
	}
	s.Device = s.Devices[0]
	s.Split = nil
	if sp := SplitOf(ls); sp != nil {
		s.Split = sp.Group
	}
	if !trust.ValidHostName(s.Host) {
		return nil, fmt.Errorf("--host %q is not a host name", s.Host)
	}
	k, err := linkIdentity(s.Gateway)
	if err != nil {
		return nil, err
	}
	s.Linked = time.Now().UnixMilli()
	if old, _ := ReadSetup(s.Gateway); old != nil && s.HostKey == "" {
		s.HostKey = old.HostKey
	}
	if err := writeJSON(filepath.Join(s.Gateway, SetupFile), s); err != nil {
		return nil, err
	}
	return ExecLinkJSON(s, k.Public)
}

// ExecConfig is exec-link.json for s and the Authority's link key, as
// trust exec reads it (trust.ExecConfig): the system's split key, or with
// none every pinned device, for root runs here; the gateway's link, the
// drain's queue, and the host's own allow (root, 15 minutes).
// ExecLinkJSON checks it as written.
func ExecConfig(s Setup, linkPub []byte) (trust.ExecConfig, error) {
	var pins trust.Pins
	if len(s.Split) == ed25519.PublicKeySize {
		pins = append(pins, trust.Pin{Pub: ed25519.PublicKey(s.Split), Scope: RunScope(s.Host)})
	} else {
		for _, d := range s.Pinned() {
			pins = append(pins, trust.Pin{Pub: ed25519.PublicKey(d), Scope: RunScope(s.Host)})
		}
	}
	if err := pins.Validate(); err != nil {
		return trust.ExecConfig{}, err
	}
	c := trust.ExecConfig{
		URL:       "unix://" + filepath.Join(s.Gateway, Socket),
		TrustLink: hex.EncodeToString(linkPub),
		Keys:      &pins,
		Names:     []string{s.Host},
		Queue:     s.Queue,
		Allow:     trust.ExecAllow{RunAs: []string{"root"}, MaxGrantLife: GrantTTL.String()},
	}
	return c, nil
}

// ExecLinkJSON is exec-link.json for s and the Authority's link key, checked
// as exec reads it before root is handed it: its bytes parsed strictly
// (trust.ParseExecConfig), then validated for s.Host with the queue
// required (the drain refuses a config with none).
func ExecLinkJSON(s Setup, linkPub []byte) ([]byte, error) {
	c, err := ExecConfig(s, linkPub)
	if err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return nil, err
	}
	back, err := trust.ParseExecConfig(b)
	if err == nil {
		err = back.Validate(trust.ExecValidation{Hostname: s.Host, RequireQueue: true})
	}
	if err != nil {
		return nil, fmt.Errorf("exec-link.json: %w", err)
	}
	return append(b, '\n'), nil
}

// HostKeyOf is trust exec's link key (hex) in what `trust exec --init
// --json` printed: one trust.ExecInit object. Its names must include the
// setup's host (the name the grants name), or the claims would not be this
// host's, and its queue (when it reports one) must be the setup's, or the
// drain reads another folder than the gateway writes. A bare 64-hex key is
// taken too (by hand, or an older setup).
func HostKeyOf(out string, s Setup) (string, error) {
	host := s.Host
	out = strings.TrimSpace(out)
	if !strings.HasPrefix(out, "{") {
		return out, nil
	}
	var in trust.ExecInit
	if err := json.Unmarshal([]byte(out), &in); err != nil {
		return "", fmt.Errorf("trust exec --init --json: %w", err)
	}
	if host != "" && !slices.Contains(in.Names, host) {
		return "", fmt.Errorf("trust exec answers to %s, not %s: exec-link.json's names", strings.Join(in.Names, ", "), host)
	}
	if in.Queue != "" && s.Queue != "" && in.Queue != s.Queue {
		return "", fmt.Errorf("trust exec drains %s, not %s: exec-link.json's queue", in.Queue, s.Queue)
	}
	return in.LinkKey, nil
}

// SetHostKey records trust exec's link key in the setup: init is `trust
// exec --init --json`'s line (HostKeyOf), or the key in hex.
func SetHostKey(gateway, init string) error {
	s, err := ReadSetup(gateway)
	if err != nil {
		return err
	}
	if s == nil {
		return errors.New("not linked: dun-acp trust link first")
	}
	key, err := HostKeyOf(init, *s)
	if err != nil {
		return err
	}
	if b, err := hex.DecodeString(key); err != nil || len(b) != 32 {
		return errors.New("a host key is 64 hex (trust exec --init --json's link_key)")
	}
	s.HostKey = key
	return writeJSON(filepath.Join(gateway, SetupFile), s)
}
