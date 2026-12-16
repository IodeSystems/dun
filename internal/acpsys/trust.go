package acpsys

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/dun/internal/webauthn"
)

// Trust changes: a privileged change on one host (a folder granted to the
// dun user, its service restarted), made by dun-acp-root, the host's small
// root helper (internal/trust; docs/dun-acp.md "Trust: the one
// elevation"). Each is an OpSet in the log, so History shows it, of the
// subject TrustSubject(host), its value the request. The helper does not
// take the host's word for the approval: it checks the change itself
// against what it pinned when it was linked (the system, this host's key,
// the devices, their passkeys, the TOTP secret), so a gateway (or an agent
// running as its user) that holds the host's keys still cannot make one.
//
// Two things differ from any other change so the helper can check them:
//   - a passkey approval signs TrustChallenge(hash), not a random
//     challenge, so the assertion is bound to this change;
//   - a TOTP approval's proof carries TrustMAC: an HMAC with the system's
//     secret over the change and the step, which only a holder of the
//     secret makes (the code itself is not kept).

// TrustPrefix starts every trust change's subject.
const TrustPrefix = "trust."

// TrustSubject is the subject of host's trust changes: TrustPrefix and the
// first 16 hex of its HostID.
func TrustSubject(hostSignPub []byte) string { return TrustPrefix + HostID(hostSignPub)[:16] }

// IsTrust reports whether c is a trust change.
func IsTrust(c *Change) bool { return c.Op == OpSet && strings.HasPrefix(c.Subject, TrustPrefix) }

// TrustChallenge is the WebAuthn challenge a passkey approval of the trust
// change hash signs.
func TrustChallenge(hash []byte) []byte {
	h := sha256.Sum256(append([]byte("dun-trust-challenge-v1\n"), hash...))
	return h[:]
}

// TrustMAC is a TOTP approval's binding to the trust change hash at step.
func TrustMAC(secret, hash []byte, step uint64) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte("dun-trust-totp-v1\n"))
	m.Write(hash)
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], step)
	m.Write(b[:])
	return m.Sum(nil)
}

// trustProof is a TOTP approval's proof on a trust change.
type trustProof struct {
	Step uint64 `json:"step"`
	MAC  []byte `json:"mac"`
}

// Verify checks a change's form and its signer's signature (not its
// approvals).
func (c *Change) Verify() error { return c.verify() }

// Link is what the helper pins of a host's system when it is linked: read
// from the gateway's home once, by root, and kept root-owned.
type Link struct {
	System []byte `json:"system"` // the system's id
	Label  string `json:"label"`  // its origin's label (passkeys' relying party)
	Host   []byte `json:"host"`   // this host's Ed25519 key: the only approver accepted
	// Devices are the device members' Ed25519 keys: a trust change is
	// signed by one of them.
	Devices [][]byte `json:"devices"`
	// Passkeys are the devices' passkeys (webauthn.Credential JSON), by
	// HostID of the device.
	Passkeys   map[string][]byte `json:"passkeys,omitempty"`
	TOTPSecret []byte            `json:"totp_secret"`
}

// ReadLink reads the system of the gateway whose home is home, without
// writing anything there (root reads it; a file it made would be root's).
func ReadLink(home string) (*Link, error) {
	kb, err := os.ReadFile(filepath.Join(home, KeyFile))
	if err != nil {
		return nil, fmt.Errorf("the gateway's key: %w", err)
	}
	var kf keyFile
	err = json.Unmarshal(kb, &kf)
	clear(kb)
	if err != nil || len(kf.Sign) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s: not a host key file", filepath.Join(home, KeyFile))
	}
	pub := ed25519.NewKeyFromSeed(kf.Sign).Public().(ed25519.PublicKey)
	clear(kf.Sign)
	clear(kf.DH)
	sb, err := os.ReadFile(filepath.Join(home, SystemFile))
	if err != nil {
		return nil, fmt.Errorf("the gateway is in no system yet: %w", err)
	}
	hf, st, err := parseHostFile(filepath.Join(home, SystemFile), sb)
	clear(sb)
	if err != nil {
		return nil, err
	}
	if len(hf.TOTPSecret) == 0 {
		return nil, errors.New("the gateway's system has no TOTP secret")
	}
	l := &Link{Host: []byte(pub), TOTPSecret: hf.TOTPSecret, Passkeys: map[string][]byte{}}
	var members []Member
	lb, err := os.ReadFile(filepath.Join(home, LogFile))
	switch {
	case err == nil:
		_, lg, err := parseLogFile(filepath.Join(home, LogFile), lb)
		if err != nil {
			return nil, err
		}
		if lg == nil {
			return nil, errors.New("the gateway's system log is empty")
		}
		ls := lg.State()
		l.System, members = ls.ID, ls.Members
		for k, v := range ls.Settings {
			if strings.HasPrefix(k, PasskeyPrefix) && len(v) > 0 {
				l.Passkeys[strings.TrimPrefix(k, PasskeyPrefix)] = v
			}
		}
	case os.IsNotExist(err) && st != nil:
		l.System, members = st.ID, st.Members
	default:
		return nil, errors.New("the gateway is in no system yet")
	}
	l.Label = sysorigin.Label(l.System)
	isMember := false
	for _, m := range members {
		switch m.Kind {
		case KindDevice:
			l.Devices = append(l.Devices, m.Key)
		case KindHost:
			isMember = isMember || bytes.Equal(m.Key, l.Host)
		}
	}
	if !isMember {
		return nil, errors.New("the gateway is not a host of its system")
	}
	sort.Slice(l.Devices, func(i, j int) bool { return bytes.Compare(l.Devices[i], l.Devices[j]) < 0 })
	return l, nil
}

