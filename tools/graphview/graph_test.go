package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// graphsIn are docs/graphs/*.yaml, read.
func graphsIn(t *testing.T) (string, []*Graph) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	paths, _ := filepath.Glob(filepath.Join(root, "docs/graphs/*.yaml"))
	sub, _ := filepath.Glob(filepath.Join(root, "docs/graphs/*/*.yaml")) // the graph system's own (docs/graphs/graphview/)
	for _, p := range sub {
		if filepath.Base(filepath.Dir(p)) != "intent" { // not graphs: the intent check's (intent_test.go)
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		t.Fatal("no docs/graphs/*.yaml")
	}
	gs, err := loadAll(paths)
	if err != nil {
		t.Fatal(err)
	}
	return root, gs
}

// The graphs cannot rot silently: every cited file and symbol exists, every
// reference resolves, every flow is its feature's specs and its goal's
// script, step for step.
func TestGraphs_CheckAgainstTheRepo(t *testing.T) {
	root, gs := graphsIn(t)
	for _, e := range check(root, gs, false) {
		t.Error(e)
	}
}

// Every flow edge's label is the visible name of what the trial pressed at
// that step, when the trial that walked it is on this machine (bin/ux-desk
// trial; docs/graphs/README.md "Renders and trials").
func TestGraphs_LabelsAreTheTrialsVisibleText(t *testing.T) {
	_, gs := graphsIn(t)
	errs, missing := checkTrials(gs)
	for _, e := range errs {
		t.Error(e)
	}
	if len(missing) > 0 {
		t.Logf("trials not on this machine, not checked: %s", strings.Join(missing, "; "))
	}
}

func TestCheck_CatchesARottedCitation(t *testing.T) {
	root, gs := graphsIn(t)
	var st *Graph
	for _, g := range gs {
		if g.structural() && !g.top() {
			st = g
		}
	}
	bad := *st
	bad.Nodes = append([]Node(nil), st.Nodes...)
	bad.Nodes[0].Source = []Cite{{File: "desk/src/App.tsx", Symbol: "NoSuchComponent"}}
	errs := check(root, []*Graph{&bad}, false)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "defines no NoSuchComponent") {
		t.Fatalf("a symbol that is not there is not caught: %v", errs)
	}
}

func TestSlug_IsGitHubs(t *testing.T) {
	for h, want := range map[string]string{
		"The Asks view: contexts, asks and the agent chain (Carl 2026-12-21)": "the-asks-view-contexts-asks-and-the-agent-chain-carl-2026-12-21",
		"dun-acp: closing a session's window hides it":                        "dun-acp-closing-a-sessions-window-hides-it",
	} {
		if got := slug(h); got != want {
			t.Errorf("slug(%q) = %q, want %q", h, got, want)
		}
	}
}

// The diff marks what was added, removed and changed, and names the flows a
// structure change reaches through what serves them.
func TestDiff_MarksAndTouches(t *testing.T) {
	_, gs := graphsIn(t)
	var base *Graph
	for _, g := range gs {
		if g.Name == "desk-discuss" {
			base = g
		}
	}
	ch := *base
	ch.Nodes = nil
	for _, n := range base.Nodes {
		switch n.ID {
		case "ItemDiscussion":
			n.Summary = "changed"
		case "svcDiscuss":
			continue
		}
		ch.Nodes = append(ch.Nodes, n)
	}
	ch.Nodes = append(ch.Nodes, Node{ID: "FileDiscuss", Kind: "component", Title: "t", Summary: "s", Status: "added"})
	ch.Edges = nil
	for _, e := range base.Edges {
		if e.From != "svcDiscuss" && e.To != "svcDiscuss" {
			ch.Edges = append(ch.Edges, e)
		}
	}
	ch.Edges = append(ch.Edges, Edge{From: "FileDiscuss", To: "ItemDiscussion", Kind: "uses", Status: "added"})
	d := diff(base, &ch, gs)
	st := map[string]string{}
	for _, n := range d.Graph.Nodes {
		st[n.ID] = n.Status
	}
	if st["ItemDiscussion"] != "changed" || st["svcDiscuss"] != "removed" || st["FileDiscuss"] != "added" || st["discussStore"] != "current" {
		t.Fatalf("statuses: %v", st)
	}
	flows := map[string]bool{}
	for _, x := range d.Touched {
		flows[x.Flow] = true
	}
	for _, f := range []string{"flow-discuss-artifact-old", "flow-approve-proposal-old"} {
		if !flows[f] {
			t.Errorf("%s is not among the flows touched: %v", f, d.Touched)
		}
	}
	if flows["flow-new-ask-old"] {
		t.Errorf("flow-new-ask-old touched: %v", d.Touched)
	}
}

// The page builds with every graph and its data, and the viewer's own
// files are the template and mermaid beside it.
func TestBuild_WritesOnePage(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the whole graph page (20-25 s alone): not in -short")
	}
	root, gs := graphsIn(t)
	page, err := build(root, t.TempDir(), gs, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<script src="mermaid.min.js">`, `"desk"`, `"desk-chat"`, `"flow-approve-proposal-old"`, `Scenario: Approve it`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("the page has no %s", want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "tools/graphview/view.html")); err != nil {
		t.Fatal(err)
	}
}

// Inside an area, an edge is a fact, not a claim: an import, a call in the
// file or package, a route the desk names, or a wire it cites stands
// behind each one (tools/graphview code.go). The imports between nodes
// that no edge draws are logged, not failed.
func TestAreas_EveryEdgeHasCodeBehindIt(t *testing.T) {
	if testing.Short() {
		t.Skip("reads the code behind every edge (20-25 s alone): not in -short")
	}
	root, gs := graphsIn(t)
	backed, unbacked, undrawn := facts(root, gs)
	for _, f := range unbacked {
		t.Errorf("drawn, with no import, call, route or wire behind it: %s", f)
	}
	if len(backed) < 50 {
		t.Errorf("only %d edges checked against the code", len(backed))
	}
	for _, f := range undrawn {
		t.Logf("imported, not drawn: %s", f)
	}
}

// An area is one screen (about 20 nodes, guidelines/design-review.md), and
// its seams' contracts are what it crosses: each operation is used by a
// file of the area's nodes, and each edge into a neighbour reaches a node
// whose file a contract entry cites.
func TestAreas_OneScreenAndContractsAreWhatTheyCross(t *testing.T) {
	root, gs := graphsIn(t)
	for _, e := range seamFacts(root, gs) {
		t.Error(e)
	}
	for _, g := range gs {
		if g.Kind != "area" {
			continue
		}
		own := 0
		for _, n := range g.Nodes {
			if n.Kind != "area" {
				own++
			}
		}
		if own > 20 {
			t.Errorf("%s: %d nodes, more than one screen (20)", g.Name, own)
		}
	}
}
