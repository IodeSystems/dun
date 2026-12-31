package acpgw

import (
	"encoding/json"
	"testing"
)

// dun-acp's end of a call its turn left running passes a woken session's
// load; any other update of the replay does not.
func TestOrphanEndPassesLoad(t *testing.T) {
	t.Parallel()
	note := func(update string) msg {
		return msg{f: fields{"jsonrpc": json.RawMessage(`"2.0"`), "method": json.RawMessage(`"session/update"`),
			"params": json.RawMessage(`{"sessionId":"s1","update":` + update + `}`)}}
	}
	if !orphanEnd(note(`{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed","_meta":{"dun":{"ended":"turn"}}}`)) {
		t.Error("the orphan end was not taken")
	}
	for _, u := range []string{
		`{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed"}`,
		`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"x"},"_meta":{"dun":{"ended":"turn"}}}`,
	} {
		if orphanEnd(note(u)) {
			t.Errorf("taken: %s", u)
		}
	}
}
