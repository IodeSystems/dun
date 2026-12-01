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
	for _, c := range []struct {
		name                 string
		profSet              bool
		prof                 string
		leanSet, leanOn      bool
		envProf, envLean     string
		lean, asked, wantErr bool
		legacy               bool // the error is ErrLegacyRemoved
	}{
		{name: "default is lean", lean: true},
		{name: "DUN_LEAN=0 refused", envLean: "0", asked: true, wantErr: true, legacy: true},
		{name: "DUN_LEAN=false refused", envLean: "false", asked: true, wantErr: true, legacy: true},
		{name: "DUN_LEAN=off refused", envLean: "off", asked: true, wantErr: true, legacy: true},
		{name: "DUN_LEAN=no refused", envLean: "no", asked: true, wantErr: true, legacy: true},
		{name: "DUN_LEAN=1 is lean", envLean: "1", lean: true, asked: true},
		{name: "DUN_PROFILE legacy refused", envProf: "legacy", asked: true, wantErr: true, legacy: true},
		{name: "DUN_PROFILE LEGACY refused", envProf: " LEGACY ", asked: true, wantErr: true, legacy: true},
		{name: "DUN_PROFILE default", envProf: "default", lean: true, asked: true},
		{name: "DUN_PROFILE lean alias", envProf: "lean", lean: true, asked: true},
		{name: "DUN_PROFILE bad", envProf: "x", wantErr: true, asked: true},
		{name: "DUN_PROFILE over DUN_LEAN", envProf: "lean", envLean: "0", lean: true, asked: true},
		{name: "--lean over DUN_PROFILE", leanSet: true, leanOn: true, envProf: "legacy", lean: true, asked: true},
		{name: "--lean=false refused", leanSet: true, asked: true, wantErr: true, legacy: true},
		{name: "--profile legacy refused", profSet: true, prof: "legacy", asked: true, wantErr: true, legacy: true},
		{name: "--profile default", profSet: true, prof: "default", lean: true, asked: true},
		{name: "--profile legacy over --lean", profSet: true, prof: "legacy", leanSet: true, leanOn: true, asked: true, wantErr: true, legacy: true},
		{name: "--profile over env", profSet: true, prof: "lean", envProf: "legacy", envLean: "0", lean: true, asked: true},
		{name: "--profile bad", profSet: true, prof: "x", wantErr: true, asked: true},
	} {
		lean, asked, err := ProfileWanted(c.profSet, c.prof, c.leanSet, c.leanOn, c.envProf, c.envLean)
		if (err != nil) != c.wantErr || (err == nil && lean != c.lean) || asked != c.asked || (c.legacy && err != ErrLegacyRemoved) || (!c.legacy && errors.Is(err, ErrLegacyRemoved)) {
			t.Errorf("%s: got lean=%v asked=%v err=%v", c.name, lean, asked, err)
		}
	}
}

// Lean is kept in the session's meta: a resume keeps it, a new session
// takes what was asked.
func TestLeanFor_FixedPerSession(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	root := t.TempDir()
	file, id := NewSessionFile(root)
	on, err := LeanFor(root, id, file, true, true)
	if err != nil || !on {
		t.Fatalf("new session: %v %v", on, err)
	}
	if !LoadSessionMeta(root, id).Lean {
		t.Fatal("not saved")
	}
	if err := os.WriteFile(file, []byte(`{"x":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if on, err := LeanFor(root, id, file, true, false); err != nil || !on {
		t.Errorf("resume, not asked: %v %v", on, err)
	}
	// The worktree's save keeps it (main.go loads, then sets the tree).
	meta := LoadSessionMeta(root, id)
	meta.WorktreePath = "/x"
	_ = SaveSessionMeta(root, id, meta)
	if !LoadSessionMeta(root, id).Lean {
		t.Error("lost on a worktree save")
	}
}
