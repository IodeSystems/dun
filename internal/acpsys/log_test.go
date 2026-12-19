package acpsys

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	mrand "math/rand/v2"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// sys is a test system: its devices and hosts (hosts sorted by HostID, so
// hosts[0] has the lowest id), and a clock for At.
type sys struct {
	t      *testing.T
	devs   []device
	hosts  []device
	create Change
	log    *Log
	clock  int64
}

func addOf(d device, kind, name string) Change {
	return Change{Op: OpAdd, Kind: kind, Key: d.pub(), DH: d.dh.PublicKey().Bytes(), Name: name}
}

func removeOf(d device, kind string) Change {
	return Change{Op: OpRemove, Kind: kind, Key: d.pub()}
}

func renameOf(d device, kind, name string) Change {
	return Change{Op: OpRename, Kind: kind, Key: d.pub(), Name: name}
}

// newSys makes a system of nDev devices and nHost hosts: devs[0] creates
// it, each host adds itself (approving its own addition, as at pairing),
// hosts[0] approves the other devices, and every host acknowledges.
func newSys(t *testing.T, nDev, nHost int) *sys {
	t.Helper()
	s := &sys{t: t}
	for range nDev {
		s.devs = append(s.devs, newDevice(t))
	}
	for range nHost {
		s.hosts = append(s.hosts, newDevice(t))
	}
	sort.Slice(s.hosts, func(i, j int) bool { return HostID(s.hosts[i].pub()) < HostID(s.hosts[j].pub()) })
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	d0 := s.devs[0]
	s.create = Change{System: id, Op: OpCreate, Kind: KindDevice, Key: d0.pub(), DH: d0.dh.PublicKey().Bytes(), Name: "dev0", SysName: "Personal", At: 1}
	s.create.Sign(d0.sign)
	l, err := NewLog(s.create)
	if err != nil {
		t.Fatal(err)
	}
	s.log = l
	for i, h := range s.hosts {
		s.do(l, d0, h, addOf(h, KindHost, "host"+string(rune('0'+i))))
	}
	for i, d := range s.devs[1:] {
		s.do(l, d0, s.hosts[0], addOf(d, KindDevice, "dev"+string(rune('1'+i))))
	}
	s.acks(l, s.hosts...)
	return s
}

// do prepares c on l, signs it as by, approves it as approver (by TOTP)
// and adds it.
func (s *sys) do(l *Log, by, approver device, c Change) Change {
	s.t.Helper()
	c = l.Prepare(c)
	s.clock++
	c.At = s.clock
	c.Sign(by.sign)
	c.Approve(approver.sign, ApproveTOTP, nil)
	if err := l.Add(c); err != nil {
		s.t.Fatal(err)
	}
	return c
}

func (s *sys) acks(l *Log, hosts ...device) {
	s.t.Helper()
	for _, h := range hosts {
		c := l.Prepare(Change{Op: OpAck})
		c.Sign(h.sign)
		if err := l.Add(c); err != nil {
			s.t.Fatal(err)
		}
	}
}

// fork copies a log: one side of a split.
func fork(l *Log) *Log {
	c := &Log{system: l.system, genesis: l.genesis, covered: map[string]bool{}, entries: map[string]*Change{}, pending: map[string]*Change{}}
	if l.cp != nil {
		c.cp = l.cp.clone()
	}
	for h := range l.covered {
		c.covered[h] = true
	}
	for h, e := range l.entries {
		c.entries[h] = e.clone()
	}
	for h, e := range l.pending {
		c.pending[h] = e.clone()
	}
	return c
}

func sameFold(t *testing.T, what string, a, b *Folded) {
	t.Helper()
	if !a.State.Equal(b.State) {
		t.Fatalf("%s: the states differ:\n%+v\n%+v", what, a.State, b.State)
	}
	if !reflect.DeepEqual(a.Fates, b.Fates) {
		t.Fatalf("%s: the fates differ", what)
	}
}

