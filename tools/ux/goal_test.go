package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every goal in ux/goals parses, names a fixture there, and has a script
// for the desk ("old") whose every line is a browser command, and none for
// the Asks view, which is gone (docs/notes/desk-asks.md phase g): the
// scripts are the harness's own test (bin/ux-desk trial --script).
func TestGoals_ParseWithADeskScript(t *testing.T) {
	goals, _ := filepath.Glob("../../ux/goals/*.md")
	if len(goals) < 4 {
		t.Fatalf("goals: %v", goals)
	}
	for _, p := range goals {
		b, _ := os.ReadFile(p)
		g, err := parseGoal(string(b))
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if _, err := os.Stat(filepath.Join("../../ux/fixtures", g.Fixture, "fixture.json")); err != nil {
			t.Errorf("%s: fixture %q: %v", p, g.Fixture, err)
		}
		s := g.Scripts["old"]
		if len(s) < 2 || s[0] != "look" {
			t.Errorf("%s: script old: %q", p, s)
		}
		for _, l := range s {
			if !trialCommands[strings.Fields(l)[0]] {
				t.Errorf("%s: %q is no command", p, l)
			}
		}
		if _, ok := g.Scripts["asks"]; ok {
			t.Errorf("%s: a script for the Asks view, which is gone", p)
		}
	}
}

// Prose in a script is not a command; a check is "- what: `command`".
func TestParseGoal_ProseAndChecks(t *testing.T) {
	g, err := parseGoal(("# Do a thing\nfixture: site\n\n## Task\n\nDo it.\n\n## Checks\n\n- it is done: `screen \"done\"`\n\n## Script: old\n\nThe old view needs two steps.\n\nlook\nclick \"Go\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if g.Title != "Do a thing" || g.Task != "Do it." || g.Fixture != "site" || len(g.Checks) != 1 || g.Checks[0].Command != `screen "done"` {
		t.Errorf("parsed: %+v", g)
	}
	if s := g.Scripts["old"]; len(s) != 2 || s[1] != `click "Go"` {
		t.Errorf("script: %q", s)
	}
}
