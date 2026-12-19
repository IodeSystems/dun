package acpsys

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
)

// Errors of the log.
var (
	ErrOtherSystem   = errors.New("the entry is of another system")
	ErrNotDescendant = errors.New("the checkpoint does not descend from this host's: refused (a rollback?)")
	ErrMismatch      = errors.New("the checkpoint's state is not what its entries fold to")
	ErrNotSettled    = errors.New("not every host has acknowledged the entries a checkpoint would cover")
	ErrCheckpointBy  = errors.New("the checkpoint is not signed by a host of the system")
)

// Log is a system's membership log: its entries since its checkpoint (if
// any), and the entries waiting for one they follow.
type Log struct {
	system  []byte
	genesis []byte // the create's hash; nil for a log opened from a checkpoint
	cp      *Checkpoint
	covered map[string]bool
	entries map[string]*Change
	pending map[string]*Change
}

// NewLog starts a log at its create.
func NewLog(create Change) (*Log, error) {
	c := create.clone()
	if c.Op != OpCreate {
		return nil, errors.New("a log starts with its create")
	}
	if err := c.verify(); err != nil {
		return nil, err
	}
	h := c.Hash()
	return &Log{system: c.System, genesis: h, covered: map[string]bool{},
		entries: map[string]*Change{string(h): c}, pending: map[string]*Change{}}, nil
}

// OpenLog starts a log from a checkpoint (a new host's, or one read from
// disk) and the entries after it. The checkpoint is trusted as given: its
// signer must be a host in its own state.
func OpenLog(cp *Checkpoint, entries ...Change) (*Log, error) {
	if err := cp.verify(); err != nil {
		return nil, err
	}
	if _, ok := cp.State.Find(cp.By); !ok {
		return nil, ErrCheckpointBy
	}
	l := &Log{system: cp.System, cp: cp.clone(), covered: map[string]bool{},
		entries: map[string]*Change{}, pending: map[string]*Change{}}
	for _, h := range cp.Covered {
		l.covered[string(h)] = true
	}
	return l, l.Add(entries...)
}

// System is the system's id.
func (l *Log) System() []byte { return l.system }

// Checkpoint is the log's checkpoint, or nil.
func (l *Log) Checkpoint() *Checkpoint {
	if l.cp == nil {
		return nil
	}
	return l.cp.clone()
}

func (l *Log) known(h []byte) bool {
	_, ok := l.entries[string(h)]
	return ok || l.covered[string(h)]
}

// Add takes entries from anywhere (a device, another host, a file): each
// is checked for form and signature and kept, its approvals united with a
// copy already held. One that follows an entry not yet here waits for it.
// Entries already covered by the checkpoint are dropped. The errors of the
// entries refused are joined; the rest are added.
func (l *Log) Add(cs ...Change) error {
	var errs []error
	for i := range cs {
		c := cs[i].clone()
		if !bytes.Equal(c.System, l.system) {
			errs = append(errs, ErrOtherSystem)
			continue
		}
		if err := c.verify(); err != nil {
			errs = append(errs, err)
			continue
		}
		h := c.Hash()
		if c.Op == OpCreate && !bytes.Equal(h, l.genesis) && !l.covered[string(h)] {
			errs = append(errs, errors.New("a second create for the system"))
			continue
		}
		if l.covered[string(h)] {
			continue
		}
		if old, ok := l.entries[string(h)]; ok {
			old.unite(c)
			continue
		}
		if old, ok := l.pending[string(h)]; ok {
			old.unite(c)
			continue
		}
		l.pending[string(h)] = c
	}
	l.promote()
	return errors.Join(errs...)
}

// promote moves the pending entries whose parents have all arrived.
func (l *Log) promote() {
	for moved := true; moved; {
		moved = false
		for h, c := range l.pending {
			ok := true
			for _, p := range c.Parents {
				if !l.known(p) {
					ok = false
					break
				}
			}
			if ok {
				l.entries[h] = c
				delete(l.pending, h)
				moved = true
			}
		}
	}
}

// Pending is the entries waiting for one they follow, and those missing.
func (l *Log) Pending() (waiting []Change, missing [][]byte) {
	miss := map[string]bool{}
	for _, c := range topo(l.pending) {
		waiting = append(waiting, *c.clone())
		for _, p := range c.Parents {
			if !l.known(p) && l.pending[string(p)] == nil {
				miss[string(p)] = true
			}
		}
	}
	for h := range miss {
		missing = append(missing, []byte(h))
	}
	return waiting, sortedUnique(missing)
}