// heal merges two sides both ways and from the entries in shuffled
// orders, checks every way folds the same, and returns the fold.
func (s *sys) heal(a, b *Log) *Folded {
	s.t.Helper()
	ab, ba := fork(a), fork(b)
	if err := ab.Merge(b); err != nil {
		s.t.Fatal(err)
	}
	if err := ba.Merge(a); err != nil {
		s.t.Fatal(err)
	}
	f := ab.Fold()
	sameFold(s.t, "a+b against b+a", f, ba.Fold())
	all := append(a.Entries(), b.Entries()...)
	for seed := range uint64(5) {
		r := mrand.New(mrand.NewPCG(seed, 7))
		r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		var l *Log
		if a.cp != nil {
			var err error
			if l, err = OpenLog(a.cp); err != nil {
				s.t.Fatal(err)
			}
		} else {
			var err error
			if l, err = NewLog(s.create); err != nil {
				s.t.Fatal(err)
			}
		}
		// One at a time, so most arrive before what they follow.
		for _, e := range all {
			if err := l.Add(e); err != nil {
				s.t.Fatal(err)
			}
		}
		if w, _ := l.Pending(); len(w) != 0 {
			s.t.Fatalf("seed %d: %d entries still pending", seed, len(w))
		}
		sameFold(s.t, "shuffled", f, l.Fold())
	}
	return f
}

func fateOf(f *Folded, c Change) Fate { return f.Fates[string(c.Hash())] }

func wantFate(t *testing.T, f *Folded, c Change, status, reason string) {
	t.Helper()
	got := fateOf(f, c)
	if got.Status != status || (reason != "" && got.Reason != reason) {
		t.Fatalf("%s: fate %+v, want %s (%s)", c.Summary(), got, status, reason)
	}
}

func members(st *LogState, kind string) []string {
	var out []string
	for _, m := range st.Of(kind) {
		out = append(out, m.Name)
	}
	return out
}

func TestLogLinear(t *testing.T) {
	s := newSys(t, 2, 1)
	l, h := s.log, s.hosts[0]
	d0, d1 := s.devs[0], s.devs[1]
	s.do(l, d0, h, Change{Op: OpRename, Name: "Home"})
	s.do(l, d1, h, renameOf(d1, KindDevice, "laptop"))
	s.do(l, d0, h, Change{Op: OpSet, Subject: "lock.idle", Value: []byte("15m")})
	s.do(l, d0, h, Change{Op: OpOffer, Subject: "mcp:files", Value: []byte("v1")})
	s.do(l, d0, h, Change{Op: OpOffer, Subject: "mcp:web", Value: []byte("v1")})
	s.do(l, d0, h, Change{Op: OpWithdraw, Subject: "mcp:web"})
	rm := s.do(l, d0, h, removeOf(d1, KindDevice))
	f := l.Fold()
	for _, hash := range f.Order {
		if fa := f.Fates[string(hash)]; fa.Status != Applied {
			t.Fatalf("an entry is %+v", fa)
		}
	}
	st := f.State
	if st.Name != "Home" || !reflect.DeepEqual(members(st, KindDevice), []string{"dev0"}) || !reflect.DeepEqual(members(st, KindHost), []string{"host0"}) {
		t.Fatalf("state %+v", st)
	}
	if string(st.Settings["lock.idle"]) != "15m" || string(st.Offers["mcp:files"]) != "v1" || st.Offers["mcp:web"] != nil {
		t.Fatalf("settings %v offers %v", st.Settings, st.Offers)
	}
	if !st.removed(d1.pub()) {
		t.Fatal("the removed device is not remembered")
	}
	hist := l.History()
	if last := hist[len(hist)-1]; !bytes.Equal(last.Hash, rm.Hash()) || last.Method != ApproveTOTP || last.Fate.Status != Applied {
		t.Fatalf("History ends with %+v", last)
	}
	for _, it := range hist {
		if it.Op == OpAck {
			t.Fatal("History lists an acknowledgement")
		}
	}
}

