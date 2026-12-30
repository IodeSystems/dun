package plansvc

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/proto"
)

// A decision is kept with its id, owner and time, across a restart; one
// without its question, choice, session or a known source is refused; a
// question its agent closed is a decision of source ask, once however
// often it is pruned; the session's drop takes them with it.
func TestDecisions_KeptListedDropped(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	for _, bad := range []proto.Decision{
		{Session: "s1", Choice: "ISO", Source: proto.DecisionAgent},
		{Session: "s1", Question: "format?", Source: proto.DecisionAgent},
		{Question: "format?", Choice: "ISO", Source: proto.DecisionAgent},
		{Session: "s1", Question: "format?", Choice: "ISO", Source: "mine"},
	} {
		if _, err := a.Decide("alice", bad); err == nil {
			t.Fatalf("kept: %+v", bad)
		}
	}
	d, err := a.Decide("alice", proto.Decision{Session: "s1", Question: "Which date format?", Choice: "ISO 8601", Why: "the importer parses ISO", Source: proto.DecisionAgent})
	if err != nil || !strings.HasPrefix(d.ID, "pad") || d.At == "" {
		t.Fatalf("%+v %v", d, err)
	}
	q := a.Put("alice", proto.StepAsk{Session: "s2", Step: "2", Kind: proto.AskClarify, Question: "cards or a list?"})
	g := taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "2", Status: taskgraph.Done, Account: "cards"}}}
	view := func(Rec) PlanView { return PlanView{Known: true, Mine: true, Graph: &g} }
	a.Prune(view)
	got := OpenAsks(DirState(dir), dir).Decisions()
	if len(got) != 2 || got[0].ID != d.ID || got[0].Owner != "alice" {
		t.Fatalf("kept across a restart: %+v", got)
	}
	if x := got[1]; x.Source != proto.DecisionAsk || x.Ask != q.ID || x.Session != "s2" || x.Step != "2" || x.Question != "cards or a list?" || x.Choice != "cards" {
		t.Fatalf("the closed question is a decision of source ask: %+v", x)
	}
	a.DropSession("s2")
	if got := a.Decisions(); len(got) != 1 || got[0].ID != d.ID {
		t.Fatalf("the dropped session's decision stays: %+v", got)
	}
	if _, err := a.Decision("bob", d.ID); !errors.Is(err, ErrNoDecision) {
		t.Fatalf("another principal's decision: %v", err)
	}
}

// A reversal is the owner's, with words, once; the record says who, when
// and the words.
func TestDecisions_Reverse(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	d, _ := a.Decide("alice", proto.Decision{Session: "s1", Question: "Which date format?", Choice: "ISO 8601", Source: proto.DecisionAgent})
	if _, err := a.Reverse("bob", d.ID, "bob", "use US dates"); !errors.Is(err, ErrNoDecision) {
		t.Fatalf("another principal reversed it: %v", err)
	}
	if _, err := a.Reverse("alice", d.ID, "alice", "  "); err == nil {
		t.Fatal("a reversal with no words")
	}
	r, err := a.Reverse("alice", d.ID, "alice", "use US dates")
	if err != nil || r.Reversed == nil || r.Reversed.By != "alice" || r.Reversed.Words != "use US dates" || r.Reversed.At == "" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := a.Reverse("alice", d.ID, "alice", "again"); err == nil {
		t.Fatal("reversed twice")
	}
	if got, _ := OpenAsks(DirState(dir), dir).Decision("alice", d.ID); got.Reversed == nil {
		t.Fatalf("the reversal is kept: %+v", got)
	}
}

// The decisions live in decisions.json: a dund from before them (its
// asks' index without the field) rewrites plan-asks.json, and the
// decisions are still there after; their ids go on from their own count.
func TestDecisions_OwnFileSurvivesAnOlderDund(t *testing.T) {
	dir := t.TempDir()
	st := DirState(dir)
	a := OpenAsks(st, dir)
	d, err := a.Decide("alice", proto.Decision{Session: "s1", Question: "Which date format?", Choice: "ISO 8601", Source: proto.DecisionAgent})
	if err != nil {
		t.Fatal(err)
	}
	a.Put("alice", proto.StepAsk{Session: "s2", Step: "1", Kind: proto.AskClarify, Question: "cards or a list?"})
	if b, _ := st.ReadState(AsksState); strings.Contains(string(b), d.ID) {
		t.Fatalf("a decision in the asks' index: %s", b)
	}
	// The older dund: its own shape of the index, read and written back.
	var old struct {
		Next int               `json:"next"`
		Asks []json.RawMessage `json:"asks"`
	}
	b, _ := st.ReadState(AsksState)
	if err := json.Unmarshal(b, &old); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(old)
	if err := st.WriteState(AsksState, b); err != nil {
		t.Fatal(err)
	}
	again := OpenAsks(st, dir)
	if got := again.Decisions(); len(got) != 1 || got[0].ID != d.ID {
		t.Fatalf("the decisions after an older dund wrote the index: %+v", got)
	}
	if err := st.WriteState(AsksState, nil); err != nil { // the index gone, its count with it
		t.Fatal(err)
	}
	next, _ := OpenAsks(st, dir).Decide("alice", proto.Decision{Session: "s1", Question: "Tabs or spaces?", Choice: "tabs", Source: proto.DecisionAgent})
	if next.ID == d.ID {
		t.Fatalf("an id given twice: %s", next.ID)
	}
}

