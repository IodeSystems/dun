package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// The fake poly-lsp covers the workspace when started with $DUN_FAKE_DIAG_ROOT
// set to it: a node_edit there answers with the file's "ERR:" lines as
// diagnostics (fakeNodeEdit), as a child LSP's answer would.
func fetchDiagHarness(t *testing.T) (*Harness, string) {
	t.Helper()
	ws := t.TempDir()
	lsp, _ := fakeBin(t, "poly-lsp-mcp", "poly-lsp", fakeDiagRootEnv+"="+ws)
	srv := []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Autostart: true}}
	// Use the same ws as the covered root, so files written under it are
	// "covered" by the fake's child LSP.
	h, _ := leanHarness(t, func(c *Config) { c.Servers = srv; c.Workspace = ws })
	if err := h.StartServer(context.Background(), mcpserver.ServerCode); err != nil {
		t.Fatal(err)
	}
	return h, ws
}

// A broken file: 11 "ERR:" lines, more than the cap, so the result is cut
// short and says how much is left out.
const fetchDiagBroken = "package x\n// ERR: one\n// ERR: two\n// ERR: three\n// ERR: four\n// ERR: five\n// ERR: six\n// ERR: seven\n// ERR: eight\n// ERR: nine\n// ERR: ten\n// ERR: eleven\nfunc f() {\n}\n"

func TestFetchDiag(t *testing.T) {
	parallel(t)
	h, ws := fetchDiagHarness(t)
	ctx := context.Background()
	client := h.mgrFor(mcpserver.ServerCode)

	// 1. Broken, covered: the new syntax errors, capped to the short cap.
	broken := filepath.Join(ws, "broken.go")
	if err := os.WriteFile(broken, []byte(fetchDiagBroken), 0o644); err != nil {
		t.Fatal(err)
	}
	got := fetchDiag(ctx, client, broken, fetchDiagBroken)
	if !strings.HasPrefix(got, "diagnostics:\n  ") {
		t.Fatalf("no diagnostics block:\n%q\nlog:\n%s", got, string(mustRead(logPathOf(t, h))))
	}
	lines := strings.Split(strings.TrimPrefix(got, "diagnostics:\n  "), "\n  ")
	if len(lines) != leanDiagMaxLines+1 {
		t.Fatalf("capped to %d lines, want %d:\n%s", len(lines), leanDiagMaxLines+1, got)
	}
	for i, want := range []string{
		broken + ":2: one", broken + ":3: two", broken + ":4: three", broken + ":5: four", broken + ":6: five",
	} {
		if lines[i] != want {
			t.Errorf("line %d: %q, want %q", i, lines[i], want)
		}
	}
	if lines[5] != "… 6 more" {
		t.Errorf("cap marker: %q, want %q", lines[5], "… 6 more")
	}

	// 2. Clean, covered: no diagnostic line.
	clean := filepath.Join(ws, "clean.go")
	cleanContent := "package x\nfunc ok() {}\n"
	if err := os.WriteFile(clean, []byte(cleanContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := fetchDiag(ctx, client, clean, cleanContent); got != "" {
		t.Errorf("clean file: %q, want \"\"", got)
	}

	// 3. Not covered by the server (outside the covered root): parse-only,
	// no diagnostic line.
	other := t.TempDir()
	outside := filepath.Join(other, "outside.go")
	outsideContent := "// ERR: should not be seen\nfunc g() {\n}\n"
	if err := os.WriteFile(outside, []byte(outsideContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := fetchDiag(ctx, client, outside, outsideContent); got != "" {
		t.Errorf("uncovered file: %q, want \"\"", got)
	}

	// 4. Empty content: nothing to ask, no call, no line.
	if got := fetchDiag(ctx, client, broken, ""); got != "" {
		t.Errorf("empty content: %q, want \"\"", got)
	}

	// 5. Server not running: the check degrades to no line, never an error.
	if err := h.StopServer(mcpserver.ServerCode); err != nil {
		t.Fatal(err)
	}
	if got := fetchDiag(ctx, client, broken, fetchDiagBroken); got != "" {
		t.Errorf("server stopped: %q, want \"\"", got)
	}

	// The ask went out as a no-op node_edit of the file's own content (the
	// fake's log: "call <tool> <json>").
	b, _ := os.ReadFile(logPathOf(t, h))
	found := false
	for _, l := range strings.Split(string(b), "\n") {
		rest, ok := strings.CutPrefix(l, "call node_edit ")
		if !ok {
			continue
		}
		found = true
		var e struct {
			Node    string `json:"node"`
			OldText string `json:"oldText"`
			NewText string `json:"newText"`
		}
		if err := json.Unmarshal([]byte(rest), &e); err != nil {
			t.Fatalf("node_edit call line: %v: %s", err, l)
		}
		if e.Node != broken {
			continue // this was the clean or outside file's call
		}
		if e.OldText != e.NewText {
			t.Errorf("node_edit for broken was not a no-op: old %q != new %q", e.OldText, e.NewText)
		}
	}
	if !found {
		t.Error("no node_edit call in the fake's log")
	}
}

func mustRead(p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		return []byte("(no log: " + err.Error() + ")")
	}
	return b
}

// logPathOf is the fake poly-lsp's log, from the server spec.
func logPathOf(t *testing.T, h *Harness) string {
	t.Helper()
	for _, s := range h.specs {
		if s.ID == mcpserver.ServerCode {
			// the fake bin's log is the command's directory + /calls.log
			return filepath.Join(filepath.Dir(s.Command), "calls.log")
		}
	}
	t.Fatal("no poly-lsp server in the spec")
	return ""
}
