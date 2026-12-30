package hostmodel

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	"github.com/iodesystems/dun/proto"
)

// Store sequences the model for its readers, the way proto.Log sequences a
// session's events (docs/sessions-and-dund.md "seq, snapshot, restart"):
// an epoch made when it is, a seq for each change (one record put, or one
// gone), the last cap changes kept. A reader names its epoch and its last
// seq and gets the changes after it, or a snapshot when it asks from
// another epoch, from before the oldest kept change, or from a seq not
// reached. One Set is one batch: its changes reach a subscriber together.
//
// A record's version counts its changes: a record put with the same type,
// kind, owner, source and body as its current one is no change; any other
// is its next version, at now.
type Store struct {
	epoch string
	cap   int
	now   func() time.Time

	mu   sync.Mutex
	seq  uint64
	recs map[string]proto.Record // as drawn: derived, marks laid over
	// derived is the last Set's records; marks the states laid over them.
	derived map[string]proto.Record
	marks   map[string]Mark
	ring    []proto.ModelDelta // ring[(seq-1)%cap] holds seq
	subs    map[*Sub]struct{}
}

// NewStore is an empty store that keeps the last capacity changes.
func NewStore(capacity int) *Store {
	if capacity < 1 {
		capacity = 1
	}
	return &Store{epoch: newEpoch(), cap: capacity, now: time.Now, recs: map[string]proto.Record{},
		derived: map[string]proto.Record{}, marks: map[string]Mark{},
		ring: make([]proto.ModelDelta, capacity), subs: map[*Sub]struct{}{}}
}

func newEpoch() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Epoch names this store.
func (s *Store) Epoch() string { return s.epoch }

// SetClock sets the clock changes are stamped with (a test's).
func (s *Store) SetClock(now func() time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// Seq is the last change's seq, 0 before the first.
func (s *Store) Seq() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// Get is record id as it is now.
func (s *Store) Get(id string) (proto.Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[id]
	return r, ok
}

func same(a, b proto.Record) bool {
	return a.Type == b.Type && a.Kind == b.Kind && a.Owner == b.Owner && a.Source == b.Source && bytes.Equal(a.Body, b.Body) &&
		a.State == b.State && samePending(a.Pending, b.Pending)
}

func samePending(a, b *proto.Pending) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Kind == b.Kind && a.What == b.What && a.By == b.By && a.At.Equal(b.At) && bytes.Equal(a.Op, b.Op) && a.Error == b.Error
}

// Mark is a record's state laid over what is derived (docs/model.md
// "Pending and loading"): State and Pending stamped on the derived record,
// and Shape, the record drawn while none is derived yet (a chat starting,
// a record asked for that no source lists yet). A pending or failed mark
// stays until it is cleared (its change confirmed: MarkSet's clear) or
// replaced (asked again); a loading mark with a Shape goes once the
// record is derived.
type Mark struct {
	State   string
	Pending *proto.Pending
	Shape   *proto.Record
}

// effectiveLocked is record id as drawn: the derived one, or the mark's
// shape, with the mark's state. ok false: no such record.
//
// A record already drawn pending keeps the body it was drawn with until
// its mark changes: a derivation that runs while the change is under way
// (the change half made) puts nothing, so the confirmed body and the
// mark's end are one change (Update), never pending twice.
func (s *Store) effectiveLocked(id string) (proto.Record, bool) {
	r, ok := s.derived[id]
	m, marked := s.marks[id]
	if was, drawn := s.recs[id]; ok && marked && m.State == proto.RecPending && drawn && was.State == proto.RecPending {
		was.Pending = m.Pending
		return was, true
	}
	if !ok {
		if !marked || m.Shape == nil {
			return proto.Record{}, false
		}
		r, ok = *m.Shape, true
		r.ID = id
	}
	if marked {
		r.State = m.State
		r.Pending = m.Pending
	}
	return r, true
}

