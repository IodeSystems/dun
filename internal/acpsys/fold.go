package acpsys

import (
	"bytes"
	"sort"
)

// Fates of an entry.
const (
	Applied    = "applied"    // it took effect (or said what the state says already)
	Superseded = "superseded" // it lost a conflict: kept, shown in History, never in effect
	Void       = "void"       // it could never take effect: unsigned by a member, unapproved, …
	Pending    = "pending"    // an entry it follows has not arrived
)

// Why an entry was superseded.
const (
	ReasonRemoval         = "removal wins"
	ReasonSignerRemoved   = "its signer was removed on the other side"
	ReasonApproverRemoved = "the host that approved it was removed on the other side"
	ReasonMajority        = "the other side had a majority of the hosts"
	ReasonLowerHost       = "the other side's lowest host id is lower"
	ReasonOrder           = "the sides tie; the other entry's hash is lower"
)

// Fate is what the fold made of an entry.
type Fate struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	By     []byte `json:"by,omitempty"` // superseded: the entry that won
}

// bits is a set of entry indexes.
type bits []uint64

func newBits(n int) bits      { return make(bits, (n+63)/64) }
func (b bits) has(i int) bool { return b[i/64]&(1<<(i%64)) != 0 }
func (b bits) set(i int)      { b[i/64] |= 1 << (i % 64) }
func (b bits) or(o bits) {
	for i := range b {
		b[i] |= o[i]
	}
}
func (b bits) and(o bits) bits {
	c := make(bits, len(b))
	for i := range b {
		c[i] = b[i] & o[i]
	}
	return c
}

// folder folds one set of entries over a base state (a checkpoint's, or
// none). Everything it does is in topological order with ties broken by
// hash, so the same set of entries folds the same on every host, whatever
// order they arrived in.
type folder struct {
	base   *LogState // nil: the set holds the create
	es     []*Change
	hash   [][]byte
	idx    map[string]int
	anc    []bits // anc[i]: i and every entry it follows
	assume int    // an entry treated as approved (Preview), or -1

	void0     []string   // phase 0: causally invalid
	void      []string   // void0 and the cascade's
	approvers [][][]byte // per entry: the hosts whose approval verifies and who could approve it
	sup       []supd
	state     *LogState
}

type supd struct {
	by     int
	reason string
}

// topo orders es parents first, ties by hash. Parents outside es (in a
// checkpoint) are ignored.
func topo(es map[string]*Change) []*Change {
	children := map[string][]string{}
	deg := map[string]int{}
	for h, c := range es {
		deg[h] += 0
		for _, p := range c.Parents {
			if _, ok := es[string(p)]; ok {
				deg[h]++
				children[string(p)] = append(children[string(p)], h)
			}
		}
	}
	var ready []string
	for h, d := range deg {
		if d == 0 {
			ready = append(ready, h)
		}
	}
	out := make([]*Change, 0, len(es))
	for len(ready) > 0 {
		sort.Strings(ready)
		h := ready[0]
		ready = ready[1:]
		out = append(out, es[h])
		for _, k := range children[h] {
			if deg[k]--; deg[k] == 0 {
				ready = append(ready, k)
			}
		}
	}
	return out
}

func newFolder(base *LogState, es map[string]*Change, assume string) *folder {
	f := &folder{base: base, es: topo(es), idx: map[string]int{}, assume: -1}
	n := len(f.es)
	f.hash = make([][]byte, n)
	f.anc = make([]bits, n)
	for i, c := range f.es {
		f.hash[i] = c.Hash()
		f.idx[string(f.hash[i])] = i
		if string(f.hash[i]) == assume {
			f.assume = i
		}
		f.anc[i] = newBits(n)
		f.anc[i].set(i)
		for _, p := range c.Parents {
			if j, ok := f.idx[string(p)]; ok {
				f.anc[i].or(f.anc[j])
			}
		}
	}
	return f
}

func (f *folder) concurrent(i, j int) bool { return !f.anc[i].has(j) && !f.anc[j].has(i) }

