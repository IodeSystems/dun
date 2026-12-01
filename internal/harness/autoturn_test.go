package harness

import (
	"context"
	"path/filepath"
	"testing"
)

// startAuto is an interactive root session that keeps asks, settle off.
func startAuto(t *testing.T, r *nudgeRunner) *Harness {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	h := startLedger(t, r, dir, filepath.Join(dir, "s.jsonl"), func(c *Config) { c.SettleDelay = -1 })
	t.Cleanup(h.Close)
	return h
}

// wakeTurn is one automatic turn: a note and the Continue it wakes.
func wakeTurn(h *Harness, text string) error {
	h.Notify(text)
	_, err := h.Continue(context.Background())
	return err
}

// Settle is armed by the person's turn only: not a [scheduled], [loop] or
// [automatic] message.
func TestSettle_NotArmedByAutomaticMessages(t *testing.T) {
	var rounds []roundFn
	for range 4 {
		rounds = append(rounds, toolRound("c", "x"), textRound("done"))
	}
	h := startSettle(t, &scriptRunner{rounds: rounds}, "", nil)
	for _, msg := range []string{
		"[scheduled 10:00 for 10:05] run the report",
		"[loop 3, run 2, every 20m: loop_ctl can stop it] check the build",
		"[automatic] continue the cut turn",
	} {
		if _, err := h.Ask(context.Background(), msg); err != nil {
			t.Fatal(err)
		}
		if settleArmed(h) {
			t.Fatalf("armed by %q", msg)
		}
	}
	if _, err := h.Ask(context.Background(), "do the work"); err != nil {
		t.Fatal(err)
	}
	if !settleArmed(h) {
		t.Error("the person's turn did not arm")
	}
}

// A [loop] or [scheduled] firing is not the person's message.
func TestPersonText(t *testing.T) {
	for text, want := range map[string]bool{
		"fix the test":                       true,
		"[wip] fix":                          false, // a bracketed tag: misread, accepted (asks.go)
		"[automatic] continue":               false,
		"[scheduled 10:00 for 10:05] run it": false,
		"[loop 4, run 2, every 20m: loop_ctl can stop it] check": false,
		"  ": false,
	} {
		if got := PersonText(text); got != want {
			t.Errorf("PersonText(%q) = %v, want %v", text, got, want)
		}
	}
}
