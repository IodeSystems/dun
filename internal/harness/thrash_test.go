package harness

import (
	"bytes"
	"log"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// captureLog collects the standard logger's lines for the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(prev); log.SetFlags(flags) })
	return &b
}

// Thrashing is weak folds back to back, not folds in one turn: a headless
// run is one turn, and its folds each freeing ~50k a few rounds apart are
// the work going on (Terminal-Bench 2026-12-07, aw4
// i_1m93t2q2g1kd5dwvqrav6b ask 3). Two folds that each freed nothing are the
// thrash, and the advice names the cause.
func TestThrash_WeakFoldsBackToBack(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	h.window.Store(131_072)
	logs := captureLog(t)
	good := agent.CompactionInfo{SubsumedCount: 120, TokensBefore: 85_000, TokensAfter: 34_000, KeptCount: 40, KeptTokens: 30_000}
	for r := int64(1); r <= 3; r++ {
		h.turnRounds.n.Store(r)
		h.noteCompaction(good)
	}
	if h.compactThrashSaid || strings.Contains(logs.String(), "THRASHING") {
		t.Fatalf("three folds that each freed 51k, a round apart, were called thrashing:\n%s", logs)
	}
	weak := agent.CompactionInfo{SubsumedCount: 2, TokensBefore: 112_800, TokensAfter: 112_700, KeptCount: 4, KeptTokens: 109_600}
	h.noteCompaction(weak)
	if h.compactThrashSaid {
		t.Error("one weak fold was called thrashing")
	}
	h.noteCompaction(weak)
	if !h.compactThrashSaid {
		t.Fatal("two weak folds back to back were not called thrashing")
	}
	out := logs.String()
	for _, want := range []string{"freed little", "2 folds in a row", "kept 109.6k", "cannot shrink the entries it keeps"} {
		if !strings.Contains(out, want) {
			t.Errorf("the log does not say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "unset = no compaction") {
		t.Errorf("the advice still says unset means no compaction (it is the server's window):\n%s", out)
	}
}
