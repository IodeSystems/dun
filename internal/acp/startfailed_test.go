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
