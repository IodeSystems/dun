package mcpserver

import (
	"os"
	"path/filepath"
	"testing"
)

// The caps and the pinned list are global: the user file sets them, a
// project's dun.json that sets them is ignored.
func TestRagGlobalKeysOnlyFromUserFile(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	t.Setenv("DUN_HOME", home)
	w := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w(UserServersFile(), `{"rag":{"max_open":2,"pinned":["/a"],"max_file_kb":10}}`)
	w(filepath.Join(proj, "dun.json"), `{"rag":{"max_open":9,"idle_close_min":1,"pinned":["/b"],"max_file_kb":20}}`)
	g := LoadRagGlobal()
	if g == nil || g.MaxOpen != 2 || len(g.Pinned) != 1 || g.Pinned[0] != "/a" || g.IdleCloseMin != 0 {
		t.Fatalf("global: %+v", g)
	}
	eff := LoadRag(proj)
	if eff.MaxOpen != 2 || eff.IdleCloseMin != 0 || len(eff.Pinned) != 1 || eff.MaxFileKB != 20 {
		t.Fatalf("effective: %+v (project's global keys must not apply, its max_file_kb must)", eff)
	}
	// With no user section, the project's global keys still do not apply.
	w(UserServersFile(), `{}`)
	if eff := LoadRag(proj); eff.MaxOpen != 0 || len(eff.Pinned) != 0 || eff.MaxFileKB != 20 {
		t.Fatalf("project-only: %+v", eff)
	}
}
