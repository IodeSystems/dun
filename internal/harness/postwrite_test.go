package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// TestWritePostEditDiagnostics drives one write through the four
// post-edit diagnostic paths in one flow:
//
//  1. Covered broken: the fake poly-lsp covers the workspace, so a broken
//     Go file in it gets the server's diagnostics, capped to diagMaxLines.
//  2. Clean: a clean file in the covered workspace gets no diagnostic line.
//  3. Uncovered broken: the server is stopped, so fetchDiag returns "" and
//     cheapDiag (gofmt -e) takes over; a broken Go file gets the parser's
//     error lines, capped to cheapDiagCap.
//  4. Time-bounded: a server that hangs past diagTimeout yields no
//     diagnostic line; the write result is unchanged and the file is on disk.
//     The file is .rs so cheapDiag has no check for it — the LSP is the
//     only check, and it times out.
func TestWritePostEditDiagnostics(t *testing.T) {
	h, ws := fetchDiagHarness(t)

	// 1. Covered broken: the server's diagnostics, capped.
	brokenContent := "package x\n// ERR: one\n// ERR: two\nfunc f() {\n}\n"
	out := dispatchCall(t, h, "w1", "write", map[string]any{"path": "broken.go", "content": brokenContent})
	if !strings.Contains(out, "diagnostics:") {
		t.Fatalf("covered broken: no diagnostics block:\n%q", out)
	}
	if !strings.Contains(out, ":2: one") {
		t.Errorf("covered broken: missing first diagnostic line:\n%q", out)
	}

	// 2. Clean: no diagnostic line.
	cleanContent := "package x\nfunc ok() {}\n"
	out2 := dispatchCall(t, h, "w2", "write", map[string]any{"path": "clean.go", "content": cleanContent})
	if strings.Contains(out2, "diagnostics:") {
		t.Errorf("clean: unexpected diagnostics:\n%q", out2)
	}

	// 3. Uncovered broken: stop the server so fetchDiag returns "";
	//    cheapDiag (gofmt -e) reports the syntax error.
	if err := h.StopServer(mcpserver.ServerCode); err != nil {
		t.Fatal(err)
	}
	brokenGo := "package x\nfunc f() {\n" // missing closing brace: gofmt -e reports it
	out3 := dispatchCall(t, h, "w3", "write", map[string]any{"path": "broken3.go", "content": brokenGo})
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
	origTimeout := diagTimeout
	diagTimeout = 100 * time.Millisecond
	defer func() { diagTimeout = origTimeout }()

	gate, _ := fakeGate(t) // never opened: the LSP hangs past the bound
	slowLsp, _ := fakeBin(t, "poly-lsp-mcp", "poly-lsp",
		fakeDiagRootEnv+"="+ws, fakeDiagGateEnv+strings.TrimPrefix(gate, fakeGateEnv))
	h.srvMu.Lock()
	h.specs = []mcpserver.Server{{ID: mcpserver.ServerCode, Command: slowLsp, Autostart: true}}
	h.srvMu.Unlock()
	if err := h.StartServer(context.Background(), mcpserver.ServerCode); err != nil {
		t.Fatal(err)
	}

	slowContent := "// ERR: hung\nfn main() { }\n"
	out4 := dispatchCall(t, h, "w4", "write", map[string]any{"path": "slow.rs", "content": slowContent})
	if strings.Contains(out4, "diagnostics:") {
		t.Errorf("time-bounded: unexpected diagnostics:\n%q", out4)
	}
	// The write landed: the file is on disk.
	slowFile := filepath.Join(ws, "slow.rs")
	if _, err := os.Stat(slowFile); err != nil {
		t.Errorf("time-bounded: file not on disk: %v", err)
	}
}

// diagRecordHarness is fetchDiagHarness with an OnToolEnd capture, so a
// test can assert what the record — the tool_result event, as dun.jsonl
// keeps it — carries for one call.
func diagRecordHarness(t *testing.T) (*Harness, func(callID string) ToolEnd) {
	t.Helper()
	ws := t.TempDir()
	lsp, _ := fakeBin(t, "poly-lsp-mcp", "poly-lsp", fakeDiagRootEnv+"="+ws)
	srv := []mcpserver.Server{{ID: mcpserver.ServerCode, Command: lsp, Autostart: true}}
	var mu sync.Mutex
	ends := map[string]ToolEnd{}
	h, _ := harness(t, func(c *Config) {
		c.Servers = srv
		c.Workspace = ws
		c.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends[e.CallID] = e; mu.Unlock() }
	})
	if err := h.StartServer(context.Background(), mcpserver.ServerCode); err != nil {
		t.Fatal(err)
	}
	return h, func(callID string) ToolEnd {
		mu.Lock()
		defer mu.Unlock()
		return ends[callID]
	}
}

// The recorded ToolEnd.Result carries the diagnostics the model saw: the
// appended block, byte for byte, not only the write's result bytes.
func TestToolResultEventKeepsAppendedDiagnostics(t *testing.T) {
	parallel(t)
	h, endOf := diagRecordHarness(t)
	broken := "package x\n// ERR: one\nfunc f() {\n}\n"
	out := dispatchCall(t, h, "d1", "write", map[string]any{"path": "broken.go", "content": broken})
	if !strings.Contains(out, "diagnostics:") {
		t.Fatalf("the model saw no diagnostics:\n%q", out)
	}
	e := endOf("d1")
	if e.CallID != "d1" {
		t.Fatalf("no tool_result event for the call: %+v", e)
	}
	if !strings.Contains(e.Result, "diagnostics:") {
		t.Errorf("the record lost the diagnostics the model saw:\nmodel: %q\nrecord: %q", out, e.Result)
	}
	block := out[strings.Index(out, "\ndiagnostics:"):]
	if !strings.HasSuffix(e.Result, block) {
		t.Errorf("the record's tail differs from the model's:\nmodel: %q\nrecord: %q", out, e.Result)
	}
}

// A clean write leaves the record unchanged: the tool_result event is
// exactly the result the model got, with no diagnostics content and no
// stray whitespace.
func TestCleanWriteResultUnchangedInRecord(t *testing.T) {
	parallel(t)
	h, endOf := diagRecordHarness(t)
	clean := "package x\nfunc ok() {}\n"
	out := dispatchCall(t, h, "d2", "write", map[string]any{"path": "clean.go", "content": clean})
	if strings.Contains(out, "diagnostics:") {
		t.Fatalf("clean write got diagnostics:\n%q", out)
	}
	e := endOf("d2")
	if e.CallID != "d2" {
		t.Fatalf("no tool_result event for the call: %+v", e)
	}
	if e.Result != out {
		t.Errorf("the record differs from the model's result:\nmodel: %q\nrecord: %q", out, e.Result)
	}
	if strings.Contains(e.Result, "diagnostics:") || strings.HasSuffix(e.Result, "\n\n") {
		t.Errorf("the record carries spurious content: %q", e.Result)
	}
}
