package hosttrust

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/trust"
)

// Service is this gateway's trust Authority, embedded (decisions.md "The
// trust Authority is embedded in dun-acp"): it asks for runs of the
// shipped scripts, takes the person's approval (the system's approval of
// the run, then the device's signature over the grant), and serves trust
// exec's claim and report on Socket. Every hook is dun's:
//
//	Keys      the link key (trust-link.key); a signing key per pinned
//	          device (Setup.Pinned), each EXTERNAL, scoped to root runs
//	          here; the approving device names its own (Decision.Key);
//	          and, through Options.Keys, the system's split key: once
//	          root pins it (Setup.Split), every run's grant names it
//	Hosts     the one host that may claim: trust exec on this machine
//	Store     trust-store.json (trust.NewFileStore)
//	Policy    only the shipped run scripts, on this host, as root, with no
//	          secrets; every approval needs fresh proof (the system's)
//	Approver  the desk: it polls GET /host/trust (Notify records nothing)
//	Secrets   none: a run here carries no secret
//	Runner    the drain's queue: an approved run's id, for root's path unit
//	Audit     trust-audit.jsonl
type Service struct {
	Setup Setup
	a     *trust.Authority
	st    *trust.FileStore
	me    trust.Requester
	home  string
	mu    sync.Mutex // the audit file's appends
	// Approved is the system's word on a run: the device approved the
	// change naming request id and its grant's sha256 (with a passkey or
	// the code). The gateway checks its system log (acpgw); nil refuses
	// every approval.
	Approved func(id, grantSHA string, device []byte) bool
	// Listening, if set, is called once Serve's Socket is bound and
	// chmodded, before it serves: a connection made then is accepted.
	Listening func()
	opts      Options
}

// Options are what Open takes from the split key's mount (internal/trustkp).
type Options struct {
	// Keys wraps the Authority's keys: the system's split key added
	// (keypart's Keys, and the log's setting on a host without part 1).
	Keys func(base trust.Keys, scope trust.Scope) trust.Keys
	// Split is the system's split key now: its trust key ID and public
	// key ("", nil: none).
	Split func() (keyID string, pub []byte)
	// Signers holds the product signing keys (Hooks.Signers): nil, every
	// sign ask is refused (trust's own refusal), as before.
	Signers trust.ProductSigners
	// TestAskable is for tests only: it admits a sign or grant ask the
	// policy otherwise refuses (only runs are asked here), so a test can
	// seed the signed items the desk lists. Production leaves it nil:
	// nothing on this host approves a sign or grant, and the linked peer
	// must not queue them.
	TestAskable func(trust.Request) bool
}

// Open is the gateway's Service (nil, nil when it is not set up for trust:
// a host running as its person's own user).
func Open(home string) (*Service, error) { return OpenWith(home, Options{}) }

