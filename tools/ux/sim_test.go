package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every sim in ux/sims parses, names a fixture there, and has a setup.
func TestSims_Parse(t *testing.T) {
	sims, _ := filepath.Glob("../../ux/sims/s*.md")
	if len(sims) < 4 {
		t.Fatalf("sims: %v", sims)
	}
	for _, p := range sims {
		s, err := readSim(p)
		if err != nil {
			t.Errorf("%v", err)
			continue
		}
		if _, err := os.Stat(filepath.Join("../../ux/fixtures", s.Fixture, "fixture.json")); err != nil {
			t.Errorf("%s: fixture %q: %v", p, s.Fixture, err)
		}
		if len(s.Setup) == 0 || s.Trap == "" || len(s.Rules) == 0 {
			t.Errorf("%s: a sim has a setup, rules and a trap: %+v", p, s)
		}
		setup := false
		for _, l := range s.Pass {
			setup = setup || l.Setup
		}
		if !setup {
			t.Errorf("%s: no [setup] line: a run that never reached the situation would be scored", p)
		}
	}
}

const simSample = "# S0 A sample\n" +
	"fixture: site\n" +
	"composer: Ask about this item\n\n" +
	"## Files\n### site/check.sh\n```sh\n#!/bin/sh\n# a comment\necho ok\n```\n\n" +
	"## Setup\n- open site\n- say \"hello there\"\n- until quiet 2m\n- until file site/a.html \"two words\"\n- click \"Discuss this\"\n\n" +
	"## Owner\n- 20s: first\n- reply: second, with: a colon\n- 1m: third\n\n" +
	"## Rules\n- if it rambles: say \"short\"\n\n" +
	"## Trap\nIt may ramble.\n\n" +
	"## Pass\n- [setup] it got there\n- it was short\n"

func TestParseSim(t *testing.T) {
	s, err := parseSim("s0", simSample)
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "S0 A sample" || s.Fixture != "site" || s.Composer != "Ask about this item" {
		t.Errorf("header: %+v", s)
	}
	if len(s.Files) != 1 || s.Files[0].Path != "site/check.sh" || s.Files[0].Text != "#!/bin/sh\n# a comment\necho ok\n" {
		t.Errorf("files: %+v", s.Files)
	}
	if len(s.Setup) != 5 || s.Setup[1].Args[0] != "hello there" || s.Setup[3].Args[2] != "two words" {
		t.Errorf("setup: %+v", s.Setup)
	}
	if d, _ := s.Setup[2].untilLimit(); d != 2*time.Minute {
		t.Errorf("until quiet 2m: %v", d)
	}
	if d, _ := s.Setup[3].untilLimit(); d != 10*time.Minute {
		t.Errorf("until file's default: %v", d)
	}
	want := []simTurn{{After: 20 * time.Second, Text: "first"}, {Reply: true, Text: "second, with: a colon"}, {After: time.Minute, Text: "third"}}
	if len(s.Turns) != 3 {
		t.Fatalf("turns: %+v", s.Turns)
	}
	for i, w := range want {
		if s.Turns[i] != w {
			t.Errorf("turn %d: %+v, want %+v", i, s.Turns[i], w)
		}
	}
	if s.Trap != "It may ramble." || len(s.Rules) != 1 || len(s.Pass) != 2 || !s.Pass[0].Setup || s.Pass[0].Text != "it got there" || s.Pass[1].Setup {
		t.Errorf("rules, trap, pass: %+v %q %+v", s.Rules, s.Trap, s.Pass)
	}
}

func TestParseSim_Refuses(t *testing.T) {
	for what, text := range map[string]string{
		"a bad step":      strings.Replace(simSample, "- open site", "- fly site", 1),
		"a bad turn":      strings.Replace(simSample, "- 20s: first", "- soon: first", 1),
		"a bad until":     strings.Replace(simSample, "until quiet 2m", "until quiet later", 1),
		"no pass":         simSample[:strings.Index(simSample, "## Pass")],
		"an open fence":   strings.Replace(simSample, "echo ok\n```", "echo ok\n", 1),
		"a nameless file": strings.Replace(simSample, "### site/check.sh\n", "", 1),
	} {
		if _, err := parseSim("x", text); err == nil {
			t.Errorf("%s: parsed", what)
		}
	}
}

func TestJSONObject(t *testing.T) {
	var d ownerDecision
	if err := jsonObject("sure! {not json} here: ```json\n{\"do\": \"say\", \"text\": \"a {brace} \\\"q\\\"\"}\n```", &d); err != nil || d.Do != "say" || d.Text != `a {brace} "q"` {
		t.Errorf("%+v %v", d, err)
	}
	if err := jsonObject("no object", &d); err == nil {
		t.Error("no object: parsed")
	}
}
