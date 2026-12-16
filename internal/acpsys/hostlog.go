package acpsys

// The membership log on a host (docs/relay.md "The log on hosts"): the
// host's copy of its system's log (log.go) on disk, the system as it folds
// to, the changes devices propose and the approvals the host checks (a
// TOTP code or a passkey assertion), the acknowledgements and checkpoints
// it signs, what it gossips with the other hosts and devices, and the lock
// (a device's tunnel does nothing but unlock until a passkey or TOTP
// unlocks it, when the system says so).
//
// A host whose system began as a linear list (list.go) moves to the log
// with CheckpointFromList: the list's verified entries become the log's
// first checkpoint. While the log holds nothing more (no change made as a
// log entry), the list's calls (/_sys/change, /_sys/sync, pairing with a
// list) still work, and each remakes the checkpoint from the longer list;
// once a log entry exists they are refused (ErrLogMoved).

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/dun/internal/webauthn"
)

// LogFile is the log's file in the gateway's home, beside SystemFile.
const LogFile = "system-log.json"

// Settings with a meaning to hosts.
const (
	// SettingLockEnforce, set to anything but "" or "0": the host serves a
	// device's tunnel nothing but the unlock calls until it unlocks.
	SettingLockEnforce = "lock.enforce"
	// PasskeyPrefix + HostID(device key) is a device's passkey: its value
	// is the credential's JSON (webauthn.Credential).
	PasskeyPrefix = "passkey."
)

// PasskeySubject is the setting that holds device's passkey.
func PasskeySubject(device []byte) string { return PasskeyPrefix + HostID(device) }

// Defaults of the host's knobs (Host fields of the same names).
const (
	DefaultUnlockTTL       = 12 * time.Hour
	DefaultCheckpointEvery = 64
	proposalTTL            = 5 * time.Minute
	challengeTTL           = 2 * time.Minute
	maxProposals           = 64
	maxChallenges          = 64
	maxTries               = 5                // wrong approvals of one proposal
	failWindow             = 10 * time.Minute // TOTP and passkey failures, per host
	maxFails               = 10
	seenSaveEvery          = time.Minute
)

// Errors of the log on a host.
var (
	ErrLogMoved      = errors.New("this system's hosts keep the membership log now: the app must use /_sys/propose and /_sys/approve (update it)")
	ErrNoProposal    = errors.New("no such change waits for approval here (it expired, or another device proposed it): propose it again")
	ErrWouldNotApply = errors.New("the change would not take effect")
	ErrBehind        = errors.New("the change follows entries this host does not have yet: send them first (/_sys/gossip)")
	ErrNoPasskey     = errors.New("this device has no passkey in the system: approve with the authenticator code")
	ErrTooMany       = errors.New("too many wrong codes or passkeys at this host; wait a few minutes")
	ErrNotDevice     = errors.New("a change is signed by the device that sends it")
	ErrNoChallenge   = errors.New("not a challenge this host gave this device (or it expired): ask for another")
	ErrTicket        = errors.New("the unlock ticket is not valid here: unlock with a passkey or the authenticator code")
)

// logFile is system-log.json.
type logFile struct {
	Checkpoint *Checkpoint `json:"checkpoint,omitempty"`
	Entries    []Change    `json:"entries,omitempty"`
	// FromList is the length of the list the checkpoint was made from (0:
	// the log did not come from a list).
	FromList int `json:"from_list,omitempty"`
	// Seen is when this host last heard from each member (HostID), or a
	// host it gossiped with did: unix ms.
	Seen map[string]int64 `json:"seen,omitempty"`
	// Counts are the passkeys' signature counters, by HostID of the device.
	Counts map[string]uint32 `json:"passkey_counts,omitempty"`
	// Locked is when each device (HostID) last locked: tickets issued
	// before it are refused here.
	Locked map[string]int64 `json:"locked,omitempty"`
}

// LogCopy is a log as it travels (a pairing, gossip to a new host) and is
// kept: its checkpoint and the entries after it, waiting ones included.
type LogCopy struct {
	Checkpoint *Checkpoint `json:"checkpoint,omitempty"`
	Entries    []Change    `json:"entries,omitempty"`
}

// Copy is the log as a LogCopy.
func (l *Log) Copy() LogCopy {
	waiting, _ := l.Pending()
	return LogCopy{Checkpoint: l.Checkpoint(), Entries: append(l.Entries(), waiting...)}
}

// Open makes a Log of the copy.
func (c LogCopy) Open() (*Log, error) { return buildLog(c.Checkpoint, c.Entries) }

func buildLog(cp *Checkpoint, entries []Change) (*Log, error) {
	if cp != nil {
		l, err := OpenLog(cp)
		if err != nil {
			return nil, err
		}
		_ = l.Add(entries...) // each was checked when it came; a bad one is dropped
		return l, nil
	}
	for _, c := range entries {
		if c.Op == OpCreate {
			l, err := NewLog(c)
			if err != nil {
				return nil, err
			}
			_ = l.Add(entries...)
			return l, nil
		}
	}
	return nil, errors.New("a log with neither a checkpoint nor its create")
}

type proposal struct {
	c         *Change
	dh        []byte
	challenge []byte
	until     time.Time
	tries     int
}

type challenge struct {
	device  []byte
	purpose string
	until   time.Time
}

// Challenge purposes.
const (
	PurposeUnlock   = "unlock"
	PurposeRegister = "register"
)

func (h *Host) lpath() string { return filepath.Join(filepath.Dir(h.path), LogFile) }

func parseLogFile(p string, b []byte) (logFile, *Log, error) {
	var lf logFile
	if err := json.Unmarshal(b, &lf); err != nil {
		return lf, nil, fmt.Errorf("%s: %w", p, err)
	}
	if lf.Checkpoint == nil && len(lf.Entries) == 0 {
		return lf, nil, nil
	}
	l, err := buildLog(lf.Checkpoint, lf.Entries)
	if err != nil {
		return lf, nil, fmt.Errorf("%s: %w", p, err)
	}
	return lf, l, nil
}

