package main

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/std/testwait"
)

// The stop-all control (Stop all; harness stopall.go): answered on the
// session with the harness's result as JSON and the action asked; an
// older gateway's "agent N" named an in-process child: none runs (6e), and
// that is said, not an error.
func TestStopAllControl(t *testing.T) {
	g := newEngineRig(t, okRunner{})
	answer := func(action string) harness.StopAllResult {
		t.Helper()
		g.send(&proto.ControlCmd{ID: "stop-all", Action: action})
		ev := g.waitFor("stop-all's answer", func(ev map[string]any) bool {
			return ev["type"] == "control" && ev["id"] == "stop-all" && (ev["action"] == action || action == "" && ev["action"] == nil)
		})
		var r harness.StopAllResult
		if err := json.Unmarshal([]byte(ev["message"].(string)), &r); err != nil {
			t.Fatalf("message %v: %v", ev["message"], err)
		}
		return r
	}
	if r := answer(""); r.Turn || len(r.Agents)+len(r.Jobs)+len(r.Calls)+len(r.Failed) > 0 {
		t.Errorf("nothing running: %+v", r)
	}
	if r := answer("agent 9"); len(r.Failed) != 1 || r.Failed[0] != `stop-all: "agent 9": no child runs in this engine (6e)` {
		t.Errorf("an older gateway's agent 9: %+v", r)
	}
}

// An older dund's stop-all for a hosted sub-agent's session (<id>.<n>)
// is dropped: it never reaches the session's own controls; the session's
// own stop-all after it does.
func TestStopAllControl_OldChildFrameDropped(t *testing.T) {
	inR, inW := io.Pipe()
	in := newInputStreamFrom(inR)
	ctl := make(chan string, 2)
	in.setCtrlCmd(func(id, _, _ string) { ctl <- id })
	old := proto.NewCommand("", &proto.ControlCmd{ID: "stop-all-old"})
	old.Session = "s.3"
	mine := proto.NewCommand("", &proto.ControlCmd{ID: "stop-all"})
	for _, c := range []proto.Command{old, mine} {
		b, _ := json.Marshal(c)
		if _, err := inW.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case id := <-ctl:
		if id != "stop-all" {
			t.Fatalf("the old child's stop-all reached the session's controls: %s", id)
		}
	case <-testwait.After(t):
		t.Fatal("the session's own stop-all did not arrive")
	}
}
