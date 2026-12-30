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

// A mark lays a state over the derived record: pending is put at once (the
// derived body, the state and what was asked), stays across derivations
// that do not clear it, and its confirmation is one batch with the
// confirmed record; a failure stays in place with its reason until it is
// asked again; a loading shape stands in for a record not derived yet and
// goes when it is.
func TestStoreMarks(t *testing.T) {
	s := NewStore(64)
	s.Set([]proto.Record{rec("q", `{"state":"open"}`)})
	asked := &proto.Pending{Kind: proto.PendAnswer, What: "approve", By: proto.PersonPrincipal(proto.PersonYou)}
	b := s.SetMarks(map[string]*Mark{"q": {State: proto.RecPending, Pending: asked}})
	if len(b) != 1 || b[0].Put.State != proto.RecPending || b[0].Put.Pending.What != "approve" || string(b[0].Put.Body) != `{"state":"open"}` || b[0].Put.Version != 2 {
		t.Fatalf("pending at once: %+v", b)
	}
	if b := s.Set([]proto.Record{rec("q", `{"state":"open"}`)}); len(b) != 0 {
		t.Fatalf("a derivation before the change holds keeps it pending: %+v", b)
	}
	if b := s.Set([]proto.Record{rec("q", `{"state":"answered"}`)}); len(b) != 0 {
		t.Fatalf("a derivation while the change is under way (half made) puts nothing: %+v", b)
	}
	again := *asked
	again.What = "reject"
	if b := s.SetMarks(map[string]*Mark{"q": {State: proto.RecPending, Pending: &again}}); len(b) != 1 || b[0].Put.Pending.What != "reject" || string(b[0].Put.Body) != `{"state":"open"}` {
		t.Fatalf("asked again while pending: the new ask, on the body drawn: %+v", b)
	}
	b = s.Update([]proto.Record{rec("q", `{"state":"answered"}`)}, map[string]*Mark{"q": nil})
	if len(b) != 1 || b[0].Put.State != "" || b[0].Put.Pending != nil || string(b[0].Put.Body) != `{"state":"answered"}` {
		t.Fatalf("confirmed in one change: %+v", b)
	}

	failed := *asked
	failed.Error = "the step is gone"
	s.SetMarks(map[string]*Mark{"q": {State: proto.RecPending, Pending: asked}})
	b = s.SetMarks(map[string]*Mark{"q": {State: proto.RecFailed, Pending: &failed}})
	if len(b) != 1 || b[0].Put.State != proto.RecFailed || b[0].Put.Pending.Error != "the step is gone" {
		t.Fatalf("failed in place: %+v", b)
	}
	if b := s.Set([]proto.Record{rec("q", `{"state":"answered"}`)}); len(b) != 0 {
		t.Fatalf("a failure stays until asked again: %+v", b)
	}
	if b := s.Set(nil); len(b) != 1 || b[0].Gone != "q" {
		t.Fatalf("gone with its record: %+v", b)
	}
	if _, ok := s.MarkOf("q"); ok {
		t.Fatal("the mark of a record gone stays")
	}

	shape := rec("", `{"cwd":"/w"}`)
	b = s.SetMarks(map[string]*Mark{"c": {State: proto.RecLoading, Shape: &shape}})
	if len(b) != 1 || b[0].Put.ID != "c" || b[0].Put.State != proto.RecLoading {
		t.Fatalf("loading in its shape: %+v", b)
	}
	if b := s.Set(nil); len(b) != 0 {
		t.Fatalf("a shape stays while nothing derives it: %+v", b)
	}
	b = s.Set([]proto.Record{rec("c", `{"cwd":"/w","words":"fix it"}`)})
	if len(b) != 1 || b[0].Put.State != "" || string(b[0].Put.Body) != `{"cwd":"/w","words":"fix it"}` {
		t.Fatalf("loaded: %+v", b)
	}
}