// readLogLocked reads system-log.json (none is no log).
func (h *Host) readLogLocked() error {
	p := h.lpath()
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		h.lg, h.lf = nil, logFile{}
		h.lstamp = fileStamp{}
		return nil
	}
	if err != nil {
		return err
	}
	lf, l, err := parseLogFile(p, b)
	if err != nil {
		return err
	}
	h.lg, h.lf = l, lf
	h.lstamp = stampOf(p)
	return nil
}

func (h *Host) saveLogLocked() error {
	if h.lg != nil {
		c := h.lg.Copy()
		h.lf.Checkpoint, h.lf.Entries = c.Checkpoint, c.Entries
	} else {
		h.lf.Checkpoint, h.lf.Entries = nil, nil
	}
	b, err := json.MarshalIndent(h.lf, "", " ")
	if err != nil {
		return err
	}
	if err := writeFile(h.lpath(), b); err != nil {
		return err
	}
	h.lstamp = stampOf(h.lpath())
	h.seenSaved = h.now()
	return nil
}

func (h *Host) refoldLocked() {
	if h.lg == nil {
		h.ls = nil
		return
	}
	h.ls = h.lg.State()
}

// legacyOKLocked: the list's calls still work while the log is nothing
// but a checkpoint made from a list.
func (h *Host) legacyOKLocked() bool {
	if h.lg == nil {
		return true
	}
	if len(h.lg.entries) > 0 || len(h.lg.pending) > 0 {
		return false
	}
	cp := h.lg.cp
	if cp == nil || len(cp.Prev) != 0 {
		return false
	}
	for _, a := range cp.Archive {
		switch a.Op {
		case OpCreate, OpAdd, OpRemove:
		default:
			return false
		}
	}
	return true
}

// migrateLocked makes the log from the list, or makes it again from a
// longer list, while legacyOKLocked. A host the list does not have (it was
// removed) drops a log made from a list.
func (h *Host) migrateLocked() error {
	if len(h.f.Entries) == 0 || !h.legacyOKLocked() {
		return nil
	}
	n := len(h.f.Entries)
	if h.lg != nil && h.lg.cp != nil && h.lg.cp.Seq >= uint64(n) {
		return nil // as long a list's already, or longer (another host's)
	}
	cp, err := CheckpointFromList(h.f.Entries, h.Keys.Sign, h.now().UnixMilli())
	if err != nil {
		if h.lg != nil {
			h.lg = nil
			h.ls = nil
			h.lf.FromList = 0
			return h.saveLogLocked()
		}
		return nil
	}
	l, err := OpenLog(cp)
	if err != nil {
		return err
	}
	h.lg = l
	h.lf.FromList = n
	h.refoldLocked()
	return h.saveLogLocked()
}

// logChangedLocked is what follows a change to the log: the fold, an
// acknowledgement when this host owes one, a checkpoint when one is due,
// the file, and the subscribers.
func (h *Host) logChangedLocked() error {
	h.refoldLocked()
	if h.ackIfOwedLocked() {
		h.refoldLocked()
	}
	if h.checkpointIfDueLocked() {
		h.refoldLocked()
	}
	if err := h.saveLogLocked(); err != nil {
		return err
	}
	h.notifyLocked(h.viewLocked())
	h.notifyLogLocked()
	return nil
}

// OnLogChange calls f (on its own goroutine) after every change to the
// log: entries, approvals or a checkpoint taken in. The host's link
// gossips then.
func (h *Host) OnLogChange(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lsubs = append(h.lsubs, f)
}

func (h *Host) notifyLogLocked() {
	subs := append([]func(){}, h.lsubs...)
	go func() {
		for _, f := range subs {
			f()
		}
	}()
}

// hostHas reports whether key (a host) acknowledged or approved an entry
// that follows entry i (or is i).
func (f *folder) hostHas(i int, key []byte) bool {
	for j, c := range f.es {
		if !f.live(j) || !f.anc[j].has(i) {
			continue
		}
		if c.Op == OpAck && bytes.Equal(c.By, key) {
			return true
		}
		for _, a := range f.approvers[j] {
			if bytes.Equal(a, key) {
				return true
			}
		}
	}
	return false
}

// ackIfOwedLocked signs an acknowledgement of the log's heads when an
// entry here is followed by nothing of this host's: one per batch, never
// one for acknowledgements alone (so two hosts' acks do not answer each
// other for ever).
func (h *Host) ackIfOwedLocked() bool {
	if h.lg == nil || !h.memberLocked() {
		return false
	}
	f := h.lg.fold("", nil)
	self := h.Keys.SignPub()
	owed := false
	for i, c := range f.es {
		if c.Op != OpAck && !f.hostHas(i, self) {
			owed = true
			break
		}
	}
	if !owed {
		return false
	}
	c := h.lg.Prepare(Change{Op: OpAck, At: h.now().UnixMilli()})
	c.Sign(h.Keys.Sign)
	return h.lg.Add(c) == nil
}

// settledHeads are the newest entries that, with all they follow, every
// host has acknowledged: what a checkpoint may cover.
func settledHeads(f *folder) [][]byte {
	n := len(f.es)
	ok := make([]bool, n)
	for i, c := range f.es {
		ok[i] = c.Op == OpAck || len(f.acked(i)) == 0
		if !ok[i] {
			continue
		}
		for _, p := range c.Parents {
			if j, in := f.idx[string(p)]; in && !ok[j] {
				ok[i] = false
				break
			}
		}
	}
	followed := make([]bool, n)
	for i, c := range f.es {
		if !ok[i] {
			continue
		}
		for _, p := range c.Parents {
			if j, in := f.idx[string(p)]; in {
				followed[j] = true
			}
		}
	}
	var heads [][]byte
	for i := range f.es {
		if ok[i] && !followed[i] {
			heads = append(heads, f.hash[i])
		}
	}
	return heads
}

