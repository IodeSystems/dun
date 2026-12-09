package memory

import (
	"strings"
	"testing"
)

// The where question: three options, project recommended; an option (with
// or without a note) is a scope, anything else is the person's own words
// and no scope.
func TestWhere_OptionsAndAnswers(t *testing.T) {
	opts, rec := WhereOptions()
	if len(opts) != 3 || len(rec) != 1 || rec[0] != WhereProject {
		t.Fatalf("options %q, recommended %q", opts, rec)
	}
	for ans, want := range map[string][2]string{
		WhereSession:                       {ScopeSession, ""},
		"Yes, for this project":            {ScopeProject, ""},
		WhereEverywhere + " — all of them": {ScopeGlobal, "all of them"},
		"actually, don't":                  {"", "actually, don't"},
	} {
		if sc, note := ParseWhere(ans); sc != want[0] || note != want[1] {
			t.Errorf("ParseWhere(%q) = %q, %q; want %q, %q", ans, sc, note, want[0], want[1])
		}
	}
	if q := WhereQuestion("I want  terse\nanswers"); !strings.Contains(q, "I want terse answers") || !strings.Contains(q, "everywhere") {
		t.Errorf("question %q", q)
	}
	if !AsksToRemember("Remember I want terse answers.") || AsksToRemember("I remember that bug") {
		t.Error("AsksToRemember")
	}
}
