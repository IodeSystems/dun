package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every intent claim cites the design text it comes from, every blind
// run's claim is about a node of its graph, and every finding on a node
// names its claim and its evidence (TestGraphs_CheckAgainstTheRepo checks
// the findings as artifacts). A missing finding not yet resolved is logged
// here; bin/graph-view --intent fails on it.
func TestIntent_EveryClaimCitesItsSource(t *testing.T) {
	root, gs := graphsIn(t)
	if _, err := os.Stat(filepath.Join(root, intentDir)); err != nil {
		t.Skip("no " + intentDir)
	}
	errs, open := checkIntent(root, intentDir, gs)
	for _, e := range errs {
		t.Error(e)
	}
	t.Logf("%d missing findings not resolved (bin/graph-view --intent fails on them)", len(open))
}

// The check catches a claim with no source, lines past the file's end, a
// blind claim on no node, and a missing finding no one resolved.
func TestIntent_CatchesAnUncitedClaimAndAnOpenFinding(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docs/asks.md", "one\ntwo\nthree\n")
	write(intentDir+"/g.yaml", `name: g
kind: area
scope: s
written_by: w
claims:
  - {id: g.1, text: cited, source: {file: docs/asks.md, lines: "1-2"}}
  - {id: g.2, text: not cited}
  - {id: g.3, text: past the end, source: [{file: docs/asks.md, lines: "9"}]}
gaps: []
`)
	write(intentDir+"/blind/g.1.yaml", `graph: g
run: 1
claims:
  - {id: b1, node: n, text: on a node}
  - {id: b2, node: nowhere, text: on no node}
`)
	g := &Graph{Name: "g", Nodes: []Node{{ID: "n", Artifacts: []Artifact{
		{Type: "finding", Finding: "missing", Target: intentDir + "/g.yaml#g.1", Title: "open"},
		{Type: "finding", Finding: "missing", Target: intentDir + "/g.yaml#g.1", Title: "settled", Resolved: "built in abc123"},
	}}}}
	errs, open := checkIntent(root, intentDir, []*Graph{g})
	all := strings.Join(errs, "\n")
	for _, want := range []string{"claim g.2: no source", "claim g.3: docs/asks.md has 4 lines, not 9", `has no node "nowhere"`} {
		if !strings.Contains(all, want) {
			t.Errorf("no error %q in:\n%s", want, all)
		}
	}
	if strings.Contains(all, "claim g.1") {
		t.Errorf("a cited claim failed:\n%s", all)
	}
	if len(open) != 1 || !strings.Contains(open[0], "g/n: open") {
		t.Errorf("open findings = %v, want the one not resolved", open)
	}

	c := &checker{root: root, files: map[string]string{}}
	c.artifact(g, "g/n", Artifact{Type: "finding", Finding: "missing", Target: intentDir + "/g.yaml#g.9", Title: "t", Relevance: "r", Implies: "i"}, false)
	c.artifact(g, "g/n", Artifact{Type: "finding", Finding: "extra", Target: intentDir + "/blind/g.1.yaml#b1", Title: "t", Relevance: "r", Implies: "i", Evidence: Sources{{File: "docs/asks.md"}}}, false)
	got := strings.Join(c.errs, "\n")
	if !strings.Contains(got, `has no claim "g.9"`) || !strings.Contains(got, "a finding has its evidence") {
		t.Errorf("a finding on no claim and with no evidence passed:\n%s", got)
	}
	if strings.Contains(got, "b1") {
		t.Errorf("a well-formed extra finding failed:\n%s", got)
	}
}
