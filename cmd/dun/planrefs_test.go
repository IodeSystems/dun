package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// The production link resolves needs on other plans' steps: the plan goes
// out as plan_refs, and dund's resolved plan comes back; a reply with no
// plan (an older dund) is an error, as is dund's refusal.
func TestPeerLinkResolveRefs(t *testing.T) {
	wire := newPeerWire()
	link := newPeerLink(&emitter{w: wire})
	g := &taskgraph.Graph{Goal: "sum", Nodes: []*taskgraph.Node{{ID: "1", Title: "Sum", Status: taskgraph.Todo, DoneWhen: "true",
		Meta: map[string]string{planfile.MetaXNeeds: "parser#3"}}}}
	go func() {
		req := <-wire.reqs
		var in taskgraph.Graph
		if req.Op != "plan_refs" || req.Refs == nil || json.Unmarshal(req.Refs.Graph, &in) != nil || planfile.XNeeds(in.Get("1"))[0] != "parser#3" {
			link.reply(proto.PeerReply{RID: req.RID, Error: "bad request"})
			return
		}
		planfile.SetXNeeds(in.Get("1"), []string{"20261217-150405#3"})
		planfile.SetXState(in.Get("1"), "20261217-150405#3", planfile.XState{Title: "Parser", State: planfile.XWaiting})
		b, _ := json.Marshal(in)
		link.reply(proto.PeerReply{RID: req.RID, Graph: b})
	}()
	got, err := link.ResolveRefs(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if st, ok := planfile.XStateOf(got.Get("1"), "20261217-150405#3"); !ok || st.Title != "Parser" {
		t.Fatalf("%+v", got.Get("1").Meta)
	}
	go answerPeer(link, wire, proto.PeerReply{})
	if _, err := link.ResolveRefs(context.Background(), g); err == nil || !strings.Contains(err.Error(), "older dund") {
		t.Fatalf("no plan back: %v", err)
	}
	go answerPeer(link, wire, proto.PeerReply{Error: `step 1 needs parser#3: no plan "parser"`})
	if _, err := link.ResolveRefs(context.Background(), g); err == nil || !strings.Contains(err.Error(), "no plan") {
		t.Fatalf("refused: %v", err)
	}
}
