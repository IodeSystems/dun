package harness

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// sqlDump is a `snow sql` result of the size i_1m99g3s3m9qw91121yv5f0 measured:
// 10-20k characters, under the 20k clip, its verdict on the last line.
func sqlDump() string {
	var b strings.Builder
	b.WriteString("ID,EVENT,TS\n")
	for i := 0; b.Len() < 15000; i++ {
		fmt.Fprintf(&b, "%d,telemetry.event.%d,2026-12-07T12:%02d:00Z\n", i, i, i%60)
	}
	b.WriteString("[exit: status 0]")
	return b.String()
}

// stubSession: an ask, a big bash result, a big read result, a small bash
// result, then `rounds` small rounds after them.
func stubSession(t *testing.T, h *Harness, big string, rounds int) {
	t.Helper()
	ctx := context.Background()
	at := int64(1)
	add := func(e agent.Entry) {
		t.Helper()
		e.CreatedAt = at
		at++
		if err := h.store.Append(ctx, "dun", e); err != nil {
			t.Fatal(err)
		}
	}
	add(agent.Entry{ID: "ask", Kind: agent.KindUser, Content: "how many telemetry events?"})
	add(agent.Entry{ID: "qc", Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: "q1", Content: `{"command":"snow sql -q 'select …'"}`})
	add(agent.Entry{ID: "qr", Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: "q1", Content: big})
	add(agent.Entry{ID: "rc", Kind: agent.KindToolCall, ToolName: "read", ToolCallID: "r1", Content: `{"path":"/app/big.go"}`})
	add(agent.Entry{ID: "rr", Kind: agent.KindToolResult, ToolName: "read", ToolCallID: "r1", Content: strings.Repeat("package x // a line\n", 800)})
	add(agent.Entry{ID: "sc", Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: "s1", Content: `{"command":"ls"}`})
	add(agent.Entry{ID: "sr", Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: "s1", Content: strings.Repeat("a.go\n", 1000)[:4000]})
	for i := 0; i < rounds; i++ {
		id := fmt.Sprintf("p%d", i)
		add(agent.Entry{ID: id + "a", Kind: agent.KindAssistant, Content: "next"})
		add(agent.Entry{ID: id + "c", Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: id, Content: `{"command":"true"}`})
		add(agent.Entry{ID: id + "r", Kind: agent.KindToolResult, ToolName: "bash", ToolCallID: id, Content: "(no output; exit 0)"})
	}
}

func stubEntry(es []agent.Entry, id string) agent.Entry {
	for _, e := range es {
		if e.ID == id {
			return e
		}
	}
	return agent.Entry{}
}

// An old bash result over 8k is a stub in what the Shaper reads: its first
// and last lines and the file holding the whole of it, which read can open.
// The stored entry keeps the whole text.
func TestBashStub_OldLargeResultIsStubbedWithItsFile(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	big := sqlDump()
	stubSession(t, h, big, 30)
	sh := &agent.Shaper{}
	es, err := h.shaperStore(sh).Context(context.Background(), "dun")
	if err != nil {
		t.Fatal(err)
	}
	got := stubEntry(es, "qr").Content
	if !strings.HasPrefix(got, bashStubMark) || len(got) > 2500 {
		t.Fatalf("not stubbed (%d chars):\n%.300s", len(got), got)
	}
	if !strings.Contains(got, "ID,EVENT,TS\n0,telemetry.event.0,") || !strings.HasSuffix(got, "[exit: status 0]") {
		t.Errorf("stub lost its head or its verdict:\n%s", got)
	}
	m := savedPath(got)
	if m == "" {
		t.Fatalf("no path in the stub:\n%.400s", got)
	}
	if b, err := os.ReadFile(m); err != nil || string(b) != big {
		t.Errorf("the file the stub names does not hold the output: %v (%d bytes)", err, len(b))
	}
	if !strings.Contains(got, "read({path:") {
		t.Errorf("the stub does not say how to read it back:\n%.400s", got)
	}
	// Not stubbed: a read (a file is read again, not recalled), a small bash
	// result, and the store itself.
	if c := stubEntry(es, "rr").Content; strings.HasPrefix(c, bashStubMark) {
		t.Error("a read result was stubbed")
	}
	if c := stubEntry(es, "sr").Content; strings.HasPrefix(c, bashStubMark) {
		t.Error("a 4000-char bash result was stubbed")
	}
	raw, _ := h.store.Context(context.Background(), "dun")
	if stubEntry(raw, "qr").Content != big {
		t.Error("the stored entry was rewritten; the stub is render-time")
	}
	// The same stub every build: the prompt prefix stays cacheable.
	es2, _ := h.shaperStore(sh).Context(context.Background(), "dun")
	if stubEntry(es2, "qr").Content != got {
		t.Error("the stub changed between builds")
	}
}

