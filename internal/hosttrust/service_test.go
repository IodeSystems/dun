package hosttrust

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/securelink"
	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/dun/internal/acpsys"
)

// fixture is a gateway home linked for trust: the system's two devices
// (either approves), and trust exec's host key (its claim's identity).
type fixture struct {
	home   string
	queue  string
	dev    ed25519.PrivateKey // the system's first device
	dev2   ed25519.PrivateKey // its second
	host   securelink.Keypair
	link   []byte // exec-link.json
	setup  Setup
	approv map[string]approval // request id -> what the "system" approved
}

type approval struct {
	sha    string
	device ed25519.PublicKey
}

func pubOf(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{home: t.TempDir(), queue: t.TempDir(), approv: map[string]approval{}}
	_, f.dev, _ = ed25519.GenerateKey(rand.Reader)
	_, f.dev2, _ = ed25519.GenerateKey(rand.Reader)
	f.setup = Setup{Host: "box", User: "dun", Person: "carl", PersonHome: "/home/carl", Home: "/var/lib/dun", Gateway: f.home, Unit: "dun-acp", Queue: f.queue}
	ls := &acpsys.LogState{Members: []acpsys.Member{{Kind: acpsys.KindHost, Key: []byte("h")}, {Kind: acpsys.KindDevice, Key: pubOf(f.dev), Name: "phone"},
		{Kind: acpsys.KindDevice, Key: pubOf(f.dev2), Name: "laptop"}}}
	b, err := Link(f.setup, ls)
	if err != nil {
		t.Fatal(err)
	}
	f.link = b
	f.host, _ = securelink.GenerateKeypair()
	if err := SetHostKey(f.home, hex.EncodeToString(f.host.Public)); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) open(t *testing.T) *Service {
	t.Helper()
	s, err := Open(f.home)
	if err != nil || s == nil {
		t.Fatalf("Open: %v %v", s, err)
	}
	s.Approved = func(id, sha string, device []byte) bool {
		a, ok := f.approv[id]
		return ok && a.sha == sha && bytes.Equal(device, a.device)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func (f *fixture) record(t *testing.T) trust.HostRecord {
	var pub [32]byte
	copy(pub[:], f.host.Public)
	return trust.HostRecord{Name: "box", Pub: pub}
}

func sign(k ed25519.PrivateKey, d *DraftView) []byte {
	return ed25519.Sign(k, append([]byte(d.Domain), d.Canon...))
}

// The whole path of a privileged step: asked, approved by the system and
// signed by the device, queued for root's drain, claimed and verified as
// trust exec does (by exec-link.json's pins), reported, and kept across
// a restart of the gateway.
func TestAGrantIsAskedApprovedSignedClaimedAndKept(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.open(t)
	st, err := s.StepFor("grant", "/home/carl/src/dun")
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Ask(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.State != trust.StatePending || v.Script != "folder-grant.sh" || v.Draft == nil {
		t.Fatalf("asked: %+v", v)
	}
	if strings.Join(v.Args, " ") != "dun carl /home/carl/src/dun dun-acp" {
		t.Fatalf("args %q", v.Args)
	}
	sig := sign(f.dev, v.Draft)
	// Signed, but the system has not approved it: refused.
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sig, nil, "carl"); !errors.Is(err, ErrNotApproved) {
		t.Fatalf("no system approval: %v", err)
	}
	f.approv[v.ID] = approval{v.Draft.SHA256, pubOf(f.dev)}
	// Approved by the system, but signed by another key: trust refuses it.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sign(other, v.Draft), nil, "carl"); !errors.Is(err, trust.ErrBadSignature) {
		t.Fatalf("another key: %v", err)
	}
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sig, nil, "carl"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.queue, v.ID)); err != nil {
		t.Fatalf("not queued for the drain: %v", err)
	}
	// trust exec's side: claim with the host's key, verify by its pins.
	claim, err := s.Authority().ClaimRun(ctx, f.record(t), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	el, err := trust.ParseExecConfig(f.link)
	if err != nil {
		t.Fatal(err)
	}
	gc, _ := base64.StdEncoding.DecodeString(claim.Grant)
	gs, _ := base64.StdEncoding.DecodeString(claim.Signature)
	g, err := trust.ParseRunGrant(*el.Keys, gc, gs)
	if err != nil {
		t.Fatalf("exec's check: %v", err)
	}
	sc, _ := ByName("folder-grant.sh")
	if g.ScriptSHA256 != sc.SHA256 || g.Host != "box" || g.RunAs != "root" || len(g.Secrets) != 0 {
		t.Fatalf("grant %+v", g)
	}
	if err := s.Authority().ReportRun(ctx, f.record(t), v.ID, claim.ResultToken, trust.LiftResult{ExitCode: 0, Stdout: "granted"}); err != nil {
		t.Fatal(err)
	}
	// A restart (a grant restarts the gateway) keeps the run.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2 := f.open(t)
	runs, err := s2.Runs(ctx, nil)
	if err != nil || len(runs) != 1 || runs[0].State != trust.StateOK || runs[0].Result == nil || runs[0].Result.Stdout != "granted" {
		t.Fatalf("after a restart: %+v %v", runs, err)
	}
}