// TrustState is what the helper keeps between checks: the last TOTP step
// used, each passkey's counter, and the changes already run.
type TrustState struct {
	TOTPLast uint64            `json:"totp_last"`
	Counts   map[string]uint32 `json:"counts,omitempty"`
	Used     map[string]int64  `json:"used,omitempty"` // hex hash: unix ms it ran
}

// TrustFresh is how long after its step a TOTP approval of a trust change
// is accepted.
const TrustFresh = 10 * time.Minute

// Errors of VerifyTrust.
var (
	ErrTrustSystem   = errors.New("the change is for another system")
	ErrTrustSubject  = errors.New("the change is not this host's trust change")
	ErrTrustDevice   = errors.New("the change is not signed by a device the helper knows: link the helper again from a device it knows")
	ErrTrustApproval = errors.New("no approval by this host the helper can check")
	ErrTrustUsed     = errors.New("this change ran already")
	ErrTrustStale    = errors.New("the approval is too old: approve it again")
)

// VerifyTrust checks a trust change against l: the system, the subject,
// a device's signature, and this host's approval, which the helper checks
// again itself (the passkey's assertion over TrustChallenge, or the TOTP
// MAC with a fresh step). On success it updates st (the step, the
// counter, the change as used) and returns the method.
func VerifyTrust(c *Change, l *Link, st *TrustState, now time.Time) (string, error) {
	if !IsTrust(c) || c.Subject != TrustSubject(l.Host) {
		return "", ErrTrustSubject
	}
	if !bytes.Equal(c.System, l.System) {
		return "", ErrTrustSystem
	}
	known := false
	for _, d := range l.Devices {
		known = known || bytes.Equal(d, c.By)
	}
	if !known {
		return "", ErrTrustDevice
	}
	if err := c.verify(); err != nil {
		return "", err
	}
	hash := c.Hash()
	key := fmt.Sprintf("%x", hash)
	if _, ok := st.Used[key]; ok {
		return "", ErrTrustUsed
	}
	var last error = ErrTrustApproval
	for _, a := range c.Approvals {
		if !bytes.Equal(a.Host, l.Host) || !a.verifies(hash) {
			continue
		}
		switch a.Method {
		case ApprovePasskey:
			id := HostID(c.By)
			cb, ok := l.Passkeys[id]
			if !ok {
				last = errors.New("the helper knows no passkey of that device: approve with the code, or link the helper again")
				continue
			}
			cred, err := webauthn.ParseCredential(cb)
			if err != nil {
				last = err
				continue
			}
			var as webauthn.Assertion
			if err := json.Unmarshal(a.Proof, &as); err != nil {
				last = err
				continue
			}
			label := l.Label
			n, err := webauthn.VerifyAssertion(cred, as, TrustChallenge(hash), func(o string) (string, error) { return sysorigin.WebOrigin(o, label, nil) }, st.Counts[id])
			if err != nil {
				last = err
				continue
			}
			if st.Counts == nil {
				st.Counts = map[string]uint32{}
			}
			st.Counts[id] = n
		case ApproveTOTP:
			var p trustProof
			if err := json.Unmarshal(a.Proof, &p); err != nil || !hmac.Equal(p.MAC, TrustMAC(l.TOTPSecret, hash, p.Step)) {
				last = errors.New("the code's approval does not check with the system's secret")
				continue
			}
			if p.Step <= st.TOTPLast {
				last = ErrTOTPUsed
				continue
			}
			if cur := TOTPCounter(now); p.Step > cur+TOTPSkew || p.Step+uint64(TrustFresh/(TOTPStep*time.Second)) < cur {
				last = ErrTrustStale
				continue
			}
			st.TOTPLast = p.Step
		default:
			continue
		}
		if st.Used == nil {
			st.Used = map[string]int64{}
		}
		st.Used[key] = now.UnixMilli()
		return a.Method, nil
	}
	return "", last
}
