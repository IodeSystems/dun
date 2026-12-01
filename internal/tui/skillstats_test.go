package tui

import (
	"strings"
	"testing"
)

// The Usage tab's skill extraction: absent while off and idle; the counts,
// tokens, cost and review once it ran; the learn side call names itself and
// shows its reported cost.
func TestSkillBlock(t *testing.T) {
	var s contextStats
	if skillBlock(&s) != "" {
		t.Error("a block with no stats")
	}
	s.readSkills(map[string]any{"skills": map[string]any{"mode": "churn", "episodes": 2.0, "fired": 2.0, "drafted": 1.0,
		"rejected": 1.0, "prompt": 900.0, "generated": 240.0, "cost": 0.004, "cur": "USD", "cost_calls": 2.0, "approved": 1.0}})
	got := skillBlock(&s)
	for _, want := range []string{"skills.extract churn", "2 fired · 1 drafted · 1 rejected", "900 proc", "$0.004", "1 approved"} {
		if !strings.Contains(got, want) {
			t.Errorf("block lacks %q:\n%s", want, got)
		}
	}
	s.readSideCalls(map[string]any{"side_calls": map[string]any{"learn": map[string]any{"calls": 2.0, "cost": 0.004, "cur": "USD", "cost_calls": 2.0}}})
	if got := sideCallBlock(&s); !strings.Contains(got, "skill extraction") || !strings.Contains(got, "$0.004") {
		t.Errorf("side calls:\n%s", got)
	}
}