// Only the shipped run scripts, on this host, as root, with no secrets:
// anything else is refused before a person sees it.
func TestOnlyShippedScriptsAreAskable(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.open(t)
	me, _ := trust.TokenRequester(trust.ViaSession, "x", "x")
	grant, _ := ByName("folder-grant.sh")
	setup, _ := ByName("trust-setup.sh")
	for name, q := range map[string]trust.LiftAsk{
		"another script":   {Host: "box", RunAs: "root", Script: "rm -rf /", Args: []string{}, Secrets: []string{}},
		"the setup script": {Host: "box", RunAs: "root", Script: setup.Text, Args: []string{}, Secrets: []string{}},
		"another host":     {Host: "elsewhere", RunAs: "root", Script: grant.Text, Args: []string{}, Secrets: []string{}},
		"another user":     {Host: "box", RunAs: "dun", Script: grant.Text, Args: []string{}, Secrets: []string{}},
		"a secret":         {Host: "box", RunAs: "root", Script: grant.Text, Args: []string{}, Secrets: []string{"TOKEN"}},
	} {
		if _, err := s.Authority().RequestRun(ctx, me, q); err == nil {
			t.Errorf("%s: asked", name)
		}
	}
	if _, err := s.StepFor("sh", ""); err == nil {
		t.Error("an unknown step was made")
	}
	if _, err := s.Ask(ctx, Step{Script: "trust-setup.sh"}, nil); err == nil {
		t.Error("the setup was asked as a run")
	}
}

// Any device of the system approves: it names its own key, so the draft it
// signs is for that key, and the system's approval must be that device's.
func TestTheSecondDeviceApprovesWithItsOwnKey(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.open(t)
	st, _ := s.StepFor("restart", "")
	dev2 := []byte(pubOf(f.dev2))
	v, err := s.Ask(ctx, st, dev2)
	if err != nil {
		t.Fatal(err)
	}
	if v.Draft == nil || v.Draft.Key != trust.KeyID(pubOf(f.dev2)) || !bytes.Equal(v.Draft.Device, dev2) {
		t.Fatalf("the second device's draft: %+v", v.Draft)
	}
	first, err := s.Run(ctx, v.ID, nil)
	if err != nil || first.Draft == nil || first.Draft.Key != trust.KeyID(pubOf(f.dev)) || first.Draft.SHA256 == v.Draft.SHA256 {
		t.Fatalf("the first device's draft is another: %+v %v", first.Draft, err)
	}
	sig := sign(f.dev2, v.Draft)
	// The first device approved in the system: not the second's approval.
	f.approv[v.ID] = approval{v.Draft.SHA256, pubOf(f.dev)}
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sig, dev2, "carl"); !errors.Is(err, ErrNotApproved) {
		t.Fatalf("approved by another device: %v", err)
	}
	f.approv[v.ID] = approval{v.Draft.SHA256, pubOf(f.dev2)}
	// A device that is not pinned is refused before trust is asked.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sign(other, v.Draft), []byte(pubOf(other)), "carl"); !errors.Is(err, ErrNotPinned) {
		t.Fatalf("an unpinned device: %v", err)
	}
	// The second device's signature, named as the first's: the draft is stale.
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sig, nil, "carl"); err == nil {
		t.Fatal("approved under the first device's key")
	}
	if err := s.Approve(ctx, v.ID, v.Draft.Canon, sig, dev2, "carl"); err != nil {
		t.Fatal(err)
	}
	claim, err := s.Authority().ClaimRun(ctx, f.record(t), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	el, _ := trust.ParseExecConfig(f.link)
	gc, _ := base64.StdEncoding.DecodeString(claim.Grant)
	gs, _ := base64.StdEncoding.DecodeString(claim.Signature)
	if _, err := trust.ParseRunGrant(*el.Keys, gc, gs); err != nil {
		t.Fatalf("exec's check of the second device's grant: %v", err)
	}
}

