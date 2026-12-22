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
		if g.Kind == "structure" {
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
		if g.Name == "desk-structure" {
			base = g
		}
	}
	ch := *base
	ch.Nodes = nil
	for _, n := range base.Nodes {
		switch n.ID {
		case "ItemDiscussion":
			n.Summary = "changed"
		case "EditorTile":
			continue
		}
		ch.Nodes = append(ch.Nodes, n)
	}
	ch.Nodes = append(ch.Nodes, Node{ID: "FileDiscuss", Kind: "component", Title: "t", Summary: "s", Status: "added"})
	ch.Edges = nil
	for _, e := range base.Edges {
		if e.From != "EditorTile" && e.To != "EditorTile" {
			ch.Edges = append(ch.Edges, e)
		}
	}
	ch.Edges = append(ch.Edges, Edge{From: "FileDiscuss", To: "ItemDiscussion", Kind: "uses", Status: "added"})
	d := diff(base, &ch, gs)
	st := map[string]string{}
	for _, n := range d.Graph.Nodes {
		st[n.ID] = n.Status
	}
	if st["ItemDiscussion"] != "changed" || st["EditorTile"] != "removed" || st["FileDiscuss"] != "added" || st["App"] != "current" {
		t.Fatalf("statuses: %v", st)
	}
	flows := map[string]bool{}
	for _, x := range d.Touched {
		flows[x.Flow] = true
	}
	for _, f := range []string{"flow-discuss-artifact-old", "flow-discuss-artifact-asks", "flow-finished-ask-old"} {
		if !flows[f] {
			t.Errorf("%s is not among the flows touched: %v", f, d.Touched)
		}
	}
	if flows["flow-new-ask-asks"] {
		t.Errorf("flow-new-ask-asks touched: %v", d.Touched)
	}
}

// The page builds with every graph and its data, and the viewer's own
// files are the template and mermaid beside it.
func TestBuild_WritesOnePage(t *testing.T) {
	root, gs := graphsIn(t)
	page, err := build(root, t.TempDir(), gs, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<script src="mermaid.min.js">`, `"desk-structure"`, `"flow-approve-proposal-asks"`, `Scenario: Approve it`} {
		if !strings.Contains(string(page), want) {
			t.Errorf("the page has no %s", want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "tools/graphview/view.html")); err != nil {
		t.Fatal(err)
	}
}
