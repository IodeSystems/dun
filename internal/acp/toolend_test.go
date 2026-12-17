package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// _dun/tool/end: advertised, sent to the engine as tool-end with the call
// and the reason, answered {ended: true}; the engine's refusal (the call
// ended already) is the request's error. The call's end itself is its
// usual tool_call_update, from the engine's tool_result.
func TestToolEnd(t *testing.T) {
	r := newRig(t)
	if _, ok := agentMeta()["dun/toolEnd"]; !ok {
		t.Fatal("initialize does not offer _dun/tool/end")
	}
	sid := r.newSession()
	r.prompt(sid, "go")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"},
		&proto.ToolCall{CallID: "c1", Tool: "exec", Args: map[string]any{"command": "make slow"}})
	type answer struct {
		raw json.RawMessage
		err error
	}
	end := func(reason string) <-chan answer {
		ch := make(chan answer, 1)
		go func() {
			raw, err := r.cc.CallExtension(context.Background(), methodToolEnd, map[string]any{"sessionId": sid, "toolCallId": "c1", "reason": reason})
			ch <- answer{raw, err}
		}()
		return ch
	}
	got := end("wrong repo")
	c := r.d.next()
	cmd, ok := c.Payload.(*proto.ControlCmd)
	if !ok || cmd.ID != "tool-end" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	var a toolEndCmd
	if json.Unmarshal([]byte(cmd.Action), &a) != nil || a.Call != "c1" || a.Reason != "wrong repo" {
		t.Fatalf("action %q", cmd.Action)
	}
	r.d.emit(&proto.ControlEvent{ID: "tool-end", Action: "c1", Message: toolEnded})
	if res := <-got; res.err != nil || !strings.Contains(string(res.raw), `"ended":true`) {
		t.Fatalf("answer %s %v", res.raw, res.err)
	}
	got = end("")
	r.d.next()
	r.d.emit(&proto.ControlEvent{ID: "tool-end", Action: "c1", Message: "that call is not running: it ended already"})
	if res := <-got; res.err == nil || !strings.Contains(res.err.Error(), "ended already") {
		t.Fatalf("second end: %s %v", res.raw, res.err)
	}
	if _, err := r.cc.CallExtension(context.Background(), methodToolEnd, map[string]any{"sessionId": sid}); err == nil {
		t.Error("no toolCallId: taken")
	}
}