// Set makes recs the whole derived model: each record new or changed is
// put (its next version), each record not in recs is gone, marks laid over
// them. The changes, in id order, are one batch; none when nothing changed.
func (s *Store) Set(recs []proto.Record) []proto.ModelDelta {
	return s.update(recs, true, nil)
}

// Update is Set with marks changed in the same batch: each mark in marks
// set, a nil one cleared. A confirmed change is one Update (the derived
// record that holds it, its mark cleared), so no reader ever draws the
// record as it was before the change between its pending and its
// confirmed version.
func (s *Store) Update(recs []proto.Record, marks map[string]*Mark) []proto.ModelDelta {
	return s.update(recs, true, marks)
}

// SetMarks changes marks only (as Update), over the records as derived.
func (s *Store) SetMarks(marks map[string]*Mark) []proto.ModelDelta {
	return s.update(nil, false, marks)
}

func (s *Store) update(recs []proto.Record, set bool, marks map[string]*Mark) []proto.ModelDelta {
	s.mu.Lock()
	defer s.mu.Unlock()
	if set {
		derived := make(map[string]proto.Record, len(recs))
		for _, r := range recs {
			if r.ID == "" {
				continue
			}
			if _, dup := derived[r.ID]; dup {
				continue
			}
			derived[r.ID] = r
		}
		s.derived = derived
		for id, m := range s.marks {
			_, ok := derived[id]
			switch {
			case ok && m.State == proto.RecLoading && m.Shape != nil: // its content is in
				delete(s.marks, id)
			case !ok && m.Shape == nil: // the record it was laid over is gone
				delete(s.marks, id)
			}
		}
	}
	for id, m := range marks {
		if m == nil {
			delete(s.marks, id)
		} else {
			s.marks[id] = *m
		}
	}
	return s.commitLocked()
}

// commitLocked puts every record whose drawn version changed and drops
// every one gone, as one batch.
func (s *Store) commitLocked() []proto.ModelDelta {
	now := s.now().UTC()
	ids := make([]string, 0, len(s.derived)+len(s.marks))
	in := map[string]bool{}
	for id := range s.derived {
		in[id] = true
		ids = append(ids, id)
	}
	for id := range s.marks {
		if !in[id] {
			in[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var batch []proto.ModelDelta
	for _, id := range ids {
		r, ok := s.effectiveLocked(id)
		if !ok {
			in[id] = false
			continue
		}
		was, had := s.recs[id]
		if had && same(was, r) {
			continue
		}
		r.Version = 1
		if had {
			r.Version = was.Version + 1
		}
		r.At = now
		if r.By.IsZero() {
			r.By = r.Owner
		}
		s.recs[id] = r
		cp := r
		batch = append(batch, s.appendLocked(proto.ModelDelta{Put: &cp}))
	}
	var gone []string
	for id := range s.recs {
		if !in[id] {
			gone = append(gone, id)
		}
	}
	sort.Strings(gone)
	for _, id := range gone {
		delete(s.recs, id)
		batch = append(batch, s.appendLocked(proto.ModelDelta{Gone: id}))
	}
	if len(batch) > 0 {
		rep := proto.ModelReply{Schema: proto.ModelSchema, ReadsFactsOnly: true, Epoch: s.epoch, Seq: s.seq, Deltas: batch}
		for sub := range s.subs {
			select {
			case sub.c <- rep:
			default:
				sub.err = proto.ErrSlow
				s.dropLocked(sub)
			}
		}
	}
	return batch
}

// MarkOf is record id's mark, if it has one.
func (s *Store) MarkOf(id string) (Mark, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.marks[id]
	return m, ok
}

func (s *Store) appendLocked(d proto.ModelDelta) proto.ModelDelta {
	s.seq++
	d.Epoch, d.Seq, d.Schema = s.epoch, s.seq, proto.ModelSchema
	s.ring[(d.Seq-1)%uint64(s.cap)] = d
	return d
}

// snapshotLocked is every record, in id order.
func (s *Store) snapshotLocked() proto.ModelReply {
	recs := make([]proto.Record, 0, len(s.recs))
	for _, r := range s.recs {
		recs = append(recs, r)
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].ID < recs[j].ID })
	return proto.ModelReply{Schema: proto.ModelSchema, ReadsFactsOnly: true, Epoch: s.epoch, Seq: s.seq, Snapshot: true, Records: recs}
}

// sinceLocked is the changes after since in epoch, or a snapshot.
func (s *Store) sinceLocked(since uint64, epoch string) proto.ModelReply {
	if epoch != s.epoch || since > s.seq {
		return s.snapshotLocked()
	}
	oldest := uint64(1)
	if s.seq > uint64(s.cap) {
		oldest = s.seq - uint64(s.cap) + 1
	}
	if since+1 < oldest {
		return s.snapshotLocked()
	}
	rep := proto.ModelReply{Schema: proto.ModelSchema, ReadsFactsOnly: true, Epoch: s.epoch, Seq: s.seq}
	for q := since + 1; q <= s.seq; q++ {
		rep.Deltas = append(rep.Deltas, s.ring[(q-1)%uint64(s.cap)])
	}
	return rep
}

// Since is the changes after since in epoch, or a snapshot (see Store).
func (s *Store) Since(since uint64, epoch string) proto.ModelReply {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sinceLocked(since, epoch)
}

// Subscribe is Since, and a subscription that gets each later batch, with
// no gap and no repeat between the two. buffer is how many batches may
// wait unread before the subscriber is dropped (ErrSlow).
func (s *Store) Subscribe(since uint64, epoch string, buffer int) (proto.ModelReply, *Sub) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if buffer < 1 {
		buffer = 1
	}
	sub := &Sub{s: s, c: make(chan proto.ModelReply, buffer)}
	s.subs[sub] = struct{}{}
	return s.sinceLocked(since, epoch), sub
}

