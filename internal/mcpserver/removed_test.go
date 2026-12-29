package mcpserver

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/project"
)

// A config written while dun had poly-lsp-mcp names it: mcp.json's switch
// and override, a project's excludes, the id before the rename ("code"), a
// session's switch. Startup resolves the rest, logs one line per file the
// first time, and leaves every file as it was.
func TestRemovedServer_SkippedWithOneLine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	user := `{"servers":[{"id":"poly-lsp","autostart":true},{"id":"poly-lsp","command":"/opt/bin/poly-lsp-mcp","lsp_roots":"auto"}]}`
	if err := os.WriteFile(UserServersFile(), []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeJSON(t, dir, project.ProjectServersFile, `{"servers":[{"id":"code","exclude":["vendor"],"index_budget":"48000ms","index_anyway":true}]}`)
	sess := filepath.Join(t.TempDir(), "s.jsonl")
	on := true
	if _, err := SaveSessionServers(sess, map[string]SessionServer{"poly-lsp": {On: &on}, "raglit": {On: &on}}); err != nil {
		t.Fatal(err)
	}

	for range 2 { // the second resolve logs nothing more
		got, err := Resolve(dir, "/ws", "/rag", DefaultServers("/ws", "/rag"), LoadSessionServers(sess), nil)
		if err != nil {
			t.Fatalf("a removed server must not fail startup: %v", err)
		}
		if ids := IDs(got); slices.Contains(ids, "poly-lsp") || slices.Contains(ids, "code") || len(ids) != 2 {
			t.Errorf("servers: %v, want raglit and structure", ids)
		}
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want one line per file, got %d:\n%s", len(lines), logs.String())
	}
	for i, file := range []string{UserServersFile(), filepath.Join(dir, project.ProjectServersFile)} {
		if !strings.Contains(lines[i], file) || !strings.Contains(lines[i], "skipped") || !strings.Contains(lines[i], "grep") {
			t.Errorf("line %d: %q, want the file %s, skipped, and what agents use instead", i, lines[i], file)
		}
	}
	if _, ok := LoadSessionServers(sess)["poly-lsp"]; ok {
		t.Error("a session switch for poly-lsp must not be read")
	}
	if b, _ := os.ReadFile(UserServersFile()); string(b) != user {
		t.Errorf("mcp.json was rewritten:\n%s", b)
	}
}
