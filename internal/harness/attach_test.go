package harness

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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

func TestUnionAttachAndSelector(t *testing.T) {
	u := mcpserver.UnionAttach([]string{"a:x", "b:y"}, nil, []string{"b:y", "own:z", "c:w"})
	if !slices.Equal(u, []string{"a:x", "b:y", "own:z", "c:w"}) {
		t.Errorf("union: %v", u)
	}
	if s := attachSelector("own", u, nil, nil, nil, false); s != "own:*,a:x,b:y,c:w" {
		t.Errorf("selector: %q", s)
	}
	// This project's own indexes are read by "<own>:*" already: no selector,
	// so raglit's default (with the config's shared namespaces) stays.
	if s := attachSelector("own", []string{"own:z"}, nil, nil, nil, false); s != "" {
		t.Errorf("own only: %q", s)
	}
	if s := attachSelector("own", nil, nil, nil, nil, false); s != "" {
		t.Errorf("none: %q", s)
	}
	// The shared namespaces are never the reason a selector is emitted: with
	// only its own attached, raglit's default already reads own plus shared.
	if s := attachSelector("own", []string{"own:z"}, nil, nil, []string{"common"}, false); s != "" {
		t.Errorf("own only, shared in config: %q", s)
	}
	// One of its own switched off: its own named one by one, less that one
	// (USER 2026-10-28: /rag); before the list is known, all of its own.
	ownIdx := []string{"own:main", "own:memory", "own:skills"}
	if s := attachSelector("own", nil, []string{"own:memory"}, ownIdx, nil, false); s != "own:main,own:skills" {
		t.Errorf("own off: %q", s)
	}
	if s := attachSelector("own", []string{"a:x"}, []string{"own:memory"}, ownIdx, nil, false); s != "own:main,own:skills,a:x" {
		t.Errorf("own off, other on: %q", s)
	}
	if s := attachSelector("own", nil, []string{"own:memory"}, nil, nil, false); s != "own:*" {
		t.Errorf("own off, list unknown: %q", s)
	}
	if s := attachSelector("own", nil, ownIdx, ownIdx, nil, false); s != "own:-*" {
		t.Errorf("all off: %q", s)
	}
	// Shared namespaces come back once a list is in force: a foreign index on,
	// or one of its own off (the list that drops raglit's default read set).
	// The project's own name is not added, and a stale one raglit skips is
	// harmless.
	if s := attachSelector("own", []string{"a:x"}, nil, nil, []string{"common", "own", "stale"}, false); s != "own:*,a:x,common:*,stale:*" {
		t.Errorf("shared with foreign: %q", s)
	}
	if s := attachSelector("own", nil, []string{"own:memory"}, ownIdx, []string{"common"}, false); s != "own:main,own:skills,common:*" {
		t.Errorf("shared with own off: %q", s)
	}
	if s := attachSelector("own", nil, ownIdx, ownIdx, []string{"common"}, false); s != "own:-*" {
		t.Errorf("all off keeps out shared: %q", s)
	}
	// A raglit that takes the default-set token (raglitCaps): the token
	// stands in for "<own>:*" and expands to own plus shared, so the
	// per-namespace additions are left to it. The all-off sentinel is its
	// own, and the token never makes a selector on its own.
	if s := attachSelector("own", []string{"a:x"}, nil, nil, []string{"common"}, true); s != "default-set,a:x" {
		t.Errorf("default-set with foreign: %q", s)
	}
	if s := attachSelector("own", []string{"own:z"}, nil, nil, []string{"common"}, true); s != "" {
		t.Errorf("default-set, own only: %q", s)
	}
	if s := attachSelector("own", nil, ownIdx, ownIdx, []string{"common"}, true); s != "own:-*" {
		t.Errorf("default-set, all off: %q", s)
	}
}

// sharedNamespaces reads the config raglit itself reads (the project home:
// RaglitHome if set, else the nearest .raglit/ above the workspace), and
// normalizes the names as raglit stores them.
func TestSharedNamespaces_ReadsTheProjectConfig(t *testing.T) {
	if got := sharedNamespaces("", t.TempDir()); got != nil {
		t.Errorf("no config: %v", got)
	}
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".raglit"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := `{"shared":["common", "OWN", "common"]}`
	if err := os.WriteFile(filepath.Join(ws, ".raglit", "config.json"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sharedNamespaces("", ws); !slices.Equal(got, []string{"common", "own"}) {
		t.Errorf("project home: %v", got)
	}
	// An explicit home wins over the discovered one, and the name is
	// normalized as raglit stores it: lowercase, stripped to [a-z0-9_-].
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"shared":["a b", ""]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sharedNamespaces(home, ws); !slices.Equal(got, []string{"ab"}) {
		t.Errorf("explicit home: %v", got)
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
