package harness

import (
	"regexp"
	"testing"
)

// The desk reads a child's id from `dunctl agent run`'s answer
// (desk/src/plans/askcall.ts spawnOfCall, this same pattern) to draw its
// card under the call; desk/src/plans/subcards.test.tsx uses this same
// line. A rewording fails here, not silently in the desk.
func TestStartedChild_TheDeskReadsItsID(t *testing.T) {
	desk := regexp.MustCompile(`Started child \S+ \(([^)\s]+)\)`) // askcall.ts spawnOfCall's
	got := startedChild("tests", "s1.2") + " on step 2: a session of its own."
	if want := "Started child tests (s1.2) on step 2: a session of its own."; got != want {
		t.Fatalf("startedChild: %q, the desk's test uses %q", got, want)
	}
	if m := desk.FindStringSubmatch(got); m == nil || m[1] != "s1.2" {
		t.Fatalf("the desk's pattern reads %v from %q, want s1.2", m, got)
	}
}
