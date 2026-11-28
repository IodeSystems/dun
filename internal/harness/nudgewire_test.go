package harness

import (
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// The harness's own reads go through the registry: the file sets them,
// the flag still wins, lean turns the plan nudges off.
func TestNudges_HarnessReads(t *testing.T) {
	t.Setenv("DUN_PLAN_NUDGE_FAILS", "")
	h := &Harness{cfg: Config{Nudges: map[string]dunconfig.NudgeSetting{
		nudgePlanRounds: {Knobs: map[string]int{"rounds": 7}},
		nudgePlanFails:  {On: boolp(false)},
	}}}
	if h.planNudgeRounds() != 7 || h.planNudgeFails() != 0 {
		t.Fatalf("rounds %d fails %d", h.planNudgeRounds(), h.planNudgeFails())
	}
	h.cfg.PlanNudgeRounds = 9
	if h.planNudgeRounds() != 9 {
		t.Fatal("the flag wins over the file")
	}
	h.cfg.Lean = true
	if h.planNudgeRounds() != 0 || h.planStallRounds() != 0 {
		t.Fatal("lean turns the plan nudges off")
	}
}

// A cue given is reported with the agent it went to; off, it is not given.
func TestNudges_FiredAndOff(t *testing.T) {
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

// The turn-limit line quotes the knob; off, it drops the warning.
func TestNudges_TurnLimitLine(t *testing.T) {
	h := &Harness{cfg: Config{TurnLimit: 100}}
	if h.systemTurnLimit() != systemTurnLimit(100) {
		t.Fatal("default line changed")
	}
	h.cfg.Nudges = map[string]dunconfig.NudgeSetting{nudgeTurnLimit: {Knobs: map[string]int{"warn_pct": 50}}}
	if s := h.systemTurnLimit(); !strings.Contains(s, "at 50 you are warned") {
		t.Fatal(s)
	}
	h.cfg.Nudges = map[string]dunconfig.NudgeSetting{nudgeTurnLimit: {On: boolp(false)}}
	if s := h.systemTurnLimit(); strings.Contains(s, "warned") || !strings.Contains(s, "at 100 the turn is cut off") {
		t.Fatal(s)
	}
}

// The recap cues read their knobs; 0 calls is the repeat cue off.
func TestNudges_RecapLimits(t *testing.T) {
	es := []agent.Entry{
		{Kind: agent.KindToolCall, ToolName: "exec"}, {Kind: agent.KindToolResult, ToolName: "exec", Content: strings.Repeat("x", 5000)},
		{Kind: agent.KindToolCall, ToolName: "exec"}, {Kind: agent.KindToolResult, ToolName: "exec", Content: strings.Repeat("x", 5000)},
		{Kind: agent.KindToolCall, ToolName: "exec"},
	}
	if c, ok := recapCueWith(es, "exec", 10, defaultRecapLimits); !ok || c.nudge != nudgeRecapRepeat {
		t.Fatalf("default: %+v %v", c, ok)
	}
	h := &Harness{cfg: Config{Nudges: map[string]dunconfig.NudgeSetting{
		nudgeRecapRepeat: {On: boolp(false)},
		nudgeRecapLarge:  {Knobs: map[string]int{"chars": 4000}},
	}}}
	c, ok := recapCueWith(es, "exec", 10, h.recapLimitsOf())
	if !ok || c.nudge != nudgeRecapLarge {
		t.Fatalf("repeat off, large at 4000: %+v %v", c, ok)
	}
}
