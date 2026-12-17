package dund

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/tasksvc"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// writeSidecar writes session id's plan sidecar, as its engine does.
func writeSidecar(t *testing.T, ws, id string, g *taskgraph.Graph) {
	t.Helper()
	f := harness.PlanFile(harness.SessionFile(ws, id))
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := plansvc.WriteFile(f, plansvc.Data{Graph: *g}); err != nil {
		t.Fatal(err)
	}
}

func xGraph(goal string, st taskgraph.Status) *taskgraph.Graph {
	n := &taskgraph.Node{ID: "1", Title: "Write it", Status: st, DoneWhen: "true"}
	if st == taskgraph.Done {
		n.Account = "go test ./parser passes"
	}
	return &taskgraph.Graph{Goal: goal, Nodes: []*taskgraph.Node{n}}
}

// The real host: dund's sessions' plans (dundPlans, an owner's queued plan
// too) resolve a need by the title's slug (peer op plan_refs), and a plan
// event syncs it: the other step's close is told to the dependent's engine
// (the control plan-xneed) and wakes it with the account (the scheduler),
// once. The plan list shows the need and what the plan waits on.
func TestPlanNeeds_ResolveAndWake(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	other, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	oses, _ := svc.Get(alice, other)
	writeSidecar(t, oses.workspace, other, xGraph("Write the parser", taskgraph.Todo))

	// A spawned owner's plan is one too (its engine's sidecar: planOpen's
	// goal is "ship it").
	folder := t.TempDir()
	rep := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: folder})
	if !testwait.Within(10*time.Second, func() bool { return kickedOff(sp, rep.ID) }) {
		t.Fatal("no kickoff")
	}
	planOpen(t, folder, rep.ID)
	found := map[string]bool{}
	for _, p := range (dundPlans{svc}).PlansOf(alice) {
		found[p.ID] = p.Graph != nil
	}
	if !found[other] || !found[rep.ID] {
		t.Fatalf("plans: %v", found)
	}

	mine := xGraph("Summary", taskgraph.Todo)
	planfile.SetXNeeds(mine.Nodes[0], []string{"write-the-parser#1", "ship-it#1"})
	b, _ := json.Marshal(mine)
	r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_refs", Refs: &proto.PlanRefsReq{Graph: b}})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	var got taskgraph.Graph
	if err := json.Unmarshal(r.Graph, &got); err != nil {
		t.Fatal(err)
	}
	if refs := planfile.XNeeds(got.Get("1")); !slices.Equal(refs, []string{other + "#1", rep.ID + "#1"}) {
		t.Fatalf("resolved: %v", refs)
	}
	bad, _ := json.Marshal(&taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "1", Title: "x", Status: taskgraph.Todo, DoneWhen: "x",
		Meta: map[string]string{planfile.MetaXNeeds: "nope#1"}}}})
	if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_refs", Refs: &proto.PlanRefsReq{Graph: bad}}); !strings.Contains(r.Error, `no plan "nope"`) {
		t.Fatalf("an unknown plan: %+v", r)
	}
	writeSidecar(t, from.workspace, from.id, &got)
	if p, ok := openPlan(svc, from.id); !ok || p.WaitingOn != "Write the parser" || len(p.Steps[0].XNeeds) != 2 || p.Steps[0].XNeeds[0].State != planfile.XWaiting {
		t.Fatalf("listed: %+v", p)
	}

	// The other step closes; its engine's plan event is the trigger.
	writeSidecar(t, oses.workspace, other, xGraph("Write the parser", taskgraph.Done))
	oses.track(proto.NewEvent(&proto.Plan{}))
	waitRecord(t, sp, "control "+from.id+": plan-xneed")
	word := waitRecord(t, sp, "waking notice "+from.id+": [dun] ")
	if !strings.Contains(word, `"Write the parser" step 1 (Write it) is done, which your step 1 needs`) || !strings.Contains(word, "go test ./parser passes") {
		t.Fatalf("word: %q", word)
	}
	svc.planXSync(alice)
	if !testwait.Within(5*time.Second, func() bool {
		b, _ := svc.xneeds.State.ReadState(tasksvc.XNeedsState)
		return strings.Contains(string(b), "met")
	}) {
		t.Fatal("the delivery is not kept")
	}
	n := 0
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "control "+from.id+": plan-xneed") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("delivered %d times", n)
	}
}

// A spawn whose plan needs a step dund does not know is refused before
// the owner is made.
func TestPlanNeeds_SpawnRefusesAnUnknownNeed(t *testing.T) {
	planCaps(t, 3, 0)
	svc, _, from := planSvc(t)
	req := proto.PlanSpawnReq{Folder: t.TempDir(), Until: "plan turns 20",
		Text: "# Plan: x\n\n## 1 [ ] Sum\nneeds: nope#1\ndone when: `true`\n"}
	if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &req}); !strings.Contains(r.Error, `no plan "nope"`) {
		t.Fatalf("%+v", r)
	}
	if _, err := svc.CreateTask(t.Context(), alice, tasksvc.CreateOpts{TaskSpec: tasksvc.TaskSpec{Title: "x"}, Folder: t.TempDir(), For: "2"}); err == nil ||
		!strings.Contains(err.Error(), "--for N") {
		t.Fatalf("for, from the person's tools: %v", err)
	}
}