// raw is the membership the entries in set say, over the base, with no
// conflict resolved: what a signer or approver had in its causal past.
func (f *folder) raw(set bits) (members map[string]string, gone map[string]bool) {
	members, gone = map[string]string{}, map[string]bool{}
	if f.base != nil {
		for _, m := range f.base.Members {
			members[string(m.Key)] = m.Kind
		}
		for _, k := range f.base.Removed {
			gone[string(k)] = true
		}
	}
	for j, c := range f.es {
		if !set.has(j) || f.void0[j] != "" {
			continue
		}
		switch c.Op {
		case OpCreate:
			members[string(c.Key)] = KindDevice
		case OpAdd:
			if !gone[string(c.Key)] {
				members[string(c.Key)] = c.Kind
			}
		case OpRemove:
			delete(members, string(c.Key))
			gone[string(c.Key)] = true
		}
	}
	return members, gone
}

// past is i's causal past without i.
func (f *folder) past(i int) bits {
	p := append(bits(nil), f.anc[i]...)
	p[i/64] &^= 1 << (i % 64)
	return p
}

// phase0 voids what could never take effect, judged by each entry's own
// causal past: a signer or approver that was not a member there, a change
// to a member that was not there, an addition of a removed key.
func (f *folder) phase0() {
	n := len(f.es)
	f.void0 = make([]string, n)
	f.approvers = make([][][]byte, n)
	for i, c := range f.es {
		if c.Op == OpCreate {
			if f.base != nil {
				f.void0[i] = "a second create"
			}
			continue
		}
		members, gone := f.raw(f.past(i))
		want := KindDevice
		if c.Op == OpAck {
			want = KindHost
		}
		if members[string(c.By)] != want {
			f.void0[i] = "its signer is not a " + want + " of the system there"
			continue
		}
		if c.Op != OpAck {
			h := f.hash[i]
			for _, a := range c.Approvals {
				if !a.verifies(h) {
					continue
				}
				if members[string(a.Host)] == KindHost || (c.Op == OpAdd && c.Kind == KindHost && bytes.Equal(a.Host, c.Key)) {
					f.approvers[i] = append(f.approvers[i], a.Host)
				}
			}
			if len(f.approvers[i]) == 0 && i != f.assume {
				f.void0[i] = "no host of the system approved it"
				continue
			}
		}
		switch c.Op {
		case OpAdd:
			if gone[string(c.Key)] {
				f.void0[i] = "that key was removed before; pair it again as a new member"
			} else if k, ok := members[string(c.Key)]; ok && k != c.Kind {
				f.void0[i] = "that key is a member already"
			}
		case OpRemove:
			if members[string(c.Key)] != c.Kind && !gone[string(c.Key)] {
				f.void0[i] = "no such member"
			}
		case OpRename:
			if len(c.Key) > 0 && members[string(c.Key)] != c.Kind {
				f.void0[i] = "no such member"
			}
		}
	}
}

func (f *folder) live(i int) bool { return f.void[i] == "" }

// presence is the hosts on a's side against b: those that acknowledged or
// approved an entry that follows a (or is a) and does not follow b.
func (f *folder) presence(a, b int) map[string]bool {
	out := map[string]bool{}
	for j, c := range f.es {
		if !f.live(j) || !f.anc[j].has(a) || f.anc[j].has(b) {
			continue
		}
		if c.Op == OpAck {
			out[string(c.By)] = true
		}
		for _, h := range f.approvers[j] {
			out[string(h)] = true
		}
	}
	return out
}

// side settles two concurrent changes to one thing: the side with a
// majority of the hosts both sides had; else the side whose lowest host id
// is lower; else the lower hash. It returns the winner.
func (f *folder) side(a, b int) (int, string) {
	pa, pb := f.presence(a, b), f.presence(b, a)
	members, _ := f.raw(f.anc[a].and(f.anc[b]))
	var voters []string
	for k, kind := range members {
		if kind == KindHost {
			voters = append(voters, k)
		}
	}
	major := func(p map[string]bool) bool {
		n := 0
		for _, v := range voters {
			if p[v] {
				n++
			}
		}
		return len(voters) > 0 && 2*n > len(voters)
	}
	if ma, mb := major(pa), major(pb); ma != mb {
		if ma {
			return a, ReasonMajority
		}
		return b, ReasonMajority
	}
	lowest := func(p map[string]bool) string {
		low := ""
		for k := range p {
			if id := HostID([]byte(k)); low == "" || id < low {
				low = id
			}
		}
		return low
	}
	if la, lb := lowest(pa), lowest(pb); la != lb {
		if lb == "" || (la != "" && la < lb) {
			return a, ReasonLowerHost
		}
		return b, ReasonLowerHost
	}
	if bytes.Compare(f.hash[a], f.hash[b]) < 0 {
		return a, ReasonOrder
	}
	return b, ReasonOrder
}

