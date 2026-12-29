package proto

import (
	"encoding/json"
	"testing"
)

// ParseChildSession is the one read of a session id's shape (6a).
func TestParseChildSession(t *testing.T) {
	if p, n, ok := ParseChildSession(ChildSession("2026-1", 3)); !ok || p != "2026-1" || n != 3 {
		t.Errorf("ParseChildSession = %q %d %v", p, n, ok)
	}
	for _, id := range []string{"s1", "a.b", "a.0", "a.", ".1", "x.1.2", "dun#3.5", "a/b.1", "a@hz.1"} {
		if _, _, ok := ParseChildSession(id); ok {
			t.Errorf("ParseChildSession(%q): a sub-agent", id)
		}
	}
}

// A session row's parent crosses the wire as SpawnedBy, a hosted
// sub-agent's too; "parent" is written for older readers; a row from an older dund ("parent" only) loads its SpawnedBy
// from its id.
func TestSessionSummaryParentRoundTrip(t *testing.T) {
	for _, in := range []SessionSummary{
		{ID: "s1"},
		{ID: "o1", SpawnedBy: "s1"},
		{ID: "o2", SpawnedBy: PlanOwnerOf},
		{ID: "s1.2", SpawnedBy: "s1", Agent: 2, Title: "Write the parser", OldParent: "s1"},
	} {
		b, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]any
		if err := json.Unmarshal(b, &raw); err != nil {
			t.Fatal(err)
		}
		if got, _ := raw["parent"].(string); got != in.OldParent {
			t.Errorf("%s: wire parent %q, want %q (for older readers)", in.ID, got, in.OldParent)
		}
		var out SessionSummary
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		if out.ID != in.ID || out.SpawnedBy != in.SpawnedBy || out.Agent != in.Agent || out.Title != in.Title || out.OldParent != in.OldParent {
			t.Errorf("round trip %+v, want %+v", out, in)
		}
	}
	// An older dund's hosted row: "parent", no spawned_by.
	var old SessionSummary
	if err := json.Unmarshal([]byte(`{"id":"s1.3","parent":"s1","agent":3}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.SpawnedBy != "s1" || old.Agent != 3 {
		t.Errorf("older dund's row: %+v", old)
	}
	// A row naming its spawner keeps it, whatever its id's shape.
	var owner SessionSummary
	if err := json.Unmarshal([]byte(`{"id":"s1.4","spawned_by":"o9"}`), &owner); err != nil {
		t.Fatal(err)
	}
	if owner.SpawnedBy != "o9" || owner.Agent != 0 {
		t.Errorf("a row with its SpawnedBy: %+v", owner)
	}
}

func TestLoadChildRow(t *testing.T) {
	by, n := "", 0
	LoadChildRow("live-1.2", &by, &n)
	if by != "live-1" || n != 2 {
		t.Errorf("an older row: %q %d", by, n)
	}
	by, n = "", 0
	LoadChildRow("live-1", &by, &n)
	if by != "" || n != 0 {
		t.Errorf("a root: %q %d", by, n)
	}
}