// The partition table: a system splits into side A and side B (each a
// set of host indexes, hosts sorted by id so 0 is the lowest), each side
// makes changes, approved and acknowledged by its own hosts, and the sides
// meet. Every case also checks that both merge orders and shuffled
// arrival fold the same.
func TestLogPartitions(t *testing.T) {
	type side struct {
		s     *sys
		l     *Log
		hosts []device
	}
	// change on a side: approved by the side's first host.
	do := func(sd *side, by device, c Change) Change { return sd.s.do(sd.l, by, sd.hosts[0], c) }
	cases := []struct {
		name         string
		devs, hosts  int
		a, b         []int
		sideA, sideB func(s *sys, a, b *side) (Change, Change)
		check        func(t *testing.T, s *sys, f *Folded, x, y Change)
	}{
		{
			name: "even split, both rename the system: the side with the lower host id wins",
			devs: 2, hosts: 4, a: []int{0, 3}, b: []int{1, 2},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(a, s.devs[0], Change{Op: OpRename, Name: "Work A"}), do(b, s.devs[1], Change{Op: OpRename, Name: "Work B"})
			},
			check: func(t *testing.T, s *sys, f *Folded, x, y Change) {
				wantFate(t, f, x, Applied, "")
				wantFate(t, f, y, Superseded, ReasonLowerHost)
				if f.State.Name != "Work A" || !bytes.Equal(fateOf(f, y).By, x.Hash()) {
					t.Fatalf("name %q, superseded by %x", f.State.Name, fateOf(f, y).By)
				}
			},
		},
		{
			name: "even split the other way round: B holds the lowest host",
			devs: 2, hosts: 4, a: []int{2, 3}, b: []int{0, 1},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(a, s.devs[0], Change{Op: OpRename, Name: "Work A"}), do(b, s.devs[1], Change{Op: OpRename, Name: "Work B"})
			},
			check: func(t *testing.T, s *sys, f *Folded, x, y Change) {
				wantFate(t, f, x, Superseded, ReasonLowerHost)
				wantFate(t, f, y, Applied, "")
			},
		},
		{
			name: "a majority beats the lower host id",
			devs: 2, hosts: 3, a: []int{0}, b: []int{1, 2},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(a, s.devs[0], Change{Op: OpSet, Subject: "lock.idle", Value: []byte("5m")}),
					do(b, s.devs[1], Change{Op: OpSet, Subject: "lock.idle", Value: []byte("1h")})
			},
			check: func(t *testing.T, s *sys, f *Folded, x, y Change) {
				wantFate(t, f, x, Superseded, ReasonMajority)
				wantFate(t, f, y, Applied, "")
				if string(f.State.Settings["lock.idle"]) != "1h" {
					t.Fatalf("lock.idle %q", f.State.Settings["lock.idle"])
				}
			},
		},
		{
			name: "the minority adds a device, the majority another: both apply",
			devs: 2, hosts: 3, a: []int{0}, b: []int{1, 2},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(a, s.devs[0], addOf(newDevice(t), KindDevice, "tablet")), do(b, s.devs[1], addOf(newDevice(t), KindDevice, "watch"))
			},
			check: func(t *testing.T, s *sys, f *Folded, x, y Change) {
				wantFate(t, f, x, Applied, "")
				wantFate(t, f, y, Applied, "")
				if got := members(f.State, KindDevice); !reflect.DeepEqual(got, []string{"dev0", "dev1", "tablet", "watch"}) && !reflect.DeepEqual(got, []string{"dev0", "dev1", "watch", "tablet"}) {
					t.Fatalf("devices %v", got)
				}
			},
		},
		{
			name: "both sides rename the same host",
			devs: 2, hosts: 2, a: []int{1}, b: []int{0},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(a, s.devs[0], renameOf(s.hosts[1], KindHost, "attic")), do(b, s.devs[1], renameOf(s.hosts[1], KindHost, "cellar"))
			},
			check: func(t *testing.T, s *sys, f *Folded, x, y Change) {
				wantFate(t, f, x, Superseded, ReasonLowerHost)
				wantFate(t, f, y, Applied, "")
				if m, _ := f.State.Find(s.hosts[1].pub()); m.Name != "cellar" {
					t.Fatalf("host named %q", m.Name)
				}
			},
		},
		{
			name: "both sides say the same thing: no conflict",
			devs: 2, hosts: 2, a: []int{0}, b: []int{1},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(a, s.devs[0], Change{Op: OpRename, Name: "Same"}), do(b, s.devs[1], Change{Op: OpRename, Name: "Same"})
			},
			check: func(t *testing.T, s *sys, f *Folded, x, y Change) {
				wantFate(t, f, x, Applied, "")
				wantFate(t, f, y, Applied, "")
			},
		},
		{
			name: "a removal wins over a concurrent rename of the same host",
			devs: 2, hosts: 3, a: []int{1, 2}, b: []int{0},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(b, s.devs[1], renameOf(s.hosts[2], KindHost, "kept")), do(a, s.devs[0], removeOf(s.hosts[2], KindHost))
			},
			check: func(t *testing.T, s *sys, f *Folded, x, y Change) {
				wantFate(t, f, x, Superseded, ReasonRemoval)
				wantFate(t, f, y, Applied, "")
				if _, ok := f.State.Find(s.hosts[2].pub()); ok {
					t.Fatal("the removed host is a member")
				}
			},
		},
		{
			name: "a withdrawal wins over a concurrent new offer of the same server",
			devs: 2, hosts: 2, a: []int{0}, b: []int{1},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(a, s.devs[0], Change{Op: OpOffer, Subject: "mcp:files", Value: []byte("v2")}), do(b, s.devs[1], Change{Op: OpWithdraw, Subject: "mcp:files"})
			},
			check: func(t *testing.T, s *sys, f *Folded, x, y Change) {
				wantFate(t, f, x, Superseded, ReasonRemoval)
				wantFate(t, f, y, Applied, "")
				if _, ok := f.State.Offers["mcp:files"]; ok {
					t.Fatal("the withdrawn offer is offered")
				}
			},
		},
		{
			name: "revoke against add: the revoked device's addition and everything its new device signed lose",
			devs: 2, hosts: 2, a: []int{0}, b: []int{1},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				rm := do(a, s.devs[0], removeOf(s.devs[1], KindDevice))
				dx := newDevice(t)
				add := do(b, s.devs[1], addOf(dx, KindDevice, "thief"))
				do(b, dx, Change{Op: OpRename, Name: "Mine now"})
				do(b, s.devs[1], renameOf(s.devs[1], KindDevice, "still here"))
				return rm, add
			},
			check: func(t *testing.T, s *sys, f *Folded, rm, add Change) {
				wantFate(t, f, rm, Applied, "")
				wantFate(t, f, add, Superseded, ReasonSignerRemoved)
				if got := members(f.State, KindDevice); !reflect.DeepEqual(got, []string{"dev0"}) || f.State.Name != "Personal" {
					t.Fatalf("devices %v, name %q", got, f.State.Name)
				}
				var void, superseded int
				for _, fa := range f.Fates {
					switch fa.Status {
					case Void:
						void++
					case Superseded:
						superseded++
					}
				}
				if void != 1 || superseded != 2 {
					t.Fatalf("%d void (the thief's rename), %d superseded (the add, the self-rename); want 1, 2", void, superseded)
				}
			},
		},
		{
			name: "two devices revoke each other: the majority side's revocation stands",
			devs: 2, hosts: 3, a: []int{0}, b: []int{1, 2},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(a, s.devs[0], removeOf(s.devs[1], KindDevice)), do(b, s.devs[1], removeOf(s.devs[0], KindDevice))
			},
			check: func(t *testing.T, s *sys, f *Folded, x, y Change) {
				wantFate(t, f, x, Superseded, ReasonMajority)
				wantFate(t, f, y, Applied, "")
				if got := members(f.State, KindDevice); !reflect.DeepEqual(got, []string{"dev1"}) {
					t.Fatalf("devices %v", got)
				}
			},
		},
		{
			name: "a change approved only by a host removed on the other side loses",
			devs: 2, hosts: 2, a: []int{0}, b: []int{1},
			sideA: func(s *sys, a, b *side) (Change, Change) {
				return do(a, s.devs[0], removeOf(s.hosts[1], KindHost)), do(b, s.devs[1], addOf(newDevice(t), KindDevice, "via the removed host"))
			},
			check: func(t *testing.T, s *sys, f *Folded, rm, add Change) {
				wantFate(t, f, rm, Applied, "")
				wantFate(t, f, add, Superseded, ReasonApproverRemoved)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSys(t, tc.devs, tc.hosts)
			a := &side{s: s, l: fork(s.log)}
			b := &side{s: s, l: fork(s.log)}
			for _, i := range tc.a {
				a.hosts = append(a.hosts, s.hosts[i])
			}
			for _, i := range tc.b {
				b.hosts = append(b.hosts, s.hosts[i])
			}
			x, y := tc.sideA(s, a, b)
			s.acks(a.l, a.hosts...)
			s.acks(b.l, b.hosts...)
			f := s.heal(a.l, b.l)
			tc.check(t, s, f, x, y)
		})
	}
}

