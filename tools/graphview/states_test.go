package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every screen state names the states it is rendered from, a typical one
// among them, and each names a fixture that is in ux/fixtures.
func TestStates_EveryScreenStateHasOneOnAFixtureThatExists(t *testing.T) {
	root, gs := graphsIn(t)
	n := 0
	for _, g := range gs {
		for _, nd := range g.Nodes {
			if nd.Kind != "screen-state" || !g.desk() {
				continue
			}
			n++
			where := g.Name + "/" + nd.ID
			if len(nd.States) == 0 {
				t.Errorf("%s: no states", where)
				continue
			}
			typical := false
			for _, st := range nd.States {
				typical = typical || st.Variant == "typical"
				if _, err := os.Stat(filepath.Join(root, "ux/fixtures", st.Fixture, "fixture.json")); err != nil {
					t.Errorf("%s: state %s names fixture %q, which is not in ux/fixtures", where, st.Variant, st.Fixture)
				}
			}
			if !typical {
				t.Errorf("%s: no typical state", where)
			}
		}
	}
	if n == 0 {
		t.Fatal("no screen states in docs/graphs")
	}
}

// Every artifact on every node says how it bears on the node and what it
// implies for it: one without both is noise.
func TestArtifacts_EverySaysItsRelevanceAndWhatItImplies(t *testing.T) {
	_, gs := graphsIn(t)
	for _, g := range gs {
		for _, nd := range g.Nodes {
			if len(nd.Artifacts) == 0 && nd.Kind != "area" { // an area node's are its graph's
				t.Errorf("%s/%s: no artifacts", g.Name, nd.ID)
			}
			for _, a := range nd.Artifacts {
				if strings.TrimSpace(a.Relevance) == "" || strings.TrimSpace(a.Implies) == "" {
					t.Errorf("%s/%s: artifact %q has no relevance or no implies", g.Name, nd.ID, a.Title)
				}
			}
		}
	}
}

// check catches a state on a fixture that is not there, and an artifact
// with no implies.
func TestCheck_CatchesAMissingFixtureAndAnArtifactWithoutImplies(t *testing.T) {
	root, gs := graphsIn(t)
	var flow *Graph
	for _, g := range gs {
		if g.Kind == "flow" {
			flow = g
			break
		}
	}
	bad := *flow
	bad.Nodes = append([]Node(nil), flow.Nodes...)
	bad.Nodes[0].States = []State{{Fixture: "no-such-fixture", Variant: "typical", Select: map[string]string{"view": flow.View}}}
	bad.Nodes[1].Artifacts = []Artifact{{Type: "doc", Target: "docs/asks.md", Title: "asks", Relevance: "it bears"}}
	all := append(withStructure(gs, &bad), &bad)
	errs := strings.Join(check(root, all, false), "\n")
	if !strings.Contains(errs, "no fixture ux/fixtures/no-such-fixture") {
		t.Errorf("a missing fixture is not caught:\n%s", errs)
	}
	if !strings.Contains(errs, "what it implies for it") {
		t.Errorf("an artifact with no implies is not caught:\n%s", errs)
	}
}

// A chain's states render along one replay, a machine a size, a shot at
// each state; a state that is not a chain's is a job of the fixture's
// machine. A chain whose replays do not go on from each other is refused.
func TestPlan_ChainsShootAlongOneReplay(t *testing.T) {
	sel := map[string]string{"view": "asks", "context": "site", "panel": "new-ask"}
	g := &Graph{Name: "flow-x", Kind: "flow", Nodes: []Node{
		{ID: "list", Kind: "screen-state", States: []State{{Fixture: "site", Variant: "typical", Select: map[string]string{"view": "asks"}}}},
		{ID: "fresh", Kind: "screen-state", States: []State{{Fixture: "site", Variant: "typical", Select: sel, Chain: "c"}}},
		{ID: "typed", Kind: "screen-state", States: []State{{Fixture: "site", Variant: "typical", Select: sel, Chain: "c", Replay: []string{"click Message", "type hi"}}}},
	}}
	boots, errs := plan([]*Graph{g}, nil)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	if len(boots) != 3 { // the fixture's machine, and the chain's at each size
		t.Fatalf("machines: %d, want 3", len(boots))
	}
	if b := boots[0]; b.Name != "site" || len(b.Jobs) != 2 || b.Jobs[0].Out != "flow-x/list/typical-1440x900.png" {
		t.Errorf("the fixture's machine: %+v", b)
	}
	c := boots[1]
	want := []string{"shot flow-x/fresh/typical-1440x900.png", "click Message", "type hi", "shot flow-x/typed/typical-1440x900.png"}
	if c.Name != "c-1440x900" || len(c.Jobs) != 1 || strings.Join(c.Jobs[0].Replay, "|") != strings.Join(want, "|") {
		t.Errorf("the chain's machine: %+v", c)
	}
	if !strings.Contains(c.Jobs[0].Hash, "%22panel%22%3A%22new-ask%22") {
		t.Errorf("the chain's address does not carry its selection: %s", c.Jobs[0].Hash)
	}
	g.Nodes[2].States[0].Replay = []string{"type hi"}
	g.Nodes[1].States[0].Replay = []string{"click Message"}
	if _, errs := plan([]*Graph{g}, nil); len(errs) == 0 {
		t.Error("a chain whose replays do not go on from each other is not refused")
	}
	if boots, _ := plan([]*Graph{g}, []string{"flow-x/list"}); len(boots) != 1 || len(boots[0].Jobs) != 2 {
		t.Errorf("-only flow-x/list draws more than its node: %+v", boots)
	}
}
