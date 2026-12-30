package dund

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// A client's client_state shows in the session list until it detaches or
// closes; an attached client that sent none is headless. The engine's last
// event and its state are there too.
func TestSessionListClients(t *testing.T) {
	svc, _, _ := newSvc(t)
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
	b := dial(t, sock)
	b.send("c3", id, &proto.Subscribe{})
	b.until(ackOf("c3"))
	since := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	a.send("c4", id, &proto.ClientState{Kind: proto.ClientACP, Name: "IntelliJ 2026.3", Pending: 2, PendingSince: since})
	if p := a.until(ackOf("c4")).Payload.(*proto.Ack); p.Error != "" {
		t.Fatal(p.Error)
	}

	sum := func() proto.SessionSummary {
		for _, s := range svc.List(me) {
			if s.ID == id {
				return s
			}
		}
		t.Fatal("session not listed")
		return proto.SessionSummary{}
	}
	// The session's first event comes from its engine on its own time
	// (late under load): wait for it, not just the ack.
	var s proto.SessionSummary
	testwait.Eventually(t, func() bool { s = sum(); return s.LastEvent != "" })
	if len(s.Clients) != 2 || s.Clients[0].Kind != proto.ClientACP || s.Clients[0].Pending != 2 ||
		s.Clients[0].Name != "IntelliJ 2026.3" || s.Clients[1].Kind != proto.ClientHeadless {
		t.Fatalf("clients: %+v", s.Clients)
	}
	if n, at := s.Pending(); n != 2 || at.Format(time.RFC3339) != since {
		t.Fatalf("pending: %d %v", n, at)
	}
	if s.State != proto.SessionIdle || s.LastEvent == "" || s.LastEventAt == "" {
		t.Fatalf("state %q last %q at %q", s.State, s.LastEvent, s.LastEventAt)
	}

	// Detached, its state goes.
	a.send("c5", id, &proto.Detach{})
	a.until(ackOf("c5"))
	if s := sum(); len(s.Clients) != 1 || s.Clients[0].Kind != proto.ClientHeadless {
		t.Fatalf("after detach: %+v", s.Clients)
	}

	// A closed connection's state goes too.
	b.send("c6", id, &proto.ClientState{Kind: proto.ClientTUI})
	b.until(ackOf("c6"))
	if s := sum(); len(s.Clients) != 1 || s.Clients[0].Kind != proto.ClientTUI {
		t.Fatalf("tui: %+v", s.Clients)
	}
	b.c.Close()
	if !testwait.Eventually(t, func() bool { return len(sum().Clients) == 0 }) {
		t.Fatalf("after close: %+v", sum().Clients)
	}
}

// The state follows turn_state: busy in a turn, asking on a question.
func TestSummaryState(t *testing.T) {
	s := &session{running: true, log: proto.NewLog("s1", 16), id: "s1", workspace: t.TempDir()}
	s.track(proto.NewEvent(&proto.TurnState{Phase: proto.PhaseWorking}))
	if got := s.summary(); got.State != proto.SessionBusy || got.LastEvent != "turn_state" {
		t.Fatalf("busy: %+v", got)
	}
	s.track(proto.NewEvent(&proto.TurnState{Phase: proto.PhaseWaitingAnswer, Ask: &proto.Ask{AskID: "a1"}}))
	if got := s.summary(); got.State != proto.SessionAsking {
		t.Fatalf("asking: %+v", got)
	}
	s.track(proto.NewEvent(idleTurn()))
	if got := s.summary(); got.State != proto.SessionIdle {
		t.Fatalf("idle: %+v", got)
	}
	s.running = false
	if got := s.summary(); got.State != "" {
		t.Fatalf("stopped: %+v", got)
	}
}

// A child is done once it reported and its engine stopped, or its step
// ended it; a root never is (SessionSummary.Done, sessionFacts' "done").
func TestSummaryDone(t *testing.T) {
	s := &session{running: true, log: proto.NewLog("s1", 16), id: "s1", workspace: t.TempDir(), lastReport: "Done: fixed"}
	if s.summary().Done {
		t.Fatal("a root that reported is not done")
	}
	s.child = &childRec{Step: "o1#2"}
	if s.summary().Done {
		t.Fatal("a child whose engine runs is not done")
	}
	s.running = false
	if !s.summary().Done {
		t.Fatal("a child that reported and stopped is done")
	}
	s.lastReport, s.child.Ended = "", true
	if !s.summary().Done {
		t.Fatal("a child its step ended is done")
	}
}