// A principal keeps decisionsPerOwner: past it the reversed ones go
// first, then the oldest; another principal's are not touched.
func TestDecisions_CapPerOwner(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	bob, _ := a.Decide("bob", proto.Decision{Session: "b1", Question: "q", Choice: "c", Source: proto.DecisionAgent})
	var ids []string
	for i := 0; i < decisionsPerOwner; i++ {
		d, _ := a.Decide("alice", proto.Decision{Session: "s1", Question: "q", Choice: "c", Source: proto.DecisionAgent})
		ids = append(ids, d.ID)
	}
	if _, err := a.Reverse("alice", ids[10], "alice", "no"); err != nil {
		t.Fatal(err)
	}
	a.Decide("alice", proto.Decision{Session: "s1", Question: "q", Choice: "c", Source: proto.DecisionAgent})
	has := func(id string) bool { _, err := a.Decision("alice", id); return err == nil }
	if has(ids[10]) || !has(ids[0]) {
		t.Fatal("over the cap: the reversed one goes first, not the oldest")
	}
	a.Decide("alice", proto.Decision{Session: "s1", Question: "q", Choice: "c", Source: proto.DecisionAgent})
	if has(ids[0]) || !has(ids[1]) {
		t.Fatal("then the oldest")
	}
	if _, err := a.Decision("bob", bob.ID); err != nil {
		t.Fatalf("another principal's went: %v", err)
	}
}

// A reversal is claimed before its words go: a second is refused while
// the first is on its way and after it holds; a claim given back (the
// words did not go) lets it be asked again.
func TestDecisions_ClaimReversal(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	d, _ := a.Decide("alice", proto.Decision{Session: "s1", Question: "Which date format?", Choice: "ISO 8601", Source: proto.DecisionAgent})
	if _, err := a.ClaimReversal("bob", d.ID); !errors.Is(err, ErrNoDecision) {
		t.Fatalf("another principal's claim: %v", err)
	}
	if _, err := a.ClaimReversal("alice", d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ClaimReversal("alice", d.ID); err == nil || !strings.Contains(err.Error(), "on its way") {
		t.Fatalf("a second while the first is on its way: %v", err)
	}
	a.ReleaseReversal(d.ID)
	if _, err := a.ClaimReversal("alice", d.ID); err != nil {
		t.Fatalf("asked again after the claim was given back: %v", err)
	}
	if _, err := a.Reverse("alice", d.ID, "alice", "use US dates"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ClaimReversal("alice", d.ID); err == nil || !strings.Contains(err.Error(), "reversed already") {
		t.Fatalf("a second after it holds: %v", err)
	}
}

// A question decided for the person, recorded again (pruned again), keeps
// when the call was made and its reversal.
func TestDecisions_RecordedAgainKeepsReversalAndTime(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	first, _ := a.Decide("alice", proto.Decision{Session: "s1", Question: "q", Choice: "cards", Source: proto.DecisionAsk, Ask: "pa1", At: "2026-12-01T10:00:00Z"})
	if _, err := a.Reverse("alice", first.ID, "alice", "a list"); err != nil {
		t.Fatal(err)
	}
	again, _ := a.Decide("alice", proto.Decision{Session: "s1", Question: "q", Choice: "cards", Source: proto.DecisionAsk, Ask: "pa1"})
	got, _ := a.Decision("alice", first.ID)
	if again.ID != first.ID || got.At != "2026-12-01T10:00:00Z" || got.Reversed == nil || got.Reversed.Words != "a list" {
		t.Fatalf("recorded again: %+v", got)
	}
}

// decisions.json lost (gone, or set aside as .bad) gives no id twice: the
// asks' index keeps the same count.
func TestDecisions_IDsNotReusedWhenTheFileIsLost(t *testing.T) {
	for _, lose := range []string{"gone", "bad"} {
		dir := t.TempDir()
		st := DirState(dir)
		a := OpenAsks(st, dir)
		d, _ := a.Decide("alice", proto.Decision{Session: "s1", Question: "q", Choice: "c", Source: proto.DecisionAgent})
		var err error
		if lose == "gone" {
			err = st.WriteState(DecisionsState, nil)
		} else {
			err = st.WriteState(DecisionsState, []byte("{not json"))
		}
		if err != nil {
			t.Fatal(err)
		}
		next, _ := OpenAsks(st, dir).Decide("alice", proto.Decision{Session: "s1", Question: "q", Choice: "c", Source: proto.DecisionAgent})
		if next.ID == d.ID {
			t.Fatalf("%s: id %s given twice", lose, d.ID)
		}
	}
}

// A dropped session's decisions take their claims with them.
func TestDecisions_DropSessionDropsTheClaim(t *testing.T) {
	dir := t.TempDir()
	a := OpenAsks(DirState(dir), dir)
	d, _ := a.Decide("alice", proto.Decision{Session: "s1", Question: "q", Choice: "c", Source: proto.DecisionAgent})
	if _, err := a.ClaimReversal("alice", d.ID); err != nil {
		t.Fatal(err)
	}
	a.DropSession("s1")
	a.mu.Lock()
	claimed := a.reversing[d.ID]
	a.mu.Unlock()
	if claimed {
		t.Fatal("the claim outlived its decision")
	}
}
