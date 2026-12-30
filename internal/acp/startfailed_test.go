package acp

import (
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A start that failed fails no prompt (docs/dun-acp.md "A failed start"):
// dund saved the message. The client is told why (_dun/start_failed),
// then told it is over once an engine starts, and the reply ends the
// prompt as any.
func TestStartFailedFailsNoPrompt(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	ch := r.prompt(sid, "go")
	r.d.next()
	r.d.emit(&proto.EngineState{State: "start_failed", Reason: "no such binary"})
	r.barrier()
	pending(t, ch, "a failed start")
	said := func(reason string) bool {
		return slices.ContainsFunc(r.ed.takeExt(), func(x string) bool {
			return strings.HasPrefix(x, noteStartFailed+" ") && strings.Contains(x, `"reason":"`+reason+`"`)
		})
	}
	if !said("no such binary") {
		t.Fatal("the client was not told why")
	}
	r.d.emit(&proto.EngineState{State: "started"})
	r.barrier()
	if !said("") {
		t.Fatal("the client was not told an engine started")
	}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "go"}, &proto.Turn{Kind: "user"}, &proto.Token{Text: "hi"}, &proto.Done{})
	endedTurn(t, ch)
}

// A snapshot carries the last engine state: a failed start in it is said
// again (a reconnect, a reload), and a start made while the bridge was
// away clears what was said.
func TestStartFailedRidesTheSnapshot(t *testing.T) {
	r, _, ch := restartRig(t)
	r.ed.takeExt()
	r.d.restart("e2", nil, &proto.EngineState{State: "start_failed", Reason: "no such binary", Person: true})
	resubscribed(t, r)
	if x := r.ed.takeExt(); !slices.ContainsFunc(x, func(s string) bool {
		return strings.HasPrefix(s, noteStartFailed+" ") && strings.Contains(s, `"reason":"no such binary"`) && strings.Contains(s, `"person":true`)
	}) {
		t.Fatalf("the snapshot's failed start was not said: %q", x)
	}
	r.d.restart("e3", nil, &proto.EngineState{State: "started"})
	resubscribed(t, r)
	if x := r.ed.takeExt(); !slices.ContainsFunc(x, func(s string) bool {
		return strings.HasPrefix(s, noteStartFailed+" ") && strings.Contains(s, `"reason":""`)
	}) {
		t.Fatalf("a start in the gap did not clear it: %q", x)
	}
	_ = ch
}
