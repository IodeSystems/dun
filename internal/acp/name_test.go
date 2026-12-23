package acp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// _dun/session/name: advertised; the engine is sent the control name (no
// prompt, so no turn) and its title is the answer; its error is one.
func TestName(t *testing.T) {
	r := newRig(t)
	if _, ok := agentMeta()["dun/name"]; !ok {
		t.Fatal("initialize does not offer _dun/session/name")
	}
	sid := r.newSession()
	type answer struct {
		raw json.RawMessage
		err error
	}
	call := func() <-chan answer {
		ch := make(chan answer, 1)
		go func() {
			raw, err := r.cc.CallExtension(context.Background(), methodName, map[string]any{"sessionId": sid})
			ch <- answer{raw, err}
		}()
		return ch
	}
	got := call()
	c := r.d.next()
	if cmd, ok := c.Payload.(*proto.ControlCmd); !ok || cmd.ID != "name" {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.ControlEvent{ID: "name", Message: `{"title":"Welcome note"}`})
	res := <-got
	var a struct {
		Title string `json:"title"`
	}
	if res.err != nil || json.Unmarshal(res.raw, &a) != nil || a.Title != "Welcome note" {
		t.Fatalf("answer %s %v", res.raw, res.err)
	}

	got = call()
	r.d.next()
	r.d.emit(&proto.ControlEvent{ID: "name", Message: `{"error":"no model to ask"}`})
	if res := <-got; res.err == nil {
		t.Fatalf("an error answered %s", res.raw)
	}
	if _, err := r.cc.CallExtension(context.Background(), methodName, map[string]any{}); err == nil {
		t.Error("no sessionId: taken")
	}
}
