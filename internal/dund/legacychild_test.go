package dund

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// An older engine's in-process child (legacychild.go): its transcript on
// disk is a session a client reads, under a session its principal may see;
// no row lists it, and it takes no command.
func TestLegacyChild_ReadOnly(t *testing.T) {
	svc, _, _ := newSvc(t)
	ws := t.TempDir()
	id, err := svc.Create(alice, ws, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	child := id + ".2"
	if _, err := svc.Get(alice, child); err != ErrNoSession {
		t.Errorf("no transcript yet: %v", err)
	}
	p := harness.SessionFile(ws, child)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(alice, child); err != nil {
		t.Fatalf("Get(%s): %v", child, err)
	}
	if _, err := svc.Get(bob, child); err != ErrNoSession {
		t.Errorf("another principal sees it: %v", err)
	}
	if got := svc.parentOf(child); got != id {
		t.Errorf("parentOf(%s) = %q, want %q", child, got, id)
	}
	err = svc.Send(alice, child, proto.NewCommand("", &proto.User{Content: "go on"}))
	if err == nil || !strings.Contains(err.Error(), "read only") {
		t.Errorf("a message to it: %v", err)
	}
	for _, r := range svc.List(alice) {
		if r.ID == child {
			t.Errorf("a row lists it: %+v", r)
		}
	}
}

// An older engine's event tagged with its child's id goes in no log: not
// the parent's, and no child's.
func TestLegacyChild_EventDropped(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	parent, _ := svc.Get(alice, id)
	_, sub, err := parent.log.Subscribe(0, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	for _, c := range []string{"childev", "after"} {
		if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: c})); err != nil {
			t.Fatal(err)
		}
	}
	for {
		ev := next(t, sub, "message")
		m := ev.Payload.(*proto.Message)
		if strings.HasPrefix(m.Content, "child re:") {
			t.Fatalf("the child's event is in the parent's log: %+v", ev)
		}
		if strings.Contains(m.Content, "after") {
			break
		}
	}
	if svc.hostedByID(id+".2") != nil {
		t.Error("a child's session was made for the event")
	}
}