// savedPath is the path a stub names.
func savedPath(stub string) string {
	const k = "the whole output is in "
	i := strings.Index(stub, k)
	if i < 0 {
		return ""
	}
	rest := stub[i+len(k):]
	j := strings.Index(rest, ": read it")
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// A result is left whole until bashStubRounds rounds have followed it, and
// the boundary moves by the step, so a young session sends it whole.
func TestBashStub_RecentResultStaysWhole(t *testing.T) {
	parallel(t)
	for _, rounds := range []int{2, 7} { // 7: four rounds back is under the 24-entry step
		h := newNoteHarness(t)
		stubSession(t, h, sqlDump(), rounds)
		es, _ := h.shaperStore(&agent.Shaper{}).Context(context.Background(), "dun")
		if c := stubEntry(es, "qr").Content; strings.HasPrefix(c, bashStubMark) {
			t.Errorf("%d rounds: stubbed already", rounds)
		}
	}
}

// A result the 20k clip already saved names that file: the clipped text is
// not saved again as if it were the output.
func TestBashStub_ClippedResultNamesTheClipsFile(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	whole := strings.Repeat(sqlDump()+"\n", 3)
	clipped := capExecOutputAs(whole, "snow sql", h.spillExec, toolRead)
	stubSession(t, h, clipped, 30)
	es, _ := h.shaperStore(&agent.Shaper{}).Context(context.Background(), "dun")
	got := stubEntry(es, "qr").Content
	p := savedPath(got)
	if b, err := os.ReadFile(p); err != nil || !strings.Contains(string(b), whole) {
		t.Errorf("stub names %q, not the clip's file of the whole output: %v", p, err)
	}
}

// The prompt the Shaper builds carries the stub, and so does its measure.
func TestBashStub_InTheBuiltPrompt(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	stubSession(t, h, sqlDump(), 30)
	sh := &agent.Shaper{Estimate: &h.meter}
	sh.Store = h.shaperStore(sh)
	msgs, err := sh.Build(context.Background(), "dun", "sys")
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, m := range msgs {
		if m.Role == "tool" && m.ToolCallID == "q1" {
			found = true
			if !strings.HasPrefix(m.Content, bashStubMark) {
				t.Errorf("the prompt sends the whole output:\n%.200s", m.Content)
			}
		}
	}
	if !found {
		t.Fatal("no tool message for q1")
	}
}

// The window note measures what the prompt holds: an old bash result already
// sent as a stub is not the item to recap.
func TestBashStub_WindowNoteSeesTheStub(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	stubSession(t, h, sqlDump(), 30)
	sh := &agent.Shaper{}
	sh.Store = h.shaperStore(sh)
	h.shaper = sh
	h.maybeNudgeRecap(195000)
	notes := h.notes()
	if len(notes) != 1 {
		t.Fatalf("want the note (the read is still large): %q", notes)
	}
	if strings.Contains(notes[0], "15,0") || !strings.Contains(notes[0], "16,000-character read result") {
		t.Errorf("the note should name the read, not the stubbed bash result:\n%s", notes[0])
	}
}