func (f *folder) supersede(loser, winner int, reason string) {
	if f.sup[loser].reason == "" {
		f.sup[loser] = supd{winner, reason}
	}
}

func (f *folder) superseded(i int) bool { return f.sup[i].reason != "" }

// approverRemoved returns a removal, among the candidates, of a host that
// approved i, when every host that approved i is removed by one of them.
func (f *folder) approverRemoved(i int, removals []int) (int, bool) {
	if len(f.approvers[i]) == 0 {
		return 0, false
	}
	first := -1
	for _, h := range f.approvers[i] {
		found := false
		for _, r := range removals {
			if f.es[r].Op == OpRemove && bytes.Equal(f.es[r].Key, h) && f.concurrent(i, r) {
				found = true
				if first < 0 {
					first = r
				}
				break
			}
		}
		if !found {
			return 0, false
		}
	}
	return first, true
}

// resolve marks the losers of every conflict between concurrent entries.
func (f *folder) resolve() {
	n := len(f.es)
	f.sup = make([]supd, n)
	var removes, removals []int
	for i, c := range f.es {
		if !f.live(i) {
			continue
		}
		if c.Op == OpRemove {
			removes = append(removes, i)
		}
		if c.isRemoval() {
			removals = append(removals, i)
		}
	}
	// Stage 1, removals among themselves: a removal signed by a member a
	// concurrent removal removed is superseded; two that remove each
	// other's signer go to the side rule.
	for _, r := range removals {
		for _, k := range removes {
			if k == r || !f.concurrent(r, k) || !bytes.Equal(f.es[r].By, f.es[k].Key) {
				continue
			}
			if f.es[r].Op == OpRemove && bytes.Equal(f.es[k].By, f.es[r].Key) {
				if w, why := f.side(r, k); w == k {
					f.supersede(r, k, why)
				}
				continue
			}
			f.supersede(r, k, ReasonSignerRemoved)
		}
		if k, ok := f.approverRemoved(r, removes); ok {
			f.supersede(r, k, ReasonApproverRemoved)
		}
	}
	var surviving, survivingRemoves []int
	for _, r := range removals {
		if !f.superseded(r) {
			surviving = append(surviving, r)
			if f.es[r].Op == OpRemove {
				survivingRemoves = append(survivingRemoves, r)
			}
		}
	}
	// Stage 2, the rest against the surviving removals.
	for i, c := range f.es {
		if !f.live(i) || c.isRemoval() || c.Op == OpCreate {
			continue
		}
		for _, r := range surviving {
			if !f.concurrent(i, r) {
				continue
			}
			if s := c.subject(); s != "" && s == f.es[r].subject() {
				f.supersede(i, r, ReasonRemoval)
			}
			if f.es[r].Op == OpRemove && bytes.Equal(c.By, f.es[r].Key) {
				f.supersede(i, r, ReasonSignerRemoved)
			}
		}
		if r, ok := f.approverRemoved(i, survivingRemoves); ok {
			f.supersede(i, r, ReasonApproverRemoved)
		}
	}
	// Stage 3, two changes to one thing that say different things.
	for i := 0; i < n; i++ {
		a := f.es[i]
		if !f.live(i) || f.superseded(i) || a.isRemoval() || a.subject() == "" {
			continue
		}
		for j := i + 1; j < n; j++ {
			b := f.es[j]
			if !f.live(j) || f.superseded(j) || b.isRemoval() || b.subject() != a.subject() || !f.concurrent(i, j) || sameValue(a, b) {
				continue
			}
			w, why := f.side(i, j)
			if w == i {
				f.supersede(j, i, why)
			} else {
				f.supersede(i, j, why)
				break
			}
		}
	}
}

