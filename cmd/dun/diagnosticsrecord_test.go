package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
)

// diagStubClient never runs a turn: this test dispatches tool calls
// directly, so nothing reaches the model.
type diagStubClient struct{}

func (diagStubClient) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	return nil, errors.New("no turn in this test")
}

// The count an analyst derives from dun.jsonl alone: how many tool_result
// events carry the appended diagnostics line — with no transcript kept
// elsewhere, and no other source consulted.
//
// A mixed stream goes through the real chain: three dispatched calls (a
// write whose file the parser rejects, a clean write, a non-write read)
// run through the harness's dispatch wrappers, whose ToolEnd the emitter
// turns into tool_result events — the wiring engine mode uses — written
// as JSON lines to a FILE, the way engine mode writes dun.jsonl. The file
// is then read back as JSON lines and the count derived from it, the way
// an analyst counts: nothing else is opened.
func TestDiagnosticsCountDerivableFromRecordAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	ctx := context.Background()

	// The record: a file the emitter writes, as engine mode writes
	// dun.jsonl — not a pipe into this test's own memory.
	recPath := filepath.Join(home, "dun.jsonl")
	rec, err := os.Create(recPath)
	if err != nil {
		t.Fatal(err)
	}
	em := &emitter{w: rec}

	ws := t.TempDir()
	h, err := harness.Start(ctx, harness.Config{
		Workspace:      ws,
		SessionFile:    filepath.Join(home, "s.jsonl"),
		Servers:        []mcpserver.Server{},
		Client:         diagStubClient{},
		Exec:           &harness.HostShell{Dir: ws},
		NonInteractive: true,
		// The engine's wiring (main.go): every tool end becomes one
		// tool_result event through the emitter.
		OnToolStart: func(c harness.ToolStart) {
			em.emit(&proto.ToolCall{CallID: c.CallID, Tool: c.Tool, Args: c.Args, Agent: c.Agent})
		},
		OnToolEnd: func(r harness.ToolEnd) {
			em.emit(&proto.ToolResult{CallID: r.CallID, Tool: r.Tool, Result: r.Result,
				IsError: r.IsError, ElapsedMS: r.Elapsed.Milliseconds(), Agent: r.Agent,
				Edits: editsProto(r.Edits)})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	call := func(id, name string, args map[string]any) {
		t.Helper()
		b, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		tc := llm.ToolCall{ID: id}
		tc.Function.Name, tc.Function.Arguments = name, string(b)
		if _, err := h.Session.Dispatch(ctx, tc); err != nil {
			t.Fatal(err)
		}
	}

	// 1. A write whose diagnostics ride: a .go file gofmt -e rejects.
	call("w1", "write", map[string]any{"path": "broken.go", "content": "package x\nfunc f() {\n"})
	// 2. A clean write: the file parses, so no diagnostics line rides.
	call("w2", "write", map[string]any{"path": "clean.go", "content": "package x\nfunc ok() {}\n"})
	// 3. A non-write tool: read, which carries no diagnostics at all.
	call("r1", "read", map[string]any{"path": "clean.go"})

	// Every call has returned, so every tool_result is in the record:
	// close it the way the engine closes dun.jsonl at session end.
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}

	// The analyst's count, from the record alone: one JSON line per
	// event, count the tool_result events whose result carries the
	// appended diagnostics line. Nothing else is opened.
	total, withDiag := 0, 0
	f, err := os.Open(recPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var ev map[string]any
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue // not an event line; the record is events only here
		}
		if ev["type"] != "tool_result" {
			continue
		}
		total++
		if s, _ := ev["result"].(string); strings.Contains(s, "diagnostics:") {
			withDiag++
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Fatalf("the record holds %d tool_result events; want one per dispatched call", total)
	}
	if withDiag != 1 {
		t.Fatalf("the record shows %d tool_result events carrying diagnostics; want exactly the one write the parser rejected", withDiag)
	}
}
