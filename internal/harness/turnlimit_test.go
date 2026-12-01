package harness

import (
	"strings"
	"testing"
)

// Warned once, at 80%, with the rounds left; a new turn counts again.
func TestTurnLimit_WarnsOnceAt80Percent(t *testing.T) {
	h := newNoteHarness(t)
	h.cfg.TurnLimit = 10
	warnings := func() (n int, last string) {
		for _, q := range queuedTexts(h) {
			if strings.Contains(q, "[turn limit]") {
				n++
				last = q
			}
		}
		return
	}
	for i := 1; i <= 7; i++ {
		h.noteTurnRound()
	}
	if n, _ := warnings(); n != 0 {
		t.Fatalf("warned before 80%%: %d", n)
	}
	h.noteTurnRound() // round 8
	n, last := warnings()
	if n != 1 || !strings.Contains(last, "8 of this turn's 10") || !strings.Contains(last, "2 are left") {
		t.Fatalf("warning at round 8: %d %q", n, last)
	}
	h.noteTurnRound()
	h.noteTurnRound()
	if n, _ := warnings(); n != 1 {
		t.Errorf("warned %d times in one turn", n)
	}
	// A new turn (prepareTurn: reset, drop the old turn's asides) warns again.
	h.turnRounds.reset()
	h.dropTurnScoped()
	if n, _ := warnings(); n != 0 {
		t.Fatalf("the old turn's warning outlived it: %d", n)
	}
	for i := 1; i <= 8; i++ {
		h.noteTurnRound()
	}
	if n, _ := warnings(); n != 1 {
		t.Errorf("a new turn was not warned again: %d", n)
	}
}

// A warning queued in the round that ended a turn does not ride the next one.
func TestTurnLimit_StaleWarningDropped(t *testing.T) {
	h := newNoteHarness(t)
	h.cfg.TurnLimit = 10
	for i := 1; i <= 8; i++ {
		h.noteTurnRound() // round 8 queues the warning; the turn then ends
	}
	h.Aside("[plan] keep me")
	h.turnRounds.reset()
	h.dropTurnScoped()
	for _, q := range queuedTexts(h) {
		if strings.HasPrefix(q, turnLimitTag) {
			t.Errorf("stale warning still queued: %q", q)
		}
	}
	if got := queuedTexts(h); len(got) != 1 || got[0] != "[plan] keep me" {
		t.Errorf("other asides must stay: %q", got)
	}
}
