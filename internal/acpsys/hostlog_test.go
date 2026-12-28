package acpsys

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/dun/internal/webauthn"
	"github.com/iodesystems/dun/internal/webauthn/webauthntest"
)

// clock is a test clock several hosts share.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

// step moves the clock to the next TOTP step and gives its code.
func (c *clock) code() string {
	c.t = c.t.Add(TOTPStep * time.Second)
	return HOTP(secret, TOTPCounter(c.t))
}

func openHost(t *testing.T, c *clock) *Host {
	t.Helper()
	h, err := OpenHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h.SetClock(c.now)
	return h
}

// logSystem is a system born as a log: phone creates it, h1 joins at
// pairing (approving its own addition).
func logSystem(t *testing.T, c *clock) (phone device, h1 *Host, create Change) {
	t.Helper()
	phone = newDevice(t)
	h1 = openHost(t, c)
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	create = Change{System: id, Op: OpCreate, Kind: KindDevice, Key: phone.pub(), DH: phone.dh.PublicKey().Bytes(), Name: "phone", SysName: "Personal", At: c.t.UnixMilli()}
	create.Sign(phone.sign)
	l, err := NewLog(create)
	if err != nil {
		t.Fatal(err)
	}
	add := l.Prepare(Change{Op: OpAdd, Kind: KindHost, Key: h1.Keys.SignPub(), DH: h1.Keys.DHPub(), Name: "box", At: c.t.UnixMilli()})
	add.Sign(phone.sign)
	if err := l.Add(add); err != nil {
		t.Fatal(err)
	}
	if _, err := h1.JoinLog(l.Copy(), secret, c.code(), "http://relay"); err != nil {
		t.Fatal(err)
	}
	if !h1.Joined() || !h1.IsDevice(phone.dh.PublicKey().Bytes()) {
		t.Fatal("not joined")
	}
	return phone, h1, create
}

// change drafts, signs, proposes and approves c at h as d, by TOTP.
func change(t *testing.T, c *clock, h *Host, d device, req DraftRequest) *Approved {
	t.Helper()
	dh := d.dh.PublicKey().Bytes()
	dr, err := h.Draft(dh, req)
	if err != nil {
		t.Fatal(err)
	}
	ch := dr.Change
	ch.Sign(d.sign)
	if !bytes.Equal(dr.SignedBytes, ch.SignedBytes()) {
		t.Fatal("the draft's signed bytes are not what the change signs")
	}
	p, err := h.Propose(ch, dh)
	if err != nil {
		t.Fatal(err)
	}
	ap, err := h.Approve(ApproveRequest{Hash: p.Hash, TOTP: c.code()}, dh)
	if err != nil {
		t.Fatal(err)
	}
	return ap
}