// One gateway per home: a second Open while the first holds the store is
// refused in words; once it closes, the next Open has it.
func TestASecondOpenOfTheStoreIsRefused(t *testing.T) {
	f := newFixture(t)
	s := f.open(t)
	if s2, err := Open(f.home); !errors.Is(err, ErrStoreBusy) || !errors.Is(err, trust.ErrStoreBusy) || s2 != nil {
		t.Fatalf("a second open: %v", err)
	}
	_ = s.Close()
	f.open(t)
}

// Runs kept by dun's own store before trust's FileStore are imported once.
func TestTheOldRunsFileIsImported(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.open(t)
	st, _ := s.StepFor("restart", "")
	v, err := s.Ask(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	rs, _ := s.Authority().List(ctx, trust.Filter{})
	_ = s.Close()
	if err := writeJSON(filepath.Join(f.home, LegacyStoreFile), rs); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(f.home, StoreFile)); err != nil {
		t.Fatal(err)
	}
	s = f.open(t)
	if r, err := s.Run(ctx, v.ID, nil); err != nil || r.State != trust.StatePending {
		t.Fatalf("imported: %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(f.home, LegacyStoreFile+".imported")); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Authority().Get(ctx, v.ID)
	if got.Version != rs[0].Version {
		t.Fatalf("version %d, was %d", got.Version, rs[0].Version)
	}
	// An import whose rename was cut short: the store has the runs, the
	// old file is still there; it is renamed, nothing imported twice.
	_ = s.Close()
	if err := writeJSON(filepath.Join(f.home, LegacyStoreFile), rs); err != nil {
		t.Fatal(err)
	}
	s = f.open(t)
	if runs, err := s.Runs(ctx, nil); err != nil || len(runs) != 1 {
		t.Fatalf("after a cut-short import: %+v %v", runs, err)
	}
	// The retry itself is Import's nil: the store holds exactly these runs.
	if err := s.st.Import(ctx, rs); err != nil {
		t.Fatalf("Import again of the same runs: %v", err)
	}
	// A store that moved on (a run decided since) is ErrConflict; the old
	// file is renamed all the same.
	if err := s.Deny(ctx, v.ID, "not now", "carl"); err != nil {
		t.Fatal(err)
	}
	if err := s.st.Import(ctx, rs); !errors.Is(err, trust.ErrConflict) {
		t.Fatalf("Import into a store that moved on: %v", err)
	}
	_ = s.Close()
	if err := writeJSON(filepath.Join(f.home, LegacyStoreFile), rs); err != nil {
		t.Fatal(err)
	}
	s = f.open(t)
	if r, _ := s.Run(ctx, v.ID, nil); r.State != trust.StateRejected {
		t.Fatalf("the stale file was imported over a decision: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(f.home, LegacyStoreFile)); !os.IsNotExist(err) {
		t.Fatalf("the stale file is left: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.home, LegacyStoreFile)); !os.IsNotExist(err) {
		t.Fatalf("the old file is left: %v", err)
	}
}

// dun-acp trust status reads the runs beside a running gateway (no lock);
// a home whose gateway never opened its store has none.
func TestStatusReadsTheRunsWhileTheGatewayHoldsThem(t *testing.T) {
	ctx := context.Background()
	if runs, err := ReadRuns(ctx, t.TempDir()); err != nil || len(runs) != 0 {
		t.Fatalf("no store yet: %v %v", runs, err)
	}
	f := newFixture(t)
	s := f.open(t)
	st, _ := s.StepFor("restart", "")
	v, err := s.Ask(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := ReadRuns(ctx, f.home)
	if err != nil || len(runs) != 1 || runs[0].ID != v.ID || runs[0].State != trust.StatePending || runs[0].Script != "service-restart.sh" {
		t.Fatalf("status's runs: %+v %v", runs, err)
	}
}

// A refusal's reason that reads like a key is not recorded, and says so.
func TestADenyReasonThatLooksLikeAKeyIsRefused(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	s := f.open(t)
	st, _ := s.StepFor("restart", "")
	v, _ := s.Ask(ctx, st, nil)
	if err := s.Deny(ctx, v.ID, "use eyJhbGciOiJIUzI1NiJ9AbCdEfGhIjKlMnOpQrStUvWxYz0123456789 instead", "carl"); !errors.Is(err, ErrReasonSecret) {
		t.Fatalf("a key as the reason: %v", err)
	}
	if err := s.Deny(ctx, v.ID, "not now", "carl"); err != nil {
		t.Fatal(err)
	}
}

// The queue hands the drain a grant id only (trust.GrantIDRE).
func TestTheQueueWritesGrantIDsOnly(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	q := queue{dir: d}
	for _, id := range []string{"../x", "-rf", "0123", "ABCDEF0123456789"} {
		if _, err := q.Submit(ctx, trust.Request{ID: id}); err == nil {
			t.Errorf("%q queued", id)
		}
	}
	id := strings.Repeat("ab", 16)
	if _, err := q.Submit(ctx, trust.Request{ID: id}); err != nil {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(d); len(es) != 1 || es[0].Name() != id {
		t.Fatalf("queued %v", es)
	}
}

// trust exec --init --json's line names the host's link key; one for
// another host's names is refused.
func TestTheHostKeyIsReadFromExecInit(t *testing.T) {
	f := newFixture(t)
	key := strings.Repeat("cd", 32)
	line, _ := json.Marshal(trust.ExecInit{HostKey: "/etc/trust/host.key", Host: "box", Names: []string{"box"}, LinkKey: key, Fingerprint: "x"})
	if err := SetHostKey(f.home, string(line)+"\n"); err != nil {
		t.Fatal(err)
	}
	if st, _ := ReadSetup(f.home); st.HostKey != key {
		t.Fatalf("host key %q", st.HostKey)
	}
	other, _ := json.Marshal(trust.ExecInit{Host: "elsewhere", Names: []string{"elsewhere"}, LinkKey: key})
	if err := SetHostKey(f.home, string(other)); err == nil {
		t.Error("another host's init taken")
	}
	q, _ := json.Marshal(trust.ExecInit{Host: "box", Names: []string{"box"}, LinkKey: key, Queue: f.queue})
	if err := SetHostKey(f.home, string(q)); err != nil {
		t.Errorf("its own queue: %v", err)
	}
	q, _ = json.Marshal(trust.ExecInit{Host: "box", Names: []string{"box"}, LinkKey: key, Queue: "/elsewhere"})
	if err := SetHostKey(f.home, string(q)); err == nil {
		t.Error("another queue's init taken")
	}
	for _, bad := range []string{"{", "host box, link key " + key, strings.Repeat("a", 63)} {
		if err := SetHostKey(f.home, bad); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
}

func TestTheGatewayRefusesAFolderTheScriptWould(t *testing.T) {
	for _, p := range []string{"relative", "/home/carl", "/home/carl/", "/home/carl/../x", "/home/carl/a b", "/home/carl/.ssh", "/home/carl/.ssh/keys", "/home/carl/.config/dun-acp", "/home/carl/x:y", "/home/carl//x"} {
		if err := CheckFolderForm(p, "/home/carl"); err == nil {
			t.Errorf("%q passed", p)
		}
	}
	for _, p := range []string{"/home/carl/src/dun", "/home/carl/.sshx", "/srv/work"} {
		if err := CheckFolderForm(p, "/home/carl"); err != nil {
			t.Errorf("%q: %v", p, err)
		}
	}
}

// exec-link.json is what trust exec reads: every device of the system
// pinned for root runs on this host only, 15 minutes at most, the queue,
// nothing else.
func TestExecLinkPinsTheDevicesToRootRunsHere(t *testing.T) {
	f := newFixture(t)
	el, err := trust.ParseExecConfig(f.link)
	if err != nil {
		t.Fatal(err)
	}
	k, _ := linkIdentity(f.home)
	if el.URL != "unix://"+filepath.Join(f.home, Socket) || el.TrustLink != hex.EncodeToString(k.Public) || el.Queue != f.queue {
		t.Fatalf("link %+v", el)
	}
	pins := *el.Keys
	if len(pins) != 2 || !bytes.Equal(pins[0].Pub, pubOf(f.dev)) || !bytes.Equal(pins[1].Pub, pubOf(f.dev2)) {
		t.Fatalf("pins %v", pins)
	}
	for _, p := range pins {
		if got, want := string(p.Scope.Canonical()), `{"allow":[{"kind":"run","run_as":["root"],"hosts":["box"],"secrets":[],"max_ttl":"15m0s"}]}`; got != want {
			t.Fatalf("scope\n got %s\nwant %s", got, want)
		}
	}
	if strings.Join(el.Names, ",") != "box" || strings.Join(el.Allow.RunAs, ",") != "root" || el.Allow.MaxGrantLife != "15m0s" {
		t.Fatalf("names/allow %+v", el)
	}
	st, _ := ReadSetup(f.home)
	if len(st.Devices) != 2 || !bytes.Equal(st.Device, pubOf(f.dev)) {
		t.Fatalf("setup's devices %+v", st)
	}
}

// exec-link.json parses as trust exec reads it: strictly (no field exec
// does not know), then its defaults for this host, then its checks.
func TestExecLinkParsesAsTrustReadsIt(t *testing.T) {
	f := newFixture(t)
	c, err := trust.ParseExecConfig(f.link)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(trust.ExecValidation{Hostname: f.setup.Host, RequireQueue: true}); err != nil {
		t.Fatal(err)
	}
	// A setup with no queue, or a relative one, is not written.
	k, _ := linkIdentity(f.home)
	st := f.setup
	st.Devices = [][]byte{pubOf(f.dev)}
	for _, q := range []string{"", "queue"} {
		st.Queue = q
		if _, err := ExecLinkJSON(st, k.Public); err == nil {
			t.Errorf("queue %q written", q)
		}
	}
	st.Queue = f.queue
	if _, err := ExecLinkJSON(st, []byte("short")); err == nil {
		t.Error("a bad link key written")
	}
}

func TestLinkNeedsADevice(t *testing.T) {
	if _, err := Link(Setup{Host: "box", Gateway: t.TempDir()}, &acpsys.LogState{}); !errors.Is(err, ErrNoDevice) {
		t.Fatal(err)
	}
	if s, err := Open(t.TempDir()); s != nil || err != nil {
		t.Fatalf("an unlinked home: %v %v", s, err)
	}
}

// The system's half: an approved set of this host's subject, by the
// device, naming the request and the grant's sha256.
func TestApprovedInNeedsTheDevicesApprovedChange(t *testing.T) {
	dev := []byte("device-key")
	val, _ := json.Marshal(Approval{Request: "r1", Grant: "abc"})
	ok := acpsys.Change{Op: acpsys.OpSet, Subject: "trust.x", Value: val, By: dev, Approvals: []acpsys.Approval{{Method: "totp"}}}
	for name, c := range map[string]acpsys.Change{
		"unapproved":     {Op: acpsys.OpSet, Subject: "trust.x", Value: val, By: dev},
		"another device": {Op: acpsys.OpSet, Subject: "trust.x", Value: val, By: []byte("other"), Approvals: ok.Approvals},
		"another host":   {Op: acpsys.OpSet, Subject: "trust.y", Value: val, By: dev, Approvals: ok.Approvals},
		"an offer":       {Op: acpsys.OpOffer, Subject: "trust.x", Value: val, By: dev, Approvals: ok.Approvals},
	} {
		if ApprovedIn(&acpsys.LogCopy{Entries: []acpsys.Change{c}}, "trust.x", "r1", "abc", dev) {
			t.Errorf("%s counted", name)
		}
	}
	l := &acpsys.LogCopy{Entries: []acpsys.Change{ok}}
	if !ApprovedIn(l, "trust.x", "r1", "abc", dev) || ApprovedIn(l, "trust.x", "r1", "abd", dev) || ApprovedIn(l, "trust.x", "r2", "abc", dev) || ApprovedIn(nil, "trust.x", "r1", "abc", dev) {
		t.Error("the approval's request and grant")
	}
}
