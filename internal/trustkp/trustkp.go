// Package trustkp is dun-acp's mount of agentkit's trust/keypart: the
// split key (part 1 on the system's primary host, part 2 on the person's
// device under its passkey, part 3 the backup) that signs root runs
// (docs/dun-acp.md "Split-key signing"). The ceremony's logic is
// keypart's; this package only implements its hooks over what dun has:
//
//	Store     keypart.json in the gateway's home (part 1, the wraps)
//	Passkeys  the devices' passkeys in the system log (acpsys), each
//	          tap's counter a compare-and-swap on the host's counters;
//	          no Registry: a passkey is registered by the log's own flow,
//	          so keypart's register and remove routes answer 404
//	Approve   the tap's challenge binds a pending system change (the
//	          Begin's ref is its hash): the change is approved with the
//	          tap as its proof (acpsys.ApproveVerified), so one tap is the
//	          log's entry (History) and the signature
//	RP.Check  the system's origins (sysorigin), the log's own check
//	Notify    trust-events.jsonl (the desk's History of the split key)
//	          and the desk's push
//	Host      this host's id (GET /keys names where part 1 is)
//
// Only the primary host serves the ceremonies: the one the system's
// setting (hosttrust.SettingSplit) names, or, before a split, any host
// the desk picks (the split's proof approves the setting that makes it
// the primary).
package trustkp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/securelink"
	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/agentkit/trust/keypart"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/hostlink"
	"github.com/iodesystems/dun/internal/hosttrust"
	"github.com/iodesystems/dun/internal/webauthn"
)

// Files in the gateway's home.
const (
	StoreFile  = "keypart.json"
	EventsFile = "trust-events.jsonl"
)

// Setting is the system's split key now (nil: none): hosttrust's
// SettingSplit.
func Setting(h *acpsys.Host) *hosttrust.SplitSetting { return hosttrust.SplitOf(h.LogState()) }

// Record is an event of the split key as History shows it: keypart's
// Event, and the reload failures of this host's own keys.
type Record struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Ceremony string    `json:"ceremony,omitempty"`
	Sub      string    `json:"sub,omitempty"`
	Name     string    `json:"name,omitempty"`
	KeyID    string    `json:"key_id,omitempty"`
	Request  string    `json:"request,omitempty"`
	Detail   string    `json:"detail,omitempty"`
}

// Proof is what the log keeps as a tap's approval (Approval.Proof).
type Proof struct {
	Keypart    string          `json:"keypart"` // the ceremony
	Kind       string          `json:"kind"`
	Challenge  []byte          `json:"challenge"`
	Assertion  json.RawMessage `json:"assertion"`
	Credential []byte          `json:"credential"`
}

// Service is what the host's link serves at /_sys/keypart/.
var _ hostlink.Keypart = (*Service)(nil)

// Service is the host's keypart.
type Service struct {
	kp   *keypart.Keypart
	st   *keypart.FileStore
	h    *acpsys.Host
	home string
	me   string
	// Push, set, is given each Record as it is kept (the desk's push).
	Push func(Record)
	mu   sync.Mutex // the events file's appends
}

