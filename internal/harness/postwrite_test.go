package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestWritePostEditDiagnostics drives one write through each post-edit
// diagnostic path:
//
//  1. Broken: cheapDiag (gofmt -e) reports a broken Go file's parse error;
//     the file is on disk (the write landed before the check).
//  2. Clean: a clean file gets no diagnostic line.
//  3. Time-bounded: a gofmt that hangs past diagTimeout yields no line; the
//     file is on disk.
//
// Not parallel: case 3 swaps diagTimeout and cheapDiagLookPath.
func TestWritePostEditDiagnostics(t *testing.T) {
	if _, err := exec.LookPath("gofmt"); err != nil {
		t.Skipf("gofmt not installed: %v", err)
	}
	h, ws := harness(t)

	// 1. Broken: gofmt -e reports the missing brace.
	out := dispatchCall(t, h, "w1", "write", map[string]any{"path": "broken.go", "content": "package x\nfunc f() {\n"})
	if !strings.Contains(out, "diagnostics:") {
		t.Errorf("broken: no diagnostics block:\n%q", out)
	}
	if _, err := os.Stat(filepath.Join(ws, "broken.go")); err != nil {
		t.Errorf("broken: file not on disk: %v", err)
	}

	// 2. Clean: no diagnostic line.
	out = dispatchCall(t, h, "w2", "write", map[string]any{"path": "clean.go", "content": "package x\n\nfunc ok() {}\n"})
	if strings.Contains(out, "diagnostics:") {
		t.Errorf("clean: unexpected diagnostics:\n%q", out)
	}

	// 3. Time-bounded: the check hangs until diagTimeout kills it.
	hang := filepath.Join(t.TempDir(), "gofmt")
	if err := writeExec(hang, []byte("#!/bin/sh\nexec tail -f /dev/null\n")); err != nil {
		t.Fatal(err)
	}
	origTimeout, origLook := diagTimeout, cheapDiagLookPath
	diagTimeout = 100 * time.Millisecond
	cheapDiagLookPath = func(string) (string, error) { return hang, nil }
	defer func() { diagTimeout, cheapDiagLookPath = origTimeout, origLook }()
	out = dispatchCall(t, h, "w3", "write", map[string]any{"path": "slow.go", "content": "package x\nfunc f() {\n"})
	if strings.Contains(out, "diagnostics:") {
		t.Errorf("time-bounded: unexpected diagnostics:\n%q", out)
	}
	if _, err := os.Stat(filepath.Join(ws, "slow.go")); err != nil {
		t.Errorf("time-bounded: file not on disk: %v", err)
	}
}

// diagRecordHarness is a harness with an OnToolEnd capture, so a test can
// assert what the record — the tool_result event, as dun.jsonl keeps it —
// carries for one call.
func diagRecordHarness(t *testing.T) (*Harness, func(callID string) ToolEnd) {
	t.Helper()
	var mu sync.Mutex
	ends := map[string]ToolEnd{}
	h, _ := harness(t, func(c *Config) {
		c.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends[e.CallID] = e; mu.Unlock() }
	})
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
	broken := "package x\nfunc f() {\n" // gofmt -e reports the missing brace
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
