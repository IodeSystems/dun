package hosttrust

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"

	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/dun/internal/acpsys"
)

// A host linked after the system's split: root pins the split key alone,
// every run's grant names it, and any device of the system approves (the
// log's change says which); a device's own key no longer signs a run.
func TestASplitKeySignsEveryRunOnceRootPinsIt(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	_, split, _ := ed25519.GenerateKey(rand.Reader) // the split key, as its ceremony's signature verifies
	id := trust.KeyID(pubOf(split))
	setting, _ := json.Marshal(SplitSetting{Host: "primary", KeyID: id, Group: pubOf(split)})
	ls := &acpsys.LogState{Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: pubOf(f.dev)}, {Kind: acpsys.KindDevice, Key: pubOf(f.dev2)}},
		Settings: map[string][]byte{SettingSplit: setting}}
	if SplitOf(ls) == nil {
		t.Fatal("the setting does not read")
	}
	opts := Options{
		Keys: func(base trust.Keys, scope trust.Scope) trust.Keys {
			return trust.StaticKeys(base.X25519(), append(base.Signing(), trust.SigningKey{Signer: trust.ExternalSigner(pubOf(split)), Scope: scope})...)
		},
		Split: func() (string, []byte) { return id, pubOf(split) },
	}
	open := func() *Service {
		s, err := OpenWith(f.home, opts)
		if err != nil {
			t.Fatal(err)
		}
		s.Approved = func(rid, sha string, device []byte) bool {
			a, ok := f.approv[rid]
			return ok && a.sha == sha && bytes.Equal(device, a.device)
		}
		return s
	}
	// Linked before the split: the device signs, as before.
	s := open()
	st, _ := s.StepFor("restart", "")
	v, err := s.Ask(ctx, st, pubOf(f.dev2))
	if err != nil || v.Draft.Split || v.Draft.Key != trust.KeyID(pubOf(f.dev2)) {
		t.Fatalf("before the re-link: %+v %v", v.Draft, err)
	}
	// Linked again: root pins the split key alone; the running gateway
	// takes it at once.
	link, err := Link(f.setup, ls)
	if err != nil {
		t.Fatal(err)
	}
	el, _ := trust.ParseExecConfig(link)
	if pins := *el.Keys; len(pins) != 1 || !bytes.Equal(pins[0].Pub, pubOf(split)) {
		t.Fatalf("pins %v", pins)
	}
	v, err = s.Run(ctx, v.ID, pubOf(f.dev2))
	if err != nil || !v.Draft.Split || v.Draft.Key != id {
		t.Fatalf("after the re-link: %+v %v", v.Draft, err)
	}
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sign(split, v.Draft), nil, v.Fingerprint, "carl"); !errors.Is(err, ErrNoApprover) {
		t.Fatalf("no approver named: %v", err)
	}
	f.approv[v.ID] = approval{v.Draft.SHA256, pubOf(f.dev2)}
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sign(f.dev2, v.Draft), pubOf(f.dev2), v.Fingerprint, "carl"); !errors.Is(err, trust.ErrBadSignature) {
		t.Fatalf("the device's own key: %v", err)
	}
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sign(split, v.Draft), pubOf(f.dev2), v.Fingerprint, "carl"); err != nil {
		t.Fatal(err)
	}
	claim, err := s.Authority().ClaimRun(ctx, f.record(t), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	gc, _ := base64.StdEncoding.DecodeString(claim.Grant)
	gs, _ := base64.StdEncoding.DecodeString(claim.Signature)
	if _, err := trust.ParseRunGrant(*el.Keys, gc, gs); err != nil {
		t.Fatalf("exec's check by the split pin: %v", err)
	}
	_ = s.Close()
}
