package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The core comes from $DUN_LEAN_PROMPT, else the workspace's .dun file, else
// $DUN_HOME's, else the built-in text; an empty file is no override.
func TestLeanCore_Override(t *testing.T) {
	home, ws := t.TempDir(), t.TempDir()
	t.Setenv("DUN_HOME", home)
	t.Setenv(leanPromptEnv, "")
	h := &Harness{cfg: Config{Workspace: ws}}
	if got := h.leanCore("BUILTIN", false); got != "BUILTIN" {
		t.Fatalf("no file: got %q", got)
	}
	write := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, leanPromptFile), "HOME\n")
	if got := h.leanCore("BUILTIN", false); got != "HOME\n" {
		t.Fatalf("home: got %q", got)
	}
	write(filepath.Join(ws, ".dun", leanPromptFile), "  \n")
	if got := h.leanCore("BUILTIN", false); got != "HOME\n" {
		t.Fatalf("an empty workspace file is no override: got %q", got)
	}
	write(filepath.Join(ws, ".dun", leanPromptFile), "WORKSPACE")
	if got := h.leanCore("BUILTIN", false); got != "WORKSPACE\n" {
		t.Fatalf("workspace: got %q", got)
	}
	env := filepath.Join(t.TempDir(), "p.md")
	write(env, "ENV")
	t.Setenv(leanPromptEnv, env)
	if got := h.leanCore("BUILTIN", false); got != "ENV\n" {
		t.Fatalf("env: got %q", got)
	}
	if got := h.leanCore("CHILD", true); got != "CHILD" {
		t.Fatalf("the child's core has its own file: got %q", got)
	}
	if !strings.HasSuffix(h.leanCore("x", false), "\n") {
		t.Fatal("core ends in a newline")
	}
}
