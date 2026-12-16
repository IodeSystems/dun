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
	"time"

	"github.com/iodesystems/agentkit/securelink"
	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/dun/internal/acpsys"
)

// Files in the gateway's home.
const (
	SetupFile = "trust.json"     // Setup
	LinkKey   = "trust-link.key" // the Authority's securelink key (X25519, hex), 0600
	StoreFile = "trust-runs.json"
	AuditFile = "trust-audit.jsonl"
	Socket    = "trust.sock" // the Authority's link: trust exec dials it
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
	// Device is the key root runs are pinned to: the person's device
	// (its Ed25519 key in the system). Its signature over a grant is the
	// approval exec checks.
	Device []byte `json:"device"`
	// HostKey is trust exec's link key on this machine (hex, from trust
	// exec --init): the one host the Authority lets claim runs.
	HostKey string `json:"host_key,omitempty"`
	Linked  int64  `json:"linked"` // unix ms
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

// ExecLink is /etc/trust/exec-link.json as `trust exec` reads it (its
// ExecConfig: cmd/trust is a main package, so the shape is kept here and
// tested against it by TestExecLinkParsesAsTrustReadsIt).
type ExecLink struct {
	URL       string      `json:"url"`
	TrustLink string      `json:"trust_link"`
	Keys      *trust.Pins `json:"keys"`
	Names     []string    `json:"names"`
	Allow     struct {
		RunAs        []string `json:"run_as"`
		Secrets      []string `json:"secrets,omitempty"`
		MaxGrantLife string   `json:"max_grant_life"`
	} `json:"allow"`
}

// ErrNoDevice: the system has no device to pin.
var ErrNoDevice = errors.New("the system has no device to approve root runs: pair this host into your system first")

// Link records the setup in the gateway's home and returns exec-link.json
// for root to write: the gateway's link, and the device pinned to root runs
// on this host. The device is the system's first (the one that made it,
// usually the person's): trust picks one external key per run (Draft), so
// one is pinned; another device approves once it is pinned instead
// (Repin), until trust lets the approver name the key (docs/dun-acp.md).
func Link(s Setup, ls *acpsys.LogState) ([]byte, error) {
	if ls == nil {
		return nil, ErrNoDevice
	}
	devs := ls.Of(acpsys.KindDevice)
	if len(devs) == 0 {
		return nil, ErrNoDevice
	}
	if len(s.Device) == 0 {
		s.Device = devs[0].Key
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

// ExecLinkJSON is exec-link.json for s and the Authority's link key.
func ExecLinkJSON(s Setup, linkPub []byte) ([]byte, error) {
	pins := trust.Pins{{Pub: ed25519.PublicKey(s.Device), Scope: RunScope(s.Host)}}
	if err := pins.Validate(); err != nil {
		return nil, err
	}
	var l ExecLink
	l.URL = "unix://" + filepath.Join(s.Gateway, Socket)
	l.TrustLink = hex.EncodeToString(linkPub)
	l.Keys = &pins
	l.Names = []string{s.Host}
	l.Allow.RunAs = []string{"root"}
	l.Allow.MaxGrantLife = GrantTTL.String()
	b, err := json.MarshalIndent(l, "", " ")
	return append(b, '\n'), err
}

// SetHostKey records trust exec's link key (hex) in the setup.
func SetHostKey(gateway, key string) error {
	b, err := hex.DecodeString(key)
	if err != nil || len(b) != 32 {
		return errors.New("a host key is 64 hex (trust exec --init's link key)")
	}
	s, err := ReadSetup(gateway)
	if err != nil {
		return err
	}
	if s == nil {
		return errors.New("not linked: dun-acp trust link first")
	}
	s.HostKey = key
	return writeJSON(filepath.Join(gateway, SetupFile), s)
}
