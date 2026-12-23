package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The core flow's main session, turn by turn as dund sends it: it plans,
// marks step 1, proposes the note and stops; once approved it writes the
// note, marks step 2 and says it is finished.
func TestCoreFlow_PlansAsksAndFinishes(t *testing.T) {
	tools := bashTools()
	ms := []json.RawMessage{msg("system", "you may run dunctl propose"), msg("user", "Plan and write a welcome note for drafts")}
	step := func(wantCall, wantIn string, then ...json.RawMessage) {
		t.Helper()
		r, c, a := playCall(chatRequest{Tools: tools, Messages: ms})
		if c != wantCall || !strings.Contains(r+a, wantIn) {
			t.Fatalf("after %d messages: reply %q call %q args %s; want %q with %q", len(ms), r, c, a, wantCall, wantIn)
		}
		switch c {
		case "bash":
			var cmd struct{ Command string }
			_ = json.Unmarshal([]byte(a), &cmd)
			ms = append(ms, assistantCall(cmd.Command))
		case "write":
			var w map[string]any
			_ = json.Unmarshal([]byte(a), &w)
			ms = append(ms, assistantWrite(w))
		default:
			ms = append(ms, msg("assistant", r))
		}
		ms = append(ms, then...)
	}
	step("bash", "plan import", msg("tool", "Imported 2 step(s) from the plan as this session's plan ($DUN_PLAN)."))
	step("write", `"section":"1"`, msg("tool", "Wrote the plan /home/sam/.dun/acp/dun-1/plan.md.\nStep 1 is [x] done."))
	step("bash", "dunctl propose --name welcome.md", msg("tool", `{"id":"pa1","status":"pending","step":"3"}`+"\nAdded as step 3 of your plan"))
	step("", "Once you say yes I write it", msg("user", "[dun] step 3 (Proposal: "+coreUse+") approved by you"))
	step("write", `"path":"welcome.md"`, msg("tool", "wrote welcome.md (3 lines, new)"))
	step("write", `"section":"2"`, msg("tool", "Wrote the plan /home/sam/.dun/acp/dun-1/plan.md.\nStep 2 is [x] done."))
	step("", "Finished: welcome.md is written")
}
