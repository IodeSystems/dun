package harness

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// askPlanFixture starts a harness with one ordinary step, then folds an
// ask into the plan (the fold's ask node, proto.AskTag). It returns the
// harness, the ordinary step's id and the ask node's id.
func askPlanFixture(t *testing.T) (*Harness, string, string) {
	t.Helper()
	h := startSettle(t, &scriptRunner{}, "", noSettleFire)
	var first string
	if err := h.planEdit(func(g *taskgraph.Graph) error {
		n, err := g.Add(taskgraph.Node{Title: "build", DoneWhen: "`true` passes"})
		if err != nil {
			return err
		}
		first = n.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	h.planAsk(context.Background(), foldAsk{id: "m1", text: "which color?"})
	g := h.currentPlan()
	ask := askNode(g)
	if ask == nil {
		t.Fatalf("store holds no ask node:\n%s", planfile.Show(g))
	}
	if !proto.IsAskNode(ask.Details) {
		t.Fatalf("ask node is not tagged: %+v", ask)
	}
	return h, first, ask.ID
}

func fileSteps(t *testing.T, h *Harness) *taskgraph.Graph {
	t.Helper()
	b, err := os.ReadFile(h.planPath())
	if err != nil {
		t.Fatal(err)
	}
	g, probs := planfile.Parse(string(b))
	if len(probs) > 0 {
		t.Fatalf("plan file does not parse: %v\n%s", probs, b)
	}
	return g
}

func stepIDs(g *taskgraph.Graph) []string {
	var out []string
	for _, n := range g.Nodes {
		out = append(out, n.ID)
	}
	return out
}

// The plan file holds every step the store holds, an ask step included:
// a fold's ask node is written to the store, so the file an agent edits
// must hold it too.
func TestPlanFile_HoldsEveryStoreStepIncludingAskNode(t *testing.T) {
	parallel(t)
	h, first, askID := askPlanFixture(t)
	store := h.currentPlan()
	file := fileSteps(t, h)
	if len(file.Nodes) != len(store.Nodes) {
		t.Fatalf("file holds %v, store holds %v:\n%s", stepIDs(file), stepIDs(store), planfile.Show(store))
	}
	for _, n := range store.Nodes {
		if file.Get(n.ID) == nil {
			t.Fatalf("store step %s (%q) missing from plan file: file %v, store %v", n.ID, n.Title, stepIDs(file), stepIDs(store))
		}
	}
	if file.Get(askID) == nil || file.Get(first) == nil {
		t.Fatalf("file steps %v: want ordinary step %s and ask step %s", stepIDs(file), first, askID)
	}
	// The ask step in the file is the ask step in the store, not a stub.
	if got := file.Get(askID); got.Title != store.Get(askID).Title || !proto.IsAskNode(got.Details) {
		t.Fatalf("file ask step %+v differs from store ask step %+v", got, store.Get(askID))
	}
}

// dunctl plan show and the plan file report the same steps, an ask
// step included: neither surface hides a step the other reports.
func TestPlanSurfaces_AgreeOnStepsIncludingAskNode(t *testing.T) {
	parallel(t)
	h, _, askID := askPlanFixture(t)
	show := planfile.Show(h.currentPlan())
	file := fileSteps(t, h)
	// Every id plan show lists is in the file, and every file step is
	// listed by plan show (the "Plan:" header and "Ready:" line are not
	// steps; step lines are "<id> [<box>] <title>").
	for _, line := range strings.Split(show, "\n") {
		id, _, _ := strings.Cut(line, " ")
		if id == "" || id == "Plan:" || id == "Ready:" {
			continue
		}
		if file.Get(id) == nil {
			t.Fatalf("plan show reports step %s, plan file does not: file %v\nshow:\n%s", id, stepIDs(file), show)
		}
	}
	if !strings.Contains(show, askID) {
		t.Fatalf("plan show does not report ask step %s:\n%s", askID, show)
	}
	for _, n := range file.Nodes {
		if !strings.Contains(show, n.ID+" [") {
			t.Fatalf("plan file holds step %s, plan show does not:\n%s", n.ID, show)
		}
	}
}
