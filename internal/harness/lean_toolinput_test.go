package harness

import (
	"strings"
	"testing"
)

// TestPlanEdit_ToleratesWhitespaceDifferences is the spec's proof: a
// plan-file edit whose old-string differs from the file only by internal
// line whitespace applies at the whitespace-matching location; different
// words are rejected with the miss hint; two matching locations are
// rejected.
func TestPlanEdit_ToleratesWhitespaceDifferences(t *testing.T) {
	const path = "plan.md"

	// A file line indented with a tab matches an old-string indented with a
	// space: the splice lands at the tab-indented line's location.
	cur := "step 1 [x]\n\tindented line\nstep 2 [ ]\n"
	got, err := replaceOnceWS(cur, " indented line", "    replaced line", path)
	if err != nil {
		t.Fatalf("tab vs space: %v", err)
	}
	if want := "step 1 [x]\n    replaced line\nstep 2 [ ]\n"; got != want {
		t.Errorf("tab vs space: %q", got)
	}

	// Runs of internal spaces in the file match the old-string's single
	// spaces (and vice versa).
	cur = "a  b  c\nother\n"
	got, err = replaceOnceWS(cur, "a b c", "x", path)
	if err != nil {
		t.Fatalf("internal spaces: %v", err)
	}
	if want := "x\nother\n"; got != want {
		t.Errorf("internal spaces: %q", got)
	}
	cur = "a b c\nother\n"
	got, err = replaceOnceWS(cur, "a  b  c", "x", path)
	if err != nil {
		t.Fatalf("internal spaces reversed: %v", err)
	}
	if want := "x\nother\n"; got != want {
		t.Errorf("internal spaces reversed: %q", got)
	}

	// Trailing whitespace in the file is tolerated by an old-string without it.
	cur = "anchor   \nnext\n"
	got, err = replaceOnceWS(cur, "anchor\nnext", "anchor2\nnext", path)
	if err != nil {
		t.Fatalf("trailing spaces: %v", err)
	}
	if want := "anchor2\nnext\n"; got != want {
		t.Errorf("trailing spaces: %q", got)
	}

	// Different words: no match, and the error carries the miss hint.
	if _, err = replaceOnceWS(cur, "totally different words\n", "x", path); err == nil {
		t.Fatal("different words: wanted an error")
	} else if !strings.Contains(err.Error(), "plan.md") {
		t.Errorf("different words: hint names the path: %v", err)
	}

	// Two matching locations: ambiguous, rejected.
	cur = "twice here\ntwice here\n"
	if _, err = replaceOnceWS(cur, "twice here", "once", path); err == nil {
		t.Fatal("ambiguous: wanted an error")
	} else if !strings.Contains(err.Error(), "2 times") {
		t.Errorf("ambiguous: hint names the count: %v", err)
	}
}