// checkpointIfDueLocked compacts the log when it holds CheckpointEvery
// entries or more that every host has: only the host with the lowest id
// does, so hosts do not race to sign the same one.
func (h *Host) checkpointIfDueLocked() bool {
	every := h.CheckpointEvery
	if every <= 0 {
		every = DefaultCheckpointEvery
	}
	if h.lg == nil || h.ls == nil || len(h.lg.entries) < every || !h.memberLocked() {
		return false
	}
	self := HostID(h.Keys.SignPub())
	for _, m := range h.ls.Of(KindHost) {
		if HostID(m.Key) < self {
			return false
		}
	}
	heads := settledHeads(h.lg.fold("", nil))
	if len(heads) == 0 {
		return false
	}
	_, err := h.lg.MakeCheckpoint(heads, h.Keys.Sign, h.now().UnixMilli())
	return err == nil
}

// Label is the system's origin label (sysorigin.Label), "" in no system.
func (h *Host) Label() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.labelLocked()
}

func (h *Host) labelLocked() string {
	if v := h.viewLocked(); v != nil && h.memberLocked() {
		return sysorigin.Label(v.ID)
	}
	return ""
}

func (h *Host) originCheckLocked() webauthn.OriginCheck {
	label := h.labelLocked()
	if h.WebOrigin != nil {
		wo := h.WebOrigin
		return func(o string) (string, error) { return wo(o, label) }
	}
	return func(o string) (string, error) { return sysorigin.WebOrigin(o, label, nil) }
}

// deviceLocked is the device whose tunnel key is dh.
func (h *Host) deviceLocked(dh []byte) (Member, error) {
	if !h.memberLocked() || h.ls == nil {
		return Member{}, ErrNotJoined
	}
	m, ok := h.ls.FindDH(dh)
	if !ok || m.Kind != KindDevice {
		return Member{}, ErrNotDevice
	}
	return m, nil
}

func (h *Host) gcLocked() {
	now := h.now()
	for k, p := range h.props {
		if now.After(p.until) {
			delete(h.props, k)
		}
	}
	for k, c := range h.chals {
		if now.After(c.until) {
			delete(h.chals, k)
		}
	}
	keep := h.fails[:0]
	for _, t := range h.fails {
		if now.Sub(t) < failWindow {
			keep = append(keep, t)
		}
	}
	h.fails = keep
}

func (h *Host) failLocked() { h.fails = append(h.fails, h.now()) }

func (h *Host) passkeyLocked(device []byte) *webauthn.Credential {
	if h.ls == nil {
		return nil
	}
	v, ok := h.ls.Settings[PasskeySubject(device)]
	if !ok {
		return nil
	}
	c, err := webauthn.ParseCredential(v)
	if err != nil {
		return nil
	}
	return c
}

