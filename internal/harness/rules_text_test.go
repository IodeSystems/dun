package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// TestRulesText_SurvivesCompaction is the composition of the session-scope
// rule text: the bridge holds it (SetRuleText, the sidecar the session
// arrived with), and every rules block renders it into the system prompt —
// before and after the session grows, which is what compaction does to a
// first-prompt prefix, and on a resumed session (a new harness on the same
// session file). A session with no text rules renders the layers exactly as
// a session without a sidecar; clearing the text takes it out.
func TestRulesText_SurvivesCompaction(t *testing.T) {
	home := userHome(t)
	ws := t.TempDir()
	writeRule(t, filepath.Join(home, "AGENTS.md"), "user rules")
	writeRule(t, filepath.Join(ws, "AGENTS.md"), "project rules")
	h := rulesHarness(t, ws)
	h.cfg.SessionFile = filepath.Join(t.TempDir(), "s.jsonl")

	// The session arrives with instructions (ACP systemPrompt, append): the
	// bridge holds them at session scope, in the sidecar.
	if err := h.SetRuleText("follow the session instructions"); err != nil {
		t.Fatal(err)
	}
	if f := loadSwitchFile(h.switchFile(rulesKind, mcpserver.ScopeSession)); f.Text != "follow the session instructions" {
		t.Fatalf("sidecar: %+v", f)
	}

	// Every request renders them, with the files' rules kept.
	block, _, _ := h.rulesBlock(false)
	for _, in := range []string{"## Session rules (session instructions)", "follow the session instructions", "user rules", "project rules"} {
		if !strings.Contains(block, in) {
			t.Fatalf("first request lacks %q:\n%s", in, block)
		}
	}
	// A later request, after the session has grown (what compaction does to
	// a prefix): the block re-reads the sidecar, so the text is still there.
	if err := os.WriteFile(h.cfg.SessionFile, []byte(strings.Repeat(`{"x":1}`+"\n", 2000)), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _, _ := h.rulesBlock(false); !strings.Contains(b, "follow the session instructions") {
		t.Fatalf("later request lost the text:\n%s", b)
	}

	// A resume: a new harness on the same session file reads the sidecar.
	h2 := rulesHarness(t, ws)
	h2.cfg.SessionFile = h.cfg.SessionFile
	if b, _, _ := h2.rulesBlock(false); !strings.Contains(b, "follow the session instructions") {
		t.Fatalf("resume lost the text:\n%s", b)
	}

	// No text rules: the block is exactly the session without a sidecar's.
	h3 := rulesHarness(t, ws)
	h3.cfg.SessionFile = filepath.Join(t.TempDir(), "t.jsonl")
	b3, _, _ := h3.rulesBlock(false)
	h4 := rulesHarness(t, ws)
	b4, _, _ := h4.rulesBlock(false)
	if b3 != b4 {
		t.Errorf("text-less session differs:\n%s\n---\n%s", b3, b4)
	}
	if strings.Contains(b3, "Session rules") {
		t.Errorf("text-less session rendered a session section:\n%s", b3)
	}

	// Clearing it takes it out.
	if err := h2.SetRuleText(""); err != nil {
		t.Fatal(err)
	}
	if b, _, _ := h2.rulesBlock(false); strings.Contains(b, "follow the session instructions") || b != b4 {
		t.Errorf("cleared text still rendered:\n%s", b)
	}
}

// The session's text is not copied when a root file switched on says the
// same (whitespace aside), and it stands on its own once that root is
// switched off: switching a file off never takes the session's text with
// it.
func TestRulesText_DuplicateOfARootFile(t *testing.T) {
	userHome(t)
	ws := t.TempDir()
	writeRule(t, filepath.Join(ws, "AGENTS.md"), "project rules\n")
	h := rulesHarness(t, ws)
	h.cfg.SessionFile = filepath.Join(t.TempDir(), "s.jsonl")
	if err := h.SetRuleText("project rules"); err != nil {
		t.Fatal(err)
	}
	if b, _, _ := h.rulesBlock(false); strings.Contains(b, "## Session rules") {
		t.Fatalf("text the same as a root file's was copied:\n%s", b)
	}
	var root string
	for _, d := range h.loadRules().Roots {
		if !d.Session {
			root = d.Name
		}
	}
	if root == "" {
		t.Fatal("no root file loaded")
	}
	if err := h.editSwitchFile(rulesKind, mcpserver.ScopeSession, func(f *SwitchFile) {
		if f.On == nil {
			f.On = map[string]bool{}
		}
		f.On[root] = false
	}); err != nil {
		t.Fatal(err)
	}
	if b, _, _ := h.rulesBlock(false); !strings.Contains(b, "## Session rules") || !strings.Contains(b, "project rules") {
		t.Fatalf("the root switched off took the session's text with it:\n%s", b)
	}
}