// apply folds the winners in order; what does not fit the state they make
// (a member whose addition lost, the last device removed) is void.
func (f *folder) apply() (newVoids bool) {
	s := &LogState{Settings: map[string][]byte{}, Offers: map[string][]byte{}}
	if f.base != nil {
		s = f.base.clone()
	}
	isHost := func(k []byte) bool { m, ok := s.Find(k); return ok && m.Kind == KindHost }
	voidNow := func(i int, why string) {
		f.void[i] = why
		newVoids = true
	}
	for i, c := range f.es {
		if !f.live(i) || f.superseded(i) {
			continue
		}
		if c.Op == OpCreate {
			s.ID = c.System
			s.Name = c.SysName
			s.Members = []Member{{KindDevice, c.Key, c.DH, c.Name}}
			continue
		}
		want := KindDevice
		if c.Op == OpAck {
			want = KindHost
		}
		if m, ok := s.Find(c.By); !ok || m.Kind != want {
			voidNow(i, "its signer is not a member: the change that added it did not take effect")
			continue
		}
		if c.Op != OpAck && i != f.assume {
			ok := false
			for _, h := range f.approvers[i] {
				if isHost(h) || (c.Op == OpAdd && bytes.Equal(h, c.Key)) {
					ok = true
					break
				}
			}
			if !ok {
				voidNow(i, "the host that approved it is not a member")
				continue
			}
		}
		switch c.Op {
		case OpAdd:
			if s.removed(c.Key) {
				voidNow(i, "that key was removed before; pair it again as a new member")
				continue
			}
			if m, ok := s.Find(c.Key); ok {
				if m.Kind != c.Kind || !bytes.Equal(m.DH, c.DH) || m.Name != c.Name {
					voidNow(i, "that key is a member already")
				}
				continue
			}
			dup := false
			for _, m := range s.Members {
				if bytes.Equal(m.DH, c.DH) {
					dup = true
				}
			}
			if dup {
				voidNow(i, "that DH key is a member's already")
				continue
			}
			s.Members = append(s.Members, Member{c.Kind, c.Key, c.DH, c.Name})
		case OpRemove:
			m, ok := s.Find(c.Key)
			if !ok {
				if !s.removed(c.Key) {
					voidNow(i, "no such member")
				}
				continue
			}
			if m.Kind == KindDevice && len(s.Of(KindDevice)) == 1 {
				voidNow(i, "a system keeps at least one device")
				continue
			}
			out := s.Members[:0:0]
			for _, x := range s.Members {
				if !bytes.Equal(x.Key, c.Key) {
					out = append(out, x)
				}
			}
			s.Members = out
			s.tombstone(c.Key)
		case OpRename:
			if len(c.Key) == 0 {
				s.Name = c.Name
				continue
			}
			found := false
			for k := range s.Members {
				if bytes.Equal(s.Members[k].Key, c.Key) {
					s.Members[k].Name = c.Name
					found = true
				}
			}
			if !found {
				voidNow(i, "no such member")
			}
		case OpSet:
			s.Settings[c.Subject] = c.Value
		case OpOffer:
			s.Offers[c.Subject] = c.Value
		case OpWithdraw:
			delete(s.Offers, c.Subject)
		}
	}
	f.state = s
	return newVoids
}

// run is the whole fold: phase 0, then conflicts and the apply, again
// while the apply voids more (a superseded addition voids what its member
// signed, which may settle a conflict differently). Voids only grow, so it
// ends.
func (f *folder) run() {
	f.phase0()
	f.void = append([]string(nil), f.void0...)
	for range len(f.es) + 1 {
		f.resolve()
		if !f.apply() {
			return
		}
	}
}

func (f *folder) fate(i int) Fate {
	switch {
	case f.void[i] != "":
		return Fate{Status: Void, Reason: f.void[i]}
	case f.superseded(i):
		return Fate{Status: Superseded, Reason: f.sup[i].reason, By: f.hash[f.sup[i].by]}
	}
	return Fate{Status: Applied}
}

// acked reports whether every host of the state acknowledged (or
// approved) an entry that follows entry i.
func (f *folder) acked(i int) []Member {
	var missing []Member
	for _, m := range f.state.Of(KindHost) {
		ok := false
		for j, c := range f.es {
			if !f.live(j) || f.superseded(j) || !f.anc[j].has(i) {
				continue
			}
			if c.Op == OpAck && bytes.Equal(c.By, m.Key) {
				ok = true
			}
			for _, h := range f.approvers[j] {
				if bytes.Equal(h, m.Key) {
					ok = true
				}
			}
			if ok {
				break
			}
		}
		if !ok {
			missing = append(missing, m)
		}
	}
	return missing
}
