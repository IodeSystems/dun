package trustkp

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/agentkit/trust/keypart"
	"github.com/iodesystems/agentkit/trust/keypart/keyparttest"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/hosttrust"
	"github.com/iodesystems/dun/internal/webauthn"
)

type fixture struct {
	t *testing.T
	// userID, set, is the passkey's WebAuthn user ID instead of dun's
	// (the device's key, as the desk's makePasskey registers it).
	userID []byte
	now    time.Time
	secret []byte
	sign   ed25519.PrivateKey
	dh     []byte
	h      *acpsys.Host
	s      *Service
	auth   *keyparttest.Authenticator
	origin string
}

func (f *fixture) code() string {
	f.now = f.now.Add(acpsys.TOTPStep * time.Second)
	return acpsys.HOTP(f.secret, acpsys.TOTPCounter(f.now))
}

// propose drafts, signs and proposes req at the host as the device.
func (f *fixture) propose(req acpsys.DraftRequest) []byte {
	f.t.Helper()
	dr, err := f.h.Draft(f.dh, req)
	if err != nil {
		f.t.Fatal(err)
	}
	c := dr.Change
	c.Sign(f.sign)
	p, err := f.h.Propose(c, f.dh)
	if err != nil {
		f.t.Fatal(err)
	}
	return p.Hash
}

// set makes a setting, approved with the code.
func (f *fixture) set(subject string, value []byte) {
	f.t.Helper()
	hash := f.propose(acpsys.DraftRequest{Op: acpsys.OpSet, Subject: subject, Value: value})
	if _, err := f.h.Approve(acpsys.ApproveRequest{Hash: hash, TOTP: f.code()}, f.dh); err != nil {
		f.t.Fatal(err)
	}
}

// newFixture is a system of one device with a passkey and one host, and
// the host's keypart.
func newFixture(t *testing.T, opts ...func(*fixture)) *fixture {
	f := &fixture{t: t, now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), secret: make([]byte, acpsys.TOTPSecretLen)}
	_, _ = rand.Read(f.secret)
	_, f.sign, _ = ed25519.GenerateKey(rand.Reader)
	dk, _ := ecdh.X25519().GenerateKey(rand.Reader)
	f.dh = dk.PublicKey().Bytes()
	home := t.TempDir()
	h, err := acpsys.OpenHost(home)
	if err != nil {
		t.Fatal(err)
	}
	h.SetClock(func() time.Time { return f.now })
	f.h = h
	for _, o := range opts {
		o(f)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	pub := f.sign.Public().(ed25519.PublicKey)
	create := acpsys.Change{System: id, Op: acpsys.OpCreate, Kind: acpsys.KindDevice, Key: pub, DH: f.dh, Name: "phone", SysName: "Personal", At: f.now.UnixMilli()}
	create.Sign(f.sign)
	l, err := acpsys.NewLog(create)
	if err != nil {
		t.Fatal(err)
	}
	add := l.Prepare(acpsys.Change{Op: acpsys.OpAdd, Kind: acpsys.KindHost, Key: h.Keys.SignPub(), DH: h.Keys.DHPub(), Name: "box", At: f.now.UnixMilli()})
	add.Sign(f.sign)
	if err := l.Add(add); err != nil {
		t.Fatal(err)
	}
	if _, err := h.JoinLog(l.Copy(), f.secret, f.code(), ""); err != nil {
		t.Fatal(err)
	}
	h.SetDesk("http://127.0.0.1:7477") // serve's: the desk's port
	label := h.Label()
	f.origin = "http://" + label + ".localhost:7477"
	f.auth = keyparttest.New(label+".localhost", f.origin)
	uid := []byte(pub) // the desk's makePasskey: user.id is the device's key
	if f.userID != nil {
		uid = f.userID
	}
	cid, key, err := f.auth.NewCredential(uid)
	if err != nil {
		t.Fatal(err)
	}
	cred, _ := json.Marshal(webauthn.Credential{ID: cid, Alg: webauthn.AlgES256, X: key.X.FillBytes(make([]byte, 32)), Y: key.Y.FillBytes(make([]byte, 32)), RP: label + ".localhost"})
	f.set(acpsys.PasskeySubject(pub), cred)
	if f.s, err = Open(home, h); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.s.Close() })
	return f
}