// Subscribers is how many subscriptions are live.
func (s *Store) Subscribers() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.subs)
}

// Close ends every subscription.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sub := range s.subs {
		sub.err = proto.ErrClosed
		s.dropLocked(sub)
	}
}

func (s *Store) dropLocked(sub *Sub) {
	if _, ok := s.subs[sub]; !ok {
		return
	}
	delete(s.subs, sub)
	close(sub.c)
}

// Sub is one subscriber's batches.
type Sub struct {
	s   *Store
	c   chan proto.ModelReply
	err error
}

// C delivers each batch in seq order; it closes when the subscription ends.
func (u *Sub) C() <-chan proto.ModelReply { return u.c }

// Err says why C closed.
func (u *Sub) Err() error {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	return u.err
}

// Close ends the subscription.
func (u *Sub) Close() {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	u.s.dropLocked(u)
}

// Apply applies a reply to recs (by id) as a reader does: a snapshot
// replaces them; deltas apply in order, each only when it is the next seq
// of epoch (a stale one is skipped). ok is false on a gap or another epoch:
// the reader must read a snapshot. A test's reader, and the reference for
// the desk's (desk/src/model/store.ts).
func Apply(recs map[string]proto.Record, epoch *string, seq *uint64, rep proto.ModelReply) bool {
	if rep.Snapshot {
		clear(recs)
		for _, r := range rep.Records {
			recs[r.ID] = r
		}
		*epoch, *seq = rep.Epoch, rep.Seq
		return true
	}
	if rep.Epoch != *epoch {
		return false
	}
	for _, d := range rep.Deltas {
		if d.Seq <= *seq {
			continue
		}
		if d.Seq != *seq+1 {
			return false
		}
		if d.Put != nil {
			recs[d.Put.ID] = *d.Put
		} else if d.Gone != "" {
			delete(recs, d.Gone)
		}
		*seq = d.Seq
	}
	return true
}
