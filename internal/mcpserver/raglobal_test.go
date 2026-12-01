package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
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

// session_keep_days is global with a project override: the project's file
// wins, the user's file is next, 30 when neither sets it.
func TestSessionKeepDaysLayers(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	t.Setenv("DUN_HOME", home)
	if got := SessionKeepDays(proj); got != SessionKeepDefault {
		t.Fatalf("default: %d", got)
	}
	if err := os.WriteFile(UserServersFile(), []byte(`{"rag":{"session_keep_days":14}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := SessionKeepDays(proj); got != 14 {
		t.Fatalf("user file: %d", got)
	}
	if err := os.WriteFile(filepath.Join(proj, "dun.json"), []byte(`{"rag":{"session_keep_days":90}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := SessionKeepDays(proj); got != 90 {
		t.Fatalf("project file: %d", got)
	}
}

// rag.sources: the project's value wins per source, the user's is next, on
// when neither sets it; SourceScope says which layer decided.
func TestSourcesLayers(t *testing.T) {
	home, proj := t.TempDir(), t.TempDir()
	t.Setenv("DUN_HOME", home)
	for _, n := range RagSources {
		if !SourceOn(proj, n) || SourceScope(proj, n) != "default" {
			t.Fatalf("default: %s on=%v scope=%s", n, SourceOn(proj, n), SourceScope(proj, n))
		}
	}
	if err := os.WriteFile(UserServersFile(), []byte(`{"rag":{"sources":{"docs":false,"memory":false}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if SourceOn(proj, "docs") || SourceScope(proj, "docs") != "global" || !SourceOn(proj, "code") {
		t.Fatalf("user file: docs=%v scope=%s", SourceOn(proj, "docs"), SourceScope(proj, "docs"))
	}
	if err := os.WriteFile(filepath.Join(proj, "dun.json"), []byte(`{"rag":{"sources":{"docs":true,"code":false}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !SourceOn(proj, "docs") || SourceScope(proj, "docs") != "project" {
		t.Errorf("a project's on beats the user's off: docs=%v", SourceOn(proj, "docs"))
	}
	if SourceOn(proj, "code") || SourceOn(proj, "memory") {
		t.Errorf("project off for code, user off for memory (not overridden)")
	}
	if got := strings.Join(SourcesOff(proj), ","); got != "code,memory" {
		t.Errorf("off: %s", got)
	}
	// No directory: the user file alone, never the working directory's.
	if SourceOn("", "docs") || !SourceOn("", "code") {
		t.Errorf("no dir: docs on=%v code on=%v", SourceOn("", "docs"), SourceOn("", "code"))
	}
}

// Editing writes the per-source key without disturbing its neighbours.
func TestEditSources(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if _, err := EditUserRag(func(c *RagConfig) { c.Sources = map[string]bool{"docs": false} }); err != nil {
		t.Fatal(err)
	}
	if _, err := EditUserRag(func(c *RagConfig) { c.Sources["code"] = false; delete(c.Sources, "docs") }); err != nil {
		t.Fatal(err)
	}
	if g := LoadRagGlobal(); g == nil || len(g.Sources) != 1 || g.Sources["code"] {
		t.Fatalf("%+v", g)
	}
}

func TestSourceOfIndex(t *testing.T) {
	for ix, want := range map[string]string{"code": "code", "docs": "docs", "sessions": "sessions", "memories": "memory", "strategies": "memory", "x": ""} {
		if got := SourceOfIndex(ix); got != want {
			t.Errorf("%s → %q, want %q", ix, got, want)
		}
	}
}
