package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// TestLeanWritePostEditDiagnostics drives one lean write through the four
// post-edit diagnostic paths in one flow:
//
//  1. Covered broken: the fake poly-lsp covers the workspace, so a broken
//     Go file in it gets the server's diagnostics, capped to leanDiagMaxLines.
//  2. Clean: a clean file in the covered workspace gets no diagnostic line.
//  3. Uncovered broken: the server is stopped, so fetchDiag returns "" and
//     cheapDiag (gofmt -e) takes over; a broken Go file gets the parser's
//     error lines, capped to cheapDiagCap.
//  4. Time-bounded: a server that hangs past leanDiagTimeout yields no
//     diagnostic line; the write result is unchanged and the file is on disk.
//     The file is .rs so cheapDiag has no check for it — the LSP is the
//     only check, and it times out.
func TestLeanWritePostEditDiagnostics(t *testing.T) {
	h, ws := fetchDiagHarness(t)

	// 1. Covered broken: the server's diagnostics, capped.
	brokenContent := "package x\n// ERR: one\n// ERR: two\nfunc f() {\n}\n"
	out := leanCall(t, h, "w1", "write", map[string]any{"path": "broken.go", "content": brokenContent})
	if !strings.Contains(out, "diagnostics:") {
		t.Fatalf("covered broken: no diagnostics block:\n%q", out)
	}
	if !strings.Contains(out, ":2: one") {
		t.Errorf("covered broken: missing first diagnostic line:\n%q", out)
	}

	// 2. Clean: no diagnostic line.
	cleanContent := "package x\nfunc ok() {}\n"
	out2 := leanCall(t, h, "w2", "write", map[string]any{"path": "clean.go", "content": cleanContent})
	if strings.Contains(out2, "diagnostics:") {
		t.Errorf("clean: unexpected diagnostics:\n%q", out2)
	}

	// 3. Uncovered broken: stop the server so fetchDiag returns "";
	//    cheapDiag (gofmt -e) reports the syntax error.
	if err := h.StopServer(mcpserver.ServerCode); err != nil {
		t.Fatal(err)
	}
	brokenGo := "package x\nfunc f() {\n" // missing closing brace: gofmt -e reports it
	out3 := leanCall(t, h, "w3", "write", map[string]any{"path": "broken3.go", "content": brokenGo})
	if !strings.Contains(out3, "diagnostics:") {
		t.Errorf("uncovered broken (go): no diagnostics block:\n%q", out3)
	}
	// The file is on disk (the write landed before the check).
	if _, err := os.Stat(filepath.Join(ws, "broken3.go")); err != nil {
		t.Errorf("uncovered broken (go): file not on disk: %v", err)
	}

	// 4. Time-bounded: a server that sleeps past the bound yields no line.
	//    The file is .rs so cheapDiag has no check for it; the LSP is the
	//    only check, and it times out.
	origTimeout := leanDiagTimeout
	leanDiagTimeout = 100 * time.Millisecond
	defer func() { leanDiagTimeout = origTimeout }()

	slowLsp, _ := fakeBin(t, "poly-lsp-mcp", "poly-lsp",
		fakeDiagRootEnv+"="+ws, fakeDiagSlowMs+"=500")
	h.srvMu.Lock()
	h.specs = []mcpserver.Server{{ID: mcpserver.ServerCode, Command: slowLsp, Autostart: true}}
	h.srvMu.Unlock()
	if err := h.StartServer(context.Background(), mcpserver.ServerCode); err != nil {
		t.Fatal(err)
	}

	slowContent := "// ERR: hung\nfn main() { }\n"
	out4 := leanCall(t, h, "w4", "write", map[string]any{"path": "slow.rs", "content": slowContent})
	if strings.Contains(out4, "diagnostics:") {
		t.Errorf("time-bounded: unexpected diagnostics:\n%q", out4)
	}
	// The write landed: the file is on disk.
	slowFile := filepath.Join(ws, "slow.rs")
	if _, err := os.Stat(slowFile); err != nil {
		t.Errorf("time-bounded: file not on disk: %v", err)
	}
}
