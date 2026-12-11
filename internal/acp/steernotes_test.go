package acp

import (
	"context"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"
)

// waitExt waits for n extension notifications and returns them.
func (e *fakeEditor) waitExt(t *testing.T, n int) []string {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && len(got) < n; time.Sleep(10 * time.Millisecond) {
		got = append(got, e.takeExt()...)
	}
	if len(got) < n {
		t.Fatalf("want %d extension notifications, got %q", n, got)
	}
	return got
}

// A steering message is said back as it goes: delivered (with the call
// whose result took it), then done when that turn ends; one taken back is
// withdrawn. Each carries the client's id from _meta.
func TestSteeringNotifications(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	first := r.prompt(sid, "fix it")
	r.d.next()
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "fix it"}, &proto.Turn{Kind: "user"})
	steer := func(text, id string) {
		t.Helper()
		if _, err := r.cc.CallExtension(context.Background(), methodSteering, map[string]any{
			"sessionId": sid, "_meta": map[string]any{steerIDKey: id}, "prompt": []map[string]string{{"type": "text", "text": text}},
		}); err != nil {
			t.Fatal(err)
		}
		r.d.next()
	}
	steer("also the tests", "q1")
	r.d.emit(&proto.UserEcho{ID: "m2", Content: "also the tests", Queued: true},
		&proto.ToolCall{CallID: "c1", Tool: "exec"}, &proto.ToolResult{CallID: "c1", Tool: "exec"},
		&proto.Delivered{IDs: []string{"m2"}, CallID: "c1"})
	got := r.ed.waitExt(t, 1)
	if want := noteSteering + ` {"callId":"c1","id":"q1","sessionId":"` + string(sid) + `","state":"delivered","text":"also the tests"}`; got[0] != want {
		t.Fatalf("delivered:\n%s\nwant\n%s", got[0], want)
	}

	steer("never mind", "q2")
	r.d.emit(&proto.UserEcho{ID: "m3", Content: "never mind", Queued: true})
	if _, err := r.cc.CallExtension(context.Background(), methodUnsteer, map[string]any{"sessionId": sid}); err != nil {
		t.Fatal(err)
	}
	if c := r.d.next(); c.Payload == nil || c.Payload.(*proto.ControlCmd).ID != "unqueue" {
		t.Fatalf("unsteer sent %s %+v", c.Type, c.Payload)
	}
	r.d.emit(&proto.Withdrawn{IDs: []string{"m3"}})
	got = r.ed.waitExt(t, 1)
	if !strings.Contains(got[0], `"id":"q2"`) || !strings.Contains(got[0], `"state":"withdrawn"`) {
		t.Fatalf("withdrawn: %s", got[0])
	}

	r.d.emit(&proto.Done{})
	if res := waitPrompt(t, first); res.stop != sdk.StopReasonEndTurn {
		t.Fatalf("prompt: %+v", res)
	}
	got = r.ed.waitExt(t, 1)
	if !strings.Contains(got[0], `"id":"q1"`) || !strings.Contains(got[0], `"state":"done"`) || !strings.Contains(got[0], `"stopReason":"end_turn"`) {
		t.Fatalf("done: %s", got[0])
	}
	time.Sleep(50 * time.Millisecond)
	if x := r.ed.takeExt(); len(x) != 0 {
		t.Fatalf("more: %q (a withdrawn message has no done)", x)
	}
}

// dun says in initialize that it takes steering and says what became of it.
func TestSteeringCaps(t *testing.T) {
	r := newRig(t)
	res, err := r.cc.Initialize(context.Background(), sdk.InitializeRequest{ProtocolVersion: sdk.ProtocolVersionNumber})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.AgentCapabilities.Meta["dun/steering"]) != `{"notifications":true,"unsteer":true}` {
		t.Fatalf("agentCapabilities._meta: %v", res.AgentCapabilities.Meta)
	}
}
