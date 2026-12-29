package harness

import (
	"strings"
	"testing"
)

// oneLine is what stops a child's 30k-line answer from becoming the parent's
// context window by accident.
func TestOneLine_FlattensAndClips(t *testing.T) {
	parallel(t)
	got := oneLine("first\n\n   second\tthird   ", 100)
	if got != "first second third" {
		t.Errorf("whitespace should collapse, got %q", got)
	}
	if got := oneLine(strings.Repeat("x", 50), 10); len([]rune(got)) != 11 || !strings.HasSuffix(got, "…") {
		t.Errorf("long text must be clipped and marked, got %q", got)
	}
}
