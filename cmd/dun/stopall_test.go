package main

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// The stop-all control (Stop all; harness stopall.go): answered on the
// session with the harness's result as JSON and the action asked; "agent
// N" names a sub-agent, and one that is not there is said, not an error.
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
	if r := answer("agent 9"); len(r.Failed) != 1 || r.Failed[0] != "no sub-agent #9" {
		t.Errorf("no such sub-agent: %+v", r)
	}
}

// A sub-agent's own session sends stop-all as a control for its id: it
// reaches the child handler as one, never the session's own controls.
func TestStopAllControl_ChildFrame(t *testing.T) {
	inR, inW := io.Pipe()
	in := newInputStreamFrom(inR)
	frames := make(chan childFrame, 1)
	in.setChildFn(func(f childFrame) { frames <- f })
	ctl := make(chan string, 1)
	in.setCtrlCmd(func(id, _ string) { ctl <- id })
	c := proto.NewCommand("", &proto.ControlCmd{ID: "stop-all"})
	c.Session = "s.3"
	b, _ := json.Marshal(c)
	if _, err := inW.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-frames:
		if f.id != "s.3" || f.n != 3 || f.typ != "control" || f.ctl != "stop-all" {
			t.Errorf("frame %+v", f)
		}
	case id := <-ctl:
		t.Fatalf("the child's stop-all reached the session's controls: %s", id)
	case <-testwait.After(t):
		t.Fatal("no frame")
	}
}
