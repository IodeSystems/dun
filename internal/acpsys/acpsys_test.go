package acpsys

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type device struct {
	sign ed25519.PrivateKey
	dh   *ecdh.PrivateKey
}

func newDevice(t *testing.T) device {
	t.Helper()
	_, s, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dh, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return device{s, dh}
}

func (d device) pub() []byte { return d.sign.Public().(ed25519.PublicKey) }

var at = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

func genesis(t *testing.T, d device) Entry {
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	e := Entry{System: id, Op: OpCreate, Kind: KindDevice, Key: d.pub(), DH: d.dh.PublicKey().Bytes(), Name: "phone", SysName: "Personal", At: at.UnixMilli()}
	e.Sign(d.sign)
	return e
}

func next(prev []Entry, by device, op, kind string, key, dh []byte, name string) Entry {
	last := prev[len(prev)-1]
	e := Entry{System: last.System, Seq: uint64(len(prev)), Prev: last.Hash(), Op: op, Kind: kind, Key: key, DH: dh, Name: name, At: at.UnixMilli()}
	e.Sign(by.sign)
	return e
}

var secret = []byte("12345678901234567890")

func TestTOTPRFC6238(t *testing.T) {
	// RFC 6238 appendix B, SHA-1: T=59 is 94287082 in 8 digits; 6 digits
	// are its last six.
	if got := HOTP(secret, TOTPCounter(time.Unix(59, 0))); got != "287082" {
		t.Fatalf("HOTP at 59 = %s, want 287082", got)
	}
	if got := HOTP(secret, TOTPCounter(time.Unix(1111111109, 0))); got != "081804" {
		t.Fatalf("HOTP at 1111111109 = %s, want 081804", got)
	}
}

