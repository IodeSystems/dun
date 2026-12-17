package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// DUN_WORKSPACE_RULES=0: the workspace's files are out of the block, the
// user's stay, and /rules says so.
func TestWorkspaceRules_Off(t *testing.T) {
	home := userHome(t)
	ws := t.TempDir()
	writeRule(t, filepath.Join(home, "CLAUDE.md"), "u-claude")
	writeRule(t, filepath.Join(ws, "AGENTS.md"), "p-agents")
	if b := loadRulesAdded(ws, true, false, nil).render(RulesFull, ""); !strings.Contains(b, "u-claude") || strings.Contains(b, "p-agents") {
		t.Errorf("workspace off:\n%s", b)
	}
	h := rulesHarness(t, ws)
	if b, _, _ := h.rulesBlock(false); !strings.Contains(b, "p-agents") {
		t.Errorf("on, block:\n%s", b)
	}
	h.cfg.NoWorkspaceRules = true
	if b, _, _ := h.rulesBlock(false); strings.Contains(b, "p-agents") || !strings.Contains(b, "u-claude") {
		t.Errorf("off, block:\n%s", b)
	}
	if st := h.RulesStatus(); !strings.Contains(st, "workspace files: off (DUN_WORKSPACE_RULES=0)") {
		t.Errorf("off, status:\n%s", st)
	}
	h.cfg.NoUserRules = true
	if b, _, _ := h.rulesBlock(false); b != "" {
		t.Errorf("both off, block:\n%s", b)
	}
}

func TestProfileWanted(t *testing.T) {
	const v, td = ProfileVanilla, ProfileTaskDriver
	for _, c := range []struct {
		name          string
		profSet       bool
		prof          string
		envProf, conf string
		want          string // the profile; "" an error
		asked         bool
	}{
		{name: "nothing: vanilla", want: v},
		{name: "the person's default", conf: "task-driver", want: td},
		{name: "a bad person's default", conf: "x"},
		{name: "DUN_PROFILE over the default", envProf: " Vanilla ", conf: "task-driver", want: v, asked: true},
		{name: "DUN_PROFILE default is vanilla", envProf: "default", want: v, asked: true},
		{name: "DUN_PROFILE lean is gone", envProf: "lean", asked: true},
		{name: "DUN_PROFILE legacy is gone", envProf: "legacy", asked: true},
		{name: "--profile over env", profSet: true, prof: "task-driver", envProf: "vanilla", want: td, asked: true},
		{name: "--profile bad", profSet: true, prof: "x", asked: true},
	} {
		got, asked, err := ProfileWanted(c.profSet, c.prof, c.envProf, c.conf)
		if (err != nil) != (c.want == "") || got != c.want || asked != c.asked {
			t.Errorf("%s: got %q asked=%v err=%v", c.name, got, asked, err)
		}
	}
}

// The profile is kept in the session's meta: a new session takes what was
// asked, a resume keeps its own and says so when another was asked.
func TestProfileFor_FixedPerSession(t *testing.T) {
	testHome(t)
	root := t.TempDir()
	file, id := NewSessionFile(root)
	if p, note, err := ProfileFor(root, id, file, ProfileTaskDriver, true); err != nil || p != ProfileTaskDriver || note != "" {
		t.Fatalf("new session: %q %q %v", p, note, err)
	}
	if m := LoadSessionMeta(root, id); m.Profile != ProfileTaskDriver {
		t.Fatalf("not saved: %+v", m)
	}
	if err := os.WriteFile(file, []byte(`{"x":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, note, err := ProfileFor(root, id, file, ProfileVanilla, false); err != nil || p != ProfileTaskDriver || note != "" {
		t.Errorf("resume, not asked: %q %q %v", p, note, err)
	}
	if p, note, err := ProfileFor(root, id, file, ProfileVanilla, true); err != nil || p != ProfileTaskDriver || !strings.Contains(note, "not applied") {
		t.Errorf("resume, other asked: %q %q %v", p, note, err)
	}
	// The worktree's save keeps it (main.go loads, then sets the tree).
	meta := LoadSessionMeta(root, id)
	meta.WorktreePath = "/x"
	_ = SaveSessionMeta(root, id, meta)
	if LoadSessionMeta(root, id).Profile != ProfileTaskDriver {
		t.Error("lost on a worktree save")
	}
}

// Old metas: "default" (every meta from 2026-12-09 to 2026-12-17, with its
// lean: true) and none (before) resume as vanilla and gain the name; one
// whose profile has gone resumes as vanilla, said.
func TestProfileFor_OldMetas(t *testing.T) {
	testHome(t)
	root := t.TempDir()
	file, id := NewSessionFile(root)
	if err := os.WriteFile(file, []byte(`{"x":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, old := range []string{`{"profile":"default","lean":true}`, `{"lean":true}`, `{}`} {
		if err := os.WriteFile(MetaFile(root, id), []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		if p, note, err := ProfileFor(root, id, file, ProfileTaskDriver, false); err != nil || p != ProfileVanilla || note != "" {
			t.Errorf("%s: %q %q %v", old, p, note, err)
		}
		if b, _ := os.ReadFile(MetaFile(root, id)); string(b) != `{"profile":"vanilla"}` {
			t.Errorf("%s after: %s", old, b)
		}
	}
	_ = SaveSessionMeta(root, id, SessionMeta{Profile: "gone"})
	if p, note, err := ProfileFor(root, id, file, ProfileVanilla, false); err != nil || p != ProfileVanilla || !strings.Contains(note, "gone was removed") {
		t.Errorf("gone profile: %q %q %v", p, note, err)
	}
	if m := LoadSessionMeta(root, id); m.Profile != ProfileVanilla {
		t.Errorf("gone profile after: %+v", m)
	}
}

// The profile's section is in a root's system prompt, fixed; vanilla adds
// nothing and a sub-agent's prompt has none.
func TestProfile_SystemSection(t *testing.T) {
	h := rulesHarness(t, t.TempDir())
	base := h.system()
	h.cfg.Profile = ProfileTaskDriver
	td := h.system()
	if td == base || !strings.Contains(td, "Work style: task-driver") || td != h.system() {
		t.Errorf("task-driver's section:\n%s", td)
	}
	h.cfg.Profile = "default"
	if h.system() != base || h.profile() != ProfileVanilla {
		t.Error("default is vanilla: no section")
	}
}
