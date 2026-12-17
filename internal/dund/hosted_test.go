package dund

import (
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A sub-agent is a session hosted by its parent's engine (hosted.go): dund
// lists it under its parent, keeps its events in its own log, and sends its
// commands to the parent's engine with its id on them.
func TestHosted_ListLogAndCommands(t *testing.T) {
	svc, sp, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	// The parent's engine says its sub-agent 2.
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "agent"})); err != nil {
		t.Fatal(err)
	}
	child := id + ".2"
	waitFor(t, func() bool {
		for _, r := range svc.List(alice) {
			if r.ID == child {
				return true
			}
		}
		return false
	})
	var row proto.SessionSummary
	for _, r := range svc.List(alice) {
		if r.ID == child {
			row = r
		}
	}
	if row.Parent != id || row.Agent != 2 || row.Title != "fix the build" || !row.Running || row.State != proto.SessionBusy {
		t.Errorf("the sub-agent's row: %+v", row)
	}

	// Its own session: a message to it goes to its parent's engine, tagged
	// with its id, and its answer is in its log, not the parent's.
	ses, err := svc.Get(alice, child)
	if err != nil {
		t.Fatalf("Get(%s): %v", child, err)
	}
	_, sub, err := ses.log.Subscribe(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if err := svc.Send(alice, child, proto.NewCommand("", &proto.User{Content: "go on"})); err != nil {
		t.Fatal(err)
	}
	msg := next(t, sub, "message")
	if msg.Session != child {
		t.Errorf("the child's message: session %q", msg.Session)
	}
	if !slices.Contains(sp.received(), "child "+child+": go on") {
		t.Errorf("the engine got %v", sp.received())
	}
	parent, _ := svc.Get(alice, id)
	evs, psub, err := parent.log.Subscribe(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	psub.Close()
	for _, ev := range evs {
		if m, ok := ev.Payload.(*proto.Message); ok && strings.HasPrefix(m.Content, "child re:") {
			t.Errorf("the child's reply is in the parent's log: %+v", ev)
		}
	}
	// An answer to its question goes the same way.
	if err := svc.Send(alice, child, proto.NewCommand("", &proto.Answer{Value: "b"})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return slices.Contains(sp.received(), "child answer "+child+": b") })
}

// A sub-agent's id is found only under a session its principal may see,
// and only for a child that exists.
func TestHosted_GetNeedsTheParent(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(alice, id+".7"); err != ErrNoSession {
		t.Errorf("no such child: %v", err)
	}
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "agent"})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { _, err := svc.Get(alice, id+".2"); return err == nil })
	if _, err := svc.Get(bob, id+".2"); err != ErrNoSession {
		t.Errorf("another principal sees it: %v", err)
	}
	if _, err := svc.Get(alice, "nope.2"); err != ErrNoSession {
		t.Errorf("no parent: %v", err)
	}
}