// checkSubjectLocked refuses a change hosts give a meaning to that says
// something they would not act on: a passkey that is not the signer's own,
// or not for this system's origin.
func (h *Host) checkSubjectLocked(c *Change) error {
	if IsTrust(c) && c.Subject != TrustSubject(h.Keys.SignPub()) {
		// Only this host's helper takes it, and only with this host's
		// approval: propose it at the host it is for.
		return ErrTrustSubject
	}
	if c.Op != OpSet || !strings.HasPrefix(c.Subject, PasskeyPrefix) {
		return nil
	}
	if c.Subject != PasskeySubject(c.By) {
		return errors.New("a device sets only its own passkey")
	}
	if len(c.Value) == 0 {
		return nil // removing it
	}
	cred, err := webauthn.ParseCredential(c.Value)
	if err != nil {
		return err
	}
	if l, _, ok := sysorigin.Split(cred.RP); !ok || l != h.labelLocked() {
		return errors.New("the passkey is not for this system's origin")
	}
	return nil
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// Proposal is a change waiting for its approval at this host.
type Proposal struct {
	Hash    []byte `json:"hash"`
	Summary string `json:"summary"`
	// Fate is what the change would do once approved: applied, or (for a
	// change the log has already) what it did.
	Fate Fate `json:"fate"`
	// Needs are the approvals this device can give: "totp", and
	// "passkey" when it has one. Empty when the log has it already.
	Needs []string `json:"needs"`
	// Challenge is the WebAuthn challenge a passkey approval signs;
	// Credential the passkey's id (allowCredentials).
	Challenge  []byte `json:"challenge,omitempty"`
	Credential []byte `json:"credential,omitempty"`
	Expires    int64  `json:"expires,omitempty"` // unix ms
}

// Propose takes a change a device signed (deviceDH is its tunnel's key)
// and keeps it for its approval: it must be signed by that device, follow
// what this host has, and take effect if approved (Log.Preview).
func (h *Host) Propose(c Change, deviceDH []byte) (*Proposal, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	dev, err := h.deviceLocked(deviceDH)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(c.System, h.lg.system) {
		return nil, ErrOtherSystem
	}
	if !bytes.Equal(dev.Key, c.By) {
		return nil, ErrNotDevice
	}
	if c.Op == OpCreate || c.Op == OpAck {
		return nil, fmt.Errorf("a device does not propose %s", c.Op)
	}
	c.Approvals = nil
	if err := c.verify(); err != nil {
		return nil, err
	}
	if err := h.checkSubjectLocked(&c); err != nil {
		return nil, err
	}
	hash := c.Hash()
	if _, ok := h.lg.entries[string(hash)]; ok || h.lg.covered[string(hash)] {
		fate := h.lg.Fold().Fates[string(hash)]
		if h.lg.covered[string(hash)] {
			fate = Fate{Status: Applied}
		}
		return &Proposal{Hash: hash, Summary: c.Summary(), Fate: fate, Needs: []string{}}, nil
	}
	fate, _, err := h.lg.Preview(c)
	if err != nil {
		return nil, err
	}
	if fate.Status == Pending {
		return nil, ErrBehind
	}
	if fate.Status != Applied {
		return nil, fmt.Errorf("%w: %s", ErrWouldNotApply, fate.Reason)
	}
	h.gcLocked()
	if len(h.props) >= maxProposals {
		return nil, errors.New("too many changes wait for approval here")
	}
	chal := randomBytes(32)
	if IsTrust(&c) {
		// The helper checks the passkey itself: the challenge is bound to
		// the change (trust.go).
		chal = TrustChallenge(hash)
	}
	p := &proposal{c: c.clone(), dh: append([]byte(nil), deviceDH...), challenge: chal, until: h.now().Add(proposalTTL)}
	h.props[string(hash)] = p
	out := &Proposal{Hash: hash, Summary: c.Summary(), Fate: fate, Needs: []string{ApproveTOTP}, Challenge: p.challenge, Expires: p.until.UnixMilli()}
	if cred := h.passkeyLocked(dev.Key); cred != nil {
		out.Needs = append(out.Needs, ApprovePasskey)
		out.Credential = cred.ID
	}
	return out, nil
}

// ApproveRequest approves a proposed change: a TOTP code, or a passkey
// assertion over the proposal's challenge.
type ApproveRequest struct {
	Hash    []byte              `json:"hash"`
	TOTP    string              `json:"totp,omitempty"`
	Passkey *webauthn.Assertion `json:"passkey,omitempty"`
}

// Approved is a change this host approved and took into its log.
type Approved struct {
	Hash    []byte `json:"hash"`
	Summary string `json:"summary"`
	Method  string `json:"method"`
	Fate    Fate   `json:"fate"`
	// TOTPSecret is given back when the change adds a host and took
	// effect, for the device to hand to the new host inside the pairing
	// channel (as the list's Apply did): the device keeps no copy.
	TOTPSecret []byte `json:"totp_secret,omitempty"`
}

// totpProof is what a TOTP approval keeps: the step used, so every host
// that learns of it refuses that code (the replay window is the system's,
// not one host's).
type totpProof struct {
	Step uint64 `json:"step"`
}

// verifyLocked checks an approval by device (its Ed25519 key): the
// passkey's assertion over chal, or a TOTP code. It returns the method and
// the proof the log keeps.
func (h *Host) verifyLocked(device []byte, code string, a *webauthn.Assertion, chal []byte) (string, []byte, error) {
	h.gcLocked()
	if len(h.fails) >= maxFails {
		return "", nil, ErrTooMany
	}
	switch {
	case a != nil:
		cred := h.passkeyLocked(device)
		if cred == nil {
			return "", nil, ErrNoPasskey
		}
		if h.lf.Counts == nil {
			h.lf.Counts = map[string]uint32{}
		}
		id := HostID(device)
		n, err := webauthn.VerifyAssertion(cred, *a, chal, h.originCheckLocked(), h.lf.Counts[id])
		if err != nil {
			h.failLocked()
			return "", nil, err
		}
		h.lf.Counts[id] = n
		proof, _ := json.Marshal(a)
		return ApprovePasskey, proof, nil
	case code != "":
		if len(h.f.TOTPSecret) == 0 {
			return "", nil, errors.New("this host has no TOTP secret")
		}
		step, err := CheckTOTP(h.f.TOTPSecret, code, h.now(), h.f.TOTPLast)
		if err != nil {
			h.failLocked()
			return "", nil, err
		}
		h.f.TOTPLast = step
		if err := h.saveLocked(); err != nil {
			return "", nil, err
		}
		proof, _ := json.Marshal(totpProof{Step: step})
		return ApproveTOTP, proof, nil
	}
	return "", nil, errors.New("an approval is an authenticator code or a passkey assertion")
}

// Approve checks the approval of a change the same device proposed here,
// signs this host's approval onto it and takes it into the log; the
// host's link then gossips it to the system's other hosts.
func (h *Host) Approve(req ApproveRequest, deviceDH []byte) (*Approved, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, err := h.deviceLocked(deviceDH); err != nil {
		return nil, err
	}
	h.gcLocked()
	p := h.props[string(req.Hash)]
	if p == nil || !bytes.Equal(p.dh, deviceDH) {
		return nil, ErrNoProposal
	}
	method, proof, err := h.verifyLocked(p.c.By, req.TOTP, req.Passkey, p.challenge)
	if err != nil {
		if p.tries++; p.tries >= maxTries {
			delete(h.props, string(req.Hash))
		}
		return nil, err
	}
	delete(h.props, string(req.Hash))
	c := p.c.clone()
	if method == ApproveTOTP && IsTrust(c) {
		// The helper does not see the code: the proof binds the step to
		// the change with the system's secret (trust.go).
		var tp totpProof
		_ = json.Unmarshal(proof, &tp)
		proof, _ = json.Marshal(trustProof{Step: tp.Step, MAC: TrustMAC(h.f.TOTPSecret, req.Hash, tp.Step)})
	}
	c.Approve(h.Keys.Sign, method, proof)
	if err := h.lg.Add(*c); err != nil {
		return nil, err
	}
	if err := h.logChangedLocked(); err != nil {
		return nil, err
	}
	out := &Approved{Hash: req.Hash, Summary: c.Summary(), Method: method, Fate: h.lg.Fold().Fates[string(req.Hash)]}
	if c.Op == OpAdd && c.Kind == KindHost && out.Fate.Status == Applied {
		out.TOTPSecret = append([]byte(nil), h.f.TOTPSecret...)
	}
	return out, nil
}

// DraftRequest is a change a device wants made, before it signs it.
type DraftRequest struct {
	Op      string `json:"op"`
	Kind    string `json:"kind,omitempty"`
	Key     []byte `json:"key,omitempty"`
	DH      []byte `json:"dh,omitempty"`
	Name    string `json:"name,omitempty"`
	Subject string `json:"subject,omitempty"`
	Value   []byte `json:"value,omitempty"`
}

// Draft is a change ready for its device to sign: SignedBytes is what
// Change.Sign signs (the device checks they say what it asked first).
type Draft struct {
	Change      Change `json:"change"`
	SignedBytes []byte `json:"signed_bytes"`
	Summary     string `json:"summary"`
}

// Draft fills in a change for the device whose tunnel key is deviceDH:
// the system, what it follows (this host's heads), the clock, the signer,
// and for a member it names, its kind (and, for a removal, its name).
func (h *Host) Draft(deviceDH []byte, d DraftRequest) (*Draft, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	dev, err := h.deviceLocked(deviceDH)
	if err != nil {
		return nil, err
	}
	if d.Op == OpCreate || d.Op == OpAck {
		return nil, fmt.Errorf("a device does not propose %s", d.Op)
	}
	c := h.lg.Prepare(Change{Op: d.Op, Kind: d.Kind, Key: d.Key, DH: d.DH, Name: d.Name, Subject: d.Subject, Value: d.Value, At: h.now().UnixMilli()})
	c.By = append([]byte(nil), dev.Key...)
	if len(c.Key) > 0 && (c.Op == OpRemove || c.Op == OpRename) {
		if m, ok := h.ls.Find(c.Key); ok {
			if c.Kind == "" {
				c.Kind = m.Kind
			}
			if c.Op == OpRemove && c.Name == "" {
				c.Name = m.Name
			}
		}
	}
	probe := c
	probe.Sig = make([]byte, ed25519.SignatureSize)
	if err := probe.wellFormed(); err != nil {
		return nil, err
	}
	if err := h.checkSubjectLocked(&c); err != nil {
		return nil, err
	}
	return &Draft{Change: c, SignedBytes: c.SignedBytes(), Summary: c.Summary()}, nil
}

// Challenge gives the device whose tunnel key is deviceDH a WebAuthn
// challenge for purpose (PurposeUnlock, PurposeRegister): single use, for
// a few minutes.
func (h *Host) Challenge(deviceDH []byte, purpose string) ([]byte, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	dev, err := h.deviceLocked(deviceDH)
	if err != nil {
		return nil, err
	}
	if purpose != PurposeUnlock && purpose != PurposeRegister {
		return nil, fmt.Errorf("a challenge is for %q or %q", PurposeUnlock, PurposeRegister)
	}
	h.gcLocked()
	if len(h.chals) >= maxChallenges {
		return nil, errors.New("too many challenges are open here")
	}
	b := randomBytes(32)
	h.chals[string(b)] = &challenge{device: dev.Key, purpose: purpose, until: h.now().Add(challengeTTL)}
	return b, nil
}

// takeChallengeLocked finds and spends the challenge clientDataJSON names.
func (h *Host) takeChallengeLocked(cdj, device []byte, purpose string) ([]byte, error) {
	h.gcLocked()
	var cd webauthn.ClientData
	if err := json.Unmarshal(cdj, &cd); err != nil {
		return nil, ErrNoChallenge
	}
	b, err := base64.RawURLEncoding.DecodeString(cd.Challenge)
	if err != nil {
		return nil, ErrNoChallenge
	}
	c := h.chals[string(b)]
	if c == nil || c.purpose != purpose || !bytes.Equal(c.device, device) {
		return nil, ErrNoChallenge
	}
	delete(h.chals, string(b))
	return b, nil
}

// PasskeyDraft is a verified registration: the setting a device signs (as
// a set change, approved with the authenticator code) to make it its
// passkey.
type PasskeyDraft struct {
	Subject string `json:"subject"`
	Value   []byte `json:"value"`
}

// RegisterPasskey checks a new passkey's registration (over a challenge
// for PurposeRegister) and gives back the setting that makes it the
// device's: the device signs it as a set change, which needs its approval.
func (h *Host) RegisterPasskey(deviceDH []byte, r webauthn.Registration) (*PasskeyDraft, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	dev, err := h.deviceLocked(deviceDH)
	if err != nil {
		return nil, err
	}
	chal, err := h.takeChallengeLocked(r.ClientDataJSON, dev.Key, PurposeRegister)
	if err != nil {
		return nil, err
	}
	cred, err := webauthn.VerifyRegistration(r, chal, h.originCheckLocked())
	if err != nil {
		return nil, err
	}
	return &PasskeyDraft{Subject: PasskeySubject(dev.Key), Value: cred.Encode()}, nil
}

// Ticket is a host's word that a device unlocked: any host of the system
// accepts it until it expires, unless the device locked since.
type Ticket struct {
	System  []byte `json:"system"`
	Device  []byte `json:"device"` // the device's Ed25519 key
	Issued  int64  `json:"issued"` // unix ms
	Expires int64  `json:"expires"`
	Host    []byte `json:"host"`
	Sig     []byte `json:"sig"`
}

const ticketLabel = "dun-unlock-ticket-v1\n"

func (t *Ticket) signedBytes() []byte {
	var e enc
	e.b.WriteString(ticketLabel)
	e.bytes(t.System)
	e.bytes(t.Device)
	e.u64(uint64(t.Issued))
	e.u64(uint64(t.Expires))
	e.bytes(t.Host)
	return e.b.Bytes()
}

// UnlockRequest unlocks a device here: a TOTP code, a passkey assertion
// (over a PurposeUnlock challenge), or a ticket another host gave.
type UnlockRequest struct {
	TOTP    string              `json:"totp,omitempty"`
	Passkey *webauthn.Assertion `json:"passkey,omitempty"`
	Ticket  *Ticket             `json:"ticket,omitempty"`
}

// Unlocked is what a host releases to a device that unlocked: the ticket
// (for the system's other hosts), and the wrap: the key the desk keeps
// this system's secrets under on the device (docs/relay.md "Locked until
// unlocked"), the same from every host of the system.
type Unlocked struct {
	Ticket  Ticket `json:"ticket"`
	Wrap    []byte `json:"wrap"`
	Method  string `json:"method"`
	Expires int64  `json:"expires"`
}

// wrapLocked is the device's wrap key: HKDF-SHA256 of the system's TOTP
// secret (the one secret every host of the system holds), salted with the
// system's id, for this device's key.
func (h *Host) wrapLocked(device []byte) ([]byte, error) {
	if len(h.f.TOTPSecret) == 0 {
		return nil, errors.New("this host has no TOTP secret")
	}
	return hkdf.Key(sha256.New, h.f.TOTPSecret, h.ls.ID, "dun-unlock-wrap-v1\n"+string(device), 32)
}

func (h *Host) unlockTTL() time.Duration {
	if h.UnlockTTL > 0 {
		return h.UnlockTTL
	}
	return DefaultUnlockTTL
}

// Unlock unlocks the device whose tunnel key is deviceDH at this host,
// and releases its ticket and wrap.
func (h *Host) Unlock(deviceDH []byte, req UnlockRequest) (*Unlocked, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	dev, err := h.deviceLocked(deviceDH)
	if err != nil {
		return nil, err
	}
	id := HostID(dev.Key)
	now := h.now().UnixMilli()
	var t Ticket
	method := ""
	switch {
	case req.Ticket != nil:
		t = *req.Ticket
		m, ok := h.ls.Find(t.Host)
		if !ok || m.Kind != KindHost || !bytes.Equal(t.System, h.ls.ID) || !bytes.Equal(t.Device, dev.Key) ||
			now >= t.Expires || t.Issued <= h.lf.Locked[id] || t.Expires-t.Issued > h.unlockTTL().Milliseconds() ||
			len(t.Sig) != ed25519.SignatureSize || !ed25519.Verify(ed25519.PublicKey(t.Host), t.signedBytes(), t.Sig) {
			return nil, ErrTicket
		}
		method = "ticket"
	default:
		var chal []byte
		if req.Passkey != nil {
			if chal, err = h.takeChallengeLocked(req.Passkey.ClientDataJSON, dev.Key, PurposeUnlock); err != nil {
				return nil, err
			}
		}
		if method, _, err = h.verifyLocked(dev.Key, req.TOTP, req.Passkey, chal); err != nil {
			return nil, err
		}
		issued := max(now, h.lf.Locked[id]+1)
		t = Ticket{System: h.ls.ID, Device: dev.Key, Issued: issued, Expires: issued + h.unlockTTL().Milliseconds(), Host: h.Keys.SignPub()}
		t.Sig = ed25519.Sign(h.Keys.Sign, t.signedBytes())
		if method == ApprovePasskey {
			if err := h.saveLogLocked(); err != nil { // the passkey's counter
				return nil, err
			}
		}
	}
	wrap, err := h.wrapLocked(dev.Key)
	if err != nil {
		return nil, err
	}
	h.unlocked[string(dev.Key)] = t.Expires
	return &Unlocked{Ticket: t, Wrap: wrap, Method: method, Expires: t.Expires}, nil
}

// Lock locks the device whose tunnel key is deviceDH here: what it
// unlocked ends, and its tickets from before now are refused.
func (h *Host) Lock(deviceDH []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	dev, err := h.deviceLocked(deviceDH)
	if err != nil {
		return err
	}
	delete(h.unlocked, string(dev.Key))
	if h.lf.Locked == nil {
		h.lf.Locked = map[string]int64{}
	}
	h.lf.Locked[HostID(dev.Key)] = h.now().UnixMilli()
	return h.saveLogLocked()
}

// LockEnforced reports whether the system asks its hosts to serve a
// locked device nothing but the unlock (SettingLockEnforce).
func (h *Host) LockEnforced() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lockEnforcedLocked()
}