// A turn that ended on signal_state waiting_on_other runs no more: the
// session is not busy (the list, its peer row, a message to it), though it
// still holds its engine (occupied, no idle loop) until the next turn.
// Before, dund keyed busy on phase != idle and said busy as long as it
// waited (the owner sims' ten-minute waits).
func TestWaitingOtherIsNotBusy(t *testing.T) {
	s := &session{running: true, log: proto.NewLog("s1", 16), id: "s1", workspace: t.TempDir()}
	s.track(proto.NewEvent(&proto.TurnState{Phase: proto.PhaseWorking}))
	s.track(proto.NewEvent(&proto.Done{}))
	s.track(proto.NewEvent(&proto.TurnState{Phase: proto.PhaseWaitingOther, Signaled: proto.SignalWaitingOther}))
	if got := s.summary(); got.State != proto.SessionIdle {
		t.Errorf("summary after a waiting_on_other end: %q, want idle", got.State)
	}
	if s.busy() {
		t.Error("busy() after a waiting_on_other end")
	}
	if row := s.peerRow(""); row.State != "idle" {
		t.Errorf("peer row: %q, want idle", row.State)
	}
	s.actMu.Lock()
	occ := s.occupied()
	s.actMu.Unlock()
	if !occ {
		t.Error("a waiting_other session is to keep its engine (occupied)")
	}
	if s.loopIdle(0, time.Time{}) {
		t.Error("an idle loop fired on a waiting_other session")
	}
	// The next turn is a turn again; its idle end frees the engine.
	s.track(proto.NewEvent(&proto.TurnState{Phase: proto.PhaseWorking}))
	if got := s.summary(); got.State != proto.SessionBusy {
		t.Errorf("the next turn: %q, want busy", got.State)
	}
	s.track(proto.NewEvent(idleTurn()))
	s.actMu.Lock()
	occ = s.occupied()
	s.actMu.Unlock()
	if occ || s.summary().State != proto.SessionIdle {
		t.Errorf("idle after the next turn: occupied %v, state %q", occ, s.summary().State)
	}
}

// The summary names the epoch its last seq is numbered in, so a client that
// keeps the seq can tell a restarted dund's log from the one it read.
func TestSummaryEpoch(t *testing.T) {
	s := &session{running: true, log: proto.NewLog("s1", 16), id: "s1", workspace: t.TempDir()}
	if got := s.summary(); got.Epoch == "" || got.Epoch != s.log.Epoch() {
		t.Fatalf("epoch %q, log's %q", got.Epoch, s.log.Epoch())
	}
}

// A client's build is its connection's hello, said before or after its
// client_state; one that sent no hello has none (`dun dund version`).
func TestSessionListClientBuilds(t *testing.T) {
	svc, _, _ := newSvc(t)
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go NewServer(svc, UnixPeer).Serve(ln)
	me := "unix:" + strconv.Itoa(os.Getuid())
	hello := func(cid string) func(proto.Event) bool {
		return func(ev proto.Event) bool { return ev.Re == cid }
	}

	a := dial(t, sock)
	a.send("h1", "", &proto.Hello{Version: "v1-old"})
	a.until(hello("h1"))
	a.send("c1", "", &proto.Create{Workspace: t.TempDir()})
	id := a.until(ackOf("c1")).Session
	a.send("c2", id, &proto.Subscribe{})
	a.until(ackOf("c2"))
	a.send("c3", id, &proto.ClientState{Kind: proto.ClientACP})
	a.until(ackOf("c3"))
	b := dial(t, sock)
	b.send("c4", id, &proto.Subscribe{})
	b.until(ackOf("c4"))
	b.send("c5", id, &proto.ClientState{Kind: proto.ClientTUI})
	b.until(ackOf("c5"))

	builds := func() map[string]string {
		for _, s := range svc.List(me) {
			if s.ID == id {
				m := map[string]string{}
				for _, c := range s.Clients {
					m[c.Kind] = c.Version
				}
				return m
			}
		}
		t.Fatal("session not listed")
		return nil
	}
	if got := builds(); got[proto.ClientACP] != "v1-old" || got[proto.ClientTUI] != "" {
		t.Fatalf("builds: %v", got)
	}
	// A hello after the client_state counts too.
	b.send("h2", "", &proto.Hello{Version: "v2"})
	b.until(hello("h2"))
	if got := builds(); got[proto.ClientACP] != "v1-old" || got[proto.ClientTUI] != "v2" {
		t.Fatalf("builds after hello: %v", got)
	}
}

// The engine's build is its ready's, while it runs.
func TestSummaryEngineBuild(t *testing.T) {
	s := &session{running: true, log: proto.NewLog("s1", 16), id: "s1", workspace: t.TempDir()}
	if got := s.summary(); got.Engine != "" {
		t.Fatalf("before ready: %q", got.Engine)
	}
	s.track(proto.NewEvent(&proto.Ready{Version: "v7"}))
	if got := s.summary(); got.Engine != "v7" {
		t.Fatalf("after ready: %q", got.Engine)
	}
	s.running = false
	if got := s.summary(); got.Engine != "" {
		t.Fatalf("stopped: %q", got.Engine)
	}
}