// Open opens the home's keypart over h.
func Open(home string, h *acpsys.Host) (*Service, error) {
	st, err := keypart.NewFileStore(filepath.Join(home, StoreFile))
	if err != nil {
		return nil, err
	}
	s := &Service{st: st, h: h, home: home, me: acpsys.HostID(h.Keys.SignPub())}
	s.kp, err = keypart.New(keypart.Config{
		Store:    st,
		Passkeys: passkeys{h},
		RP:       keypart.RP{Check: func(o string) (string, error) { return h.OriginCheck()(o) }},
		Approve:  s.approve,
		Notify:   s.notify,
		Host:     s.me,
	})
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the store.
func (s *Service) Close() error { return s.st.Close() }

// Keypart is the running keypart.
func (s *Service) Keypart() *keypart.Keypart { return s.kp }

// Primary reports whether this host serves the ceremonies: the setting
// names it, or there is none yet.
func (s *Service) Primary() bool {
	k := Setting(s.h)
	return k == nil || k.Host == s.me
}

// Keys is the trust.Keys for this host's Authority: base, the system's
// split key from the log when this host does not hold it (an external
// signer: the primary's ceremony signs, the signature is delivered here),
// and keypart's active split keys (kp.Keys), each with scope.
func (s *Service) Keys(base trust.Keys, scope trust.Scope) trust.Keys {
	scopeFor := func(k keypart.HostKey) (trust.Scope, bool) { return scope, k.Product == "" }
	return s.kp.Keys(logKeys{base: base, s: s, scope: scope}, scopeFor)
}

// Split is the system's split key (hosttrust.Options.Split): the
// setting's, approved by the split's proof.
func (s *Service) Split() (string, []byte) {
	if k := Setting(s.h); k != nil {
		return k.KeyID, k.Group
	}
	return "", nil
}

func (s *Service) active() []keypart.HostKey {
	keys, _ := s.st.Keys(context.Background())
	var out []keypart.HostKey
	for _, k := range keys {
		if k.Active && k.Product == "" {
			out = append(out, k)
		}
	}
	return out
}

func (s *Service) holds(keyID string) bool {
	for _, k := range s.active() {
		if k.KeyID() == keyID {
			return true
		}
	}
	return false
}

type logKeys struct {
	base  trust.Keys
	s     *Service
	scope trust.Scope
}

func (l logKeys) X25519() securelink.Identity { return l.base.X25519() }

func (l logKeys) Signing() []trust.SigningKey {
	out := l.base.Signing()
	if k := Setting(l.s.h); k != nil && !l.s.holds(k.KeyID) {
		out = append(out, trust.SigningKey{
			Signer: trust.DomainSigner(trust.ExternalSigner(ed25519.PublicKey(k.Group)), trust.DomainGrant, trust.DomainProposal, trust.DomainKeys),
			Scope:  l.scope,
		})
	}
	return out
}

// Watch reloads a's keys whenever the system's split key changes (another
// host split, or the setting came by gossip), and keeps a refused reload
// as key.reload_failed.
func (s *Service) Watch(ctx context.Context, a *trust.Authority) {
	var mu sync.Mutex
	last := settingBytes(s.h)
	s.h.OnLogChange(func() {
		if ctx.Err() != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		now := settingBytes(s.h)
		if bytes.Equal(now, last) {
			return
		}
		last = now
		if err := a.ReloadKeys(ctx); err != nil {
			k := Setting(s.h)
			r := Record{Kind: keypart.EventReloadFailed, Detail: err.Error()}
			if k != nil {
				r.KeyID = k.KeyID
			}
			s.keep(r)
		}
	})
}

func settingBytes(h *acpsys.Host) []byte {
	if ls := h.LogState(); ls != nil {
		return ls.Settings[hosttrust.SettingSplit]
	}
	return nil
}

// Person is the device whose tunnel key is peer, as keypart knows it:
// its id, its name, a member of the system (Owner: every device of the
// system may split), recently proved when it is unlocked here, at origin.
//
// origin is the page's origin as the desk claims it: a tunnel stream
// carries no Origin a browser set. That is safe because keypart checks
// the tap's own origin (the clientDataJSON the authenticator signed) maps
// to the same RP ID as this one (RP.Check, at Begin and again at the
// tap): a wrong claim fails the tap, it never widens it.
func (s *Service) Person(peer []byte, origin string) (keypart.Person, error) {
	m, err := s.h.DeviceOf(peer)
	if err != nil {
		return keypart.Person{}, err
	}
	return keypart.Person{Sub: acpsys.HostID(m.Key), Name: m.Name, Owner: true, Recent: s.h.Unlocked(peer), Origin: origin}, nil
}

// ErrNotPrimary: the ceremonies are the primary host's.
var ErrNotPrimary = errors.New("the system's split key is held by another host: ask its primary host")

// Serve serves keypart's route (relative to its mount: /begin,
// /draft/begin, …) for the device peer, at origin. GET /history is dun's
// own: this host's Records, newest first, whether it is the primary, and
// the system's split key (hosttrust.SplitSetting) when it has one.
func (s *Service) Serve(ctx context.Context, peer []byte, origin, method, route string, body []byte) (int, any) {
	who, err := s.Person(peer, origin)
	if err != nil {
		return http.StatusForbidden, keypart.ErrorOut{Code: "forbidden", Error: err.Error()}
	}
	if route == "/history" && method == http.MethodGet {
		rs, err := s.History()
		if err != nil {
			return http.StatusInternalServerError, keypart.ErrorOut{Code: "internal", Error: err.Error()}
		}
		out := map[string]any{"history": rs, "primary": s.Primary(), "host": s.me}
		if k := Setting(s.h); k != nil {
			out["split"] = k // the system's split key and its primary host
		}
		return http.StatusOK, out
	}
	if !s.Primary() && route != "/keys" {
		return http.StatusConflict, map[string]string{"code": "not_primary", "error": ErrNotPrimary.Error(), "primary": Setting(s.h).Host}
	}
	return s.kp.Serve(ctx, who, method, route, body)
}

// approve is Config.Approve: the tap approves the pending system change
// its ref names, and that change must say what is about to be signed.
func (s *Service) approve(_ context.Context, who keypart.Person, a keypart.Approval) error {
	hash, err := hex.DecodeString(a.Ref)
	if err != nil || len(hash) != sha256.Size {
		return fmt.Errorf("%w: a split key signs here only with the system change it is (ref: the proposed change's hash)", keypart.ErrForbidden)
	}
	m, _, _, ok := s.h.DevicePasskey(who.Sub)
	if !ok {
		return fmt.Errorf("%w: not a device of the system", keypart.ErrForbidden)
	}
	proof, _ := json.Marshal(Proof{Keypart: a.Ceremony, Kind: a.Kind, Challenge: a.Challenge, Assertion: a.Assertion, Credential: a.CredentialID})
	_, err = s.h.ApproveVerified(hash, m.Key, acpsys.ApprovePasskey, proof, func(c acpsys.Change) error { return s.says(c, a) })
	return err
}

// says checks the change c is the approval a signs: a run's (its grant's
// request and sha256), or the split's proof (the setting naming this key
// here).
func (s *Service) says(c acpsys.Change, a keypart.Approval) error {
	refuse := func(why string) error {
		return fmt.Errorf("%w: the system change is not this approval: %s", keypart.ErrForbidden, why)
	}
	if c.Op != acpsys.OpSet {
		return refuse("not a setting")
	}
	switch {
	case a.Kind == keypart.KindRun || (a.Kind == keypart.KindDraft && a.Domain == trust.DomainGrant):
		if !strings.HasPrefix(c.Subject, "trust.") || c.Subject == hosttrust.SettingSplit {
			return refuse("not a run's approval")
		}
		var v hosttrust.Approval
		if json.Unmarshal(c.Value, &v) != nil {
			return refuse("not a run's approval")
		}
		sum := sha256.Sum256(a.Canon)
		if v.Request != a.Request || v.Grant != hex.EncodeToString(sum[:]) {
			return refuse("another run or grant")
		}
		return nil
	case a.Kind == keypart.KindProof:
		var v hosttrust.SplitSetting
		if c.Subject != hosttrust.SettingSplit || json.Unmarshal(c.Value, &v) != nil {
			return refuse("not the split key's setting")
		}
		if v.KeyID != a.KeyID || v.Host != s.me || len(v.Group) != ed25519.PublicKeySize || trust.KeyID(ed25519.PublicKey(v.Group)) != a.KeyID {
			return refuse("another key, or another host")
		}
		return nil
	}
	return fmt.Errorf("%w: a split key here signs root runs and its own proof only, not a %s", keypart.ErrForbidden, a.Kind)
}

func (s *Service) notify(e keypart.Event) {
	s.keep(Record{At: e.At, Kind: e.Kind, Ceremony: e.Ceremony, Sub: e.Sub, Name: e.Name, KeyID: e.KeyID, Request: e.Request, Detail: e.Detail})
}

// keep appends r to the events file and pushes it.
func (s *Service) keep(r Record) {
	if r.At.IsZero() {
		r.At = time.Now()
	}
	b, _ := json.Marshal(r)
	s.mu.Lock()
	if f, err := os.OpenFile(filepath.Join(s.home, EventsFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.Write(append(b, '\n'))
		_ = f.Close()
	}
	s.mu.Unlock()
	if s.Push != nil {
		s.Push(r)
	}
}

// maxHistory bounds History's answer.
const maxHistory = 500

// History is the kept Records, newest first.
func (s *Service) History() ([]Record, error) {
	f, err := os.Open(filepath.Join(s.home, EventsFile))
	if errors.Is(err, os.ErrNotExist) {
		return []Record{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var all []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var r Record
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			all = append(all, r)
		}
	}
	out := make([]Record, 0, min(len(all), maxHistory))
	for i := len(all) - 1; i >= 0 && len(out) < maxHistory; i-- {
		out = append(out, all[i])
	}
	return out, sc.Err()
}

// passkeys is keypart's PasskeySource over the system log: a device's one
// passkey (acpsys.PasskeySubject), its counter the host's.
type passkeys struct{ h *acpsys.Host }

func (p passkeys) Passkeys(_ context.Context, sub string) ([]keypart.Passkey, error) {
	_, cred, n, ok := p.h.DevicePasskey(sub)
	if !ok || cred == nil {
		return []keypart.Passkey{}, nil
	}
	key, err := publicKey(cred)
	if err != nil {
		return nil, err
	}
	return []keypart.Passkey{{Name: "passkey", CredentialID: cred.ID, Key: key, SignCount: n}}, nil
}

func (p passkeys) Used(_ context.Context, sub string, credID []byte, count uint32, _ time.Time) error {
	_, cred, _, ok := p.h.DevicePasskey(sub)
	if !ok || cred == nil || !bytes.Equal(cred.ID, credID) {
		return keypart.ErrNotFound
	}
	if err := p.h.PasskeyUsed(sub, count); err != nil {
		if errors.Is(err, acpsys.ErrCounter) {
			return fmt.Errorf("%w: %v", keypart.ErrConflict, err)
		}
		return err
	}
	return nil
}

// publicKey is a dun credential's key as keypart takes it.
func publicKey(c *webauthn.Credential) (any, error) {
	switch c.Alg {
	case webauthn.AlgEdDSA:
		if len(c.X) != ed25519.PublicKeySize {
			return nil, errors.New("an EdDSA passkey with a bad key")
		}
		return ed25519.PublicKey(c.X), nil
	case webauthn.AlgES256:
		if len(c.X) != 32 || len(c.Y) != 32 {
			return nil, errors.New("an ES256 passkey with a bad key")
		}
		return ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, c.X...), c.Y...))
	}
	return nil, fmt.Errorf("a passkey of algorithm %d", c.Alg)
}