func (h *Host) lockEnforcedLocked() bool {
	if h.ls == nil {
		return false
	}
	v := string(h.ls.Settings[SettingLockEnforce])
	return v != "" && v != "0"
}

// Unlocked reports whether the device whose tunnel key is deviceDH is
// unlocked here now.
func (h *Host) Unlocked(deviceDH []byte) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.unlockedLocked(deviceDH)
}

func (h *Host) unlockedLocked(deviceDH []byte) bool {
	if h.ls == nil {
		return false
	}
	m, ok := h.ls.FindDH(deviceDH)
	if !ok {
		return false
	}
	until, ok := h.unlocked[string(m.Key)]
	return ok && h.now().UnixMilli() < until
}

// Saw records that the member whose tunnel key is dh was heard from now.
func (h *Host) Saw(dh []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ls == nil {
		return
	}
	m, ok := h.ls.FindDH(dh)
	if !ok {
		return
	}
	if h.lf.Seen == nil {
		h.lf.Seen = map[string]int64{}
	}
	h.lf.Seen[HostID(m.Key)] = h.now().UnixMilli()
	if h.now().Sub(h.seenSaved) > seenSaveEvery {
		_ = h.saveLogLocked()
	}
}

// Gossip is what hosts (and devices carrying entries) send each other:
// the sender's heads and checkpoint sequence, the entries the receiver
// lacks (when the sender knows the receiver's heads), a newer checkpoint,
// and when each member was last seen.
type Gossip struct {
	System     []byte           `json:"system"`
	Heads      [][]byte         `json:"heads"`
	Seq        uint64           `json:"seq"`
	Checkpoint *Checkpoint      `json:"checkpoint,omitempty"`
	Entries    []Change         `json:"entries,omitempty"`
	Seen       map[string]int64 `json:"seen,omitempty"`
}

