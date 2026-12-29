package dund

import (
	"slices"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// dunctl q's dund half (peer op "query"): your ask's steps, then their
// needs across the person's sessions' plans, read from each sidecar; this
// host's name is this host; an unknown address is refused.
func TestQuery_AskStepsAndNeeds(t *testing.T) {
	svc, _, from := planSvc(t)
	other, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	oses, _ := svc.Get(alice, other)
	writeSidecar(t, oses.workspace, other, xGraph("Write the parser", taskgraph.Todo))
	mine := xGraph("Summary", taskgraph.Todo)
	planfile.SetXNeeds(mine.Nodes[0], []string{other + "#1"})
	writeSidecar(t, from.workspace, from.id, mine)
	got := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{
		{Kind: "request", Words: "sum it up", Message: proto.YourQuote{ID: "m1", At: time.Now(), Text: "sum it up"}, DoneWhen: "the summary is posted"}}})
	yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: got[0].ID, State: "working", Steps: []string{"1"}}}})

	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "query", Text: "ask:" + got[0].ID + "@" + localHostName() + "?depth=1&depsDepth=1"})
	if rep.Error != "" || rep.Query == nil {
		t.Fatalf("%+v", rep)
	}
	var addrs []string
	for _, n := range rep.Query.Nodes {
		addrs = append(addrs, n.Address)
	}
	want := []string{"ask:" + got[0].ID, from.id + "#1", other + "#1"}
	if len(addrs) != 3 || addrs[0] != want[0] || addrs[1] != want[1] || addrs[2] != want[2] || rep.Query.Nodes[2].Title != "Write it" {
		t.Fatalf("nodes %v, want %v", addrs, want)
	}
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "query", Text: "ask:ya99"}); rep.Error != "no ask ya99" {
		t.Fatalf("unknown: %+v", rep)
	}
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "query", Text: "x?filter=1"}); rep.Error == "" {
		t.Fatalf("a param it does not take: %+v", rep)
	}
}

// dunctl q's hierarchy (6a): the chain up from SpawnedBy, as the header,
// for a grandchild; depth=all lists a coordinator's descendants: a spawned
// child, its own child, and a legacy in-process child (<C>.2), found as
// any session is.
func TestQuery_ChainAndDescendants(t *testing.T) {
	svc, _, c := planSvc(t)
	spawn := func(by string) string {
		id, err := svc.Create(alice, t.TempDir(), nil, "")
		if err != nil {
			t.Fatal(err)
		}
		ses, _ := svc.Get(alice, id)
		ses.actMu.Lock()
		ses.spawnedBy = by
		ses.actMu.Unlock()
		return id
	}
	o := spawn(c.id)
	g := spawn(o)
	if err := svc.Send(alice, c.id, proto.NewCommand("", &proto.User{Content: "agent"})); err != nil { // its sub-agent 2
		t.Fatal(err)
	}
	legacy := c.id + ".2"
	waitFor(t, func() bool {
		for _, r := range svc.List(alice) {
			if r.ID == legacy {
				return true
			}
		}
		return false
	})

	// The real sessionTree (plansvc.QueryTree) the query reads: Up and Kids.
	tree := sessionTree{svc, alice}
	if up, ok := tree.Up(g); !ok || up != o {
		t.Fatalf("sessionTree.Up(grandchild) = %q, %v; want %q", up, ok, o)
	}
	if kids := tree.Kids(c.id); !slices.Contains(kids, o) || !slices.Contains(kids, legacy) {
		t.Fatalf("sessionTree.Kids(root) = %v; want %s and %s", kids, o, legacy)
	}

	rep := svc.peerOp(c, nil, proto.PeerRequest{Op: "query", Text: g})
	if rep.Error != "" || rep.Query == nil {
		t.Fatalf("%+v", rep)
	}
	if got, want := rep.Query.Chain, []string{o, c.id, proto.PlanOwnerOf}; !slices.Equal(got, want) {
		t.Fatalf("chain %v, want %v", got, want)
	}
	if rep := svc.peerOp(c, nil, proto.PeerRequest{Op: "query", Text: legacy}); rep.Error != "" || !slices.Equal(rep.Query.Chain, []string{c.id, proto.PlanOwnerOf}) {
		t.Fatalf("the legacy child's chain: %+v", rep)
	}

	rep = svc.peerOp(c, nil, proto.PeerRequest{Op: "query", Text: c.id + "?depth=all"})
	if rep.Error != "" || rep.Query == nil {
		t.Fatalf("%+v", rep)
	}
	if !slices.Equal(rep.Query.Chain, []string{proto.PlanOwnerOf}) {
		t.Fatalf("the root's chain %v", rep.Query.Chain)
	}
	var addrs []string
	for _, n := range rep.Query.Nodes {
		addrs = append(addrs, n.Address)
		if n.State == "gone" {
			t.Errorf("%s: gone", n.Address)
		}
	}
	if want := []string{c.id, legacy, o, g}; !slices.Equal(addrs, want) {
		t.Fatalf("nodes %v, want %v", addrs, want)
	}
	edges := map[string]bool{}
	for _, e := range rep.Query.Edges {
		edges[e.From+" "+e.Kind+" "+e.To] = true
	}
	for _, e := range []string{c.id + " contains " + o, c.id + " contains " + legacy, o + " contains " + g} {
		if !edges[e] {
			t.Errorf("no edge %q in %v", e, rep.Query.Edges)
		}
	}
}
