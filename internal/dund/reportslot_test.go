package dund

import (
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/proto"
)

// An unread report holds no slot: the queue's idle rule does not read it
// (Carl 2026-12-29: "The slots are the queue processor, not resource
// locks"). The tree-settled check does (settleIdle;
// TestClientRun_TreeSettledOnceAfterTheLastReport).

// reportTo sends id a waking message, as a child's settle report wakes
// its spawner, from a session of its own (a message from the owner's
// spawner would be a reply to the owner's report, and wake nothing).
func reportTo(t *testing.T, svc *Service, id, text string) {
	t.Helper()
	fid, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	from, _ := svc.Get(alice, fid)
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "msg", To: id, Text: text, Wake: true}); rep.Error != "" {
		t.Fatalf("msg %s: %+v", id, rep)
	}
}

// reads is how many turns session id's engine took for a message with text.
func reads(t *testing.T, svc *Service, id, text string) int {
	ses, err := svc.Get(alice, id)
	if err != nil {
		return 0
	}
	n := 0
	for _, ev := range logEvents(t, ses) {
		if m, ok := ev.Payload.(*proto.Message); ok && m.Role == "assistant" && m.Content == "read: "+text {
			n++
		}
	}
	return n
}

// reportSvc is a dund with one slot (plans.running 1, agents.max 1)
// whose engines run a turn for a waking message.
func reportSvc(t *testing.T) (*Service, *fakeSpawner, *session) {
	t.Helper()
	briefCaps(t, 1, 1)
	svc, sp, root := planSvc(t)
	sp.peerTurns.Store(true)
	return svc, sp, root
}

func anyStarted(sp *fakeSpawner, id string) bool {
	return slices.ContainsFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, "user "+id+": ") })
}

// One slot: owner A idle with a report it has not read (its turn held),
// child B queued. B starts at once.
func TestReportSlot_AnUnreadReportGivesTheSlotBack(t *testing.T) {
	svc, sp, root := reportSvc(t)
	gate := make(chan struct{})
	sp.mu.Lock()
	sp.peerGate = gate
	sp.mu.Unlock()
	t.Cleanup(func() { close(gate) })
	a := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "a first"})
	as, _ := svc.Get(alice, a.ID)
	testwait.Until(t, "A's turn", 0, func() bool { return briefStarted(sp, a.ID, "a first") && !as.busy() })
	reportTo(t, svc, a.ID, "report for a")
	if r := waitRecord(t, sp, "peer "+a.ID+": from "); !strings.Contains(r, "wake=true") {
		t.Fatalf("the report wakes nothing: %s", r)
	}
	b := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "b first"})
	testwait.Until(t, "B's start, with A's report unread", 0, func() bool { return briefStarted(sp, b.ID, "b first") })
}

// One slot, two owners, each sent a report: each reads it once, in turn.
func TestReportSlot_TwoOwnersTakeTurns(t *testing.T) {
	svc, sp, root := reportSvc(t)
	o1 := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "one"})
	s1, _ := svc.Get(alice, o1.ID)
	testwait.Until(t, "O1's turn", 0, func() bool { return briefStarted(sp, o1.ID, "one") && !s1.busy() })
	o2 := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "two"})
	s2, _ := svc.Get(alice, o2.ID)
	testwait.Until(t, "O2's turn", 0, func() bool { return briefStarted(sp, o2.ID, "two") && !s2.busy() })
	reportTo(t, svc, o2.ID, "report two") // O2 runs: read now
	reportTo(t, svc, o1.ID, "report one") // O1 yielded to O2: it waits for the slot
	testwait.Until(t, "both reports read", 0, func() bool {
		return reads(t, svc, o1.ID, "report one") > 0 && reads(t, svc, o2.ID, "report two") > 0
	})
	if n1, n2 := reads(t, svc, o1.ID, "report one"), reads(t, svc, o2.ID, "report two"); n1 != 1 || n2 != 1 {
		t.Fatalf("reads: O1 %d, O2 %d; want 1 each", n1, n2)
	}
}

// A report is read once: its turn, then the owner's yield to a queued
// one, then a later start of the owner, read it once in all.
func TestReportSlot_ReadExactlyOnce(t *testing.T) {
	svc, sp, root := reportSvc(t)
	a := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "a first"})
	as, _ := svc.Get(alice, a.ID)
	testwait.Until(t, "A's turn", 0, func() bool { return briefStarted(sp, a.ID, "a first") && !as.busy() })
	reportTo(t, svc, a.ID, "the report")
	testwait.Until(t, "A reads it", 0, func() bool { return reads(t, svc, a.ID, "the report") > 0 })
	b := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "b first"})
	testwait.Until(t, "B's start", 0, func() bool { return anyStarted(sp, b.ID) })
	if err := svc.Send(alice, a.ID, proto.NewCommand("", &proto.User{Content: "a again"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "A's next start", 0, func() bool { return briefStarted(sp, a.ID, "a again") })
	testwait.Until(t, "A's next turn's end", 0, func() bool { return !as.busy() })
	if n := reads(t, svc, a.ID, "the report"); n != 1 {
		t.Fatalf("the report read %d times", n)
	}
}