// Entries is the log's entries after its checkpoint, parents first.
func (l *Log) Entries() []Change {
	var out []Change
	for _, c := range topo(l.entries) {
		out = append(out, *c.clone())
	}
	return out
}

// Heads is what a new entry follows: the entries nothing follows (the
// checkpoint's heads, when nothing does since).
func (l *Log) Heads() [][]byte {
	followed := map[string]bool{}
	for _, c := range l.entries {
		for _, p := range c.Parents {
			followed[string(p)] = true
		}
	}
	var heads [][]byte
	for h := range l.entries {
		if !followed[h] {
			heads = append(heads, []byte(h))
		}
	}
	if l.cp != nil {
		for _, h := range l.cp.Heads {
			if !followed[string(h)] {
				heads = append(heads, h)
			}
		}
	}
	return sortedUnique(heads)
}

// Prepare fills in what a new change follows: the system and the heads.
// The caller signs it next.
func (l *Log) Prepare(c Change) Change {
	c.System = append([]byte(nil), l.system...)
	c.Parents = l.Heads()
	c.Approvals = nil
	return c
}

// Since is the entries a peer whose heads are these lacks (gossip): every
// entry here that none of them follows. Heads unknown here are ignored.
func (l *Log) Since(heads [][]byte) []Change {
	f := newFolder(l.base(), l.entries, "")
	seen := newBits(len(f.es))
	for _, h := range heads {
		if i, ok := f.idx[string(h)]; ok {
			seen.or(f.anc[i])
		}
	}
	var out []Change
	for i, c := range f.es {
		if !seen.has(i) {
			out = append(out, *c.clone())
		}
	}
	return out
}

// Merge takes another copy of the log in: its checkpoint when it is newer
// and descends from this one, then its entries. A refused checkpoint is an
// error; the entries are still taken.
func (l *Log) Merge(o *Log) error {
	var errs []error
	if o.cp != nil && (l.cp == nil || o.cp.Seq > l.cp.Seq) {
		if err := l.Adopt(o.cp); err != nil {
			errs = append(errs, err)
		}
	}
	errs = append(errs, l.Add(o.Entries()...))
	return errors.Join(errs...)
}

func (l *Log) base() *LogState {
	if l.cp == nil {
		return nil
	}
	return l.cp.State
}

func (l *Log) fold(assume string, extra *Change) *folder {
	es := l.entries
	if extra != nil {
		es = make(map[string]*Change, len(l.entries)+1)
		for h, c := range l.entries {
			es[h] = c
		}
		es[string(extra.Hash())] = extra
	}
	f := newFolder(l.base(), es, assume)
	f.run()
	return f
}

// Folded is a fold's result.
type Folded struct {
	State *LogState
	Fates map[string]Fate // by string(hash)
	Order [][]byte        // the entries' hashes, in the order folded
}

// Fold folds the log.
func (l *Log) Fold() *Folded {
	f := l.fold("", nil)
	out := &Folded{State: f.state, Fates: map[string]Fate{}}
	for i := range f.es {
		out.Fates[string(f.hash[i])] = f.fate(i)
		out.Order = append(out.Order, f.hash[i])
	}
	for h := range l.pending {
		out.Fates[h] = Fate{Status: Pending}
	}
	return out
}

// State is the system the log says now.
func (l *Log) State() *LogState { return l.fold("", nil).state }

// Preview folds the log with c added and taken as approved: what a host
// checks before it approves c (and refuses c unless it would apply).
func (l *Log) Preview(c Change) (Fate, *LogState, error) {
	d := c.clone()
	if !bytes.Equal(d.System, l.system) {
		return Fate{}, nil, ErrOtherSystem
	}
	if err := d.verify(); err != nil {
		return Fate{}, nil, err
	}
	for _, p := range d.Parents {
		if !l.known(p) {
			return Fate{Status: Pending}, nil, nil
		}
	}
	h := d.Hash()
	f := l.fold(string(h), d)
	return f.fate(f.idx[string(h)]), f.state, nil
}

