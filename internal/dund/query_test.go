package dund

import (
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
