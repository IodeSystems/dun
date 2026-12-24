package planfile

import (
	"slices"
	"strings"
	"testing"
)

const lowPlan = "# Plan: Pricing\n\n" +
	"## 1 [ ] Add the Team tier\ndone when: `true`\n\n" +
	"## 2 [ ] Fix the date stamp\npriority: low\nfrom: m-41\nwhy: stamp.sh prints day and month swapped\nfiles: site/stamp.sh\ndone when: `true`\n"

// A step of low priority keeps its field and its context through a write,
// is not ready to start on its own though nothing blocks it, and a step
// that comes to need it raises it to normal priority, once.
func TestPriority_LowIsNotStartedUntilANeedRaisesIt(t *testing.T) {
	g, probs := Parse(lowPlan)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	low := g.Get("2")
	if !IsLow(low) || !OpenLow(low) || Meta(low, MetaFrom) != "m-41" {
		t.Fatalf("%+v", low.Meta)
	}
	if md := Markdown(g); !strings.Contains(md, "priority: low\n") || !strings.Contains(md, "from: m-41\n") {
		t.Fatalf("written:\n%s", md)
	}
	if r := Ready(g); !slices.Equal(r, []string{"1"}) {
		t.Fatalf("ready %v: a low-priority step waits for the person, a need or its start", r)
	}
	if r := Raise(g); len(r) != 0 {
		t.Fatalf("nothing needs it: %v", r)
	}
	if _, err := Add(g, "Add a prices-as-of line", "", []string{"2"}, "`true`", "", ""); err != nil {
		t.Fatal(err)
	}
	r := Raise(g)
	if len(r) != 1 || r[0] != (Raised{Step: "2", Title: "Fix the date stamp", By: "3"}) {
		t.Fatalf("raised %v", r)
	}
	if IsLow(g.Get("2")) || Meta(g.Get("2"), MetaWhy) == "" {
		t.Fatalf("raised to normal, its context kept: %+v", g.Get("2").Meta)
	}
	if r := Ready(g); !slices.Contains(r, "2") {
		t.Fatalf("ready %v", r)
	}
	if r := Raise(g); len(r) != 0 {
		t.Fatalf("raised once: %v", r)
	}
	// A low step needing another low one raises nothing; RaiseStep (another
	// plan's need) raises an open low step and nothing else.
	g, _ = Parse(lowPlan + "\n## 3 [ ] Tidy\npriority: low\nneeds: 2\ndone when: `true`\n")
	if r := Raise(g); len(r) != 0 {
		t.Fatalf("a low step's need raises nothing: %v", r)
	}
	if !RaiseStep(g, "2") || IsLow(g.Get("2")) || RaiseStep(g, "2") || RaiseStep(g, "1") {
		t.Fatal("RaiseStep")
	}
}
