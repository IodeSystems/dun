package plansvc

import (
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
