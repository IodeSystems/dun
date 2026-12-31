package acpgw

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/trust/keypart"
	"github.com/iodesystems/agentkit/trust/keypart/keyparttest"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/hosttrust"
	"github.com/iodesystems/dun/internal/trustkp"
	"github.com/iodesystems/dun/internal/webauthn"
)

// The primary host's embedded Authority, driven by the real trustkp
// service: dun-acp's start path (acpsys.OpenHost, trustkp.Open,
// hosttrust.Link, hosttrust.OpenWith with the real kp.Keys and
// kp.Split, kp.Keypart().Attach, Server.EnableTrust, and svc.Serve
// on trust.sock), observed through GET /host/trust. No fake
// Options.Keys: before the split the Authority drafts with the
// pinned device, and the split ceremony through trustkp.Service
// reloads the real split key into the same Authority, whose run
// drafts then name the split key. A home with no trust setup brings
// no Authority up.
func TestTrust_PrimaryHostRunsTheAuthorityInProcess(t *testing.T) {
	t.Parallel()
	f := newPrimaryFixture(t)
	me, _ := user.Current()
	setup := hosttrust.Setup{Host: "box", User: me.Username, Person: "carl", PersonHome: "/home/carl", Home: f.home, Gateway: f.home, Unit: "dun-acp", Queue: t.TempDir()}
	if _, err := hosttrust.Link(setup, f.h.LogState()); err != nil {
		t.Fatal(err)
	}
	hostKey, _, _ := ed25519.GenerateKey(rand.Reader)
	if err := hosttrust.SetHostKey(f.home, hex.EncodeToString(hostKey)); err != nil {
		t.Fatal(err)
	}
	if !f.kp.Primary() {
		t.Fatal("a host with no split yet is the primary")
	}
	if id, pub := f.kp.Split(); id != "" || pub != nil {
		t.Fatalf("no split yet: %q %v", id, pub)
	}
	svc, err := hosttrust.OpenWith(f.home, hosttrust.Options{Keys: f.kp.Keys, Split: f.kp.Split})
	if err != nil || svc == nil {
		t.Fatalf("OpenWith: %v %v", svc, err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	if svc.Authority() == nil {
		t.Fatal("the embedded Authority is nil")
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f.kp.Keypart().Attach(svc.Authority())
	f.kp.Watch(ctx)
	subject := hosttrust.Subject(f.h.Keys.SignPub())
	svc.Approved = func(id, sha string, device []byte) bool {
		return hosttrust.ApprovedIn(f.h.LogCopy(), subject, id, sha, device)
	}
	s, hs := newTestServer(t)
	s.EnableTrust(svc, subject)
	listening := make(chan struct{})
	svc.Listening = func() { close(listening) }
	served := make(chan error, 1)
	go func() { served <- svc.Serve(ctx) }()
	// The Authority's link is served in-process on trust.sock.
	select {
	case <-listening:
	case err := <-served:
		t.Fatalf("Serve returned before trust.sock was served: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(f.home, hosttrust.Socket)); err != nil || fi.Mode()&os.ModeSocket == 0 {
		t.Fatalf("trust.sock is not a socket in %s: %v", f.home, err)
	}

	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, strings.TrimSpace(string(b))
	}
	state := func() trustAnswer {
		t.Helper()
		c, b := do("GET", "/host/trust", "")
		if c != 200 {
			t.Fatalf("/host/trust: %d %s", c, b)
		}
		var a trustAnswer
		if err := json.Unmarshal([]byte(b), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}

	// Linked, with the pinned device, before any split: the gateway
	// state the Trust window renders, from the real LogState.
	a := state()
	if !a.Linked || !a.HostKey || a.Subject != subject || a.Split != "" || len(a.Devices) != 1 ||
		!bytes.Equal(a.Devices[0], f.sign.Public().(ed25519.PublicKey)) || len(a.Steps) == 0 || len(a.Scripts) == 0 {
		t.Fatalf("linked, before the split: %+v", a)
	}
	if svc.SplitKey() != "" {
		t.Fatal("a split key before the split")
	}

	// The split ceremony, as the device's desk runs it against the
	// primary host: part 1 stays here (keypart.json), part 2 goes
	// to the device's Finish. The setting names this host primary.
	pub, _ := f.split()
	if id, pub2 := f.kp.Split(); id != pub.KeyID() || !bytes.Equal(pub2, pub.Group) {
		t.Fatalf("the split: %q %v", id, pub2)
	}
	if !f.kp.Primary() {
		t.Fatal("the setting does not name this host primary")
	}
	keys, err := f.kp.Keypart().ListKeys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var held *keypart.KeyView
	for i := range keys.Keys {
		if keys.Keys[i].KeyID == pub.KeyID() {
			held = &keys.Keys[i]
		}
	}
	if held == nil || !held.Active {
		t.Fatalf("part 1 is not held active in keypart.json: %+v", keys)
	}
	if fi, err := os.Stat(filepath.Join(f.home, trustkp.StoreFile)); err != nil || fi.Size() == 0 {
		t.Fatalf("keypart.json: %v", err)
	}
	// Re-linking (trust-setup.sh --link-only) pins the split key in
	// trust.json; the running Authority picks it up at once.
	if _, err := hosttrust.Link(setup, f.h.LogState()); err != nil {
		t.Fatal(err)
	}
	a = state()
	if a.Split != pub.KeyID() || svc.SplitKey() != pub.KeyID() {
		t.Fatalf("the split after re-link: answer %q svc %q", a.Split, svc.SplitKey())
	}
	// A run drafted by the embedded Authority now names the split
	// key: kp.Keys, reloaded by the proof, is in the Authority.
	c, b := do("POST", "/host/trust/ask", `{"step":"grant","arg":"/home/carl/src/dun"}`)
	var v hosttrust.RunView
	if c != 200 || json.Unmarshal([]byte(b), &v) != nil || v.State != "pending" || v.Draft == nil ||
		v.Draft.Key != pub.KeyID() || !v.Draft.Split {
		t.Fatalf("a run drafted with the split key: %d %s", c, b)
	}

	// Absence: a fresh home has no setup, so OpenWith and Open
	// bring no Authority up, and a gateway that never calls
	// EnableTrust reports no trust.
	empty := t.TempDir()
	h2, err := acpsys.OpenHost(empty)
	if err != nil {
		t.Fatal(err)
	}
	kp2, err := trustkp.Open(empty, h2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kp2.Close() })
	if svc2, err := hosttrust.OpenWith(empty, hosttrust.Options{Keys: kp2.Keys, Split: kp2.Split}); err != nil || svc2 != nil {
		t.Fatalf("OpenWith on an empty home: %v %v", svc2, err)
	}
	if svc2, err := hosttrust.Open(empty); err != nil || svc2 != nil {
		t.Fatalf("Open on an empty home: %v %v", svc2, err)
	}
	_, hs2 := newTestServer(t)
	req, _ := http.NewRequest("GET", hs2.URL+"/host/trust", nil)
	req.Header.Set("Authorization", "Bearer tok")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	bb, _ := io.ReadAll(r.Body)
	var a2 trustAnswer
	if r.StatusCode != 200 || json.Unmarshal(bb, &a2) != nil {
		t.Fatalf("empty home's /host/trust: %d %s", r.StatusCode, bb)
	}
	if a2.Linked || a2.HostKey || len(a2.Devices) != 0 || len(a2.Steps) != 0 || len(a2.Scripts) != 0 || a2.Split != "" {
		t.Fatalf("an empty home reports trust: %+v", a2)
	}
	if _, err := os.Stat(filepath.Join(empty, hosttrust.Socket)); !os.IsNotExist(err) {
		t.Fatalf("an empty home serves trust.sock: %v", err)
	}
}

// primaryHostFixture is a system of one device with a passkey and
// one primary host, with the host's trustkp service open over it.
type primaryHostFixture struct {
	t      *testing.T
	home   string
	now    time.Time
	secret []byte
	sign   ed25519.PrivateKey
	dh     []byte
	h      *acpsys.Host
	kp     *trustkp.Service
	auth   *keyparttest.Authenticator
	origin string
}

func (f *primaryHostFixture) code() string {
	f.now = f.now.Add(acpsys.TOTPStep * time.Second)
	return acpsys.HOTP(f.secret, acpsys.TOTPCounter(f.now))
}

func (f *primaryHostFixture) propose(req acpsys.DraftRequest) []byte {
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

func (f *primaryHostFixture) set(subject string, value []byte) {
	f.t.Helper()
	hash := f.propose(acpsys.DraftRequest{Op: acpsys.OpSet, Subject: subject, Value: value})
	if _, err := f.h.Approve(acpsys.ApproveRequest{Hash: hash, TOTP: f.code()}, f.dh); err != nil {
		f.t.Fatal(err)
	}
}

func newPrimaryFixture(t *testing.T) *primaryHostFixture {
	t.Helper()
	f := &primaryHostFixture{t: t, now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), secret: make([]byte, acpsys.TOTPSecretLen)}
	_, _ = rand.Read(f.secret)
	_, f.sign, _ = ed25519.GenerateKey(rand.Reader)
	dk, _ := ecdh.X25519().GenerateKey(rand.Reader)
	f.dh = dk.PublicKey().Bytes()
	f.home = t.TempDir()
	h, err := acpsys.OpenHost(f.home)
	if err != nil {
		t.Fatal(err)
	}
	h.SetClock(func() time.Time { return f.now })
	f.h = h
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
	h.SetDesk("http://127.0.0.1:7477")
	label := h.Label()
	f.origin = "http://" + label + ".localhost:7477"
	f.auth = keyparttest.New(label+".localhost", f.origin)
	cid, key, err := f.auth.NewCredential([]byte(pub))
	if err != nil {
		t.Fatal(err)
	}
	cred, _ := json.Marshal(webauthn.Credential{ID: cid, Alg: webauthn.AlgES256, X: key.X.FillBytes(make([]byte, 32)), Y: key.Y.FillBytes(make([]byte, 32)), RP: label + ".localhost"})
	f.set(acpsys.PasskeySubject(pub), cred)
	if f.kp, err = trustkp.Open(f.home, h); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.kp.Close() })
	return f
}

// primaryTransport is a keyparttest.Transport over trustkp's Serve:
// the device's calls as the tunnel brings them, in-process.
type primaryTransport struct{ f *primaryHostFixture }

func (tr primaryTransport) call(route string, in, out any) error {
	tr.f.t.Helper()
	b, _ := json.Marshal(in)
	st, v := tr.f.kp.Serve(context.Background(), tr.f.dh, tr.f.origin, http.MethodPost, route, b)
	vb, _ := json.Marshal(v)
	if st != http.StatusOK {
		return &primaryTransportError{status: st, body: string(vb)}
	}
	return json.Unmarshal(vb, out)
}

func (tr primaryTransport) Unlock(in keypart.UnlockIn) (keypart.UnlockOut, error) {
	var o keypart.UnlockOut
	return o, tr.call("/unlock", in, &o)
}

func (tr primaryTransport) Round(in keypart.RoundIn) (keypart.RoundOut, error) {
	var o keypart.RoundOut
	return o, tr.call("/round", in, &o)
}

type primaryTransportError struct {
	status int
	body   string
}

func (e *primaryTransportError) Error() string { return http.StatusText(e.status) + ": " + e.body }

// split deals a new split key through the primary host: part 1
// stored here, part 2 finished by the device. Returns its public.
func (f *primaryHostFixture) split() (keypart.Public, *keypart.Part) {
	f.t.Helper()
	pub, host, parts, err := keypart.Deal(nil, [8]byte{1, 2, 3, 4, 5, 6, 7, 8})
	if err != nil {
		f.t.Fatal(err)
	}
	v, _ := json.Marshal(hosttrust.SplitSetting{Host: acpsys.HostID(f.h.Keys.SignPub()), KeyID: pub.KeyID(), Group: pub.Group})
	ref := hex.EncodeToString(f.propose(acpsys.DraftRequest{Op: acpsys.OpSet, Subject: hosttrust.SettingSplit, Value: v}))
	var out keypart.BeginOut
	if err := (primaryTransport{f}).call("/split", keypart.SplitIn{Mode: keypart.ModeGenerate, Public: pub, Part1: host.Secret(), Ref: ref}, &out); err != nil {
		f.t.Fatal(err)
	}
	dev := keyparttest.Device{Auth: f.auth, Part: parts[0]}
	done, err := dev.Finish(primaryTransport{f}, out)
	if err != nil || done.State != keypart.StateTested {
		f.t.Fatalf("the split proof: %+v %v", done, err)
	}
	return pub, parts[0]
}