// Acked lists the hosts that have not acknowledged entry h yet (none: every
// host has it, so a checkpoint may cover it). A covered entry is acked.
func (l *Log) Acked(h []byte) ([]Member, error) {
	if l.covered[string(h)] {
		return nil, nil
	}
	if _, ok := l.entries[string(h)]; !ok {
		return nil, fmt.Errorf("no entry %x here", h[:4])
	}
	f := l.fold("", nil)
	return f.acked(f.idx[string(h)]), nil
}

// HistoryItem is one change as History shows it.
type HistoryItem struct {
	Hash    []byte `json:"hash"`
	Op      string `json:"op"`
	Summary string `json:"summary"`
	By      []byte `json:"by"`     // the signing device
	At      int64  `json:"at"`     // unix ms, the signer's clock
	Method  string `json:"method"` // how it was approved; "" for the create
	// From is where the approval came from (Approval.From; "" when the
	// approving host did not say, or a checkpoint covers the change), and
	// Origin the page origin a passkey approval was made at, when its
	// proof names one.
	From   string `json:"from,omitempty"`
	Origin string `json:"origin,omitempty"`
	Fate   Fate   `json:"fate"`
}

func method(c *Change) string {
	if len(c.Approvals) == 0 {
		return ""
	}
	return c.Approvals[0].Method
}

func from(c *Change) (class, origin string) {
	if len(c.Approvals) == 0 {
		return "", ""
	}
	a := c.Approvals[0]
	if a.Method == ApprovePasskey {
		origin = ProofOrigin(a.Proof)
	}
	return a.From, origin
}

// History is every change the log knows of, the checkpoints' archive
// first, then the entries since in the order folded; acknowledgements are
// left out. A superseded change names what superseded it and why.
func (l *Log) History() []HistoryItem {
	var out []HistoryItem
	if l.cp != nil {
		for _, a := range l.cp.Archive {
			out = append(out, HistoryItem{Hash: a.Hash, Op: a.Op, Summary: a.Summary, By: a.By, At: a.At, Method: a.Method,
				Fate: Fate{Status: a.Status, Reason: a.Reason, By: a.SupersededBy}})
		}
	}
	f := l.fold("", nil)
	for i, c := range f.es {
		if c.Op == OpAck {
			continue
		}
		cls, o := from(c)
		out = append(out, HistoryItem{Hash: f.hash[i], Op: c.Op, Summary: c.Summary(), By: c.By, At: c.At, Method: method(c), From: cls, Origin: o, Fate: f.fate(i)})
	}
	return out
}

// Archived is a change a checkpoint covers, kept in its archive for
// History: superseded ones included, with what superseded them.
type Archived struct {
	Hash         []byte `json:"hash"`
	Op           string `json:"op"`
	Summary      string `json:"summary"`
	By           []byte `json:"by"`
	At           int64  `json:"at"`
	Method       string `json:"method,omitempty"`
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
	SupersededBy []byte `json:"superseded_by,omitempty"`
}

// Checkpoint is the folded state of every entry it covers, signed by a
// host when every host had acknowledged them. Entries it covers can be
// dropped; one that arrives late, following covered entries, is folded on
// top of it as if made after it.
type Checkpoint struct {
	System  []byte     `json:"system"`
	Seq     uint64     `json:"seq"`            // 1 for the first; each next is higher
	Prev    []byte     `json:"prev,omitempty"` // the hash of the checkpoint it replaces
	Heads   [][]byte   `json:"heads"`          // the newest entries it covers
	Covered [][]byte   `json:"covered"`        // every entry it covers, its predecessors' included, sorted
	State   *LogState  `json:"state"`
	Archive []Archived `json:"archive,omitempty"`
	At      int64      `json:"at"`
	By      []byte     `json:"by"` // the signing host
	Sig     []byte     `json:"sig"`
}

func (cp *Checkpoint) signedBytes() []byte {
	var e enc
	e.b.WriteString(checkpointLabel)
	e.bytes(cp.System)
	e.u64(cp.Seq)
	e.bytes(cp.Prev)
	e.list(cp.Heads)
	e.list(cp.Covered)
	cp.State.encode(&e)
	e.u64(uint64(len(cp.Archive)))
	for _, a := range cp.Archive {
		e.bytes(a.Hash)
		e.str(a.Op)
		e.str(a.Summary)
		e.bytes(a.By)
		e.u64(uint64(a.At))
		e.str(a.Method)
		e.str(a.Status)
		e.str(a.Reason)
		e.bytes(a.SupersededBy)
	}
	e.u64(uint64(cp.At))
	e.bytes(cp.By)
	return e.b.Bytes()
}

