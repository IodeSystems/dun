package plansvc

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// queryPlans: coordinator C's plan (step 1, step 2 needs 1 and O#1,
// delegated to O), owner O's plan (step 1, step 2 needs 1), and D's,
// which needs C#2; your ask ya3 on C's step 2, plan ask pa67 on D's step 1.
func queryPlans() ([]PlanNow, func(string) (QueryAsk, bool)) {
	c := &taskgraph.Graph{Goal: "Ship it", Nodes: []*taskgraph.Node{
		{ID: "1", Title: "Write it", Status: taskgraph.Done},
		{ID: "2", Title: "Review it", Status: taskgraph.Doing, Needs: []string{"1"}},
	}}
	planfile.SetMeta(c.Nodes[1], planfile.MetaDelegate, "O")
	planfile.SetXNeeds(c.Nodes[1], []string{"O#1"})
	o := &taskgraph.Graph{Goal: "Review", Nodes: []*taskgraph.Node{
		{ID: "1", Title: "Read", Status: taskgraph.Todo},
		{ID: "2", Title: "Say", Status: taskgraph.Todo, Needs: []string{"1"}},
	}}
	d := &taskgraph.Graph{Goal: "Announce", Nodes: []*taskgraph.Node{{ID: "1", Title: "Post", Status: taskgraph.Todo}}}
	planfile.SetXNeeds(d.Nodes[0], []string{"C#2", "gone#4"})
	asks := map[string]QueryAsk{
		"ya3":  {Session: "C", Steps: []string{"2"}, Title: "ship the parser", State: "working"},
		"pa67": {Session: "D", Steps: []string{"1"}, Title: "Post it?", State: "open"},
	}
	return []PlanNow{{ID: "C", Graph: c}, {ID: "O", Graph: o}, {ID: "D", Graph: d}},
		func(id string) (QueryAsk, bool) { a, ok := asks[id]; return a, ok }
}

