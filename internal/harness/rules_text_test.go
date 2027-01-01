package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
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
	h.cfg.SessionFile = testSessionFile(t, t.TempDir())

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

// Holding the session's instructions at session/new writes no transcript
// entry. session/new waits on holdRules (internal/acp/server.go), which
// sends only a ControlCmd "rules-text" (server.go:286); the engine
// answers it with harness.SetRuleText (cmd/dun/engine.go:869), which
// writes only the .context-files.json sidecar. A KindUser entry there
// would make sesslist (internal/sesslist/sesslist.go:343-345) report
// Last and SessionAskedIn true for a never-written session, defeating
// hostmodel.notAsked in the two-source derivation after a reload.
// This test pins the negative: after SetRuleText there is no transcript
// file at all, so both readers stay empty; a real KindUser entry then
// flips both, so the negative is not a reader that never fires.
func TestSetRuleTextWritesNoTranscriptEntry(t *testing.T) {
	ws := t.TempDir()
	dir := t.TempDir()
	h := rulesHarness(t, ws)
	sf := filepath.Join(dir, "n1.jsonl")
	h.cfg.SessionFile = sf
	if err := h.SetRuleText("follow the session instructions"); err != nil {
		t.Fatal(err)
	}
	if f := loadSwitchFile(h.switchFile(rulesKind, mcpserver.ScopeSession)); f.Text != "follow the session instructions" {
		t.Fatalf("sidecar: %+v", f)
	}
	if _, err := os.Stat(sf); !os.IsNotExist(err) {
		t.Fatalf("SetRuleText created a transcript file %s (err=%v)", sf, err)
	}
	if SessionAskedIn(dir, "n1") {
		t.Error("SessionAskedIn true after SetRuleText alone")
	}
	if got := ReadSessionTail(dir, "n1").Ask; got != "" {
		t.Errorf("ReadSessionTail Ask %q after SetRuleText alone, want empty", got)
	}
	// Control: a real KindUser entry flips both readers.
	line, err := json.Marshal(agent.Entry{Kind: agent.KindUser, Content: "first words"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sf, append(line, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if !SessionAskedIn(dir, "n1") {
		t.Error("SessionAskedIn false after a KindUser entry")
	}
	if got := ReadSessionTail(dir, "n1").Ask; got != "first words" {
		t.Errorf("ReadSessionTail Ask %q after a KindUser entry, want %q", got, "first words")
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
	h.cfg.SessionFile = testSessionFile(t, t.TempDir())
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
