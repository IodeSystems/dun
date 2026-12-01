package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

func TestQualifyAttach(t *testing.T) {
	for in, want := range map[string]string{
		"docs":         "own:docs",
		" Docs ":       "own:docs",
		"other:handbk": "other:handbk",
		"OTHER:Handbk": "other:handbk",
		"own:my_idx-2": "own:my_idx-2",
		":code":        ":code", // a global index (raglit 359f049)
	} {
		if got, err := qualifyAttach("own", in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "a:b:c", "other:*", "x/y", "other:", ":"} {
		if got, err := qualifyAttach("own", bad); err == nil {
			t.Errorf("%q: accepted as %q", bad, got)
		}
	}
}

func TestArgValue(t *testing.T) {
	args := []string{"serve", "--project", "p1", "--index=i", "-home", "/h"}
	for name, want := range map[string]string{"project": "p1", "index": "i", "home": "/h", "daemon": ""} {
		if got := argValue(args, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// /rag watch runs the index CLI: `<cli> watch <abs dir> <store flags>
// --index <name>`, the name defaulting to the directory's.
func TestWatchDir_RunsTheIndexCLI(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	bin := t.TempDir()
	argv := filepath.Join(bin, "argv")
	script := "#!/bin/sh\necho \"$@\" > " + argv + "\necho watching\n"
	if err := os.WriteFile(filepath.Join(bin, "raglit"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "My Notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	h, err := Start(context.Background(), Config{Workspace: ws, Servers: []mcpserver.Server{{ID: mcpserver.ServerDocs,
		Command: filepath.Join(bin, "raglit"), Args: []string{"serve", "--project", "p", "--index", "w", "--daemon", "http://x"}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	idx, out, err := h.WatchDir(context.Background(), mcpserver.ServerDocs, "My Notes", "")
	if err != nil || idx != "my-notes" || out != "watching" {
		t.Fatalf("watch: %q %q %v", idx, out, err)
	}
	b, _ := os.ReadFile(argv)
	want := "watch " + filepath.Join(ws, "My Notes") + " --index my-notes --project p --daemon http://x"
	if strings.TrimSpace(string(b)) != want {
		t.Errorf("argv: %q, want %q", strings.TrimSpace(string(b)), want)
	}
	if _, _, err := h.WatchDir(context.Background(), mcpserver.ServerDocs, "nope", "x"); err == nil {
		t.Error("a missing directory is refused")
	}
	// A name is spelled as raglit stores it, so the one reported attaches.
	if idx, _, err := h.WatchDir(context.Background(), mcpserver.ServerDocs, "My Notes", "Hand.Book"); err != nil || idx != "handbook" {
		t.Errorf("name: %q %v", idx, err)
	}
}