func q(t *testing.T, addr string) proto.QueryResult {
	t.Helper()
	plans, asks := queryPlans()
	a, err := proto.ParseAddress(addr)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Query(plans, asks, nil, a)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func addrs(r proto.QueryResult) string {
	var out []string
	for _, n := range r.Nodes {
		out = append(out, n.Address)
	}
	return strings.Join(out, " ")
}

// depth follows containment (an ask's steps, a delegated step's owner's
// steps, a session's steps); depsDepth follows needs from every node
// reached, own and across plans; a need whose plan is gone is a node,
// gone.
func TestQuery_DepthAndDepsDepth(t *testing.T) {
	if r := q(t, "ask:pa67"); addrs(r) != "ask:pa67" || r.Nodes[0].Title != "Post it?" || len(r.Edges) != 0 {
		t.Fatalf("alone: %+v", r)
	}
	if r := q(t, "ya3?depth=1"); addrs(r) != "ask:ya3 C#2" {
		t.Fatalf("depth 1: %+v", r)
	}
	r := q(t, "ask:ya3?depth=2&depsDepth=2")
	if addrs(r) != "ask:ya3 C#2 O#1 O#2 C#1" {
		t.Fatalf("depth 2, depsDepth 2: %s", addrs(r))
	}
	want := `ask:ya3 · working · ship the parser
C#2 · doing · Review it
O#1 · todo · Read
O#2 · todo · Say
C#1 · done · Write it
ask:ya3 contains C#2
C#2 contains O#1
C#2 contains O#2
C#2 needs C#1
C#2 needs O#1
O#2 needs O#1`
	if got := QueryText(r); got != want {
		t.Fatalf("text:\n%s\nwant:\n%s", got, want)
	}
	if r := q(t, "D#1?depsDepth=3"); addrs(r) != "D#1 C#2 gone#4 C#1 O#1" || r.Nodes[2].State != "gone" {
		t.Fatalf("needs across plans: %s %+v", addrs(r), r.Nodes)
	}
	if r := q(t, "O?depth=1"); addrs(r) != "O O#1 O#2" || r.Nodes[0].Kind != proto.QuerySession || r.Nodes[0].Title != "Review" {
		t.Fatalf("a session: %+v", r)
	}
}

// What is not there, or not here, is refused with why.
func TestQuery_Refused(t *testing.T) {
	plans, asks := queryPlans()
	for addr, want := range map[string]string{
		"ask:ya9":  "no ask ya9",
		"X#1":      "no session X",
		"C#9":      `"Ship it" has no step 9`,
		"C#1@hz":   "another host",
		"claude:a": "no session claude:a",
	} {
		a, err := proto.ParseAddress(addr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Query(plans, asks, nil, a); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", addr, err, want)
		}
	}
}

// fakeTree: C spawned O, O spawned G; K has no plan; L's parent is gone.
type fakeTree map[string]string

func (f fakeTree) Up(id string) (string, bool) { p, ok := f[id]; return p, ok }

// Facts: O works step C#1, has spent $0.25, asks, and reported; the rest
// idle roots' or briefs'.
func (f fakeTree) Facts(id string) proto.SessionFacts {
	if id == "O" {
		v := 0.25
		return proto.SessionFacts{Run: "busy", Work: "step C#1", Spent: &v, Asks: []string{"ask:pa1 which port?"}, Report: "the parser is in"}
	}
	return proto.SessionFacts{Run: "idle"}
}

func (f fakeTree) Kids(id string) []string {
	var out []string
	for _, k := range []string{"O", "G", "K", "L"} {
		if f[k] == id {
			out = append(out, k)
		}
	}
	return out
}

// The hierarchy from SpawnedBy (6a): the chain up, the person last, is
// the header; a session contains its children; depth=all reaches every
// level; a session with no plan is no "gone" node.
func TestQueryTree(t *testing.T) {
	plans, asks := queryPlans()
	tree := fakeTree{"C": "", "O": "C", "G": "O", "K": "C", "L": "X", "D": proto.PlanOwnerOf}
	run := func(addr string) proto.QueryResult {
		a, err := proto.ParseAddress(addr)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Query(plans, asks, tree, a)
		if err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
		return r
	}
	if r := run("G"); strings.Join(r.Chain, " ") != "O C you" || !strings.HasPrefix(QueryText(r), "up: O › C › you\nG") {
		t.Fatalf("G: %v\n%s", r.Chain, QueryText(r))
	}
	if r := run("L"); strings.Join(r.Chain, " ") != "X you" {
		t.Fatalf("L, its parent gone: %v", r.Chain)
	}
	if r := run("D#1"); strings.Join(r.Chain, " ") != "you" {
		t.Fatalf("a step's chain is its plan's: %v", r.Chain)
	}
	if r := run("ask:ya3"); r.Chain != nil {
		t.Fatalf("an ask has no chain: %v", r.Chain)
	}
	r := run("C?depth=all")
	if got := addrs(r); got != "C C#1 C#2 O K O#1 O#2 G" {
		t.Fatalf("C?depth=all: %s", got)
	}
	for _, n := range r.Nodes {
		if n.State == "gone" {
			t.Errorf("%s: gone", n.Address)
		}
	}
	if r := run("C?depth=1"); addrs(r) != "C C#1 C#2 O K" {
		t.Fatalf("C?depth=1: %s", addrs(r))
	}
	// A session's facts (6f): each session node carries them, the text
	// prints them on its line and under it; a step carries none.
	for _, n := range r.Nodes {
		if (n.Kind == proto.QuerySession) != (n.Session != nil) {
			t.Errorf("%s (%s): facts %+v", n.Address, n.Kind, n.Session)
		}
	}
	txt := QueryText(r)
	for _, want := range []string{"\nO · Review · busy · step C#1 · $0.25\n  asks ask:pa1 which port?\n  report: the parser is in\n", "\nK · idle\n"} {
		if !strings.Contains(txt, want) {
			t.Errorf("no %q in:\n%s", want, txt)
		}
	}
}
