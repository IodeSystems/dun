package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// _dun/discuss: advertised; the engine is sent discuss with the step, the
// ask and start, and its answer (the sub-agent, or its refusal) is the
// reply.
func TestDiscuss(t *testing.T) {
	r := newRig(t)
	if _, ok := agentMeta()["dun/discuss"]; !ok {
		t.Fatal("initialize does not offer _dun/discuss")
	}
	sid := r.newSession()
	type answer struct {
		raw json.RawMessage
		err error
	}
	call := func(params map[string]any) <-chan answer {
		ch := make(chan answer, 1)
		go func() {
			raw, err := r.cc.CallExtension(context.Background(), methodDiscuss, params)
			ch <- answer{raw, err}
		}()
		return ch
	}
	got := call(map[string]any{"sessionId": sid, "step": "3", "ask": "pa1", "start": true})
	c := r.d.next()
	cmd, ok := c.Payload.(*proto.ControlCmd)
	if !ok || cmd.ID != "discuss" || cmd.Action != `{"ask":"pa1","start":true,"step":"3"}` {
		t.Fatalf("sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.ControlEvent{ID: "discuss", Action: cmd.Action, Message: `{"agent":2,"started":true}`})
	if res := <-got; res.err != nil || string(res.raw) != `{"agent":2,"started":true}` {
		t.Fatalf("answer %s %v", res.raw, res.err)
	}
	// The person's first message: sent with it; said when the engine ran it
	// as the discussion's first, and not said by an engine older than say.
	got = call(map[string]any{"sessionId": sid, "step": "5", "start": true, "say": "why Redis?"})
	cmd = r.d.next().Payload.(*proto.ControlCmd)
	if cmd.Action != `{"ask":"","say":"why Redis?","start":true,"step":"5"}` {
		t.Fatalf("sent %q", cmd.Action)
	}
	r.d.emit(&proto.ControlEvent{ID: "discuss", Action: cmd.Action, Message: `{"agent":3,"started":true,"said":true}`})
	if res := <-got; res.err != nil || string(res.raw) != `{"agent":3,"said":true,"started":true}` {
		t.Fatalf("said: %s %v", res.raw, res.err)
	}
	got = call(map[string]any{"sessionId": sid, "step": "6", "start": true, "say": "why Redis?"})
	cmd = r.d.next().Payload.(*proto.ControlCmd)
	r.d.emit(&proto.ControlEvent{ID: "discuss", Action: cmd.Action, Message: `{"agent":4,"started":true}`})
	if res := <-got; res.err != nil || string(res.raw) != `{"agent":4,"started":true}` {
		t.Fatalf("an old engine: %s %v", res.raw, res.err)
	}
	got = call(map[string]any{"sessionId": sid, "step": "4"})
	c = r.d.next()
	cmd = c.Payload.(*proto.ControlCmd)
	r.d.emit(&proto.ControlEvent{ID: "discuss", Action: cmd.Action, Message: `{"error":"step 4 holds no proposal or ask waiting on the person"}`})
	if res := <-got; res.err == nil || !strings.Contains(res.err.Error(), "holds no proposal") {
		t.Fatalf("a refusal: %s %v", res.raw, res.err)
	}
	// One of the person's asks: keyed by its id (harness discussyours.go).
	got = call(map[string]any{"sessionId": sid, "yours": "ya3"})
	c = r.d.next()
	cmd = c.Payload.(*proto.ControlCmd)
	if cmd.Action != `{"start":false,"yours":"ya3"}` {
		t.Fatalf("sent %q", cmd.Action)
	}
	r.d.emit(&proto.ControlEvent{ID: "discuss", Action: cmd.Action, Message: `{}`})
	if res := <-got; res.err != nil || string(res.raw) != `{"agent":0,"started":false}` {
		t.Fatalf("a lookup: %s %v", res.raw, res.err)
	}
	// A session review, from the gateway: keyed by its id, its item with it;
	// its end dismisses it (harness discussreview.go).
	got = call(map[string]any{"sessionId": sid, "review": "review:ab", "item": "1. A make target", "start": true})
	c = r.d.next()
	cmd = c.Payload.(*proto.ControlCmd)
	if cmd.Action != `{"end":false,"item":"1. A make target","review":"review:ab","start":true}` {
		t.Fatalf("sent %q", cmd.Action)
	}
	r.d.emit(&proto.ControlEvent{ID: "discuss", Action: cmd.Action, Message: `{"agent":1,"started":true}`})
	if res := <-got; res.err != nil || string(res.raw) != `{"agent":1,"started":true}` {
		t.Fatalf("a review: %s %v", res.raw, res.err)
	}
	if _, err := r.cc.CallExtension(context.Background(), methodDiscuss, map[string]any{"sessionId": sid}); err == nil {
		t.Error("no step: taken")
	}
}
