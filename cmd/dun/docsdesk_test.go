package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDocsLeadWithTheDeskAndMarkTheTUIDeprecated pins the reader's entry
// point: README's "How to use dun" leads with the desk (`dun-acp serve` on
// a local origin) ahead of any TUI instruction, marks the TUI deprecated
// where it is introduced, and still documents it as working. It also
// checks docs/dun-acp.md carries the same local-origin serve and
// deprecation marking, and that neither doc tells the reader the desk is
// unavailable or the TUI is the recommended way. Reorder the section, drop
// the deprecation, or flip a recommendation and this fails.

// docsDeskRepoRoot walks up from the test's cwd (cmd/dun) to the
// checkout's root.
func docsDeskRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "Makefile")); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no checkout root (go.mod + Makefile) above " + dir)
		}
		dir = parent
	}
}

func docsDeskRead(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// docsDeskSection returns the body of the `## heading` section, up to the
// next `## ` heading (or EOF).
func docsDeskSection(t *testing.T, doc, heading string) string {
	t.Helper()
	start := strings.Index(doc, "## "+heading+"\n")
	if start < 0 {
		t.Fatalf("no `## %s` section", heading)
	}
	rest := doc[start+len("## "+heading)+1:]
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

func TestDocsLeadWithTheDeskAndMarkTheTUIDeprecated(t *testing.T) {
	root := docsDeskRepoRoot(t)
	readme := docsDeskRead(t, root, "README.md")
	dunACP := docsDeskRead(t, root, "docs/dun-acp.md")

	// README: the entry point leads with the desk, on a local origin.
	sec := docsDeskSection(t, readme, "How to use dun")
	lower := strings.ToLower(sec)
	desk := strings.Index(sec, "dun-acp serve")
	if desk < 0 {
		t.Fatal("README's 'How to use dun' never names `dun-acp serve`")
	}
	if !strings.Contains(sec, "http://127.0.0.1:7477") {
		t.Error("README's 'How to use dun' does not give the local origin http://127.0.0.1:7477")
	}
	if !strings.Contains(lower, "no relay") || !strings.Contains(lower, "special domain") {
		t.Error("README's 'How to use dun' does not say local use needs no relay or special domain name")
	}
	if i := strings.Index(lower, "recommended"); i < 0 || i > desk {
		t.Error("README's 'How to use dun' does not call the desk the recommended way before the serve command")
	}

	// README: the TUI is introduced only after the desk, marked
	// deprecated, and still documented as working.
	tui := strings.Index(sec, "TUI")
	if tui < 0 {
		t.Fatal("README's 'How to use dun' never introduces the TUI")
	}
	if tui < desk {
		t.Error("README's 'How to use dun' introduces the TUI before the desk's `dun-acp serve`")
	}
	deprecated := strings.Index(lower, "deprecated")
	if deprecated < 0 || deprecated <= tui || deprecated-tui > 200 {
		t.Errorf("the TUI is not marked deprecated at its introduction in 'How to use dun' (TUI at %d, deprecated at %d)", tui, deprecated)
	}
	if i := strings.Index(lower[tui:], "still works"); i < 0 {
		t.Error("README's 'How to use dun' does not say the deprecated TUI still works")
	}
	if strings.Contains(readme, "the DEFAULT") {
		t.Error("README still calls the interactive UI 'the DEFAULT'")
	}

	// docs/dun-acp.md: same local-origin serve and deprecation marking.
	if !strings.Contains(dunACP, "dun-acp serve") || !strings.Contains(dunACP, "127.0.0.1:7477") {
		t.Error("docs/dun-acp.md does not name `dun-acp serve` on 127.0.0.1:7477")
	}
	dLower := strings.ToLower(dunACP)
	dTUI := strings.Index(dLower, "the tui is deprecated")
	if dTUI < 0 {
		t.Fatal("docs/dun-acp.md never marks the TUI deprecated")
	}
	if !strings.Contains(dLower[dTUI:], "still works") {
		t.Error("docs/dun-acp.md does not say the deprecated TUI still works")
	}

	// Absence case: no doc tells the reader the desk is unavailable or
	// that the TUI is the recommended/default way.
	absent := []*regexp.Regexp{
		regexp.MustCompile(`(?i)desk is (not )?unavailable`),
		regexp.MustCompile(`(?i)desk is not (ready|available)`),
		regexp.MustCompile(`(?i)desk[^.\n]{0,30}\bunavailable\b`),
		regexp.MustCompile(`(?i)the TUI is (the )?(recommended|default)\b`),
		regexp.MustCompile(`(?i)\bTUI\b[^.\n]{0,40}\brecommended\b`),
		regexp.MustCompile(`(?i)\brecommended\b[^.\n]{0,40}\bTUI\b`),
		regexp.MustCompile(`(?i)use the TUI (instead|first|as (the )?(default|recommended))`),
	}
	for _, name := range []struct {
		name, doc string
	}{{"README.md", readme}, {"docs/dun-acp.md", dunACP}} {
		for _, re := range absent {
			if loc := re.FindStringIndex(name.doc); loc != nil {
				t.Errorf("%s says %q, which contradicts the desk-first, TUI-deprecated ordering", name.name, name.doc[loc[0]:loc[1]])
			}
		}
	}
}