func (h *Host) digestLocked() string {
	if h.lg == nil {
		return ""
	}
	n := 0
	for _, c := range h.lg.entries {
		n += 1 + len(c.Approvals)
	}
	var seq uint64
	if h.lg.cp != nil {
		seq = h.lg.cp.Seq
	}
	return fmt.Sprintf("%d/%d/%d", seq, n, len(h.lg.pending))
}

// GossipIn takes what another host or a device sent: a newer checkpoint
// that descends from this host's, the entries, their TOTP steps (each
// refused here from now on), when members were seen. changed says the log
// took something new in (the host then gossips on).
func (h *Host) GossipIn(g Gossip) (changed bool, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lg == nil || !h.memberLocked() {
		return false, ErrNotJoined
	}
	if !bytes.Equal(g.System, h.lg.system) {
		return false, ErrOtherSystem
	}
	before := h.digestLocked()
	var errs []error
	if g.Checkpoint != nil && (h.lg.cp == nil || g.Checkpoint.Seq > h.lg.cp.Seq) {
		if err := h.lg.Adopt(g.Checkpoint); err != nil {
			errs = append(errs, err)
		}
	}
	if err := h.lg.Add(g.Entries...); err != nil {
		errs = append(errs, err)
	}
	h.refoldLocked()
	h.takeStepsLocked(g.Entries)
	for id, at := range g.Seen {
		if h.isMemberIDLocked(id) && at > h.lf.Seen[id] && at <= h.now().UnixMilli()+int64(time.Minute/time.Millisecond) {
			if h.lf.Seen == nil {
				h.lf.Seen = map[string]int64{}
			}
			h.lf.Seen[id] = at
		}
	}
	if h.digestLocked() != before {
		changed = true
		if err := h.logChangedLocked(); err != nil {
			errs = append(errs, err)
		}
	}
	return changed, errors.Join(errs...)
}

