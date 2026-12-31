package acpgw

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A linked file chatted with as an artifact is bound to a sub-agent
// session owned through the parent session that carried the link:
// the first bind is <parent>.1, the next <parent>.2, and the bound
// file is re-read version-guarded. Without a parent there is nothing
// to own the chat through, so the bind is refused and records nothing.
func TestArtifactChatBindsFileToSubagentSession(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(base, "linked.md")
	if err := os.WriteFile(doc, []byte("# Linked\n\nThe file the link names.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// No parent: refused, and nothing is recorded.
	if c, out := call(t, hs, http.MethodPost, "/artifacts/chat", map[string]any{"parent": "", "path": doc}); c != http.StatusBadRequest {
		t.Fatalf("no parent: %d %v", c, out)
	}
	if _, err := os.Stat(filepath.Join(s.Home, "artifacts.json")); !os.IsNotExist(err) {
		t.Fatalf("no-parent refusal recorded a binding (stat err %v)", err)
	}

	// A child (non-root) parent is refused, and records nothing: its
	// <parent>.<n> would not parse back as a child id. The same for
	// the address forms '/', '#' that ParseChildID rejects.
	for _, parent := range []string{"sess-1.1", "sess-1#1", "sess/1"} {
		if c, out := call(t, hs, http.MethodPost, "/artifacts/chat", map[string]any{"parent": parent, "path": doc}); c != http.StatusBadRequest {
			t.Fatalf("child parent %q: %d %v, want 400", parent, c, out)
		}
		if _, err := os.Stat(filepath.Join(s.Home, "artifacts.json")); !os.IsNotExist(err) {
			t.Fatalf("child parent %q recorded a binding (stat err %v)", parent, err)
		}
	}

	// A missing file binds nothing.
	if c, out := call(t, hs, http.MethodPost, "/artifacts/chat", map[string]any{"parent": "sess-1", "path": filepath.Join(base, "missing.md")}); c != http.StatusNotFound {
		t.Fatalf("missing file: %d %v", c, out)
	}

	// Positive bind: parent sess-1 -> sub-agent sess-1.1 on the file.
	c, out := call(t, hs, http.MethodPost, "/artifacts/chat", map[string]any{"parent": "sess-1", "path": doc, "message": "What does this file say?"})
	if c != http.StatusCreated {
		t.Fatalf("bind: %d %v", c, out)
	}
	if out["parent"] != "sess-1" || out["session"] != "sess-1.1" || out["agent"] != float64(1) {
		t.Fatalf("bind chain: %v, want parent sess-1, session sess-1.1, agent 1", out)
	}
	if out["file"] != doc || out["content"] != "# Linked\n\nThe file the link names.\n" || out["version"] == "" {
		t.Fatalf("bind file: %v", out)
	}
	if out["message"] != "What does this file say?" {
		t.Fatalf("bind message: %v", out)
	}
	v1 := out["version"].(string)

	// A second bind under the same parent takes the next child number.
	if c, out := call(t, hs, http.MethodPost, "/artifacts/chat", map[string]any{"parent": "sess-1", "path": doc}); c != http.StatusCreated || out["session"] != "sess-1.2" || out["agent"] != float64(2) {
		t.Fatalf("second bind: %d %v, want sess-1.2 agent 2", c, out)
	}

	// The bound file re-reads through the child session, version-guarded.
	if c, out := call(t, hs, http.MethodGet, "/artifacts/chat?session=sess-1.1&version="+v1, nil); c != http.StatusOK || out["content"] != "# Linked\n\nThe file the link names.\n" || out["parent"] != "sess-1" {
		t.Fatalf("read at bind version: %d %v", c, out)
	}
	if err := os.WriteFile(doc, []byte("# Linked\n\nChanged.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, out := call(t, hs, http.MethodGet, "/artifacts/chat?session=sess-1.1&version="+v1, nil); c != http.StatusConflict || out["content"] != "# Linked\n\nChanged.\n" || out["version"] == v1 {
		t.Fatalf("stale version: %d %v, want 409 with the disk's version and content", c, out)
	}
	if c, _ := call(t, hs, http.MethodGet, "/artifacts/chat?session=sess-1.99", nil); c != http.StatusNotFound {
		t.Fatalf("unknown session: %d, want 404", c)
	}

	// No write-back: PUT is refused; the binding is a record and a read.
	if c, _ := call(t, hs, http.MethodPut, "/artifacts/chat?session=sess-1.1", map[string]any{"content": "x"}); c != http.StatusMethodNotAllowed {
		t.Fatalf("PUT: %d, want 405", c)
	}

	// The binding persists on disk, keyed by the child session.
	b, err := os.ReadFile(filepath.Join(s.Home, "artifacts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]artifactBinding
	if err := json.Unmarshal(b, &stored); err != nil {
		t.Fatal(err)
	}
	if got := stored["sess-1.1"]; got.Parent != "sess-1" || got.Agent != 1 || got.File != doc || got.Version != v1 {
		t.Fatalf("stored binding: %+v", got)
	}
}

// A bind whose save fails answers 500 and records nothing: the
// child session does not re-read and the next bind reuses its number
// instead of advancing past a binding that was never persisted.
func TestArtifactChatBindSaveFailureRecordsNothing(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	doc := filepath.Join(base, "linked.md")
	if err := os.WriteFile(doc, []byte("# Linked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Block the save's temp file with a directory: saveLocked's
	// WriteFile fails, so the bind answers 500.
	if err := os.Mkdir(filepath.Join(s.Home, "artifacts.json.tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if c, out := call(t, hs, http.MethodPost, "/artifacts/chat", map[string]any{"parent": "sess-1", "path": doc}); c != http.StatusInternalServerError {
		t.Fatalf("unwritable home: %d %v, want 500", c, out)
	}
	if _, err := os.Stat(filepath.Join(s.Home, "artifacts.json")); !os.IsNotExist(err) {
		t.Fatalf("failed save left artifacts.json (stat err %v)", err)
	}
	if c, _ := call(t, hs, http.MethodGet, "/artifacts/chat?session=sess-1.1", nil); c != http.StatusNotFound {
		t.Fatalf("failed bind re-reads: %d, want 404", c)
	}

	// With the block cleared the same parent binds sess-1.1, not .2:
	// the failed attempt left no in-memory binding or number behind.
	if err := os.Remove(filepath.Join(s.Home, "artifacts.json.tmp")); err != nil {
		t.Fatal(err)
	}
	if c, out := call(t, hs, http.MethodPost, "/artifacts/chat", map[string]any{"parent": "sess-1", "path": doc}); c != http.StatusCreated || out["session"] != "sess-1.1" || out["agent"] != float64(1) {
		t.Fatalf("bind after failed save: %d %v, want sess-1.1 agent 1", c, out)
	}
}
