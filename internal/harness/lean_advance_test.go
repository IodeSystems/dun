package harness

import (
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

func TestPlanAdvanceOff(t *testing.T) {
	for env, off := range map[string]bool{"": false, "1": false, "0": true, "false": true, "OFF": true, "no": true, "yes": false} {
		if PlanAdvanceOff(env) != off {
			t.Errorf("%q: want off=%v", env, off)
		}
	}
}

// The wording rule: low or medium with a done when leads with the
// hand-off; high (or no effort) says work on it here.
func TestLeanAdvanceNotice(t *testing.T) {
	low := &taskgraph.Node{ID: "3", Title: "add the flag", Effort: "low", DoneWhen: "go test ./cmd passes"}
	text, rec := leanAdvanceNotice(low)
	want := "[plan] step 3 is now yours: add the flag · effort: low\ndone when: go test ./cmd passes\n" +
		"Self-contained (clear done when, few files)? Hand it off: dun agent run --step 3. Otherwise work on it here."
	if text != want || rec != recommendHandoff {
		t.Errorf("low:\n%s\n%s", text, rec)
	}
	high := &taskgraph.Node{ID: "4", Title: "redesign", Effort: "high", DoneWhen: "the bench is 2x"}
	text, rec = leanAdvanceNotice(high)
	want = "[plan] step 4 is now yours: redesign · effort: high\ndone when: the bench is 2x\n" +
		"Work on it here; hand off sub-steps if they are self-contained."
	if text != want || rec != recommendHere {
		t.Errorf("high:\n%s\n%s", text, rec)
	}
	if _, rec := leanAdvanceNotice(&taskgraph.Node{ID: "5", Title: "x", Effort: "medium", DoneWhen: "y"}); rec != recommendHandoff {
		t.Errorf("medium: %s", rec)
	}
	if _, rec := leanAdvanceNotice(&taskgraph.Node{ID: "6", Title: "x", DoneWhen: "y"}); rec != recommendHere {
		t.Errorf("no effort: %s", rec)
	}
	if got := leanWaitingNotice([][2]string{{"2", "1"}}); got != "[plan] waiting on step 2 (child 1); nothing else is ready." {
		t.Errorf("waiting: %s", got)
	}
	if got := leanWaitingNotice([][2]string{{"2", "1"}, {"5", "3"}}); got != "[plan] waiting on steps 2 (child 1), 5 (child 3); nothing else is ready." {
		t.Errorf("waiting, two: %s", got)
	}
}