func (h *Host) isMemberIDLocked(id string) bool {
	if h.ls == nil {
		return false
	}
	for _, m := range h.ls.Members {
		if HostID(m.Key) == id {
			return true
		}
	}
	return false
}

// takeStepsLocked raises the TOTP step used to the highest a host of the
// system approved a change with: a code spent anywhere is spent here.
func (h *Host) takeStepsLocked(cs []Change) {
	if h.ls == nil {
		return
	}
	top := h.f.TOTPLast
	for i := range cs {
		hash := cs[i].Hash()
		for _, a := range cs[i].Approvals {
			if a.Method != ApproveTOTP {
				continue
			}
			if m, ok := h.ls.Find(a.Host); !ok || m.Kind != KindHost || !a.verifies(hash) {
				continue
			}
			var p totpProof
			if json.Unmarshal(a.Proof, &p) == nil && p.Step > top && p.Step <= TOTPCounter(h.now())+TOTPSkew {
				top = p.Step
			}
		}
	}
	if top > h.f.TOTPLast {
		h.f.TOTPLast = top
		_ = h.saveLocked()
	}
}

// GossipOut is what this host sends a peer whose heads and checkpoint
// sequence are these: every entry they do not follow, the checkpoint when
// theirs is older, this host's heads.
func (h *Host) GossipOut(heads [][]byte, seq uint64) (Gossip, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lg == nil || !h.memberLocked() {
		return Gossip{}, ErrNotJoined
	}
	return h.gossipOutLocked(heads, seq), nil
}

func (h *Host) gossipOutLocked(heads [][]byte, seq uint64) Gossip {
	g := Gossip{System: h.lg.system, Heads: h.lg.Heads()}
	if h.lg.cp != nil {
		g.Seq = h.lg.cp.Seq
		if seq < h.lg.cp.Seq {
			g.Checkpoint = h.lg.cp.clone()
		}
	}
	if heads != nil {
		g.Entries = h.lg.Since(heads)
		waiting, _ := h.lg.Pending()
		g.Entries = append(g.Entries, waiting...)
	}
	if len(h.lf.Seen) > 0 {
		g.Seen = map[string]int64{}
		for k, v := range h.lf.Seen {
			g.Seen[k] = v
		}
	}
	return g
}

// Hello is the gossip a round opens with: this host's heads, no entries
// (the peer answers with what this host lacks).
func (h *Host) Hello() (Gossip, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lg == nil || !h.memberLocked() {
		return Gossip{}, ErrNotJoined
	}
	return h.gossipOutLocked(nil, ^uint64(0)), nil
}

// Exchange answers a peer's gossip: what it sent is taken in, and the
// answer carries what it lacks.
// Entries or a checkpoint it refuses are left out; the answer still goes.
func (h *Host) Exchange(g Gossip) (Gossip, error) {
	if _, err := h.GossipIn(g); errors.Is(err, ErrOtherSystem) || errors.Is(err, ErrNotJoined) {
		return Gossip{}, err
	}
	heads := g.Heads
	if heads == nil {
		heads = [][]byte{}
	}
	return h.GossipOut(heads, g.Seq)
}

// HostPeers are the system's other hosts: those to gossip with.
func (h *Host) HostPeers() []Member {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ls == nil || !h.memberLocked() {
		return nil
	}
	var out []Member
	for _, m := range h.ls.Of(KindHost) {
		if !bytes.Equal(m.Key, h.Keys.SignPub()) {
			out = append(out, m)
		}
	}
	return out
}

// IsHostPeer reports whether dh is the X25519 key of another host of the
// system (which may gossip with this one, nothing else).
func (h *Host) IsHostPeer(dh []byte) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ls == nil || !h.memberLocked() {
		return false
	}
	m, ok := h.ls.FindDH(dh)
	return ok && m.Kind == KindHost && !bytes.Equal(m.Key, h.Keys.SignPub())
}

// MemberView is a member as the desk's device management shows it.
type MemberView struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Key      []byte `json:"key"`
	DH       []byte `json:"dh"`
	ID       string `json:"id"`                  // HostID: the hash of its key, fixed
	LastSeen int64  `json:"last_seen,omitempty"` // unix ms, as this host knows it
	Passkey  bool   `json:"passkey,omitempty"`   // a device with a passkey in the system
	You      bool   `json:"you,omitempty"`       // the device asking
	This     bool   `json:"this,omitempty"`      // the host answering
}

// LockView is the lock as the asking device has it here.
type LockView struct {
	Enforced bool  `json:"enforced"`
	Unlocked bool  `json:"unlocked"`
	Until    int64 `json:"until,omitempty"`
}