// serve is a keyparttest.Transport over Service.Serve: the device's
// calls as the tunnel brings them.
type serve struct{ f *fixture }

func (s serve) call(route string, in, out any) error {
	b, _ := json.Marshal(in)
	st, v := s.f.s.Serve(context.Background(), s.f.dh, s.f.origin, http.MethodPost, route, b)
	vb, _ := json.Marshal(v)
	if st != http.StatusOK {
		return fmt.Errorf("%d %s", st, vb)
	}
	return json.Unmarshal(vb, out)
}

func (s serve) Unlock(in keypart.UnlockIn) (o keypart.UnlockOut, err error) {
	return o, s.call("/unlock", in, &o)
}

func (s serve) Round(in keypart.RoundIn) (o keypart.RoundOut, err error) {
	return o, s.call("/round", in, &o)
}

func (f *fixture) split() (keypart.Public, *keypart.Part) {
	f.t.Helper()
	pub, host, parts, err := keypart.Deal(nil, [8]byte{1, 2, 3, 4, 5, 6, 7, 8})
	if err != nil {
		f.t.Fatal(err)
	}
	v, _ := json.Marshal(hosttrust.SplitSetting{Host: acpsys.HostID(f.h.Keys.SignPub()), KeyID: pub.KeyID(), Group: pub.Group})
	ref := hex.EncodeToString(f.propose(acpsys.DraftRequest{Op: acpsys.OpSet, Subject: hosttrust.SettingSplit, Value: v}))
	var out keypart.BeginOut
	if err := (serve{f}).call("/split", keypart.SplitIn{Mode: keypart.ModeGenerate, Public: pub, Part1: host.Secret(), Ref: ref}, &out); err != nil {
		f.t.Fatal(err)
	}
	dev := keyparttest.Device{Auth: f.auth, Part: parts[0]}
	done, err := dev.Finish(serve{f}, out)
	if err != nil || done.State != keypart.StateTested {
		f.t.Fatalf("the proof: %+v %v", done, err)
	}
	return pub, parts[0]
}

