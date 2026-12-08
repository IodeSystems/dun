package harness

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/ctl"
)

// dunctl recap through bash, end to end: the CLI queues it over the socket,
// the fold is applied as that bash call returns, and the session reads
// [user][summary][bash call][bash result]; the next request has no trace
// of the folded span.
func TestLean_RecapCLI_FoldAtBashResult(t *testing.T) {
	builtDun(t)
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	cmd, _ := json.Marshal(map[string]string{"command": "echo 'the noise was nothing' | dunctl recap"})
	r := &scriptRunner{rounds: []roundFn{
		callRound("c1", "bash", `{"command":"echo BIGNOISE-MARKER"}`),
		callRound("c2", "bash", string(cmd)),
		textRound("done"),
	}}
	h, err := Start(context.Background(), Config{Workspace: ws, SessionFile: filepath.Join(t.TempDir(), "leanrecap.jsonl"),
		Client: r, Exec: &HostShell{Dir: ws}, NonInteractive: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	var notes []RecapNote
	h.cfg.OnRecap = func(n RecapNote) { notes = append(notes, n) }
	if _, err := h.Ask(context.Background(), "do it"); err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || notes[0].Entries == 0 {
		t.Fatalf("recap events: %+v", notes)
	}
	// The request right after the recap's bash call: the folded call and
	// its result are gone (a one-line stub in the summary stands for them),
	// and the last message is the bash result with the recap's account.
	r.mu.Lock()
	next := r.sent[2]
	r.mu.Unlock()
	for _, m := range next {
		if m.ToolCallID == "c1" || strings.Contains(m.Content, "BIGNOISE-MARKER\n") {
			t.Errorf("the folded span is in the next request: %+v", m)
		}
		for _, tc := range m.ToolCalls {
			if tc.ID == "c1" {
				t.Errorf("the folded call is in the next request")
			}
		}
	}
	if tail := next[len(next)-1]; tail.ToolCallID != "c2" || !strings.Contains(tail.Content, "Recap queued") || !strings.Contains(tail.Content, "[recap] Done") {
		t.Errorf("the bash result carries the recap's account: %+v", tail)
	}
	entries, _ := h.store.Context(context.Background(), "dun")
	sum, call, res := -1, -1, -1
	for i, e := range entries {
		switch {
		case e.Kind == agent.KindAssistant && strings.HasPrefix(e.Content, "the noise was nothing"):
			sum = i
			if !strings.Contains(e.Content, leanStubHead) {
				t.Errorf("lean stubs name read:\n%s", e.Content)
			}
		case e.Kind == agent.KindToolCall && e.ToolCallID == "c2":
			call = i
		case e.Kind == agent.KindToolResult && e.ToolCallID == "c2":
			res = i
		}
	}
	if !(sum >= 0 && sum < call && call < res) {
		var b strings.Builder
		for _, e := range entries {
			b.WriteString(string(e.Kind) + ": " + e.ToolCallID + " " + oneLine(e.Content, 60) + "\n")
		}
		t.Errorf("order summary %d, call %d, result %d:\n%s", sum, call, res, b.String())
	}
}

// A sub-agent's token may recap (its own context); an empty summary is refused.
func TestLean_RecapSocket_ChildTokenAndSummary(t *testing.T) {
	h, _ := leanHarness(t)
	h.lean.srv.Allow("child-tok", ctl.Caller{Session: h.SessionID(), Role: ctl.RoleChild, Ref: h})
	if out, msg := ctlCall(t, h, "child-tok", "recap", map[string]any{"summary": "x"}); msg != "" || !strings.Contains(out, "Recap queued") {
		t.Fatalf("child token: %q %q", out, msg)
	}
	if h.lean.recap == nil || h.lean.recap.Summary != "x" {
		t.Fatalf("queued: %+v", h.lean.recap)
	}
	if _, msg := ctlCall(t, h, h.lean.token, "recap", map[string]any{"from": "y"}); !strings.Contains(msg, "a summary") {
		t.Errorf("no summary: %q", msg)
	}
	v, _, _, help, _ := ctl.Parse([]string{"recap", "--help"})
	if !strings.Contains(help, "Your own context only") || v.Name != "recap" && help == "" {
		t.Errorf("help:\n%s", help)
	}
}

// In lean the recap cues name dunctl recap.
func TestLean_RecapCueWording(t *testing.T) {
	lean := &Harness{}
	if a := lean.recapAdviceFor("d"); !strings.Contains(a, "dunctl recap") || strings.Contains(a, "recap({") {
		t.Fatalf("lean: %s", a)
	}
	if !strings.Contains(wholeAside, "dunctl recap") || !strings.Contains(wholeAsideBig, "dunctl recap") {
		t.Fatal("lean whole-read wording")
	}
}

// In lean the clip note and the recap stubs name read; by default, file_read
// as before. A lean stub block is still read back by a later recap.
func TestLean_ReadToolNamed(t *testing.T) {
	big := strings.Repeat("line\n", 6000)
	spill := func(string, string) string { return "/tmp/x.out" }
	def := capExecOutput(big, "cat x", spill)
	if def != capExecOutputAs(big, "cat x", spill, "file_read") || !strings.Contains(def, "read it with file_read({path:") {
		t.Fatalf("default clip note changed:\n%s", def[len(def)/2-200:len(def)/2+200])
	}
	if l := capExecOutputAs(big, "cat x", spill, leanRead); !strings.Contains(l, "read it with read({path:") || strings.Contains(l, "file_read") {
		t.Fatal("lean clip note names file_read")
	}
	long := strings.Repeat("x", 30000)
	if l := capExecOutputAs(long, "cat y", spill, leanRead); !strings.Contains(l, "page it with read({path:") {
		t.Fatal("lean one-line clip note")
	}
	lines := []stubLine{{tool: "bash", text: "- bash: {} → ok, 3 chars, /tmp/a.out", path: "/tmp/a.out"}}
	if stubBlock(lines, nil) != stubBlockAs(lines, nil, recapStubHead) || !strings.HasPrefix(stubBlock(lines, nil), recapStubHead) {
		t.Fatal("default stub head changed")
	}
	lb := stubBlockAs(lines, nil, leanStubHead)
	if strings.Contains(lb, "file_read") || !strings.Contains(lb, "read it with read") {
		t.Fatalf("lean stub head: %s", lb)
	}
	got, _ := carriedStubs([]agent.Entry{{Kind: agent.KindAssistant, Content: "sum\n\n" + lb}})
	if len(got) != 1 || got[0].tool != "bash" {
		t.Fatalf("a lean stub block is carried: %+v", got)
	}
}

// A recap is there to shrink the window; a note of 90k characters (on
// Terminal-Bench 2026-12-07 a recap's stdin carried whole C files) grew it
// by twice that: once in the bash call, once as the replacement. Refused,
// with what to do instead (aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3). A --keep
// is a phrase from a call, not a second note.
func TestLean_RecapRefusesAHugeNote(t *testing.T) {
	h, _ := leanHarness(t)
	_, msg := ctlCall(t, h, h.lean.token, "recap", map[string]any{"summary": strings.Repeat("enc.c: int x = 1;\n", 5000)})
	for _, want := range []string{"recap not queued", "8000", "short"} {
		if !strings.Contains(msg, want) {
			t.Errorf("a 90k summary: the error does not say %q: %q", want, msg)
		}
	}
	_, msg = ctlCall(t, h, h.lean.token, "recap", map[string]any{"summary": "short", "keep": []string{strings.Repeat("a note, not a phrase ", 20)}})
	if !strings.Contains(msg, "--keep") {
		t.Errorf("a 420-char --keep was not refused: %q", msg)
	}
	if out, msg := ctlCall(t, h, h.lean.token, "recap", map[string]any{"summary": strings.Repeat("s", recapSummaryMax), "keep": []string{"make test"}}); msg != "" || !strings.Contains(out, "Recap queued") {
		t.Errorf("a summary at the limit was refused: %q %q", out, msg)
	}
}
