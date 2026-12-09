package harness

import (
	"errors"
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
	const d = ProfileDefault
	for _, c := range []struct {
		name             string
		profSet          bool
		prof             string
		leanSet, leanOn  bool
		envProf, envLean string
		want             string // the profile; "" an error
		asked            bool
		legacy           bool // the error is ErrLegacyRemoved
	}{
		{name: "default", want: d},
		{name: "DUN_LEAN=0 refused", envLean: "0", asked: true, legacy: true},
		{name: "DUN_LEAN=false refused", envLean: "false", asked: true, legacy: true},
		{name: "DUN_LEAN=off refused", envLean: "off", asked: true, legacy: true},
		{name: "DUN_LEAN=no refused", envLean: "no", asked: true, legacy: true},
		{name: "DUN_LEAN=1 is default", envLean: "1", want: d, asked: true},
		{name: "DUN_PROFILE legacy refused", envProf: "legacy", asked: true, legacy: true},
		{name: "DUN_PROFILE LEGACY refused", envProf: " LEGACY ", asked: true, legacy: true},
		{name: "DUN_PROFILE default", envProf: "default", want: d, asked: true},
		{name: "DUN_PROFILE lean alias", envProf: "lean", want: d, asked: true},
		{name: "DUN_PROFILE bad", envProf: "x", asked: true},
		{name: "DUN_PROFILE over DUN_LEAN", envProf: "lean", envLean: "0", want: d, asked: true},
		{name: "--lean over DUN_PROFILE", leanSet: true, leanOn: true, envProf: "legacy", want: d, asked: true},
		{name: "--lean=false refused", leanSet: true, asked: true, legacy: true},
		{name: "--profile legacy refused", profSet: true, prof: "legacy", asked: true, legacy: true},
		{name: "--profile default", profSet: true, prof: "default", want: d, asked: true},
		{name: "--profile legacy over --lean", profSet: true, prof: "legacy", leanSet: true, leanOn: true, asked: true, legacy: true},
		{name: "--profile over env", profSet: true, prof: "lean", envProf: "legacy", envLean: "0", want: d, asked: true},
		{name: "--profile bad", profSet: true, prof: "x", asked: true},
	} {
		got, asked, err := ProfileWanted(c.profSet, c.prof, c.leanSet, c.leanOn, c.envProf, c.envLean)
		if (err != nil) != (c.want == "") || got != c.want || asked != c.asked || c.legacy != errors.Is(err, ErrLegacyRemoved) {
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
	if p, note, err := ProfileFor(root, id, file, ProfileDefault, true); err != nil || p != ProfileDefault || note != "" {
		t.Fatalf("new session: %q %q %v", p, note, err)
	}
	if m := LoadSessionMeta(root, id); m.Profile != ProfileDefault || !m.Lean {
		t.Fatalf("not saved: %+v", m)
	}
	if err := os.WriteFile(file, []byte(`{"x":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, note, err := ProfileFor(root, id, file, ProfileDefault, false); err != nil || p != ProfileDefault || note != "" {
		t.Errorf("resume, not asked: %q %q %v", p, note, err)
	}
	// A candidate the session did not start under is not applied.
	profiles["cand"] = "cand"
	t.Cleanup(func() { delete(profiles, "cand") })
	if p, note, err := ProfileFor(root, id, file, "cand", true); err != nil || p != ProfileDefault || !strings.Contains(note, "not applied") {
		t.Errorf("resume, other asked: %q %q %v", p, note, err)
	}
	// The worktree's save keeps it (main.go loads, then sets the tree).
	meta := LoadSessionMeta(root, id)
	meta.WorktreePath = "/x"
	_ = SaveSessionMeta(root, id, meta)
	if LoadSessionMeta(root, id).Profile != ProfileDefault {
		t.Error("lost on a worktree save")
	}
}

// A meta from before the name (lean, no profile) resumes under default and
// gains the name; one whose profile has gone resumes under default, said.
func TestProfileFor_OldMetas(t *testing.T) {
	testHome(t)
	root := t.TempDir()
	file, id := NewSessionFile(root)
	if err := os.WriteFile(file, []byte(`{"x":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = SaveSessionMeta(root, id, SessionMeta{Lean: true})
	if p, note, err := ProfileFor(root, id, file, ProfileDefault, false); err != nil || p != ProfileDefault || note != "" {
		t.Errorf("lean meta: %q %q %v", p, note, err)
	}
	if m := LoadSessionMeta(root, id); m.Profile != ProfileDefault || m.FromLegacy {
		t.Errorf("lean meta after: %+v", m)
	}
	_ = SaveSessionMeta(root, id, SessionMeta{Profile: "gone", Lean: true})
	if p, note, err := ProfileFor(root, id, file, ProfileDefault, false); err != nil || p != ProfileDefault || !strings.Contains(note, "gone was removed") {
		t.Errorf("gone profile: %q %q %v", p, note, err)
	}
	if m := LoadSessionMeta(root, id); m.Profile != ProfileDefault {
		t.Errorf("gone profile after: %+v", m)
	}
}
