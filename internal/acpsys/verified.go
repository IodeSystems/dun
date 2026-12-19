package acpsys

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/iodesystems/dun/internal/webauthn"
)

// Approvals checked elsewhere (agentkit's trust/keypart, docs/dun-acp.md
// "Split-key signing"): a passkey tap that a ceremony verified, whose
// WebAuthn challenge bound the pending proposal's hash (keypart's Begin
// ref), so one tap is both the log's approval and the split key's
// signature. The log keeps the ceremony's challenge and assertion as the
// approval's proof, as it keeps its own passkey approvals' assertion; the
// other hosts check only this host's signature over it (Approval.verifies),
// as for every approval.

// ErrCounter: a passkey's signature counter did not move forward (a clone
// of the authenticator, or a replay).
var ErrCounter = errors.New("the passkey's counter went back: refused (a cloned authenticator, or a replay)")

// PendingChange is the change waiting here for its approval under hash
// (false: none, or it expired).
func (h *Host) PendingChange(hash []byte) (Change, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gcLocked()
	p := h.props[string(hash)]
	if p == nil {
		return Change{}, false
	}
	return *p.c.clone(), true
}

// ApproveVerified approves the pending proposal hash, which device (its
// Ed25519 key) proposed, with a passkey approval verified elsewhere: it
// does NOT check proof again (the verifier moved the passkey's counter
// already, through PasskeyUsed, so a second check would refuse it). check,
// when set, sees the change first and may refuse it. method is
// ApprovePasskey; proof is what the log keeps.
func (h *Host) ApproveVerified(hash, device []byte, method string, proof []byte, check func(Change) error) (*Approved, error) {
	if method != ApprovePasskey {
		return nil, fmt.Errorf("an approval verified elsewhere is a passkey's, not %q", method)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.memberLocked() || h.ls == nil {
		return nil, ErrNotJoined
	}
	if m, ok := h.ls.Find(device); !ok || m.Kind != KindDevice {
		return nil, ErrNotDevice
	}
	h.gcLocked()
	p := h.props[string(hash)]
	if p == nil || !bytes.Equal(p.c.By, device) {
		return nil, ErrNoProposal
	}
	if check != nil {
		if err := check(*p.c.clone()); err != nil {
			return nil, err
		}
	}
	delete(h.props, string(hash))
	c := p.c.clone()
	c.ApproveFrom(h.Keys.Sign, method, proof, h.fromLocked(method, proof))
	if err := h.lg.Add(*c); err != nil {
		return nil, err
	}
	if err := h.logChangedLocked(); err != nil {
		return nil, err
	}
	return &Approved{Hash: append([]byte(nil), hash...), Summary: c.Summary(), Method: method, Fate: h.lg.Fold().Fates[string(hash)]}, nil
}

// DeviceOf is the device whose tunnel key is dh.
func (h *Host) DeviceOf(dh []byte) (Member, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.deviceLocked(dh)
}

// DevicePasskey is the device whose id (HostID of its key) is id, its
// passkey (nil: none set) and the passkey's counter kept here.
func (h *Host) DevicePasskey(id string) (m Member, cred *webauthn.Credential, count uint32, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ls == nil {
		return Member{}, nil, 0, false
	}
	for _, m := range h.ls.Members {
		if m.Kind == KindDevice && HostID(m.Key) == id {
			return m, h.passkeyLocked(m.Key), h.lf.Counts[id], true
		}
	}
	return Member{}, nil, 0, false
}

// PasskeyUsed records a tap of device id's passkey verified elsewhere: its
// counter moves to count, or, when the one kept is non-zero and count is
// not above it, ErrCounter (a compare-and-swap under the host's lock; 0
// after 0 is a normal tap: synced passkeys always report 0). Saved before
// it returns.
func (h *Host) PasskeyUsed(id string, count uint32) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lf.Counts == nil {
		h.lf.Counts = map[string]uint32{}
	}
	if old := h.lf.Counts[id]; old != 0 && count <= old {
		return ErrCounter
	}
	if count == 0 {
		return nil
	}
	h.lf.Counts[id] = count
	return h.saveLogLocked()
}

// OriginCheck is this system's WebAuthn origin check now (the page origins
// of its label: sysorigin), for a verifier other than the log's own.
func (h *Host) OriginCheck() webauthn.OriginCheck {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.originCheckLocked()
}