// OpenWith is Open with the split key's hooks.
func OpenWith(home string, o Options) (*Service, error) {
	s0, err := ReadSetup(home)
	if err != nil || s0 == nil {
		return nil, err
	}
	k, err := linkIdentity(home)
	if err != nil {
		return nil, err
	}
	pinned := s0.Pinned()
	if len(pinned) == 0 {
		return nil, ErrNoDevice
	}
	signing := make([]trust.SigningKey, 0, len(pinned))
	for _, d := range pinned {
		signing = append(signing, trust.SigningKey{Signer: trust.ExternalSigner(ed25519.PublicKey(d)), Scope: RunScope(s0.Host)})
	}
	st, err := openStore(home)
	if err != nil {
		return nil, err
	}
	var hosts []trust.HostRecord
	if b, err := hex.DecodeString(s0.HostKey); err == nil && len(b) == 32 {
		var pub [32]byte
		copy(pub[:], b)
		hosts = append(hosts, trust.HostRecord{Name: s0.Host, Pub: pub})
	}
	s := &Service{Setup: *s0, home: home, st: st, opts: o}
	s.me, err = trust.TokenRequester(trust.ViaSession, "dun-acp", "dun-acp on "+s0.Host)
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	var keys trust.Keys = trust.StaticKeys(k, signing...)
	if o.Keys != nil {
		keys = o.Keys(keys, RunScope(s0.Host))
	}
	h := trust.Hooks{
		Keys:     keys,
		Hosts:    trust.NewMemHosts(hosts...),
		Store:    st,
		Policy:   policy{s},
		Approver: approver{},
		Secrets:  noSecrets{},
		Runner:   queue{dir: s0.Queue},
		Audit:    audit{s},
		Signers:  o.Signers,
		GrantTTL: GrantTTL,
		// PendingTTLFor unset: agentkit's wait per kind. A run here waits
		// 30 minutes (its cap too); only runs are asked here (Askable).
	}
	if s.a, err = trust.NewAuthority(h); err != nil {
		_ = st.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the store (its lock): another Open of this home may then
// have it.
func (s *Service) Close() error { return s.st.Close() }

// Authority is the embedded Authority (a seam: the trust web experience,
// aw4 i_1m9zsy82t3cqk03tn4ctm9, builds on it).
func (s *Service) Authority() *trust.Authority { return s.a }

// Serve serves trust exec's claim and report on Socket until ctx ends.
func (s *Service) Serve(ctx context.Context) error {
	p := filepath.Join(s.home, Socket)
	_ = os.Remove(p)
	ln, err := net.Listen("unix", p)
	if err != nil {
		return err
	}
	_ = os.Chmod(p, 0o600)
	if s.Listening != nil {
		s.Listening()
	}
	k, _ := linkIdentity(s.home)
	srv := &trust.Server{Static: k, Authority: func() (*trust.Authority, error) { return s.a, nil }, NoOwners: true}
	return srv.ServeListener(ctx, ln, nil)
}

type policy struct{ s *Service }

func (p policy) Standing(context.Context, trust.Request) (trust.Decision, bool) {
	return trust.Decision{}, false
}

func (p policy) Askable(_ context.Context, r trust.Request) error {
	// Only runs are asked here: nothing on this host approves a sign or a
	// grant, and Askable is the only gate at ask time (the linked peer
	// reaches it over grant.ask). A test seeds signed items through
	// Options.TestAskable.
	if r.Kind != trust.KindRun && p.s.opts.TestAskable != nil && p.s.opts.TestAskable(r) {
		return nil
	}
	if r.Kind != trust.KindRun || r.Run == nil {
		return fmt.Errorf("%w: only runs of dun-acp's scripts are asked here", trust.ErrForbidden)
	}
	if _, ok := RunScriptBySHA(r.Run.ScriptSHA256); !ok {
		return fmt.Errorf("%w: not one of the scripts this dun-acp ships", trust.ErrForbidden)
	}
	if !strings.EqualFold(r.Run.Host, p.s.Setup.Host) || r.Run.RunAs != "root" || len(r.Run.Secrets) != 0 {
		return fmt.Errorf("%w: a root run on %s with no secrets", trust.ErrForbidden, p.s.Setup.Host)
	}
	return nil
}

func (p policy) NeedsFresh(context.Context, trust.Request) bool { return true }

type approver struct{}

func (approver) Notify(context.Context, trust.Request) error { return nil }

type noSecrets struct{}

func (noSecrets) Get(context.Context, string, trust.Requester, string) (map[string]string, time.Time, error) {
	return nil, time.Time{}, trust.ErrForbidden
}

// queue hands an approved run to root's drain: an empty file named by its
// id in the queue (root:USER 1730).
type queue struct{ dir string }

func (q queue) Submit(_ context.Context, r trust.Request) (string, error) {
	// trust exec --drain takes an entry named by a grant id only.
	if !trust.GrantIDRE.MatchString(r.ID) {
		return "", fmt.Errorf("run id %q: not a grant id the drain takes", r.ID)
	}
	if q.dir == "" {
		return r.ID, nil
	}
	f, err := os.OpenFile(filepath.Join(q.dir, r.ID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	return r.ID, f.Close()
}

type audit struct{ s *Service }

func (a audit) Record(_ context.Context, e trust.Event) error {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(a.s.home, AuditFile), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	_, err = f.Write(append(b, '\n'))
	return err
}

// Step is a privileged step the desk asks for: one shipped script and its
// arguments.
type Step struct {
	ID      string   // grant, revoke, restart, remove-service, remove-user, install-build
	Script  string   // its script
	Args    []string // the script's arguments
	Summary string   // what it does, in the person's words
}

// StepFor is the step id with arg (a folder for grant and revoke).
func (s *Service) StepFor(id, arg string) (Step, error) {
	st := s.Setup
	switch id {
	case "grant":
		if err := CheckFolderForm(arg, st.PersonHome); err != nil {
			return Step{}, err
		}
		return Step{id, "folder-grant.sh", []string{st.User, st.Person, arg, st.Unit}, "Let " + st.User + " work in " + arg + " (dun-acp restarts to see it)"}, nil
	case "revoke":
		if err := CheckFolderForm(arg, ""); err != nil {
			return Step{}, err
		}
		return Step{id, "folder-revoke.sh", []string{st.User, arg, st.Unit}, "Take " + arg + " back from " + st.User + " (dun-acp restarts)"}, nil
	case "restart":
		return Step{id, "service-restart.sh", []string{st.Unit}, "Restart dun-acp on " + st.Host}, nil
	case "remove-service":
		return Step{id, "service-remove.sh", []string{st.Unit}, "Stop dun-acp on " + st.Host + " and remove its service"}, nil
	case "remove-user":
		return Step{id, "user-remove.sh", []string{st.User, st.Unit}, "Remove the user " + st.User + " (its home is kept)"}, nil
	}
	return Step{}, fmt.Errorf("no step %q: grant, revoke, restart, remove-service, remove-user", id)
}

// BuildStep is installing a build the gateway downloaded and checked (its
// manifest's signature): version, the archive's sha256 from the signed
// manifest, and its path in the user's home.
func (s *Service) BuildStep(version, sha, archive string) Step {
	st := s.Setup
	return Step{"install-build", "build-install.sh", []string{st.User, st.Home, version, sha, archive}, "Install dun-acp " + version + " for " + st.User}
}

// RunView is a run as the desk shows it.
type RunView struct {
	ID     string      `json:"id"`
	State  trust.State `json:"state"`
	Script string      `json:"script"`
	SHA256 string      `json:"sha256"`
	// Host and RunAs are where it ran (the run's spec): the desk shows
	// each run with its script sha, host, run user and result.
	Host    string   `json:"host,omitempty"`
	RunAs   string   `json:"runAs,omitempty"`
	Args    []string `json:"args"`
	Summary string   `json:"summary"`
	// Fingerprint is trust's for the request (six base32 characters,
	// drawn at the filing): the desk shows it beside the run and sends
	// it back with the approve. Fresh is what an approval needs
	// (trust.View.Fresh: code+fingerprint, code, or "": pending only).
	Fingerprint string    `json:"fingerprint,omitempty"`
	Fresh       string    `json:"fresh,omitempty"`
	Created     time.Time `json:"created"`
	Decided     time.Time `json:"decided,omitzero"`
	Ended       time.Time `json:"ended,omitzero"`
	// Draft is what the device signs to approve it (pending only): the
	// key, the domain, the canonical grant (base64 in JSON) and its sha256.
	// It is the asking device's (its key names the grant), or with no
	// device named the first pinned one's.
	Draft *DraftView `json:"draft,omitempty"`
	// Result is what trust exec reported.
	Result *trust.LiftResult `json:"result,omitempty"`
}

// DraftView is a pending run's draft.
type DraftView struct {
	Device []byte `json:"device,omitempty"` // the device that signs it (base64 in JSON)
	Key    string `json:"key"`
	// Split: Key is the system's split key, signed by its ceremony at the
	// primary host (POST /_sys/keypart/draft/begin there), not by the
	// device alone.
	Split  bool   `json:"split,omitempty"`
	Domain string `json:"domain"`
	Canon  []byte `json:"canon"`
	SHA256 string `json:"sha256"`
}

// view is r as the desk shows it, with what an approval needs (Fresh):
// the Authority's Policy alone (FreshNeed), under ctx, with no host lookup.
func (s *Service) view(ctx context.Context, r trust.Request) RunView {
	v := view(r)
	v.Fresh = s.a.FreshNeed(ctx, r)
	return v
}

// view is r as the desk shows it, except Fresh (the Authority's).
func view(r trust.Request) RunView {
	v := RunView{ID: r.ID, State: r.State, Summary: r.Reason, Fingerprint: r.Fingerprint,
		Created: r.Created, Decided: r.Decided, Ended: r.Ended, Result: r.Result}
	if r.Run != nil {
		v.SHA256, v.Args, v.Host, v.RunAs = r.Run.ScriptSHA256, r.Run.Args, r.Run.Host, r.Run.RunAs
		if sc, ok := RunScriptBySHA(r.Run.ScriptSHA256); ok {
			v.Script = sc.Name
		}
	}
	return v
}

// Ask asks for step's run and drafts its grant for device (nil: the first
// pinned): the run, pending, with the bytes the device signs.
func (s *Service) Ask(ctx context.Context, st Step, device []byte) (RunView, error) {
	sc, ok := ByName(st.Script)
	if !ok || !sc.Run {
		return RunView{}, fmt.Errorf("no run script %s", st.Script)
	}
	r, err := s.a.RequestRun(ctx, s.me, trust.LiftAsk{Host: s.Setup.Host, RunAs: "root", Script: sc.Text, Args: st.Args, Secrets: []string{},
		Reason: st.Summary, Ctx: trust.Context{Name: "dun-acp on " + s.Setup.Host}})
	if err != nil {
		return RunView{}, err
	}
	return s.withDraft(ctx, r, device)
}

// ErrNotPinned: the device named is not one root runs here are pinned to.
var ErrNotPinned = errors.New("this device is not pinned for root runs on this host: link it again (trust-setup.sh --link-only) to pin the system's devices")

// SplitKey is the split key root runs here are signed with: the system's
// (Options.Split), once root pins it (trust.json's Split, read now: a
// re-link while the gateway runs counts at once). "" for none: each
// device signs with its own key.
func (s *Service) SplitKey() string {
	if s.opts.Split == nil {
		return ""
	}
	id, pub := s.opts.Split()
	if id == "" {
		return ""
	}
	if now, err := ReadSetup(s.home); err != nil || now == nil || !bytes.Equal(now.Split, pub) {
		return ""
	}
	return id
}

// ErrNoApprover: with a split key, the approving device is named.
var ErrNoApprover = errors.New("name the device that approved the run (its key)")

// approval is the Decision device approves with: it names the split key
// when root runs are pinned to one (any device of the system approves:
// the log's change says which), else device's own key, so the Draft and
// ApproveSigned agree (nil: the first pinned device). fingerprint is the
// request's as the person's client sent it ("" for a Draft, which checks
// none): never read from the request here, or trust's check of it would
// pass every approval.
func (s *Service) approval(device []byte, by, fingerprint string) ([]byte, trust.Decision, error) {
	if id := s.SplitKey(); id != "" {
		return device, trust.Decision{Verdict: trust.Approve, Fresh: true, Fingerprint: fingerprint, By: by, Key: id}, nil
	}
	if len(device) == 0 {
		device = s.Setup.Pinned()[0]
	}
	if !s.Setup.IsPinned(device) {
		return nil, trust.Decision{}, ErrNotPinned
	}
	return device, trust.Decision{Verdict: trust.Approve, Fresh: true, Fingerprint: fingerprint, By: by, Key: trust.KeyID(ed25519.PublicKey(device))}, nil
}

func (s *Service) withDraft(ctx context.Context, r trust.Request, device []byte) (RunView, error) {
	v := s.view(ctx, r)
	if r.State != trust.StatePending {
		return v, nil
	}
	dev, dec, err := s.approval(device, "", "")
	if err != nil {
		return v, err
	}
	d, err := s.a.Draft(ctx, r.ID, dec)
	if err != nil {
		return v, err
	}
	h := sha256.Sum256(d.Canon)
	v.Draft = &DraftView{Device: dev, Key: d.Key, Split: dec.Key == s.SplitKey() && dec.Key != "", Domain: d.Domain, Canon: d.Canon, SHA256: hex.EncodeToString(h[:])}
	return v, nil
}

// ErrNotApproved: the system has no approval of this run by the device.
var ErrNotApproved = errors.New("the system has no approval of this run: approve it with your passkey or the code first")

// ErrFingerprint: the fingerprint sent with an approval is missing or not
// the request's (trust.ErrFingerprint); the run stays pending.
var ErrFingerprint = errors.New("the code doesn't match this request")

// Approve takes device's signature over the run's draft (device nil: the
// first pinned), once the system has its approval by that device
// (Approved): trust checks the fingerprint the person's client sent
// (RunView.Fingerprint, as shown beside the run), then the signature by
// that pinned key and scope, and the run goes to root's drain.
func (s *Service) Approve(ctx context.Context, id string, canon, sig, device []byte, fingerprint, by string) error {
	dev, dec, err := s.approval(device, by, fingerprint)
	if err != nil {
		return err
	}
	if len(dev) == 0 {
		return ErrNoApprover
	}
	h := sha256.Sum256(canon)
	if s.Approved == nil || !s.Approved(id, hex.EncodeToString(h[:]), dev) {
		return ErrNotApproved
	}
	err = s.a.ApproveSigned(ctx, id, dec, canon, sig)
	if errors.Is(err, trust.ErrFingerprint) {
		return ErrFingerprint
	}
	return err
}

// ErrReasonSecret: a refusal's reason trust would not record, as it reads
// like a key or a token (trust.ErrReasonSecret; it goes to the requester
// word for word).
var ErrReasonSecret = errors.New("this looks like a key or token: rephrase or drop it")

// Deny refuses a pending run.
func (s *Service) Deny(ctx context.Context, id, reason, by string) error {
	err := s.a.Decide(ctx, id, trust.Decision{Verdict: trust.Deny, Reason: reason, By: by})
	if errors.Is(err, trust.ErrReasonSecret) {
		return ErrReasonSecret
	}
	return err
}

// Runs are the runs, newest first; a pending one carries its draft for
// device (nil: the first pinned).
func (s *Service) Runs(ctx context.Context, device []byte) ([]RunView, error) {
	rs, err := s.a.List(ctx, trust.Filter{Kind: trust.KindRun})
	if err != nil {
		return nil, err
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].Created.After(rs[j].Created) })
	out := make([]RunView, 0, len(rs))
	for _, r := range rs {
		v, err := s.withDraft(ctx, r, device)
		if err != nil {
			v = s.view(ctx, r)
		}
		out = append(out, v)
	}
	return out, nil
}

// Run is one run, a pending one with its draft for device.
func (s *Service) Run(ctx context.Context, id string, device []byte) (RunView, error) {
	r, err := s.a.Get(ctx, id)
	if err != nil {
		return RunView{}, err
	}
	return s.withDraft(ctx, r, device)
}

// SignedView is a signed item as the desk shows it: a product or release
// signature (KindSign), or a profile grant (KindGrant).
type SignedView struct {
	ID    string      `json:"id"`
	Kind  string      `json:"kind"` // sign, grant
	State trust.State `json:"state"`
	// The sign's (KindSign): the product, its version (a release when
	// set), the artifact's name and BLAKE2b-512 prehash (the artifact is
	// named by its hash, never sent), the signing key's id and the
	// signature (base64 in JSON, once approved).
	Product   string `json:"product,omitempty"`
	Version   string `json:"version,omitempty"`
	File      string `json:"file,omitempty"`
	Prehash   string `json:"prehash,omitempty"`
	KeyID     string `json:"keyId,omitempty"`
	Signature []byte `json:"signature,omitempty"`
	// The grant's (KindGrant): what was asked and what was approved, and
	// how long it lasts.
	Diff    []trust.Change `json:"diff,omitempty"`
	Granted []trust.Change `json:"granted,omitempty"`
	Expiry  time.Duration  `json:"expiry,omitempty"`
	Created time.Time      `json:"created"`
	Decided time.Time      `json:"decided,omitzero"`
}

// Signed lists the host's signed items — product and release signatures
// and profile grants (KindSign, KindGrant), newest first — for the desk.
func (s *Service) Signed(ctx context.Context) ([]SignedView, error) {
	var out []SignedView
	for _, k := range []trust.Kind{trust.KindSign, trust.KindGrant} {
		rs, err := s.a.List(ctx, trust.Filter{Kind: k})
		if err != nil {
			return nil, err
		}
		for _, r := range rs {
			out = append(out, signedView(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}

func signedView(r trust.Request) SignedView {
	v := SignedView{ID: r.ID, Kind: string(r.Kind), State: r.State, Created: r.Created, Decided: r.Decided}
	switch {
	case r.Sign != nil:
		v.Product, v.Version, v.File, v.Prehash = r.Sign.Product, r.Sign.Version, r.Sign.File, r.Sign.Prehash
		v.KeyID, v.Signature = r.Sign.KeyID, r.Sign.Signature
	case r.Kind == trust.KindGrant:
		v.Diff, v.Granted, v.Expiry = r.Diff, r.Granted, r.Expiry
	}
	return v
}
