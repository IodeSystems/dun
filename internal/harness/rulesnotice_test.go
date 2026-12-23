package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A sub-agent with its rules off is told its workspace's rules files, and
// to read them unless its brief says otherwise (Carl 2026-12-10); with its
// rules on, or none in its workspace, nothing is said.
func TestRulesNotice(t *testing.T) {
	parallel(t)
	testUserHome(t)
	ws := t.TempDir()
	child := &Harness{cfg: Config{Workspace: ws, NoWorkspaceRules: true}}
	if got := rulesNotice(child); got != "" {
		t.Errorf("no rules files: %q", got)
	}
	for _, f := range []string{"AGENTS.md", "CLAUDE.md"} {
		if err := os.WriteFile(filepath.Join(ws, f), []byte("# rules\nuse tabs\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := rulesNotice(child)
	for _, want := range []string{"[rules]", filepath.Join(ws, "AGENTS.md"), filepath.Join(ws, "CLAUDE.md"), "unless your brief says otherwise"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	child.cfg.NoWorkspaceRules = false
	if got := rulesNotice(child); got != "" {
		t.Errorf("rules on, already in its prompt: %q", got)
	}
}