func TestLogVoid(t *testing.T) {
	s := newSys(t, 3, 2)
	l, h0 := s.log, s.hosts[0]
	d0, d1, d2 := s.devs[0], s.devs[1], s.devs[2]
	stranger := newDevice(t)

	rm := s.do(l, d0, h0, removeOf(d1, KindDevice))
	after := s.do(l, d1, h0, Change{Op: OpRename, Name: "after its revocation"})
	unapproved := l.Prepare(Change{Op: OpRename, Name: "unapproved"})
	unapproved.Sign(d0.sign)
	byStranger := l.Prepare(Change{Op: OpRename, Name: "approved by a stranger"})
	byStranger.Sign(d0.sign)
	byStranger.Approve(stranger.sign, ApprovePasskey, []byte("assertion"))
	readd := s.do(l, d0, h0, addOf(d1, KindDevice, "back again"))
	strangerSigns := s.do(l, stranger, h0, Change{Op: OpRename, Name: "a stranger's"})
	for _, c := range []Change{unapproved, byStranger} {
		if err := l.Add(c); err != nil {
			t.Fatal(err)
		}
	}
	rmLast := s.do(l, d0, h0, removeOf(d2, KindDevice))
	last := s.do(l, d0, h0, removeOf(d0, KindDevice))
	f := l.Fold()
	wantFate(t, f, rm, Applied, "")
	wantFate(t, f, rmLast, Applied, "")
	for _, c := range []Change{after, unapproved, byStranger, readd, strangerSigns, last} {
		if fateOf(f, c).Status != Void {
			t.Fatalf("%s: %+v, want void", c.Summary(), fateOf(f, c))
		}
	}
	if !strings.Contains(fateOf(f, after).Reason, "signer") || !strings.Contains(fateOf(f, readd).Reason, "removed before") || !strings.Contains(fateOf(f, last).Reason, "at least one device") {
		t.Fatalf("reasons: %q, %q, %q", fateOf(f, after).Reason, fateOf(f, readd).Reason, fateOf(f, last).Reason)
	}
	if f.State.Name != "Personal" || !reflect.DeepEqual(members(f.State, KindDevice), []string{"dev0"}) {
		t.Fatalf("state %+v", f.State)
	}

	// Refused outright: another system's, a bad signature, a second create.
	other := newSys(t, 1, 1)
	if err := l.Add(other.log.Entries()[1]); !errors.Is(err, ErrOtherSystem) {
		t.Fatalf("another system's entry: %v", err)
	}
	bad := l.Prepare(Change{Op: OpRename, Name: "tampered"})
	bad.Sign(d0.sign)
	bad.Name = "tampered!"
	if err := l.Add(bad); !errors.Is(err, errBadSig) {
		t.Fatalf("a tampered entry: %v", err)
	}
	second := s.create
	second.SysName = "Again"
	second.Sign(d0.sign)
	if err := l.Add(second); err == nil {
		t.Fatal("a second create was taken")
	}
}