// Hash names a checkpoint.
func (cp *Checkpoint) Hash() []byte {
	h := sha256.New()
	h.Write(cp.signedBytes())
	h.Write(cp.Sig)
	return h.Sum(nil)
}

func (cp *Checkpoint) sign(host ed25519.PrivateKey) {
	cp.By = append([]byte(nil), host.Public().(ed25519.PublicKey)...)
	cp.Sig = ed25519.Sign(host, cp.signedBytes())
}

func (cp *Checkpoint) verify() error {
	if cp == nil || cp.State == nil || len(cp.System) != 16 || len(cp.By) != ed25519.PublicKeySize || len(cp.Sig) != ed25519.SignatureSize {
		return errors.New("not a checkpoint")
	}
	if !ed25519.Verify(ed25519.PublicKey(cp.By), cp.signedBytes(), cp.Sig) {
		return fmt.Errorf("checkpoint: %w", errBadSig)
	}
	if m, ok := cp.State.Find(cp.By); !ok || m.Kind != KindHost {
		return ErrCheckpointBy
	}
	return nil
}

func (cp *Checkpoint) clone() *Checkpoint {
	c := *cp
	c.State = cp.State.clone()
	c.Heads = append([][]byte(nil), cp.Heads...)
	c.Covered = append([][]byte(nil), cp.Covered...)
	c.Archive = append([]Archived(nil), cp.Archive...)
	return &c
}

// MakeCheckpoint writes a checkpoint covering heads and every entry before
// them, signed by host, and compacts the log to it. Every host of the
// system must have acknowledged every change it covers (Acked).
func (l *Log) MakeCheckpoint(heads [][]byte, host ed25519.PrivateKey, at int64) (*Checkpoint, error) {
	f := l.fold("", nil)
	set := newBits(len(f.es))
	for _, h := range heads {
		i, ok := f.idx[string(h)]
		if !ok {
			if l.covered[string(h)] {
				continue
			}
			return nil, fmt.Errorf("no entry %x here", h[:4])
		}
		set.or(f.anc[i])
	}
	// Every change covered must be acknowledged by every host; the
	// acknowledgements themselves need not be.
	for i, c := range f.es {
		if !set.has(i) || c.Op == OpAck {
			continue
		}
		if missing := f.acked(i); len(missing) > 0 {
			return nil, fmt.Errorf("%w: %s has not", ErrNotSettled, missing[0].Name)
		}
	}
	sub := map[string]*Change{}
	for i, c := range f.es {
		if set.has(i) {
			sub[string(f.hash[i])] = c
		}
	}
	cp, err := l.checkpointOf(sub, heads, at)
	if err != nil {
		return nil, err
	}
	cp.sign(host)
	if err := cp.verify(); err != nil {
		return nil, err
	}
	if err := l.Adopt(cp); err != nil {
		return nil, err
	}
	return cp.clone(), nil
}

// checkpointOf is the unsigned checkpoint after this log's covering sub.
func (l *Log) checkpointOf(sub map[string]*Change, heads [][]byte, at int64) (*Checkpoint, error) {
	g := newFolder(l.base(), sub, "")
	g.run()
	cp := &Checkpoint{System: l.system, Seq: 1, State: g.state, At: at}
	covered := map[string]bool{}
	if l.cp != nil {
		cp.Seq = l.cp.Seq + 1
		cp.Prev = l.cp.Hash()
		cp.Archive = append(cp.Archive, l.cp.Archive...)
		for h := range l.covered {
			covered[h] = true
		}
	}
	for i, c := range g.es {
		covered[string(g.hash[i])] = true
		if c.Op == OpAck {
			continue
		}
		fa := g.fate(i)
		cp.Archive = append(cp.Archive, Archived{Hash: g.hash[i], Op: c.Op, Summary: c.Summary(), By: c.By, At: c.At,
			Method: method(c), Status: fa.Status, Reason: fa.Reason, SupersededBy: fa.By})
	}
	for h := range covered {
		cp.Covered = append(cp.Covered, []byte(h))
	}
	cp.Covered = sortedUnique(cp.Covered)
	// The heads: the covered entries no covered entry follows, and the
	// asked heads already covered.
	followed := map[string]bool{}
	for _, c := range sub {
		for _, p := range c.Parents {
			followed[string(p)] = true
		}
	}
	for h := range sub {
		if !followed[h] {
			cp.Heads = append(cp.Heads, []byte(h))
		}
	}
	if l.cp != nil {
		for _, h := range l.cp.Heads {
			if !followed[string(h)] {
				cp.Heads = append(cp.Heads, h)
			}
		}
	}
	cp.Heads = sortedUnique(cp.Heads)
	if len(cp.Heads) == 0 {
		return nil, errors.New("a checkpoint covers at least one entry")
	}
	return cp, nil
}

