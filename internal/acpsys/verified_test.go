package acpsys

import (
	"bytes"
	"errors"
	"testing"
)

// A proposal approved with a proof checked elsewhere (keypart's tap): the
// log keeps the proof as given, signed by this host, and a second host
// takes it by that signature; nothing is checked twice.
func TestAProposalIsApprovedWithAProofCheckedElsewhere(t *testing.T) {
	c := &clock{at}
	phone, h, _ := logSystem(t, c)
	dh := phone.dh.PublicKey().Bytes()
	dr, err := h.Draft(dh, DraftRequest{Op: OpSet, Subject: "trust.x", Value: []byte(`{"request":"r1"}`)})
	if err != nil {
		t.Fatal(err)
	}
	ch := dr.Change
	ch.Sign(phone.sign)
	p, err := h.Propose(ch, dh)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := h.PendingChange(p.Hash)
	if !ok || got.Subject != "trust.x" {
		t.Fatalf("pending: %+v %v", got, ok)
	}
	other := newDevice(t)
	if _, err := h.ApproveVerified(p.Hash, other.pub(), ApprovePasskey, []byte("{}"), nil); !errors.Is(err, ErrNotDevice) {
		t.Fatalf("another key: %v", err)
	}
	if _, err := h.ApproveVerified(p.Hash, phone.pub(), ApproveTOTP, []byte("{}"), nil); err == nil {
		t.Fatal("a TOTP approval verified elsewhere")
	}
	refused := errors.New("not this one")
	if _, err := h.ApproveVerified(p.Hash, phone.pub(), ApprovePasskey, []byte("{}"), func(Change) error { return refused }); !errors.Is(err, refused) {
		t.Fatalf("the check: %v", err)
	}
	proof := []byte(`{"challenge":"Y2g","assertion":{}}`)
	ap, err := h.ApproveVerified(p.Hash, phone.pub(), ApprovePasskey, proof, func(c Change) error { return nil })
	if err != nil || ap.Method != ApprovePasskey || ap.Fate.Status != Applied {
		t.Fatalf("approve: %+v %v", ap, err)
	}
	if _, ok := h.PendingChange(p.Hash); ok {
		t.Fatal("still pending")
	}
	if _, err := h.ApproveVerified(p.Hash, phone.pub(), ApprovePasskey, proof, nil); !errors.Is(err, ErrNoProposal) {
		t.Fatalf("twice: %v", err)
	}
	var kept *Change
	for _, e := range h.LogCopy().Entries {
		if bytes.Equal(e.Hash(), p.Hash) {
			kept = &e
		}
	}
	if kept == nil || len(kept.Approvals) != 1 || !bytes.Equal(kept.Approvals[0].Proof, proof) {
		t.Fatalf("the log's entry: %+v", kept)
	}
	if string(h.LogState().Settings["trust.x"]) != `{"request":"r1"}` {
		t.Fatal("the setting did not take")
	}
}

// The counter a verifier elsewhere moves: a compare-and-swap.
func TestThePasskeyCounterOnlyMovesForward(t *testing.T) {
	c := &clock{at}
	phone, h, _ := logSystem(t, c)
	id := HostID(phone.pub())
	if err := h.PasskeyUsed(id, 0); err != nil {
		t.Fatalf("0 after 0: %v", err)
	}
	if err := h.PasskeyUsed(id, 5); err != nil {
		t.Fatal(err)
	}
	for _, n := range []uint32{5, 4, 0} {
		if err := h.PasskeyUsed(id, n); !errors.Is(err, ErrCounter) {
			t.Fatalf("%d after 5: %v", n, err)
		}
	}
	if err := h.PasskeyUsed(id, 6); err != nil {
		t.Fatal(err)
	}
	m, cred, n, ok := h.DevicePasskey(id)
	if !ok || cred != nil || n != 6 || !bytes.Equal(m.Key, phone.pub()) {
		t.Fatalf("device: %+v %v %d %v", m, cred, n, ok)
	}
	if d, err := h.DeviceOf(phone.dh.PublicKey().Bytes()); err != nil || !bytes.Equal(d.Key, phone.pub()) {
		t.Fatalf("DeviceOf: %v", err)
	}
}
