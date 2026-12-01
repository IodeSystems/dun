package harness

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// ledgerRepo is a git repository with one committed file, a.txt.
func ledgerRepo(t *testing.T) string {
	t.Helper()
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@t", "GIT_COMMITTER_NAME": "t",
		"GIT_COMMITTER_EMAIL": "t@t", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1"} {
		t.Setenv(k, v)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "a.txt"}, {"commit", "-qm", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// startLedger starts an interactive root session in dir that the script
// drives; mut adjusts the config.
func startLedger(t *testing.T, r *nudgeRunner, dir, sessionFile string, mut func(*Config)) *Harness {
	t.Helper()
	cfg := Config{Workspace: dir, Servers: []mcpserver.Server{}, Client: r, Exec: &HostShell{Dir: dir},
		SessionFile: sessionFile, PlanNudgeRounds: -1, PlanNudgeFails: -1, PlanStallRounds: -1}
	if mut != nil {
		mut(&cfg)
	}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// script is a turn's calls by request index, then text.
func script(calls ...string) func(int, bool) *llm.ToolCall {
	return func(i int, _ bool) *llm.ToolCall {
		if i >= len(calls) {
			return nil
		}
		return planNudgeCall(fmt.Sprintf("c%d", i), calls[i])
	}
}

func journalOf(h *Harness, kind string) []JournalEntry {
	var out []JournalEntry
	for _, e := range h.Journal() {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// A turn with no tool call gets no entry; one with a call and no ask is a
// turn entry. An interrupted turn says so.
func TestLedger_TurnEntries(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	r := &nudgeRunner{}
	h := startLedger(t, r, dir, filepath.Join(dir, "s.jsonl"), func(c *Config) { c.NoAsks = true })
	t.Cleanup(h.Close)
	if _, err := h.Ask(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	if j := h.Journal(); len(j) != 0 {
		t.Fatalf("a tool-less turn made %+v", j)
	}
	r.mu.Lock()
	r.choice, r.reply = nil, script(`exec {"command":"echo hi"}`)
	r.mu.Unlock()
	if _, err := h.Ask(context.Background(), "run it"); err != nil {
		t.Fatal(err)
	}
	ts := journalOf(h, JournalTurn)
	if len(ts) != 1 || ts[0].Turn.N != 2 || ts[0].Turn.Facts.NCmds != 1 {
		t.Fatalf("turn entries %+v", h.Journal())
	}
	if row := ts[0].Line(1); !strings.Contains(row, "turn 2 · 1 cmd · ") {
		t.Errorf("row %q", row)
	}
	// Interrupted: the turn's facts are kept and flagged.
	h.ledgerBegin()
	h.ledgerNote(h, "exec", "", "", "sleep 9", nil, "", false, &ledgerCall{set: true, verdict: "killed", failed: true, exit: -1}, time.Second)
	h.ledgerEnd(context.Background(), ErrInterrupted)
	ts = journalOf(h, JournalTurn)
	if len(ts) != 2 || !ts[1].Turn.Facts.Interrupted || !strings.Contains(ts[1].Line(3), "· interrupted ·") ||
		!strings.Contains(ts[1].Body(), "\ninterrupted") {
		t.Errorf("interrupted turn %+v", ts)
	}
}

// Lists stop at the cap and say how many more; the totals count all.
func TestLedger_Caps(t *testing.T) {
	var f LedgerFacts
	for i := range 60 {
		f.addFile(LedgerFile{Path: fmt.Sprintf("f%d.go", i), Added: 1})
		f.Cmds = append(f.Cmds, LedgerCmd{Command: "true"})
		f.NCmds++
	}
	f.capLists()
	if len(f.Files) != ledgerListMax || f.NFiles != 60 || f.Added != 60 || len(f.Cmds) != ledgerListMax || f.NCmds != 60 {
		t.Fatalf("capped: %d files (%d, +%d), %d cmds (%d)", len(f.Files), f.NFiles, f.Added, len(f.Cmds), f.NCmds)
	}
	text := f.Text()
	if strings.Count(text, "… +10 more") != 2 {
		t.Errorf("no \"+10 more\" for both lists:\n%s", text)
	}
	if s := f.Summary(); s != "60 files (+60/−0) · 60 cmds" {
		t.Errorf("summary %q", s)
	}
}

func TestLedger_LineDiff(t *testing.T) {
	for _, c := range []struct {
		a, b   string
		ad, rm int
	}{
		{"", "x\ny\n", 2, 0},
		{"a\nb\nc\n", "a\nc\n", 0, 1},
		{"a\nb\nc\n", "a\nB\nc\nd\n", 2, 1},
		{"a\nb\n", "a\nb\n", 0, 0},
		{"1\n2\n3\n4\n", "4\n3\n2\n1\n", 3, 3},
	} {
		if ad, rm := lineDiff(c.a, c.b); ad != c.ad || rm != c.rm {
			t.Errorf("lineDiff(%q, %q) = +%d −%d, want +%d −%d", c.a, c.b, ad, rm, c.ad, c.rm)
		}
	}
}

// ── asks ────────────────────────────────────────────────────────────────
