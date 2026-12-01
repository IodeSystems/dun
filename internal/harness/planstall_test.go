package harness

import (
	"fmt"

	"github.com/iodesystems/agentkit/llm"
)

const planStallAsk = "Update the plan now: mark done what is done"

// stallScript answers request i: first[i] when set, a plan show when the plan
// call is forced, an exec before upto (each a new command, so the loop guard
// stays out of it), and text from upto on. With open nodes the end-of-turn
// check adds one more request after the text (idlecheck.go).
func stallScript(upto int, first map[int]string) func(int, bool) *llm.ToolCall {
	return func(i int, forced bool) *llm.ToolCall {
		id := fmt.Sprintf("c%d", i)
		if a, ok := first[i]; ok {
			return planNudgeCall(id, a)
		}
		if forced {
			return nudgeCall(id, "plan_show", `{}`)
		}
		if i >= upto {
			return nil
		}
		return nudgeCall(id, "exec", fmt.Sprintf(`{"command":"true %d"}`, i))
	}
}

const (
	stallAddArgs = `{"title":"the work","done_when":"it works"}`
	stallAdd     = "plan_add " + stallAddArgs
)