func TestHostMigratesTheList(t *testing.T) {
	h, phone, list, now := joinedHost(t)
	c := &clock{now}
	h.SetClock(c.now)
	if ls := h.LogState(); ls == nil || len(ls.Members) != 2 {
		t.Fatalf("no log after a list join: %+v", ls)
	}
	// The list's calls still work, and the log follows.
	laptop := newDevice(t)
	e := next(list, phone, OpAdd, KindDevice, laptop.pub(), laptop.dh.PublicKey().Bytes(), "laptop")
	if _, err := h.Apply(e, c.code(), phone.dh.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	if !h.IsDevice(laptop.dh.PublicKey().Bytes()) || h.LogCopy().Checkpoint.Seq != 3 {
		t.Fatalf("the log did not follow the list: seq %d", h.LogCopy().Checkpoint.Seq)
	}
	// A log change: the list's calls stop.
	ap := change(t, c, h, phone, DraftRequest{Op: OpRename, Name: "Home"})
	if ap.Fate.Status != Applied || h.State().Name != "Home" {
		t.Fatalf("rename: %+v, name %q", ap, h.State().Name)
	}
	e2 := next(append(list, e), phone, OpRemove, KindDevice, laptop.pub(), laptop.dh.PublicKey().Bytes(), "laptop")
	if _, err := h.Apply(e2, c.code(), phone.dh.PublicKey().Bytes()); !errors.Is(err, ErrLogMoved) {
		t.Fatalf("a list change after the log moved: %v", err)
	}
	// What is on disk reads back the same.
	h2, err := OpenHost(dirOf(h))
	if err != nil {
		t.Fatal(err)
	}
	if h2.State().Name != "Home" || !h2.IsDevice(laptop.dh.PublicKey().Bytes()) {
		t.Fatalf("reopened: %+v", h2.State())
	}
}

func dirOf(h *Host) string { return h.path[:len(h.path)-len(SystemFile)] }

func TestHostApprovals(t *testing.T) {
	c := &clock{at}
	phone, h, _ := logSystem(t, c)
	dh := phone.dh.PublicKey().Bytes()
	dr, err := h.Draft(dh, DraftRequest{Op: OpOffer, Subject: "mcp.files", Value: []byte(`{"cmd":"x"}`)})
	if err != nil {
		t.Fatal(err)
	}
	ch := dr.Change
	ch.Sign(phone.sign)
	p, err := h.Propose(ch, dh)
	if err != nil || len(p.Needs) != 1 || p.Needs[0] != ApproveTOTP {
		t.Fatalf("propose: %+v %v", p, err)
	}
	// Another device may not approve it; a wrong code is refused.
	other := newDevice(t)
	if _, err := h.Approve(ApproveRequest{Hash: p.Hash, TOTP: c.code()}, other.dh.PublicKey().Bytes()); err == nil {
		t.Fatal("a stranger approved")
	}
	if _, err := h.Approve(ApproveRequest{Hash: p.Hash, TOTP: "000000"}, dh); !errors.Is(err, ErrTOTPWrong) {
		t.Fatalf("a wrong code: %v", err)
	}
	code := c.code()
	if _, err := h.Approve(ApproveRequest{Hash: p.Hash, TOTP: code}, dh); err != nil {
		t.Fatal(err)
	}
	if string(h.LogState().Offers["mcp.files"]) != `{"cmd":"x"}` {
		t.Fatal("the offer is not in effect")
	}
	// The same code again, for another change: refused.
	dr, _ = h.Draft(dh, DraftRequest{Op: OpRename, Name: "Work"})
	ch = dr.Change
	ch.Sign(phone.sign)
	p, _ = h.Propose(ch, dh)
	if _, err := h.Approve(ApproveRequest{Hash: p.Hash, TOTP: code}, dh); !errors.Is(err, ErrTOTPUsed) {
		t.Fatalf("a replayed code: %v", err)
	}
	// A change that would not apply is refused before it is approved.
	dr, err = h.Draft(dh, DraftRequest{Op: OpRemove, Key: phone.pub()})
	if err != nil {
		t.Fatal(err)
	}
	ch = dr.Change
	ch.Sign(phone.sign)
	if _, err := h.Propose(ch, dh); !errors.Is(err, ErrWouldNotApply) {
		t.Fatalf("removing the last device: %v", err)
	}
	// Too many wrong codes: refused for a while.
	for range maxFails {
		_, _ = h.Approve(ApproveRequest{Hash: p.Hash, TOTP: "111111"}, dh)
		p, _ = h.Propose(p2(t, h, phone), dh)
	}
	if _, err := h.Approve(ApproveRequest{Hash: p.Hash, TOTP: c.code()}, dh); !errors.Is(err, ErrTooMany) {
		t.Fatalf("after many wrong codes: %v", err)
	}
	c.t = c.t.Add(failWindow + time.Minute)
	p, _ = h.Propose(p2(t, h, phone), dh)
	if _, err := h.Approve(ApproveRequest{Hash: p.Hash, TOTP: c.code()}, dh); err != nil {
		t.Fatalf("after the window: %v", err)
	}
	// History has every change, approved how.
	hist, err := h.History(dh)
	if err != nil || len(hist) < 4 || hist[len(hist)-1].Method != ApproveTOTP || hist[0].ByName != "phone" {
		t.Fatalf("history: %+v %v", hist, err)
	}
}

// p2 is a fresh rename to propose.
func p2(t *testing.T, h *Host, d device) Change {
	dr, err := h.Draft(d.dh.PublicKey().Bytes(), DraftRequest{Op: OpRename, Name: "Work " + string(rune('a'+len(h.props)))})
	if err != nil {
		t.Fatal(err)
	}
	ch := dr.Change
	ch.Sign(d.sign)
	return ch
}

func TestHostsGossip(t *testing.T) {
	c := &clock{at}
	phone, h1, _ := logSystem(t, c)
	h1.CheckpointEvery = 4
	dh := phone.dh.PublicKey().Bytes()
	// A second host joins: the phone adds it on h1's log, h2 approves its
	// own addition at pairing.
	h2 := openHost(t, c)
	h2.CheckpointEvery = 4
	lc := h1.LogCopy()
	l, _ := lc.Open()
	add := l.Prepare(Change{Op: OpAdd, Kind: KindHost, Key: h2.Keys.SignPub(), DH: h2.Keys.DHPub(), Name: "box2", At: c.t.UnixMilli()})
	add.Sign(phone.sign)
	_ = l.Add(add)
	if _, err := h2.JoinLog(l.Copy(), secret, c.code(), ""); err != nil {
		t.Fatal(err)
	}
	// The phone carries h2's log to h1.
	g, _ := h2.GossipOut([][]byte{}, 0)
	if _, err := h1.GossipIn(g); err != nil {
		t.Fatal(err)
	}
	if len(h1.HostPeers()) != 1 || !h1.IsHostPeer(h2.Keys.DHPub()) {
		t.Fatal("h1 does not know h2")
	}
	sync := func() {
		for range 3 {
			hello, _ := h1.Hello()
			ans, err := h2.Exchange(hello)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h1.GossipIn(ans); err != nil {
				t.Fatal(err)
			}
			back, _ := h1.GossipOut(ans.Heads, ans.Seq)
			if _, err := h2.GossipIn(back); err != nil {
				t.Fatal(err)
			}
		}
	}
	sync()
	// A change at h1 reaches h2; its code is spent at h2 too.
	code := c.code()
	dr, _ := h1.Draft(dh, DraftRequest{Op: OpSet, Subject: "theme", Value: []byte("dark")})
	ch := dr.Change
	ch.Sign(phone.sign)
	p, _ := h1.Propose(ch, dh)
	if _, err := h1.Approve(ApproveRequest{Hash: p.Hash, TOTP: code}, dh); err != nil {
		t.Fatal(err)
	}
	sync()
	if string(h2.LogState().Settings["theme"]) != "dark" {
		t.Fatal("the change did not reach h2")
	}
	dr, _ = h2.Draft(dh, DraftRequest{Op: OpRename, Name: "Other"})
	ch = dr.Change
	ch.Sign(phone.sign)
	p, _ = h2.Propose(ch, dh)
	if _, err := h2.Approve(ApproveRequest{Hash: p.Hash, TOTP: code}, dh); !errors.Is(err, ErrTOTPUsed) {
		t.Fatalf("a code spent at h1, at h2: %v", err)
	}
	// Enough settled entries: the lower host compacts, the other adopts.
	for i := range 3 {
		change(t, c, h1, phone, DraftRequest{Op: OpSet, Subject: "n", Value: []byte{byte(i)}})
		sync()
	}
	c1, c2 := h1.LogCopy().Checkpoint, h2.LogCopy().Checkpoint
	if c1 == nil || c2 == nil || c1.Seq != c2.Seq || c1.Seq < 1 {
		t.Fatalf("no shared checkpoint: %+v %+v", c1, c2)
	}
	if !h1.LogState().Equal(h2.LogState()) {
		t.Fatal("the hosts disagree")
	}
	// Another system's gossip is refused.
	_, other, _ := logSystem(t, c)
	og, _ := other.Hello()
	if _, err := h1.Exchange(og); !errors.Is(err, ErrOtherSystem) {
		t.Fatalf("another system's gossip: %v", err)
	}
	// A revocation at h2 closes the device at h1 once gossiped.
	laptop := newDevice(t)
	change(t, c, h1, phone, DraftRequest{Op: OpAdd, Kind: KindDevice, Key: laptop.pub(), DH: laptop.dh.PublicKey().Bytes(), Name: "laptop"})
	sync()
	change(t, c, h2, phone, DraftRequest{Op: OpRemove, Key: laptop.pub()})
	sync()
	if h1.IsDevice(laptop.dh.PublicKey().Bytes()) {
		t.Fatal("the revocation did not reach h1")
	}
	v, err := h1.View(dh)
	if err != nil || len(v.Members) != 3 || v.Label != sysorigin.Label(v.ID) {
		t.Fatalf("view: %+v %v", v, err)
	}
}

func TestHostPasskeyAndUnlock(t *testing.T) {
	c := &clock{at}
	phone, h, _ := logSystem(t, c)
	dh := phone.dh.PublicKey().Bytes()
	h.SetDesk("http://127.0.0.1:7477") // the gateway serve gives it: its desk's port
	label := h.Label()
	origin := "http://" + label + ".localhost:7477"
	key := webauthntest.New(label + ".localhost")
	key.Count = 1
	chal, err := h.Challenge(dh, PurposeRegister)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := h.RegisterPasskey(dh, key.Create(chal, origin))
	if err != nil {
		t.Fatal(err)
	}
	// The challenge is spent.
	if _, err := h.RegisterPasskey(dh, key.Create(chal, origin)); !errors.Is(err, ErrNoChallenge) {
		t.Fatalf("a spent challenge: %v", err)
	}
	change(t, c, h, phone, DraftRequest{Op: OpSet, Subject: reg.Subject, Value: reg.Value})
	// Now the passkey approves a change.
	dr, _ := h.Draft(dh, DraftRequest{Op: OpRename, Name: "Work"})
	ch := dr.Change
	ch.Sign(phone.sign)
	p, err := h.Propose(ch, dh)
	if err != nil || len(p.Needs) != 2 || !bytes.Equal(p.Credential, key.ID) {
		t.Fatalf("propose: %+v %v", p, err)
	}
	// The challenge names the change: its hash, then 16 random bytes.
	if len(p.Challenge) != len(p.Hash)+16 || !bytes.Equal(p.Challenge[:len(p.Hash)], p.Hash) || !bytes.Equal(p.Hash, ch.Hash()) {
		t.Fatalf("the challenge %x does not begin with the change's hash %x", p.Challenge, p.Hash)
	}
	// An assertion over the hash alone (no random part) is not this proposal's.
	if _, err := h.Approve(ApproveRequest{Hash: p.Hash, Passkey: ptr(key.Get(p.Hash, origin))}, dh); err == nil {
		t.Fatal("an assertion over another challenge approved")
	}
	// From another system's origin: refused.
	other := "http://" + sysorigin.Label([]byte("another system id")) + ".localhost:7477"
	if _, err := h.Approve(ApproveRequest{Hash: p.Hash, Passkey: ptr(key.Get(p.Challenge, other))}, dh); err == nil {
		t.Fatal("an assertion from another origin approved")
	}
	// From this system's label on another local port: the same rpId, so
	// the same passkey answers; only the port tells it from the desk.
	// Refused (docs/desk-integrity.md).
	elsewhere := "http://" + label + ".localhost:7478"
	if _, err := h.Approve(ApproveRequest{Hash: p.Hash, Passkey: ptr(key.Get(p.Challenge, elsewhere))}, dh); err == nil {
		t.Fatal("an assertion from another local port approved")
	}
	ap, err := h.Approve(ApproveRequest{Hash: p.Hash, Passkey: ptr(key.Get(p.Challenge, origin))}, dh)
	if err != nil || ap.Method != ApprovePasskey || h.State().Name != "Work" {
		t.Fatalf("approve by passkey: %+v %v", ap, err)
	}
	// Recorded: approved at the host's own desk, by its origin.
	hist, err := h.History(dh)
	if err != nil {
		t.Fatal(err)
	}
	if last := hist[len(hist)-1]; last.Hash == nil || !bytes.Equal(last.Hash, p.Hash) || last.From != FromOwn || last.Origin != origin {
		t.Fatalf("the passkey approval's record: %+v", last)
	}
	if joined, set := hist[1], hist[2]; joined.From != FromShell || set.Method != ApproveTOTP || set.From != FromUnknown || set.Origin != "" {
		t.Fatalf("the code at pairing, and a TOTP approval: %+v %+v", joined, set)
	}
	// Unlock: locked first; the passkey unlocks and releases the wrap.
	change(t, c, h, phone, DraftRequest{Op: OpSet, Subject: SettingLockEnforce, Value: []byte("1")})
	if !h.LockEnforced() || h.Unlocked(dh) {
		t.Fatal("not locked")
	}
	chal, _ = h.Challenge(dh, PurposeUnlock)
	u, err := h.Unlock(dh, UnlockRequest{Passkey: ptr(key.Get(chal, origin))})
	if err != nil || !h.Unlocked(dh) || len(u.Wrap) != 32 {
		t.Fatalf("unlock: %+v %v", u, err)
	}
	// By TOTP: the same wrap.
	u2, err := h.Unlock(dh, UnlockRequest{TOTP: c.code()})
	if err != nil || !bytes.Equal(u.Wrap, u2.Wrap) {
		t.Fatalf("unlock by code: %v", err)
	}
	// The ticket opens a second host of the system; Lock ends it there.
	h2 := openHost(t, c)
	lc := h.LogCopy()
	l, _ := lc.Open()
	add := l.Prepare(Change{Op: OpAdd, Kind: KindHost, Key: h2.Keys.SignPub(), DH: h2.Keys.DHPub(), Name: "box2", At: c.t.UnixMilli()})
	add.Sign(phone.sign)
	_ = l.Add(add)
	if _, err := h2.JoinLog(l.Copy(), secret, c.code(), ""); err != nil {
		t.Fatal(err)
	}
	g, _ := h2.GossipOut([][]byte{}, 0)
	_, _ = h.GossipIn(g)
	hist, _ = h.History(dh)
	if last := hist[len(hist)-1]; !bytes.Equal(last.Hash, add.Hash()) || last.From != FromShell {
		t.Fatalf("a host's own addition, approved by the code at its shell: %+v", last)
	}
	if _, err := h2.Unlock(dh, UnlockRequest{Ticket: &u.Ticket}); err != nil {
		t.Fatalf("a ticket at h2: %v", err)
	}
	u3, err := h2.Unlock(dh, UnlockRequest{Ticket: &u.Ticket})
	if err != nil || !bytes.Equal(u3.Wrap, u.Wrap) || !h2.Unlocked(dh) {
		t.Fatal("the wrap differs between hosts")
	}
	if err := h2.Lock(dh); err != nil || h2.Unlocked(dh) {
		t.Fatal("lock")
	}
	if _, err := h2.Unlock(dh, UnlockRequest{Ticket: &u.Ticket}); !errors.Is(err, ErrTicket) {
		t.Fatalf("a ticket from before the lock: %v", err)
	}
	forged := u.Ticket
	forged.Expires += 1000
	if _, err := h.Unlock(dh, UnlockRequest{Ticket: &forged}); !errors.Is(err, ErrTicket) {
		t.Fatalf("a forged ticket: %v", err)
	}
	c.t = c.t.Add(DefaultUnlockTTL + time.Minute)
	if h.Unlocked(dh) {
		t.Fatal("an unlock outlived its time")
	}
	// A passkey for another system's origin is not taken.
	alien := webauthntest.New(sysorigin.Label([]byte("x")) + ".localhost")
	chal, _ = h.Challenge(dh, PurposeRegister)
	if _, err := h.RegisterPasskey(dh, alien.Create(chal, "http://"+alien.RP)); err == nil {
		t.Fatal("another system's passkey registered")
	}
}

func ptr[T any](v T) *T { return &v }

// A host added by a proposal an existing host approved: the approval
// gives back the TOTP secret for the device to hand the new host at
// pairing, and the new host joins with that log.
func TestApproveAddHostGivesTheSecret(t *testing.T) {
	c := &clock{at}
	phone, h1, _ := logSystem(t, c)
	dh := phone.dh.PublicKey().Bytes()
	h2 := openHost(t, c)
	dr, err := h1.Draft(dh, DraftRequest{Op: OpAdd, Kind: KindHost, Key: h2.Keys.SignPub(), DH: h2.Keys.DHPub(), Name: "box2"})
	if err != nil {
		t.Fatal(err)
	}
	ch := dr.Change
	ch.Sign(phone.sign)
	p, err := h1.Propose(ch, dh)
	if err != nil {
		t.Fatal(err)
	}
	code := c.code()
	a, err := h1.Approve(ApproveRequest{Hash: p.Hash, TOTP: code}, dh)
	if err != nil || !bytes.Equal(a.TOTPSecret, secret) {
		t.Fatalf("approve: %+v %v", a, err)
	}
	if _, err := h2.JoinLog(*h1.LogCopy(), a.TOTPSecret, code, ""); err != nil {
		t.Fatal(err)
	}
	// Anything else approved gives no secret.
	dr, _ = h1.Draft(dh, DraftRequest{Op: OpSet, Subject: "lock.enforce", Value: []byte("1")})
	ch = dr.Change
	ch.Sign(phone.sign)
	p, _ = h1.Propose(ch, dh)
	if a, err := h1.Approve(ApproveRequest{Hash: p.Hash, TOTP: c.code()}, dh); err != nil || a.TOTPSecret != nil {
		t.Fatalf("a setting: %+v %v", a, err)
	}
}

// ProofOrigin reads the page origin out of both proofs a passkey approval
// keeps: the log's own assertion, and a split-key ceremony's (the
// browser's PublicKeyCredential JSON, base64url clientDataJSON).
func TestProofOrigin(t *testing.T) {
	cd := []byte(`{"type":"webauthn.get","challenge":"x","origin":"https://abc.app.example"}`)
	own, _ := json.Marshal(webauthn.Assertion{ClientDataJSON: cd})
	kp, _ := json.Marshal(map[string]any{"keypart": "c1", "assertion": map[string]any{"response": map[string]string{"clientDataJSON": base64.RawURLEncoding.EncodeToString(cd)}}})
	for _, p := range [][]byte{own, kp} {
		if got := ProofOrigin(p); got != "https://abc.app.example" {
			t.Errorf("ProofOrigin(%s) = %q", p, got)
		}
	}
	if ProofOrigin([]byte(`{"step":12}`)) != "" || ProofOrigin(nil) != "" {
		t.Fatal("a TOTP proof names no origin")
	}
}
