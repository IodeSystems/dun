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
	// Its row carries the one parent link, SpawnedBy, and "parent" for
	// readers older than it (OldParent, one release).
	if row.SpawnedBy != id || row.OldParent != id || row.Agent != 2 || row.Title != "fix the build" || !row.Running || row.State != proto.SessionBusy {
		t.Errorf("the sub-agent's row: %+v", row)
	}
	// parentOf reads the session's SpawnedBy, never the id's shape: an id
	// shaped as a sub-agent's that dund never made has no parent.
	if got := svc.parentOf(child); got != id {
		t.Errorf("parentOf(%s) = %q, want %q", child, got, id)
	}
	if got := svc.parentOf(id + ".9"); got != "" {
		t.Errorf("parentOf(%s.9) = %q: read from the id's shape", id, got)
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

// A sub-agent's row is named for what it does: a plan step's sub-agent by
// its step's title, not its brief's first line ("Work step 2.1 of your
// parent's plan:"); any other by its brief's first line.
func TestHosted_RowNamesItsStep(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "stepagent"})); err != nil {
		t.Fatal(err)
	}
	var row proto.SessionSummary
	waitFor(t, func() bool {
		for _, r := range svc.List(alice) {
			if r.ID == id+".3" {
				row = r
				return true
			}
		}
		return false
	})
	if row.Title != "Write the parser" || row.SpawnedBy != id || row.State != proto.SessionBusy {
		t.Errorf("the step's sub-agent's row: %+v", row)
	}
}

func TestHostedTitle(t *testing.T) {
	for in, want := range map[string]string{
		"fix the build":                  "fix the build",
		"\n\n  Find the list code\nmore": "Find the list code",
		"Work step 3 of your parent's plan:\n\n## 3 [ ] Ship it\n": "Ship it",
		"Work step 3 of your parent's plan:\n\nno heading":         "Work step 3 of your parent's plan:",
		"": "",
	} {
		if got := hostedTitle(in); got != want {
			t.Errorf("hostedTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

// A sub-agent started in another folder lists that folder as its
// workspace, not its parent's (docs/asks.md "The agent chain").
func TestHosted_RowSaysItsFolder(t *testing.T) {
	svc, _, _ := newSvc(t)
	ws := t.TempDir()
	id, err := svc.Create(alice, ws, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "diragent"})); err != nil {
		t.Fatal(err)
	}
	var row, parent proto.SessionSummary
	waitFor(t, func() bool {
		for _, r := range svc.List(alice) {
			if r.ID == id+".4" {
				row = r
			}
			if r.ID == id {
				parent = r
			}
		}
		return row.ID != ""
	})
	if row.Workspace != "/srv/site" || row.SpawnedBy != id || parent.Workspace != ws {
		t.Errorf("the sub-agent's row: %+v; its parent's workspace %q", row, parent.Workspace)
	}
}