// Adopt replaces the log's checkpoint with cp, and drops the entries it
// covers. It refuses a checkpoint that does not descend from what the log
// has: a lower Seq, one that does not cover everything the current one
// covers (or, with none, the create), or one signed by a host that is not
// one now. When the log holds every entry cp newly covers, cp's state must
// be what they fold to.
func (l *Log) Adopt(cp *Checkpoint) error {
	if !bytes.Equal(cp.System, l.system) {
		return ErrOtherSystem
	}
	if err := cp.verify(); err != nil {
		return err
	}
	if m, ok := l.State().Find(cp.By); !ok || m.Kind != KindHost {
		return ErrCheckpointBy
	}
	in := map[string]bool{}
	for _, h := range cp.Covered {
		in[string(h)] = true
	}
	if l.cp != nil {
		if cp.Seq <= l.cp.Seq {
			return ErrNotDescendant
		}
		for h := range l.covered {
			if !in[h] {
				return ErrNotDescendant
			}
		}
	} else if !in[string(l.genesis)] {
		return ErrNotDescendant
	}
	// Every covered entry held must have its parents covered too.
	sub := map[string]*Change{}
	all := true
	for _, h := range cp.Covered {
		if l.covered[string(h)] {
			continue
		}
		c, ok := l.entries[string(h)]
		if !ok {
			all = false
			continue
		}
		for _, p := range c.Parents {
			if !in[string(p)] {
				return fmt.Errorf("%w: it covers an entry but not one it follows", ErrNotDescendant)
			}
		}
		sub[string(h)] = c
	}
	if all {
		want, err := l.checkpointOf(sub, cp.Heads, cp.At)
		if err != nil {
			return err
		}
		if !want.State.Equal(cp.State) {
			return ErrMismatch
		}
	}
	l.cp = cp.clone()
	l.covered = in
	for h := range in {
		delete(l.entries, h)
		delete(l.pending, h)
	}
	l.promote()
	return nil
}

// CheckpointFromList turns a host's linear list (list.go) into the log's
// first checkpoint, signed by the host: how a host moves from the chain to
// the log. The list must verify, and the host must be in it. Its Seq is
// the list's length, so a checkpoint of a longer list (another host's,
// whose list grew by a change this one has not seen) descends from a
// shorter one's and is adopted over it.
func CheckpointFromList(entries []Entry, host ed25519.PrivateKey, at int64) (*Checkpoint, error) {
	st, err := Verify(entries, 0)
	if err != nil {
		return nil, err
	}
	cp := &Checkpoint{System: st.ID, Seq: uint64(len(entries)), At: at,
		State: &LogState{ID: st.ID, Name: st.Name, Members: append([]Member(nil), st.Members...), Settings: map[string][]byte{}, Offers: map[string][]byte{}}}
	for i := range entries {
		e := &entries[i]
		h := e.Hash()
		cp.Covered = append(cp.Covered, h)
		if e.Op == OpRemove {
			cp.State.tombstone(e.Key)
		}
		summary := (&Change{Op: e.Op, Kind: e.Kind, Key: e.Key, Name: e.Name, SysName: e.SysName}).Summary()
		cp.Archive = append(cp.Archive, Archived{Hash: h, Op: e.Op, Summary: summary, By: e.By, At: e.At, Method: ApproveTOTP, Status: Applied})
	}
	cp.Archive[0].Method = ""
	cp.Heads = [][]byte{entries[len(entries)-1].Hash()}
	cp.Covered = sortedUnique(cp.Covered)
	cp.sign(host)
	if err := cp.verify(); err != nil {
		return nil, err
	}
	return cp, nil
}