func TestLogPreviewAndReapply(t *testing.T) {
	s := newSys(t, 2, 2)
	a, b := fork(s.log), fork(s.log)
	x := s.do(a, s.devs[0], s.hosts[0], Change{Op: OpRename, Name: "A"})
	y := s.do(b, s.devs[1], s.hosts[1], Change{Op: OpRename, Name: "B"})
	s.acks(a, s.hosts[0])
	s.acks(b, s.hosts[1])
	f := s.heal(a, b)
	wantFate(t, f, y, Superseded, ReasonLowerHost)
	if err := a.Merge(b); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, it := range a.History() {
		if bytes.Equal(it.Hash, y.Hash()) {
			found = it.Fate.Status == Superseded && bytes.Equal(it.Fate.By, x.Hash()) && it.Method == ApproveTOTP
		}
	}
	if !found {
		t.Fatal("History does not show the superseded rename with its winner")
	}

	// Re-applying the loser is a new change, previewed before it is approved.
	re := a.Prepare(Change{Op: y.Op, Name: y.Name})
	re.Sign(s.devs[1].sign)
	fa, st, err := a.Preview(re)
	if err != nil || fa.Status != Applied || st.Name != "B" {
		t.Fatalf("preview %+v %v %v", fa, st, err)
	}
	if a.State().Name != "A" {
		t.Fatal("a preview changed the log")
	}
	rm := s.do(a, s.devs[0], s.hosts[0], removeOf(s.devs[1], KindDevice))
	_ = rm
	re2 := a.Prepare(Change{Op: OpRename, Name: "B"})
	re2.Sign(s.devs[1].sign)
	if fa, _, _ := a.Preview(re2); fa.Status != Void {
		t.Fatalf("a revoked device's change previews %+v", fa)
	}
	orphan := re2
	orphan.Parents = [][]byte{bytes.Repeat([]byte{1}, 32)}
	orphan.Sign(s.devs[0].sign)
	if fa, _, _ := a.Preview(orphan); fa.Status != Pending {
		t.Fatalf("a change after an unknown one previews %+v", fa)
	}
}

