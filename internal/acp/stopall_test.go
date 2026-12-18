package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// _dun/session/stop_all: advertised; the turn is stopped as Stop stops it
// (an interrupt), then the engine is sent stop-all and its result is the
// answer. agent N is that sub-agent's alone: no interrupt of the session.
func TestStopAll(t *testing.T) {
	r := newRig(t)
	if _, ok := agentMeta()["dun/stopAll"]; !ok {
		t.Fatal("initialize does not offer _dun/session/stop_all")
	}
	sid := r.newSession()
	type answer struct {
		raw json.RawMessage
		err error
	}
	call := func(params map[string]any) <-chan answer {
		ch := make(chan answer, 1)
		go func() {
			raw, err := r.cc.CallExtension(context.Background(), methodStopAll, params)
			ch <- answer{raw, err}
		}()
		return ch
	}
	got := call(map[string]any{"sessionId": sid})
	interrupted := false
	for {
		c := r.d.next()
		if c.Type == "interrupt" {
			interrupted = true
			continue
		}
		cmd, ok := c.Payload.(*proto.ControlCmd)
		if !ok || cmd.ID != "stop-all" || cmd.Action != "" {
			t.Fatalf("sent %s %+v", c.Type, c.Payload)
		}
		break
	}
	if !interrupted {
		t.Error("the turn was not stopped first")
	}
	r.d.emit(&proto.ControlEvent{ID: "stop-all", Message: `{"turn":true,"agents":["#2 build"],"jobs":["job #3 killed — ` + "`make`" + `"]}`})
	res := <-got
	if res.err != nil {
		t.Fatal(res.err)
	}
	var a stopAllAnswer
	if err := json.Unmarshal(res.raw, &a); err != nil || !a.Turn || len(a.Agents) != 1 || len(a.Jobs) != 1 || a.Calls == nil {
		t.Fatalf("answer %s", res.raw)
	}

	got = call(map[string]any{"sessionId": sid, "agent": 2})
	c := r.d.next()
	if cmd, ok := c.Payload.(*proto.ControlCmd); !ok || cmd.ID != "stop-all" || cmd.Action != "agent 2" {
		t.Fatalf("for a sub-agent, sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.ControlEvent{ID: "stop-all", Action: "agent 2", Message: `{"jobs":[],"failed":["job #1 has not exited yet"]}`})
	if res := <-got; res.err != nil || !strings.Contains(string(res.raw), "has not exited yet") || !strings.Contains(string(res.raw), `"turn":false`) {
		t.Fatalf("a sub-agent's answer %s %v", res.raw, res.err)
	}
	if _, err := r.cc.CallExtension(context.Background(), methodStopAll, map[string]any{}); err == nil {
		t.Error("no sessionId: taken")
	}
}
