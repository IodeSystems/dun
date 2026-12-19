package main

import (
	"os"
	"strings"
	"testing"
)

func TestPersonaText(t *testing.T) {
	got, err := personaText("---\nname: lenny\ntools: Read, Write\nmodel: sonnet\n---\n\nYou are **Lenny**.\n\n---\nA rule below.\n")
	if err != nil || got != "You are **Lenny**.\n\n---\nA rule below.\n" {
		t.Fatalf("got %q %v", got, err)
	}
	for _, bad := range []string{"You are Lenny.\n", "---\nname: x\n"} {
		if _, err := personaText(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The repository's personas strip to their text, the frontmatter's
// settings gone and the persona's first words first.
func TestPersonaText_TheAgents(t *testing.T) {
	for _, n := range []string{"lenny", "george", "ives"} {
		b, err := os.ReadFile("../../.claude/agents/" + n + ".md")
		if err != nil {
			t.Fatal(err)
		}
		got, err := personaText(string(b))
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		if strings.Contains(got, "\ntools:") || strings.Contains(got, "\nmodel:") || !strings.HasPrefix(got, "You are") {
			t.Errorf("%s: %q…", n, got[:min(len(got), 80)])
		}
		if !strings.Contains(string(b), got) {
			t.Errorf("%s: not word for word", n)
		}
	}
}