func TestTOTPWindowAndReplay(t *testing.T) {
	now := time.Unix(1111111109, 0)
	code := HOTP(secret, TOTPCounter(now))
	step, err := CheckTOTP(secret, code, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckTOTP(secret, code, now, step); !errors.Is(err, ErrTOTPUsed) {
		t.Fatalf("a replayed code: %v, want ErrTOTPUsed", err)
	}
	// One step either side is accepted; two is not.
	if _, err := CheckTOTP(secret, code, now.Add(30*time.Second), 0); err != nil {
		t.Fatalf("one step later: %v", err)
	}
	if _, err := CheckTOTP(secret, code, now.Add(61*time.Second), 0); !errors.Is(err, ErrTOTPWrong) {
		t.Fatalf("two steps later: %v", err)
	}
	if _, err := CheckTOTP(secret, "000000", now, 0); !errors.Is(err, ErrTOTPWrong) {
		t.Fatal("a wrong code passed")
	}
	if _, err := CheckTOTP(secret, "12345", now, 0); !errors.Is(err, ErrTOTPWrong) {
		t.Fatal("a short code passed")
	}
	// An older step than the last used is refused too.
	old := HOTP(secret, TOTPCounter(now)-1)
	if _, err := CheckTOTP(secret, old, now, step); !errors.Is(err, ErrTOTPUsed) {
		t.Fatalf("an older code after a newer one: %v", err)
	}
	s := TOTPSecretString(secret)
	b, err := ParseTOTPSecret(s)
	if err != nil || string(b) != string(secret) {
		t.Fatalf("base32 round trip: %v", err)
	}
}

func TestListSignAndVerify(t *testing.T) {
	phone := newDevice(t)
	g := genesis(t, phone)
	st, err := Verify([]Entry{g}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st.Name != "Personal" || len(st.Members) != 1 {
		t.Fatalf("state %+v", st)
	}
	// A tampered first entry fails.
	bad := g
	bad.Name = "evil"
	if _, err := Verify([]Entry{bad}, 0); !errors.Is(err, errBadSig) {
		t.Fatalf("tampered: %v", err)
	}
	// The first entry must be self-signed by its device.
	other := newDevice(t)
	g2 := g
	g2.Sign(other.sign)
	if _, err := Verify([]Entry{g2}, 0); err == nil {
		t.Fatal("a first entry signed by another key passed")
	}
	host := newDevice(t)
	add := next([]Entry{g}, phone, OpAdd, KindHost, host.pub(), host.dh.PublicKey().Bytes(), "box")
	// Unattested, it passes only as the change being checked.
	if _, err := Verify([]Entry{g, add}, 0); !errors.Is(err, errNotYet) {
		t.Fatalf("unattested: %v", err)
	}
	if _, err := Verify([]Entry{g, add}, 1); err != nil {
		t.Fatal(err)
	}
	add.Attest(host.sign)
	st, err = Verify([]Entry{g, add}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Of(KindHost)) != 1 {
		t.Fatal("no host")
	}
	// An attestation by a key outside the system does not count.
	add2 := add
	add2.Att = nil
	add2.Attest(other.sign)
	if _, err := Verify([]Entry{g, add2}, 0); !errors.Is(err, errNotYet) {
		t.Fatalf("attested by a stranger: %v", err)
	}
	// An entry signed by a non-member is refused.
	stranger := next([]Entry{g, add}, other, OpAdd, KindDevice, other.pub(), other.dh.PublicKey().Bytes(), "x")
	if _, err := Verify([]Entry{g, add, stranger}, 1); err == nil {
		t.Fatal("an entry by a non-member passed")
	}
	// A broken chain is refused.
	laptop := newDevice(t)
	e3 := next([]Entry{g, add}, phone, OpAdd, KindDevice, laptop.pub(), laptop.dh.PublicKey().Bytes(), "laptop")
	e3.Prev = g.Hash()
	e3.Sign(phone.sign)
	if _, err := Verify([]Entry{g, add, e3}, 1); !errors.Is(err, errChain) {
		t.Fatalf("broken chain: %v", err)
	}
	// Removing the last device is refused.
	rm := next([]Entry{g, add}, phone, OpRemove, KindDevice, phone.pub(), phone.dh.PublicKey().Bytes(), "phone")
	if _, err := Verify([]Entry{g, add, rm}, 1); !errors.Is(err, errMembers) {
		t.Fatalf("removing the last device: %v", err)
	}
	// A host cannot sign entries.
	byHost := next([]Entry{g, add}, host, OpAdd, KindDevice, laptop.pub(), laptop.dh.PublicKey().Bytes(), "laptop")
	if _, err := Verify([]Entry{g, add, byHost}, 1); err == nil {
		t.Fatal("an entry signed by a host passed")
	}
}

func joinedHost(t *testing.T) (*Host, device, []Entry, time.Time) {
	t.Helper()
	home := t.TempDir()
	h, err := OpenHost(home)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	h.SetClock(func() time.Time { return now })
	phone := newDevice(t)
	g := genesis(t, phone)
	add := next([]Entry{g}, phone, OpAdd, KindHost, h.Keys.SignPub(), h.Keys.DHPub(), "box")
	entries, err := h.Join([]Entry{g, add}, secret, HOTP(secret, TOTPCounter(now)), "http://relay")
	if err != nil {
		t.Fatal(err)
	}
	return h, phone, entries, now
}

func TestHostJoinApplyReplay(t *testing.T) {
	h, phone, entries, now := joinedHost(t)
	if !h.Joined() || !h.IsDevice(phone.dh.PublicKey().Bytes()) {
		t.Fatal("not joined")
	}
	if _, err := Verify(entries, 0); err != nil {
		t.Fatalf("the joined list: %v", err)
	}
	// The host's file is 0600 and survives a reopen.
	fi, err := os.Stat(h.path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("system.json: %v %v", fi.Mode(), err)
	}
	if fi, _ := os.Stat(filepath.Join(filepath.Dir(h.path), KeyFile)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("host.key mode %v", fi.Mode())
	}
	h2, err := OpenHost(filepath.Dir(h.path))
	if err != nil || !h2.Joined() {
		t.Fatalf("reopen: %v", err)
	}

	laptop := newDevice(t)
	add := next(entries, phone, OpAdd, KindDevice, laptop.pub(), laptop.dh.PublicKey().Bytes(), "laptop")
	// The code used to join cannot be used again.
	if _, err := h.Apply(add, HOTP(secret, TOTPCounter(now)), phone.dh.PublicKey().Bytes()); !errors.Is(err, ErrTOTPUsed) {
		t.Fatalf("replayed join code: %v", err)
	}
	now = now.Add(30 * time.Second)
	h.SetClock(func() time.Time { return now })
	code := HOTP(secret, TOTPCounter(now))
	// Sent by another device than the signer: refused.
	if _, err := h.Apply(add, code, laptop.dh.PublicKey().Bytes()); err == nil {
		t.Fatal("a change sent by a device that did not sign it passed")
	}
	// A wrong code: refused.
	if _, err := h.Apply(add, "000000", phone.dh.PublicKey().Bytes()); !errors.Is(err, ErrTOTPWrong) {
		t.Fatalf("wrong code: %v", err)
	}
	res, err := h.Apply(add, code, phone.dh.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 3 || res.TOTPSecret != nil {
		t.Fatalf("apply: %d entries, secret %v", len(res.Entries), res.TOTPSecret != nil)
	}
	if !h.IsDevice(laptop.dh.PublicKey().Bytes()) {
		t.Fatal("the laptop is not a device")
	}
	// The same change again is answered as applied, without the code.
	if _, err := h.Apply(add, "", phone.dh.PublicKey().Bytes()); err != nil {
		t.Fatalf("idempotent apply: %v", err)
	}
	// Another change with the same code: replay refused.
	tablet := newDevice(t)
	add2 := next(res.Entries, phone, OpAdd, KindDevice, tablet.pub(), tablet.dh.PublicKey().Bytes(), "tablet")
	if _, err := h.Apply(add2, code, phone.dh.PublicKey().Bytes()); !errors.Is(err, ErrTOTPUsed) {
		t.Fatalf("replay: %v", err)
	}
	// Removing a device; the removed device's sessions close (hostlink).
	now = now.Add(30 * time.Second)
	rm := next(res.Entries, phone, OpRemove, KindDevice, laptop.pub(), laptop.dh.PublicKey().Bytes(), "laptop")
	if _, err := h.Apply(rm, HOTP(secret, TOTPCounter(now)), phone.dh.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	if h.IsDevice(laptop.dh.PublicKey().Bytes()) {
		t.Fatal("the removed laptop is still a device")
	}
}

func TestHostAddHostGivesSecretAndSync(t *testing.T) {
	h, phone, entries, now := joinedHost(t)
	now = now.Add(30 * time.Second)
	h.SetClock(func() time.Time { return now })
	h2, err := OpenHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h2.SetClock(func() time.Time { return now })
	add := next(entries, phone, OpAdd, KindHost, h2.Keys.SignPub(), h2.Keys.DHPub(), "box2")
	code := HOTP(secret, TOTPCounter(now))
	res, err := h.Apply(add, code, phone.dh.PublicKey().Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if string(res.TOTPSecret) != string(secret) {
		t.Fatal("adding a host does not give the secret back for it")
	}
	// The new host joins with the list (attested by the first) and checks
	// the same code itself.
	got, err := h2.Join(res.Entries, res.TOTPSecret, code, "http://relay")
	if err != nil {
		t.Fatal(err)
	}
	if len(got[len(got)-1].Att) != 2 {
		t.Fatalf("attestations %d, want 2", len(got[len(got)-1].Att))
	}
	// Sync: a host behind adopts a longer list whose new entries are
	// attested; one with an unattested entry is refused.
	h3, phone3, entries3, now3 := joinedHost(t)
	_ = now3
	laptop := newDevice(t)
	unatt := next(entries3, phone3, OpAdd, KindDevice, laptop.pub(), laptop.dh.PublicKey().Bytes(), "laptop")
	if _, err := h3.Sync(append(append([]Entry(nil), entries3...), unatt)); err == nil {
		t.Fatal("an unattested entry was synced")
	}
	if _, err := h.Sync(got); err != nil {
		t.Fatalf("sync: %v", err)
	}
}

func TestJoinRefusesOthers(t *testing.T) {
	h, err := OpenHost(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	h.SetClock(func() time.Time { return now })
	phone := newDevice(t)
	g := genesis(t, phone)
	other := newDevice(t)
	addOther := next([]Entry{g}, phone, OpAdd, KindHost, other.pub(), other.dh.PublicKey().Bytes(), "box")
	if _, err := h.Join([]Entry{g, addOther}, secret, HOTP(secret, TOTPCounter(now)), ""); err == nil {
		t.Fatal("joined by a list adding another host")
	}
	add := next([]Entry{g}, phone, OpAdd, KindHost, h.Keys.SignPub(), h.Keys.DHPub(), "box")
	if _, err := h.Join([]Entry{g, add}, secret, "000000", ""); !errors.Is(err, ErrTOTPWrong) {
		t.Fatalf("a wrong code joined: %v", err)
	}
	if h.Joined() {
		t.Fatal("joined after failures")
	}
}

func TestMailboxID(t *testing.T) {
	k := make([]byte, 32)
	if id := MailboxID(k); len(id) != 32 {
		t.Fatalf("mailbox id %q", id)
	}
}

// How a host learns it was removed: the relay's word (kept across a
// restart, cleared by a new pairing, which a running host picks up by
// Reload), or its own list.
func TestHostRemovalAndReload(t *testing.T) {
	h, _, _, now := joinedHost(t)
	if h.Removal() != nil {
		t.Fatal("a member is not removed")
	}
	if err := h.MarkRemovedByRelay("http://relay"); err != nil {
		t.Fatal(err)
	}
	r := h.Removal()
	if r == nil || r.Relay != "http://relay" || r.By != "" || r.System != "Personal" || !r.At.Equal(now.Truncate(time.Millisecond)) {
		t.Fatalf("by the relay: %+v", r)
	}
	home := filepath.Dir(h.path)
	again, err := OpenHost(home)
	if err != nil || again.Removal() == nil {
		t.Fatalf("after a restart: %+v %v", again.Removal(), err)
	}
	if changed, err := h.Reload(); changed || err != nil {
		t.Fatalf("Reload with no change: %v %v", changed, err)
	}
	// dun-acp pair, in another process, joins a new system (after it
	// left the old).
	if err := again.Leave(); err != nil {
		t.Fatal(err)
	}
	other := newDevice(t)
	g := genesis(t, other)
	add := next([]Entry{g}, other, OpAdd, KindHost, h.Keys.SignPub(), h.Keys.DHPub(), "box")
	again.SetClock(func() time.Time { return now.Add(time.Minute) })
	if _, err := again.Join([]Entry{g, add}, secret, HOTP(secret, TOTPCounter(now.Add(time.Minute))), "http://relay"); err != nil {
		t.Fatal(err)
	}
	told := make(chan *State, 1)
	h.OnChange(func(s *State) { told <- s })
	if changed, err := h.Reload(); !changed || err != nil {
		t.Fatalf("Reload after a pairing: %v %v", changed, err)
	}
	if s := <-told; !bytes.Equal(s.ID, g.System) || h.Removal() != nil || !h.Joined() {
		t.Fatalf("after the reload: %+v %+v", s, h.Removal())
	}

	// Removed by its list: the entry names who and when.
	now = now.Add(2 * time.Minute)
	h.SetClock(func() time.Time { return now })
	rm := next(h.Entries(), other, OpRemove, KindHost, h.Keys.SignPub(), h.Keys.DHPub(), "box")
	rm.At = now.UnixMilli()
	rm.Sign(other.sign)
	if _, err := h.Apply(rm, HOTP(secret, TOTPCounter(now)), other.dh.PublicKey().Bytes()); err != nil {
		t.Fatal(err)
	}
	r = h.Removal()
	if h.Joined() || r == nil || r.By != "phone" || r.Relay != "" || r.At.UnixMilli() != now.UnixMilli() {
		t.Fatalf("by the list: %+v", r)
	}
}