// SystemView is GET /_sys/state's answer.
type SystemView struct {
	ID         []byte            `json:"id"`
	Label      string            `json:"label"` // the origin label: <label>.localhost, <label>.<app host>
	Name       string            `json:"name"`
	Members    []MemberView      `json:"members"`
	Heads      [][]byte          `json:"heads"`
	Checkpoint uint64            `json:"checkpoint"` // its sequence; 0: none
	Entries    int               `json:"entries"`    // after the checkpoint
	Pending    int               `json:"pending"`    // waiting for an entry they follow
	Settings   map[string][]byte `json:"settings"`
	Offers     map[string][]byte `json:"offers"`
	Lock       LockView          `json:"lock"`
	Legacy     bool              `json:"legacy"` // the list's calls still work (nothing but a list's checkpoint yet)
}

// View is the system for the device whose tunnel key is deviceDH.
func (h *Host) View(deviceDH []byte) (*SystemView, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	dev, err := h.deviceLocked(deviceDH)
	if err != nil {
		return nil, err
	}
	s := h.ls
	v := &SystemView{ID: s.ID, Label: sysorigin.Label(s.ID), Name: s.Name, Heads: h.lg.Heads(), Entries: len(h.lg.entries),
		Pending: len(h.lg.pending), Settings: map[string][]byte{}, Offers: map[string][]byte{}, Legacy: h.legacyOKLocked()}
	if h.lg.cp != nil {
		v.Checkpoint = h.lg.cp.Seq
	}
	for _, m := range s.Members {
		mv := MemberView{Kind: m.Kind, Name: m.Name, Key: m.Key, DH: m.DH, ID: HostID(m.Key), LastSeen: h.lf.Seen[HostID(m.Key)],
			You: bytes.Equal(m.Key, dev.Key), This: bytes.Equal(m.Key, h.Keys.SignPub())}
		if m.Kind == KindDevice {
			mv.Passkey = h.passkeyLocked(m.Key) != nil
		}
		v.Members = append(v.Members, mv)
	}
	for k, x := range s.Settings {
		v.Settings[k] = x
	}
	for k, x := range s.Offers {
		v.Offers[k] = x
	}
	v.Lock = LockView{Enforced: h.lockEnforcedLocked(), Unlocked: h.unlockedLocked(deviceDH)}
	if v.Lock.Unlocked {
		v.Lock.Until = h.unlocked[string(dev.Key)]
	}
	return v, nil
}

// HistoryEntry is a History row with its signer's name.
type HistoryEntry struct {
	HistoryItem
	ByName string `json:"by_name,omitempty"`
}

// History is the system's History (Log.History) for a device of it.
func (h *Host) History(deviceDH []byte) ([]HistoryEntry, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, err := h.deviceLocked(deviceDH); err != nil {
		return nil, err
	}
	var out []HistoryEntry
	for _, it := range h.lg.History() {
		out = append(out, HistoryEntry{HistoryItem: it, ByName: h.nameOfLocked(it.By)})
	}
	return out, nil
}

// nameOfLocked is a key's name: a member's now, else what the entry that
// added it said.
func (h *Host) nameOfLocked(key []byte) string {
	if h.ls != nil {
		if m, ok := h.ls.Find(key); ok {
			return m.Name
		}
	}
	if h.lg != nil {
		for _, c := range h.lg.entries {
			if (c.Op == OpAdd || c.Op == OpCreate) && bytes.Equal(c.Key, key) {
				return c.Name
			}
		}
	}
	return nameOf(h.f.Entries, key)
}

// JoinLog takes this host into a system at pairing, as Join does for a
// list: log holds an entry adding this host, signed by a device; code is
// checked against secret (kept from now on); the host approves its own
// addition and keeps the log.
func (h *Host) JoinLog(log LogCopy, secret []byte, code, relay string) (LogCopy, error) {
	l, err := log.Open()
	if err != nil {
		return LogCopy{}, err
	}
	if len(secret) < 16 {
		return LogCopy{}, errors.New("no TOTP secret")
	}
	var add *Change
	for _, c := range l.entries {
		if c.Op == OpAdd && c.Kind == KindHost && bytes.Equal(c.Key, h.Keys.SignPub()) && bytes.Equal(c.DH, h.Keys.DHPub()) {
			add = c.clone()
		}
	}
	if add == nil {
		return LogCopy{}, errors.New("the log has no entry adding this host")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if v := h.viewLocked(); v != nil && h.memberLocked() && !bytes.Equal(v.ID, l.system) {
		return LogCopy{}, errors.New("this host is in another system already")
	}
	step, err := CheckTOTP(secret, code, h.now(), 0)
	if err != nil {
		return LogCopy{}, err
	}
	proof, _ := json.Marshal(totpProof{Step: step})
	add.Approve(h.Keys.Sign, ApproveTOTP, proof)
	if err := l.Add(*add); err != nil {
		return LogCopy{}, err
	}
	if m, ok := l.State().Find(h.Keys.SignPub()); !ok || m.Kind != KindHost {
		fate := l.Fold().Fates[string(add.Hash())]
		return LogCopy{}, fmt.Errorf("the addition of this host would not take effect: %s %s", fate.Status, fate.Reason)
	}
	h.lg = l
	h.lf = logFile{}
	clear(h.f.TOTPSecret)
	h.f.TOTPSecret = append([]byte(nil), secret...)
	h.f.TOTPLast = step
	h.f.RemovedByRelay = nil
	h.f.Entries = nil
	h.state = nil
	if relay != "" {
		h.f.Relay = relay
	}
	if err := h.saveLocked(); err != nil {
		return LogCopy{}, err
	}
	if err := h.logChangedLocked(); err != nil {
		return LogCopy{}, err
	}
	return h.lg.Copy(), nil
}

// LogCopy is this host's log as it travels (nil-able: no log).
func (h *Host) LogCopy() *LogCopy {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lg == nil {
		return nil
	}
	c := h.lg.Copy()
	return &c
}
