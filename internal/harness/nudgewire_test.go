package harness

import (
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// A cue given is reported with the agent it went to; off, it is not given.
func TestNudges_FiredAndOff(t *testing.T) {
	parallel(t)
	var got []string
	h := &Harness{cfg: Config{AgentID: 2, OnNudge: func(n string, a int) {
		got = append(got, n+"@"+string(rune('0'+a)))
	}}}
	h.NoteBudget(time.Minute, time.Second)
	if len(got) != 1 || got[0] != "budget-notice@2" || h.budgetNote == "" {
		t.Fatalf("fired %v, note %q", got, h.budgetNote)
	}
	h.budgetNote, got = "", nil
	h.cfg.Nudges = map[string]dunconfig.NudgeSetting{nudgeBudget: {On: boolp(false)}}
	h.NoteBudget(time.Minute, time.Second)
	if len(got) != 0 || h.budgetNote != "" {
		t.Fatalf("off: fired %v, note %q", got, h.budgetNote)
	}
}
