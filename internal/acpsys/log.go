package acpsys

// The membership log (docs/relay.md "A system's membership: the signed
// log"): a system's changes as a DAG of signed entries, each naming the
// hashes of the entries it follows, folded to one state by rules that need
// no leader and no vote. Two sides of a split each keep working; when they
// meet, the union of their entries folds to the same state on every host.
//
// It is the successor of list.go's linear chain (Entry, Verify): additive,
// with its own labels, so nothing that reads the chain changes. A host's
// chain becomes the log's first checkpoint (CheckpointFromList).
//
// Pure: no files, no clock, no network. A Log is not safe for concurrent
// use; its owner holds a lock around it.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
)

// The log's ops, beside list.go's OpCreate, OpAdd and OpRemove.
const (
	OpRename   = "rename"   // a member's name (Key), or the system's (no Key)
	OpSet      = "set"      // a system setting: Subject, Value (opaque)
	OpOffer    = "offer"    // an offer of a provider or MCP server: Subject, Value (opaque)
	OpWithdraw = "withdraw" // an offer withdrawn: Subject
	OpAck      = "ack"      // signed by a host: it holds every entry its parents name
)

// How a change was approved: the verifying host's word on it.
const (
	ApproveTOTP    = "totp"
	ApprovePasskey = "passkey"
)

const (
	changeLabel     = "dun-system-change-v2\n"
	approvalLabel   = "dun-system-approval-v2\n"
	checkpointLabel = "dun-system-checkpoint-v2\n"

	maxValue   = 4096
	maxParents = 64
)

var subjectRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,63}$`)

// Change is one entry of the log. Every field but Sig and Approvals is
// signed by By. Its Hash names it; Approvals are outside the hash, so a
// host adds its approval to an entry a device signed, and two copies of an
// entry merge by uniting them.
type Change struct {
	System  []byte   `json:"system"`            // the system's id (16 bytes)
	Parents [][]byte `json:"parents,omitempty"` // the hashes it follows, sorted; none only for create
	Op      string   `json:"op"`
	Kind    string   `json:"kind,omitempty"`    // device or host: create, add, remove, a member's rename
	Key     []byte   `json:"key,omitempty"`     // the member's Ed25519 key: create, add, remove, rename
	DH      []byte   `json:"dh,omitempty"`      // the member's X25519 key: create, add
	Name    string   `json:"name,omitempty"`    // the member's name (create, add, remove, rename) or the system's (rename, no Key)
	SysName string   `json:"sysname,omitempty"` // create only
	Subject string   `json:"subject,omitempty"` // set, offer, withdraw
	Value   []byte   `json:"value,omitempty"`   // set, offer: opaque to the log
	At      int64    `json:"at"`                // unix ms, as the signer's clock said; shown, never compared
	By      []byte   `json:"by"`                // the signer's Ed25519 key: a device, or a host for ack
	Sig     []byte   `json:"sig"`

	Approvals []Approval `json:"approvals,omitempty"`
}

// Approval is a host's statement that it verified the change's approval:
// a TOTP code it checked, or a WebAuthn assertion it checked against the
// device's passkey. The log treats Proof as opaque (kept for the record);
// the host's signature is the verified flag.
type Approval struct {
	Method string `json:"method"`          // ApproveTOTP or ApprovePasskey
	Proof  []byte `json:"proof,omitempty"` // the WebAuthn assertion; empty for TOTP
	Host   []byte `json:"host"`            // the verifying host's Ed25519 key
	Sig    []byte `json:"sig"`
	// From is where the approval came from, as the verifying host classed
	// it (FromOwn, FromHosted, FromShell, FromUnknown; origin.go). A
	// record only: nothing enforces it, the signature does not cover it,
	// and a host that does not know it drops it (docs/decisions.md
	// "Approvals record where they came from").
	From string `json:"from,omitempty"`
}

// enc is the fixed, length-prefixed encoding signatures cover: each field
// a 4-byte big-endian length and its bytes; never JSON.
type enc struct{ b bytes.Buffer }

func (e *enc) bytes(p []byte) {
	var n [4]byte
	binary.BigEndian.PutUint32(n[:], uint32(len(p)))
	e.b.Write(n[:])
	e.b.Write(p)
}

func (e *enc) str(s string) { e.bytes([]byte(s)) }

func (e *enc) u64(v uint64) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], v)
	e.bytes(n[:])
}

func (e *enc) list(ps [][]byte) {
	e.u64(uint64(len(ps)))
	for _, p := range ps {
		e.bytes(p)
	}
}

func (c *Change) signedBytes() []byte {
	var e enc
	e.b.WriteString(changeLabel)
	e.bytes(c.System)
	e.list(c.Parents)
	e.str(c.Op)
	e.str(c.Kind)
	e.bytes(c.Key)
	e.bytes(c.DH)
	e.str(c.Name)
	e.str(c.SysName)
	e.str(c.Subject)
	e.bytes(c.Value)
	e.u64(uint64(c.At))
	e.bytes(c.By)
	return e.b.Bytes()
}

// SignedBytes is what By signs (docs/relay.md "The bytes"): a device
// given a change to sign may sign these, after checking they say what it
// asked for.
func (c *Change) SignedBytes() []byte {
	d := *c
	d.Parents = sortedUnique(c.Parents)
	return d.signedBytes()
}

// Hash names a change: SHA-256 of its signed bytes and its signature.
func (c *Change) Hash() []byte {
	h := sha256.New()
	h.Write(c.signedBytes())
	h.Write(c.Sig)
	return h.Sum(nil)
}

// Sign sorts Parents and signs c as priv (By is set to its key).
func (c *Change) Sign(priv ed25519.PrivateKey) {
	c.Parents = sortedUnique(c.Parents)
	c.By = append([]byte(nil), priv.Public().(ed25519.PublicKey)...)
	c.Sig = ed25519.Sign(priv, c.signedBytes())
}

func approvalBytes(hash []byte, method string, proof []byte) []byte {
	var e enc
	e.b.WriteString(approvalLabel)
	e.bytes(hash)
	e.str(method)
	p := sha256.Sum256(proof)
	e.bytes(p[:])
	return e.b.Bytes()
}

// Approve adds host's approval of c (once per host): call it after the
// host has verified the TOTP code or the passkey assertion.
func (c *Change) Approve(host ed25519.PrivateKey, method string, proof []byte) {
	pub := host.Public().(ed25519.PublicKey)
	for _, a := range c.Approvals {
		if bytes.Equal(a.Host, pub) {
			return
		}
	}
	c.Approvals = append(c.Approvals, Approval{
		Method: method,
		Proof:  append([]byte(nil), proof...),
		Host:   append([]byte(nil), pub...),
		Sig:    ed25519.Sign(host, approvalBytes(c.Hash(), method, proof)),
	})
}

// ApproveFrom is Approve, the approval recording where it came from
// (Approval.From).
func (c *Change) ApproveFrom(host ed25519.PrivateKey, method string, proof []byte, from string) {
	n := len(c.Approvals)
	c.Approve(host, method, proof)
	if len(c.Approvals) > n {
		c.Approvals[n].From = from
	}
}

func (a *Approval) verifies(hash []byte) bool {
	return (a.Method == ApproveTOTP || a.Method == ApprovePasskey) &&
		len(a.Host) == ed25519.PublicKeySize && len(a.Sig) == ed25519.SignatureSize &&
		ed25519.Verify(ed25519.PublicKey(a.Host), approvalBytes(hash, a.Method, a.Proof), a.Sig)
}

// subject is the thing a change is about, for the conflict rules: two
// concurrent changes conflict only when their subjects are equal. Create
// and ack are about nothing.
func (c *Change) subject() string {
	switch c.Op {
	case OpAdd, OpRemove:
		return "member:" + string(c.Key)
	case OpRename:
		if len(c.Key) == 0 {
			return "name"
		}
		return "member:" + string(c.Key)
	case OpSet:
		return "set:" + c.Subject
	case OpOffer, OpWithdraw:
		return "offer:" + c.Subject
	}
	return ""
}

// isRemoval: teardown, which wins over anything concurrent about the same
// thing.
func (c *Change) isRemoval() bool { return c.Op == OpRemove || c.Op == OpWithdraw }

// sameValue: two changes to one subject that say the same do not conflict.
func sameValue(a, b *Change) bool {
	return a.Op == b.Op && a.Kind == b.Kind && bytes.Equal(a.DH, b.DH) && a.Name == b.Name && bytes.Equal(a.Value, b.Value)
}

// wellFormed checks the fields an op needs, and nothing else.
func (c *Change) wellFormed() error {
	if len(c.System) != 16 || len(c.By) != ed25519.PublicKeySize || len(c.Sig) != ed25519.SignatureSize {
		return errors.New("the system id, signer or signature has the wrong length")
	}
	if len(c.Parents) > maxParents {
		return errors.New("too many parents")
	}
	for i, p := range c.Parents {
		if len(p) != sha256.Size || (i > 0 && bytes.Compare(c.Parents[i-1], p) >= 0) {
			return errors.New("parents are distinct hashes, sorted")
		}
	}
	if (c.Op == OpCreate) != (len(c.Parents) == 0) {
		return errors.New("only the create has no parents")
	}
	if len(c.Value) > maxValue {
		return errors.New("a value is at most 4096 bytes")
	}
	member := func() error {
		if c.Kind != KindDevice && c.Kind != KindHost {
			return fmt.Errorf("kind %q", c.Kind)
		}
		if len(c.Key) != ed25519.PublicKeySize {
			return errors.New("a member's key has the wrong length")
		}
		return nil
	}
	name := func(n string) error {
		if !nameRE.MatchString(n) {
			return errors.New("a name is 1 to 64 printable characters")
		}
		return nil
	}
	subject := func() error {
		if !subjectRE.MatchString(c.Subject) {
			return errors.New("a subject is 1 to 64 of a-z 0-9 . _ : -")
		}
		return nil
	}
	switch c.Op {
	case OpCreate:
		if c.Kind != KindDevice || !bytes.Equal(c.Key, c.By) || len(c.DH) != 32 {
			return errors.New("the create adds its signer as the first device")
		}
		if err := name(c.SysName); err != nil {
			return err
		}
		return name(c.Name)
	case OpAdd:
		if err := member(); err != nil {
			return err
		}
		if len(c.DH) != 32 {
			return errors.New("an added member's DH key has the wrong length")
		}
		return name(c.Name)
	case OpRemove:
		if err := member(); err != nil {
			return err
		}
		if c.Name != "" {
			return name(c.Name)
		}
		return nil
	case OpRename:
		if len(c.Key) != 0 {
			if err := member(); err != nil {
				return err
			}
		} else if c.Kind != "" {
			return errors.New("the system's rename names no kind")
		}
		return name(c.Name)
	case OpSet, OpOffer, OpWithdraw:
		return subject()
	case OpAck:
		return nil
	}
	return fmt.Errorf("op %q", c.Op)
}

// verify checks c's form and its signer's signature.
func (c *Change) verify() error {
	if err := c.wellFormed(); err != nil {
		return fmt.Errorf("%s: %w", c.Op, err)
	}
	if !ed25519.Verify(ed25519.PublicKey(c.By), c.signedBytes(), c.Sig) {
		return fmt.Errorf("%s: %w", c.Op, errBadSig)
	}
	return nil
}

func (c *Change) clone() *Change {
	d := *c
	d.Parents = append([][]byte(nil), c.Parents...)
	d.Approvals = append([]Approval(nil), c.Approvals...)
	return &d
}

// unite adds o's approvals that c lacks (the same entry from two hosts).
func (c *Change) unite(o *Change) {
	for _, a := range o.Approvals {
		dup := false
		for _, b := range c.Approvals {
			if bytes.Equal(a.Host, b.Host) {
				dup = true
				break
			}
		}
		if !dup {
			c.Approvals = append(c.Approvals, a)
		}
	}
}

// Summary is a change in a line, for History.
func (c *Change) Summary() string {
	who := c.Name
	if who == "" && len(c.Key) > 0 {
		who = hex.EncodeToString(c.Key[:4])
	}
	switch c.Op {
	case OpCreate:
		return fmt.Sprintf("create the system %q with device %q", c.SysName, c.Name)
	case OpAdd:
		return fmt.Sprintf("add %s %q", c.Kind, who)
	case OpRemove:
		return fmt.Sprintf("remove %s %q", c.Kind, who)
	case OpRename:
		if len(c.Key) == 0 {
			return fmt.Sprintf("rename the system to %q", c.Name)
		}
		return fmt.Sprintf("rename %s %s to %q", c.Kind, hex.EncodeToString(c.Key[:4]), c.Name)
	case OpSet:
		return fmt.Sprintf("set %s", c.Subject)
	case OpOffer:
		return fmt.Sprintf("offer %s", c.Subject)
	case OpWithdraw:
		return fmt.Sprintf("withdraw %s", c.Subject)
	case OpAck:
		return "acknowledge"
	}
	return c.Op
}

// HostID is a host's fixed id, the one the conflict rule's "lowest host
// id" compares: its mailbox id, the hash of its key.
func HostID(key []byte) string { return MailboxID(key) }

func sortedUnique(ps [][]byte) [][]byte {
	out := append([][]byte(nil), ps...)
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i], out[j]) < 0 })
	w := 0
	for i, p := range out {
		if i > 0 && bytes.Equal(out[w-1], p) {
			continue
		}
		out[w] = p
		w++
	}
	return out[:w]
}

// LogState is what a log folds to.
type LogState struct {
	ID       []byte
	Name     string
	Members  []Member          // in the order they took effect
	Removed  [][]byte          // keys removed, sorted: never members again (pair again as a new key)
	Settings map[string][]byte // OpSet's subjects
	Offers   map[string][]byte // OpOffer's subjects, less those withdrawn
}

// Find returns the member with Ed25519 key k.
func (s *LogState) Find(k []byte) (Member, bool) {
	for _, m := range s.Members {
		if bytes.Equal(m.Key, k) {
			return m, true
		}
	}
	return Member{}, false
}

// FindDH returns the member whose X25519 key is dh.
func (s *LogState) FindDH(dh []byte) (Member, bool) {
	for _, m := range s.Members {
		if bytes.Equal(m.DH, dh) {
			return m, true
		}
	}
	return Member{}, false
}

// Of returns the members of a kind.
func (s *LogState) Of(kind string) []Member {
	var out []Member
	for _, m := range s.Members {
		if m.Kind == kind {
			out = append(out, m)
		}
	}
	return out
}

func (s *LogState) removed(k []byte) bool {
	i := sort.Search(len(s.Removed), func(i int) bool { return bytes.Compare(s.Removed[i], k) >= 0 })
	return i < len(s.Removed) && bytes.Equal(s.Removed[i], k)
}

func (s *LogState) tombstone(k []byte) {
	if s.removed(k) {
		return
	}
	s.Removed = sortedUnique(append(s.Removed, append([]byte(nil), k...)))
}

func (s *LogState) clone() *LogState {
	c := &LogState{ID: s.ID, Name: s.Name, Settings: map[string][]byte{}, Offers: map[string][]byte{}}
	c.Members = append([]Member(nil), s.Members...)
	c.Removed = append([][]byte(nil), s.Removed...)
	for k, v := range s.Settings {
		c.Settings[k] = v
	}
	for k, v := range s.Offers {
		c.Offers[k] = v
	}
	return c
}

func (s *LogState) encode(e *enc) {
	e.bytes(s.ID)
	e.str(s.Name)
	e.u64(uint64(len(s.Members)))
	for _, m := range s.Members {
		e.str(m.Kind)
		e.bytes(m.Key)
		e.bytes(m.DH)
		e.str(m.Name)
	}
	e.list(s.Removed)
	kv := func(m map[string][]byte) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		e.u64(uint64(len(keys)))
		for _, k := range keys {
			e.str(k)
			e.bytes(m[k])
		}
	}
	kv(s.Settings)
	kv(s.Offers)
}

// Equal reports whether two states say the same.
func (s *LogState) Equal(o *LogState) bool {
	var a, b enc
	s.encode(&a)
	o.encode(&b)
	return bytes.Equal(a.b.Bytes(), b.b.Bytes())
}