func TestLogGossip(t *testing.T) {
	s := newSys(t, 1, 2)
	a := s.log
	b := fork(a)
	heads := b.Heads()
	c1 := s.do(a, s.devs[0], s.hosts[0], Change{Op: OpRename, Name: "one"})
	c2 := s.do(a, s.devs[0], s.hosts[0], Change{Op: OpRename, Name: "two"})
	since := a.Since(heads)
	if len(since) != 2 || !bytes.Equal(since[0].Hash(), c1.Hash()) || !bytes.Equal(since[1].Hash(), c2.Hash()) {
		t.Fatalf("Since gave %d entries", len(since))
	}
	// The later first: it waits for the one it follows.
	if err := b.Add(since[1]); err != nil {
		t.Fatal(err)
	}
	if w, miss := b.Pending(); len(w) != 1 || len(miss) != 1 || !bytes.Equal(miss[0], c1.Hash()) {
		t.Fatalf("pending %d, missing %d", len(w), len(miss))
	}
	if fateOf(b.Fold(), c2).Status != Pending {
		t.Fatal("the waiting entry is not pending")
	}
	if err := b.Add(since[0]); err != nil {
		t.Fatal(err)
	}
	if b.State().Name != "two" || len(b.Since(a.Heads())) != 0 {
		t.Fatalf("b says %q", b.State().Name)
	}
	// The same entry from another host unites the approvals.
	again := c2
	again.Approvals = nil
	again.Approve(s.hosts[1].sign, ApprovePasskey, []byte("assertion"))
	if err := b.Add(again); err != nil {
		t.Fatal(err)
	}
	for _, e := range b.Entries() {
		if bytes.Equal(e.Hash(), c2.Hash()) && len(e.Approvals) != 2 {
			t.Fatalf("%d approvals, want 2", len(e.Approvals))
		}
	}
}