// The split's proof approves the setting that names it (one tap), and a
// run's draft is signed only with the run's approval in the log, the tap
// its proof, as keypart verified it.
func TestOneTapApprovesTheChangeAndSignsTheGrant(t *testing.T) {
	f := newFixture(t)
	if !f.s.Primary() {
		t.Fatal("a host with no split yet serves the ceremonies")
	}
	pub, part := f.split()
	k := Setting(f.h)
	if k == nil || k.KeyID != pub.KeyID() || !f.s.Primary() {
		t.Fatalf("the setting: %+v", k)
	}
	if id, g := f.s.Split(); id != pub.KeyID() || !bytes.Equal(g, pub.Group) {
		t.Fatal("Split")
	}

	canon := []byte(`{"key":"` + pub.KeyID() + `","request":"r1"}`)
	sum := sha256.Sum256(canon)
	subject := "trust.0123456789abcdef"
	draft := func(grant string) string {
		v, _ := json.Marshal(hosttrust.Approval{Request: "r1", Grant: grant})
		return hex.EncodeToString(f.propose(acpsys.DraftRequest{Op: acpsys.OpSet, Subject: subject, Value: v}))
	}
	begin := func(ref string) keypart.BeginOut {
		var out keypart.BeginOut
		if err := (serve{f}).call("/draft/begin", keypart.DraftBeginIn{Domain: trust.DomainGrant, Canon: canon, KeyID: pub.KeyID(), Request: "r1", Ref: ref}, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	dev := keyparttest.Device{Auth: f.auth, Part: part}

	// A change for another grant: the tap is refused, nothing approved.
	if _, err := dev.Finish(serve{f}, begin(draft(strings.Repeat("0", 64)))); err == nil || !strings.Contains(err.Error(), "another run or grant") {
		t.Fatalf("another grant: %v", err)
	}
	if string(f.h.LogState().Settings[subject]) != "" {
		t.Fatal("a refused tap approved the change")
	}
	// No ref: refused.
	if _, err := dev.Finish(serve{f}, begin("")); err == nil {
		t.Fatal("a tap with no change approved")
	}

	ref := draft(hex.EncodeToString(sum[:]))
	done, err := dev.Finish(serve{f}, begin(ref))
	if err != nil || done.State != keypart.StateDrafted {
		t.Fatalf("the draft: %+v %v", done, err)
	}
	if !ed25519.Verify(ed25519.PublicKey(pub.Group), append([]byte(trust.DomainGrant), canon...), done.Signature) {
		t.Fatal("the signature does not verify by the split key")
	}
	// The tap's record: made at the host's own desk (its origin, read out
	// of the ceremony's assertion).
	sys, err := f.h.History(f.dh)
	if err != nil {
		t.Fatal(err)
	}
	if last := sys[len(sys)-1]; last.Method != acpsys.ApprovePasskey || last.From != acpsys.FromOwn || last.Origin != f.origin {
		t.Fatalf("the tap's record: %+v", last)
	}
	if !hosttrust.ApprovedIn(f.h.LogCopy(), subject, "r1", hex.EncodeToString(sum[:]), f.sign.Public().(ed25519.PublicKey)) {
		t.Fatal("the log has no approval of the run")
	}
	hash, _ := hex.DecodeString(ref)
	var proof Proof
	for _, e := range f.h.LogCopy().Entries {
		if bytes.Equal(e.Hash(), hash) {
			if len(e.Approvals) != 1 || e.Approvals[0].Method != acpsys.ApprovePasskey || json.Unmarshal(e.Approvals[0].Proof, &proof) != nil {
				t.Fatalf("the approval: %+v", e.Approvals)
			}
		}
	}
	if proof.Kind != keypart.KindDraft || len(proof.Challenge) != 32 || len(proof.Assertion) == 0 {
		t.Fatalf("the proof: %+v", proof)
	}

	hist, err := f.s.History()
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, r := range hist {
		kinds[r.Kind] = true
	}
	for _, k := range []string{keypart.EventKeySplit, keypart.EventDraftSigned, keypart.EventFailed} {
		if !kinds[k] {
			t.Fatalf("History has no %s: %+v", k, hist)
		}
	}
	if hist[0].Kind != keypart.EventDraftSigned {
		t.Fatalf("History is not newest first: %+v", hist[0])
	}
}

// keypart's passkey routes are the log's: 404.
func TestPasskeysAreRegisteredByTheLogNotKeypart(t *testing.T) {
	f := newFixture(t)
	st, _ := f.s.Serve(context.Background(), f.dh, f.origin, http.MethodPost, "/passkeys/register/begin", []byte(`{"name":"x"}`))
	if st != http.StatusNotFound {
		t.Fatalf("register: %d", st)
	}
	// Not a device of the system: refused before keypart.
	other, _ := ecdh.X25519().GenerateKey(rand.Reader)
	if st, _ := f.s.Serve(context.Background(), other.PublicKey().Bytes(), f.origin, http.MethodGet, "/keys", nil); st != http.StatusForbidden {
		t.Fatalf("a stranger: %d", st)
	}
}

// A tap whose counter went back is refused (the log's counters, CAS).
func TestACounterThatWentBackIsRefused(t *testing.T) {
	f := newFixture(t)
	p := passkeys{f.h}
	sub := acpsys.HostID(f.sign.Public().(ed25519.PublicKey))
	ps, err := p.Passkeys(context.Background(), sub)
	if err != nil || len(ps) != 1 || ps[0].Key == nil {
		t.Fatalf("passkeys: %+v %v", ps, err)
	}
	if err := p.Used(context.Background(), sub, ps[0].CredentialID, 3, f.now); err != nil {
		t.Fatal(err)
	}
	if err := p.Used(context.Background(), sub, ps[0].CredentialID, 3, f.now); !errors.Is(err, keypart.ErrConflict) {
		t.Fatalf("the same count again: %v", err)
	}
	if err := p.Used(context.Background(), sub, []byte("other"), 9, f.now); !errors.Is(err, keypart.ErrNotFound) {
		t.Fatalf("another credential: %v", err)
	}
}

// Another host's split: this host serves no ceremony, and its Authority
// learns the split key from the log (an external signer, once).
func TestAnotherHostsSplitIsLearnedFromTheLog(t *testing.T) {
	f := newFixture(t)
	pub, _, _, _ := keypart.Deal(nil, [8]byte{9})
	v, _ := json.Marshal(hosttrust.SplitSetting{Host: "elsewhere", KeyID: pub.KeyID(), Group: pub.Group})
	f.set(hosttrust.SettingSplit, v)
	if f.s.Primary() {
		t.Fatal("primary though the setting names another host")
	}
	st, out := f.s.Serve(context.Background(), f.dh, f.origin, http.MethodPost, "/draft/begin", []byte(`{}`))
	if st != http.StatusConflict || !strings.Contains(fmt.Sprint(out), "elsewhere") {
		t.Fatalf("a ceremony here: %d %v", st, out)
	}
	st, h := f.s.Serve(context.Background(), f.dh, f.origin, http.MethodGet, "/history", nil)
	if sp, _ := h.(map[string]any)["split"].(*hosttrust.SplitSetting); st != http.StatusOK || sp == nil || sp.Host != "elsewhere" {
		t.Fatalf("history: %d %+v", st, h)
	}
	n := 0
	for _, k := range f.s.Keys(trust.StaticKeys(nil), hosttrust.RunScope("box")).Signing() {
		if p, ok := k.Signer.Public().(ed25519.PublicKey); ok && bytes.Equal(p, pub.Group) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the split key is in the keys %d times", n)
	}
}

// dun's passkeys carry the device's key as their WebAuthn user ID
// (Passkey.UserID): the tap sends that handle and it is taken; a handle
// that is not the device's key is refused.
func TestADunPasskeyTapsWithItsUserHandle(t *testing.T) {
	split := func(f *fixture) error {
		pub, host, parts, _ := keypart.Deal(nil, [8]byte{7})
		v, _ := json.Marshal(hosttrust.SplitSetting{Host: acpsys.HostID(f.h.Keys.SignPub()), KeyID: pub.KeyID(), Group: pub.Group})
		ref := hex.EncodeToString(f.propose(acpsys.DraftRequest{Op: acpsys.OpSet, Subject: hosttrust.SettingSplit, Value: v}))
		var out keypart.BeginOut
		if err := (serve{f}).call("/split", keypart.SplitIn{Mode: keypart.ModeGenerate, Public: pub, Part1: host.Secret(), Ref: ref}, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out.Assertion), "allowCredentials") {
			t.Fatalf("options %s", out.Assertion)
		}
		dev := keyparttest.Device{Auth: f.auth, Part: parts[0]}
		_, err := dev.Finish(serve{f}, out)
		return err
	}
	if err := split(newFixture(t)); err != nil {
		t.Fatalf("with the device key's handle: %v", err)
	}
	f := newFixture(t, func(f *fixture) { f.userID = keypart.UserID(acpsys.HostID(f.sign.Public().(ed25519.PublicKey))) })
	if err := split(f); err == nil || !strings.Contains(err.Error(), "User handle") {
		t.Fatalf("with another handle: %v", err)
	}
}
