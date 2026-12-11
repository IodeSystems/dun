package dund

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A session's origin is the first client that said what it is: it stays
// when that client goes and another comes, and across a restart of dund.
// dun-acp's desk marks dund's sessions with it (docs/dun-acp.md "dund's
// sessions in the desk").
func TestSessionOrigin(t *testing.T) {
	svc, sp, dir := newSvc(t)
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go NewServer(svc, UnixPeer).Serve(ln)
	me := "unix:" + strconv.Itoa(os.Getuid())

	a := dial(t, sock)
	a.send("c1", "", &proto.Create{Workspace: t.TempDir()})
	id := a.until(ackOf("c1")).Session
	a.send("c2", id, &proto.Subscribe{})
	a.until(ackOf("c2"))
	origin := func(s *Service) *proto.ClientState {
		for _, x := range s.List(me) {
			if x.ID == id {
				return x.Origin
			}
		}
		t.Fatal("session not listed")
		return nil
	}
	if o := origin(svc); o != nil {
		t.Fatalf("origin before any client said: %+v", o)
	}
	a.send("c3", id, &proto.ClientState{Kind: proto.ClientACP, Name: "IntelliJ IDEA 2026.3", Pending: 1})
	a.until(ackOf("c3"))
	a.send("c4", id, &proto.Detach{})
	a.until(ackOf("c4"))
	b := dial(t, sock)
	b.send("c5", id, &proto.Subscribe{})
	b.until(ackOf("c5"))
	b.send("c6", id, &proto.ClientState{Kind: proto.ClientTUI})
	b.until(ackOf("c6"))
	if o := origin(svc); o == nil || o.Kind != proto.ClientACP || o.Name != "IntelliJ IDEA 2026.3" || o.Pending != 0 {
		t.Fatalf("origin: %+v", o)
	}
	setAsked(t, id, true)
	svc.Close()
	svc2, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	defer svc2.Close()
	if o := origin(svc2); o == nil || o.Kind != proto.ClientACP || o.Name != "IntelliJ IDEA 2026.3" {
		t.Fatalf("origin after a restart: %+v", o)
	}
}

// The HTTP API's create marks its session web; a client that says what it
// is later does not change that.
func TestSetOriginWeb(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	svc.SetOrigin(alice, id, proto.ClientWeb)
	svc.SetOrigin(alice, id, proto.ClientTUI)
	if l := svc.List(alice); len(l) != 1 || l[0].Origin == nil || l[0].Origin.Kind != proto.ClientWeb {
		t.Fatalf("list: %+v", l)
	}
	svc.SetOrigin(bob, id, proto.ClientTUI) // not a member: nothing
}

// Two clients resuming one saved conversation at once (an editor and
// dun-acp's desk) start one engine: the second waits for the first and
// gets the session it started. Two engines would both write its
// transcript.
func TestConcurrentResumeStartsOneEngine(t *testing.T) {
	svc, sp, _ := newSvc(t)
	ws := t.TempDir()
	const n = 4
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids[i], errs[i] = svc.Create(alice, ws, nil, "20261211-090000")
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil || ids[i] != "20261211-090000" {
			t.Fatalf("resume %d: %q %v", i, ids[i], errs[i])
		}
	}
	resumes := 0
	for _, args := range sp.spawnArgs() {
		if slices.Contains(args, "--resume") {
			resumes++
		}
	}
	if resumes != 1 {
		t.Fatalf("%d engines resumed the session: %v", resumes, sp.spawnArgs())
	}
	if l := svc.List(alice); len(l) != 1 {
		t.Fatalf("list: %+v", l)
	}
}
