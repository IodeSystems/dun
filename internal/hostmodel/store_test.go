package hostmodel

import (
	"testing"

	"github.com/iodesystems/dun/proto"
)

func rec(id, body string) proto.Record {
	return proto.Record{ID: id, Type: proto.RecChat, Owner: proto.PersonPrincipal(proto.PersonYou), Body: []byte(body)}
}

// A change is the record's next version; no change is no delta; a reader
// gets the deltas after its seq, and a snapshot on a gap, another epoch or
// a seq not reached.
func TestStoreSequencesChanges(t *testing.T) {
	s := NewStore(3)
	if b := s.Set([]proto.Record{rec("a", `{"x":1}`), rec("b", `{"x":1}`)}); len(b) != 2 || b[0].Seq != 1 || b[1].Seq != 2 || b[0].Put.Version != 1 {
		t.Fatalf("%+v", b)
	}
	if b := s.Set([]proto.Record{rec("a", `{"x":1}`), rec("b", `{"x":1}`)}); len(b) != 0 {
		t.Fatalf("no change: %+v", b)
	}
	b := s.Set([]proto.Record{rec("a", `{"x":2}`)})
	if len(b) != 2 || b[0].Put == nil || b[0].Put.Version != 2 || b[1].Gone != "b" {
		t.Fatalf("a changed, b gone: %+v", b)
	}
	rep := s.Since(2, s.Epoch())
	if rep.Snapshot || len(rep.Deltas) != 2 || rep.Seq != 4 {
		t.Fatalf("since 2: %+v", rep)
	}
	if rep := s.Since(1, "another"); !rep.Snapshot || len(rep.Records) != 1 || rep.Records[0].Version != 2 {
		t.Fatalf("another epoch: %+v", rep)
	}
	if rep := s.Since(9, s.Epoch()); !rep.Snapshot {
		t.Fatalf("a seq not reached: %+v", rep)
	}
	s.Set([]proto.Record{rec("a", `{"x":3}`), rec("c", `{}`)})
	if rep := s.Since(1, s.Epoch()); !rep.Snapshot { // 6 changes, 3 kept: 2..3 are gone
		t.Fatalf("a gap: %+v", rep)
	}
}

// A subscriber gets each Set as one batch after what Subscribe answered,
// with no gap and no repeat; a reader applying them ignores a stale one and
// reads a snapshot on a gap.
func TestStoreSubscribeAndApply(t *testing.T) {
	s := NewStore(100)
	s.Set([]proto.Record{rec("a", `{"x":1}`)})
	first, sub := s.Subscribe(0, "", 4)
	defer sub.Close()
	recs := map[string]proto.Record{}
	var epoch string
	var seq uint64
	if !first.Snapshot || !Apply(recs, &epoch, &seq, first) || seq != 1 {
		t.Fatalf("%+v", first)
	}
	s.Set([]proto.Record{rec("a", `{"x":2}`), rec("b", `{}`)})
	batch := <-sub.C()
	if len(batch.Deltas) != 2 || !Apply(recs, &epoch, &seq, batch) || seq != 3 || recs["a"].Version != 2 {
		t.Fatalf("%+v %+v", batch, recs)
	}
	if !Apply(recs, &epoch, &seq, batch) || seq != 3 { // stale: applied already, skipped
		t.Fatal("a stale batch")
	}
	s.Set([]proto.Record{rec("a", `{"x":2}`)})
	s.Set([]proto.Record{})
	<-sub.C()
	last := <-sub.C()
	if Apply(recs, &epoch, &seq, last) {
		t.Fatal("a gap must ask for a snapshot")
	}
	if Apply(recs, &epoch, &seq, proto.ModelReply{Epoch: "other", Deltas: last.Deltas}) {
		t.Fatal("another epoch must ask for a snapshot")
	}
}