func TestLogCheckpoint(t *testing.T) {
	s := newSys(t, 3, 2)
	l := s.log
	d0, d1, d2 := s.devs[0], s.devs[1], s.devs[2]
	h0, h1 := s.hosts[0], s.hosts[1]

	// The phone (d1) goes offline holding the log as it is now.
	phone := fork(l)
	a := s.do(l, d0, h0, Change{Op: OpRename, Name: "A"})
	b := fork(l)
	s.do(b, d2, h1, Change{Op: OpRename, Name: "B"})
	s.acks(b, h1)
	s.do(l, d0, h0, removeOf(d2, KindDevice))
	s.acks(l, h0)
	if err := l.Merge(b); err != nil {
		t.Fatal(err)
	}
	head := l.Heads()

	// Not yet: h1 has not acknowledged the removal, nor h0 B's rename.
	if _, err := l.MakeCheckpoint(head, h0.sign, 100); !errors.Is(err, ErrNotSettled) {
		t.Fatalf("a checkpoint before every host acked: %v", err)
	}
	s.acks(l, h1)
	if _, err := l.MakeCheckpoint(l.Heads(), h0.sign, 100); !errors.Is(err, ErrNotSettled) {
		t.Fatalf("a checkpoint before h0 acked B's rename: %v", err)
	}
	s.acks(l, h0)
	head = l.Heads()
	before := l.Fold().State
	cp, err := l.MakeCheckpoint(head, h0.sign, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries()) != 0 || !l.State().Equal(before) || !cp.State.Equal(before) {
		t.Fatalf("after compaction: %d entries, state %+v", len(l.Entries()), l.State())
	}
	// The archive survives compaction: the superseded rename is in History.
	var superseded int
	for _, it := range l.History() {
		if it.Fate.Status == Superseded {
			superseded++
		}
	}
	if superseded != 1 {
		t.Fatalf("%d superseded in History after compaction, want 1", superseded)
	}
	_ = a

	// Late entries, following entries the checkpoint covers.
	late := s.do(phone, d1, h1, renameOf(d1, KindDevice, "phone"))
	lateRemoved := s.do(phone, d2, h1, Change{Op: OpSet, Subject: "lock.idle", Value: []byte("1m")})
	lateReadd := s.do(phone, d1, h1, addOf(d2, KindDevice, "back"))
	for _, c := range []Change{late, lateRemoved, lateReadd} {
		if err := l.Add(c); err != nil {
			t.Fatal(err)
		}
	}
	f := l.Fold()
	wantFate(t, f, late, Applied, "")
	wantFate(t, f, lateRemoved, Void, "")
	wantFate(t, f, lateReadd, Void, "")
	if m, _ := f.State.Find(d1.pub()); m.Name != "phone" || f.State.Settings["lock.idle"] != nil {
		t.Fatalf("state after the late entries: %+v", f.State)
	}

	// A host opened from the checkpoint folds the same.
	o, err := OpenLog(cp, l.Entries()...)
	if err != nil {
		t.Fatal(err)
	}
	sameFold(t, "opened from the checkpoint", f, o.Fold())

	// The next checkpoint descends from the first.
	s.acks(l, h0, h1)
	cp2, err := l.MakeCheckpoint(l.Heads(), h1.sign, 200)
	if err != nil {
		t.Fatal(err)
	}
	if cp2.Seq != 2 || !bytes.Equal(cp2.Prev, cp.Hash()) {
		t.Fatalf("cp2 seq %d", cp2.Seq)
	}
	if err := o.Merge(l); err != nil {
		t.Fatal(err)
	}
	if o.Checkpoint().Seq != 2 || !o.State().Equal(l.State()) {
		t.Fatal("a merge did not take the newer checkpoint")
	}
}

func TestLogRollback(t *testing.T) {
	s := newSys(t, 2, 2)
	l := s.log
	d0, d1 := s.devs[0], s.devs[1]
	h0, h1 := s.hosts[0], s.hosts[1]
	old := fork(l)
	s.acks(l, h0, h1)
	cp1, err := l.MakeCheckpoint(l.Heads(), h0.sign, 1)
	if err != nil {
		t.Fatal(err)
	}
	afterCP1 := fork(l)
	rm := s.do(l, d0, h0, removeOf(d1, KindDevice))
	s.acks(l, h0, h1)

	// An old copy of the log, without the revocation, merged in: the
	// revocation stays.
	if err := l.Merge(old); err != nil && !errors.Is(err, ErrNotDescendant) {
		t.Fatal(err)
	}
	if _, ok := l.State().Find(d1.pub()); ok {
		t.Fatal("merging an old log brought a revoked device back")
	}
	if _, err := l.MakeCheckpoint(l.Heads(), h1.sign, 2); err != nil {
		t.Fatal(err)
	}

	// The old checkpoint again: refused.
	if err := l.Adopt(cp1); !errors.Is(err, ErrNotDescendant) {
		t.Fatalf("adopting the older checkpoint: %v", err)
	}

	// A checkpoint that covers the revocation but says the device is
	// still in, signed by a real host, to a host that holds the entries.
	forged, err := afterCP1.checkpointOf(afterCP1.entries, afterCP1.Heads(), 3)
	if err != nil {
		t.Fatal(err)
	}
	holder := fork(afterCP1)
	if err := holder.Add(rm); err != nil {
		t.Fatal(err)
	}
	forged.Covered = sortedUnique(append(forged.Covered, rm.Hash()))
	forged.Heads = [][]byte{rm.Hash()}
	forged.sign(h1.sign)
	if err := holder.Adopt(forged); !errors.Is(err, ErrMismatch) {
		t.Fatalf("a checkpoint whose state ignores the revocation: %v", err)
	}
	if _, ok := holder.State().Find(d1.pub()); ok {
		t.Fatal("the forged checkpoint was taken")
	}

	// A checkpoint signed by a host that was removed: refused.
	s2 := newSys(t, 1, 2)
	gone := s2.hosts[1]
	m := s2.log
	keep := fork(m)
	s2.acks(keep, s2.hosts...)
	cpGone, err := keep.MakeCheckpoint(keep.Heads(), gone.sign, 5)
	if err != nil {
		t.Fatal(err)
	}
	s2.do(m, s2.devs[0], s2.hosts[0], removeOf(gone, KindHost))
	if err := m.Adopt(cpGone); !errors.Is(err, ErrCheckpointBy) {
		t.Fatalf("a removed host's checkpoint: %v", err)
	}
}

