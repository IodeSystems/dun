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

// dun recap through bash, end to end: the CLI queues it over the socket,
// the fold is applied as that bash call returns, and the session reads
// [user][summary][bash call][bash result]; the next request has no trace
// of the folded span.
func TestLean_RecapCLI_FoldAtBashResult(t *testing.T) {
	builtDun(t)
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	cmd, _ := json.Marshal(map[string]string{"command": "echo 'the noise was nothing' | dun recap"})
	r := &scriptRunner{rounds: []roundFn{
		callRound("c1", "bash", `{"command":"echo BIGNOISE-MARKER"}`),
		callRound("c2", "bash", string(cmd)),
		textRound("done"),
	}}
	h, err := Start(context.Background(), Config{Workspace: ws, SessionFile: filepath.Join(t.TempDir(), "leanrecap.jsonl"),
		Client: r, Exec: &HostShell{Dir: ws}, NonInteractive: true, Lean: true})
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
		case e.Kind == agent.KindToolCall && e.ToolCallID == "c2":
			call = i
		case e.Kind == agent.KindToolResult && e.ToolCallID == "c2":
			res = i
		}
	}
	if !(sum >= 0 && sum < call && call < res) {
		var b strings.Builder
		for _, e := range entries {
			b.WriteString(string(e.Kind) + ": " + e.ToolCallID + " " + clipMiddle(e.Content, 60) + "\n")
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

// In lean the recap cues name dun recap; the default wording is unchanged.
func TestLean_RecapCueWording(t *testing.T) {
	def := &Harness{}
	lean := &Harness{cfg: Config{Lean: true}}
	if def.recapAdviceFor("d") != recapAdvice("d") || !strings.Contains(recapAdvice("d"), "recap({summary:") {
		t.Fatal("default wording changed")
	}
	if a := lean.recapAdviceFor("d"); !strings.Contains(a, "dun recap") || strings.Contains(a, "recap({") {
		t.Fatalf("lean: %s", a)
	}
	if wholeAsideLeanIf(wholeAside, false) != wholeAside || wholeAsideLeanIf(wholeAsideBig, false) != wholeAsideBig {
		t.Fatal("default whole-read wording changed")
	}
	if wholeAsideLeanIf(wholeAside, true) != wholeAsideLean || wholeAsideLeanIf(wholeAsideBig, true) != wholeAsideBigLean {
		t.Fatal("lean whole-read wording")
	}
}