func TestCheckpointFromList(t *testing.T) {
	d, hk := newDevice(t), newDevice(t)
	list := []Entry{genesis(t, d)}
	add := next(list, d, OpAdd, KindHost, hk.pub(), hk.dh.PublicKey().Bytes(), "desktop")
	add.Attest(hk.sign)
	list = append(list, add)
	cp, err := CheckpointFromList(list, hk.sign, 9)
	if err != nil {
		t.Fatal(err)
	}
	l, err := OpenLog(cp)
	if err != nil {
		t.Fatal(err)
	}
	if l.State().Name != "Personal" || len(l.State().Members) != 2 || len(l.History()) != 2 {
		t.Fatalf("state %+v", l.State())
	}
	c := l.Prepare(Change{Op: OpRename, Name: "Home"})
	c.Sign(d.sign)
	c.Approve(hk.sign, ApproveTOTP, nil)
	if err := l.Add(c); err != nil {
		t.Fatal(err)
	}
	if l.State().Name != "Home" {
		t.Fatalf("name %q after a change on the converted list", l.State().Name)
	}
}

// An approval's From is a record outside its signature: a host that does
// not know the field (an older release decodes the entry without it, and
// gossips it on without it) keeps a valid approval, and two copies of the
// entry, with and without it, unite as one (rollback is dropping the
// field).
func TestApprovalFromIsUnsigned(t *testing.T) {
	d, h := newDevice(t), newDevice(t)
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	create := Change{System: id, Op: OpCreate, Kind: KindDevice, Key: d.pub(), DH: d.dh.PublicKey().Bytes(), Name: "d", SysName: "S", At: 1}
	create.Sign(d.sign)
	l, err := NewLog(create)
	if err != nil {
		t.Fatal(err)
	}
	add := l.Prepare(addOf(h, KindHost, "h"))
	add.Sign(d.sign)
	add.ApproveFrom(h.sign, ApproveTOTP, []byte(`{"step":1}`), FromShell)
	if add.Approvals[0].From != FromShell || !add.Approvals[0].verifies(add.Hash()) {
		t.Fatalf("the approval: %+v", add.Approvals[0])
	}
	b, _ := json.Marshal(add)
	if !bytes.Contains(b, []byte(`"from":"shell"`)) {
		t.Fatalf("not kept: %s", b)
	}
	// An old host's copy: the field gone.
	var old map[string]any
	_ = json.Unmarshal(b, &old)
	for _, a := range old["approvals"].([]any) {
		delete(a.(map[string]any), "from")
	}
	ob, _ := json.Marshal(old)
	var back Change
	if err := json.Unmarshal(ob, &back); err != nil || back.Approvals[0].From != "" || !back.Approvals[0].verifies(back.Hash()) {
		t.Fatalf("without From: %+v %v", back.Approvals, err)
	}
	if err := l.Add(back); err != nil {
		t.Fatal(err)
	}
	if err := l.Add(add); err != nil || len(l.entries[string(add.Hash())].Approvals) != 1 {
		t.Fatalf("the two copies: %v", err)
	}
}
