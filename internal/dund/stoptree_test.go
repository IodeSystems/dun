package dund

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// stoppedMark: ses is marked stopped (stoptree.go): paused "stopped",
// nothing queued, not in the queue, no engine.
func stoppedMark(svc *Service, ses *session) bool {
	ses.mu.Lock()
	running := ses.running
	ses.mu.Unlock()
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return !running && ses.spend.Paused == plansvc.PausedStopped && len(ses.queued) == 0 && !svc.plans.Queued(ses.id)
}

// recIndex is the index of the first record with prefix, -1 none.
func recIndex(sp *fakeSpawner, prefix string) int {
	return slices.IndexFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, prefix) })
}

// Stop all's sessions: StopTree on the root stops two children, a
// grandchild and a queued child. The deepest goes first; each running
// one gets its engine's stop-all (its turn, its job) and its engine is
// stopped; the queued one leaves the queue and never starts, a slot free
// or a message for it. The answer lists them; the root's engine runs on.
// No new session starts under a stopped one; the root still spawns.
func TestStopTree_StopsEveryLevelAndTheQueued(t *testing.T) {
	briefCaps(t, 16, 2)
	svc, sp, root := planSvc(t)
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "hi"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+root.id+": hi")
	c1 := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	c2 := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow "})
	c3 := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow  "})
	testwait.Until(t, "c1 and c2 at work", 0, func() bool {
		return briefStarted(sp, c1.ID, "slow") && briefStarted(sp, c2.ID, "slow")
	})
	if !strings.Contains(c3.Sent, "agents.max 2") {
		t.Fatalf("c3 is not queued: %q", c3.Sent)
	}
	s1, _ := svc.Get(alice, c1.ID)
	g1 := spawnBrief(t, svc, s1, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "g1 at work", 0, func() bool { return briefStarted(sp, g1.ID, "slow") })
	if err := svc.Send(alice, c2.ID, proto.NewCommand("", &proto.User{Content: "job"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+c2.ID+": job")

	r, err := svc.StopTree(alice, root.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Agents) != 4 || r.Agents[0] != g1.ID || !slices.Contains(r.Agents, c1.ID) || !slices.Contains(r.Agents, c2.ID) || !slices.Contains(r.Agents, c3.ID) {
		t.Fatalf("stopped %v, want %s first, then %s, %s and %s", r.Agents, g1.ID, c1.ID, c2.ID, c3.ID)
	}
	if len(r.Jobs) != 1 || !strings.Contains(r.Jobs[0], "job #3 killed") || len(r.Failed) != 0 {
		t.Fatalf("jobs %q failed %q", r.Jobs, r.Failed)
	}
	for _, id := range []string{g1.ID, c1.ID, c2.ID} {
		if recIndex(sp, "control "+id+": stop-all "+treeStopAction) < 0 || recIndex(sp, "stop "+id) < 0 {
			t.Errorf("%s: no stop-all and stop among %q", id, sp.received())
		}
	}
	if g, c := recIndex(sp, "stop "+g1.ID), recIndex(sp, "control "+c1.ID+": stop-all"); g > c {
		t.Errorf("g1 was stopped after c1's stop-all began (%d > %d)", g, c)
	}
	for _, id := range []string{g1.ID, c1.ID, c2.ID, c3.ID} {
		ses, _ := svc.Get(alice, id)
		if !stoppedMark(svc, ses) {
			t.Errorf("%s is not marked stopped", id)
		}
		if f := (sessionTree{svc, alice}).Facts(id); f.Run != "stopped" {
			t.Errorf("%s runs %q", id, f.Run)
		}
	}
	if recIndex(sp, "stop "+root.id) >= 0 || !root.loaded() {
		t.Error("the root's engine was stopped")
	}

	// The queued one: never started, with slots free and a message for it.
	if err := svc.Send(alice, c3.ID, proto.NewCommand("", &proto.User{Content: "[automatic] go on", Auto: true})); err != nil {
		t.Fatal(err)
	}
	svc.plans.Kick()
	if sp.hasRun(c3.ID) {
		t.Fatal("the queued child started")
	}

	if rep := svc.peerOp(s1, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Brief: "more", Folder: s1.workspace}}); !strings.Contains(rep.Error, "was stopped by the person") {
		t.Fatalf("a spawn under a stopped session: %+v", rep)
	}
	again := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "after"})
	testwait.Until(t, "the root's new child", 0, func() bool { return briefStarted(sp, again.ID, "after") })
}

// A spawn racing the stop: a child spawning while its tree is stopped
// either is refused or its session is found and stopped. None survives.
func TestStopTree_ASpawnRacingTheStop(t *testing.T) {
	briefCaps(t, 64, 64)
	svc, sp, root := planSvc(t)
	c1 := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "c1 at work", 0, func() bool { return briefStarted(sp, c1.ID, "slow") })
	s1, _ := svc.Get(alice, c1.ID)
	stop := make(chan struct{})
	var made, refused []string
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 50 {
			rep := svc.peerOp(s1, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Brief: "slow" + strings.Repeat(" ", i), Folder: s1.workspace}})
			if rep.Error != "" {
				refused = append(refused, rep.Error)
				return // c1 is stopped: every spawn after is refused
			}
			made = append(made, rep.ID)
			select {
			case <-stop:
				return
			default:
			}
		}
	}()
	testwait.Until(t, "a spawn by c1 through", 0, func() bool { // the race needs one
		kids, _ := svc.Descendants(alice, c1.ID)
		return len(kids) > 0
	})
	r, err := svc.StopTree(alice, root.id)
	close(stop)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range refused {
		if !strings.Contains(e, "was stopped by the person") && !strings.Contains(e, "is being stopped") {
			t.Errorf("refused for another reason: %s", e)
		}
	}
	kids, _ := svc.Descendants(alice, root.id)
	for _, id := range kids {
		ses, _ := svc.Get(alice, id)
		if !stoppedMark(svc, ses) {
			ses.actMu.Lock()
			why := fmt.Sprintf("paused %q, %d queued, in the queue %v, loaded %v, spawned by %s", ses.spend.Paused, len(ses.queued), svc.plans.Queued(ses.id), ses.loaded(), ses.spawnedBy)
			ses.actMu.Unlock()
			t.Errorf("%s survived the stop: %s; stopped %v", id, why, r.Agents)
		}
	}
	for _, id := range made {
		if !slices.Contains(kids, id) {
			t.Errorf("spawned %s is not under the root", id)
		}
	}
	if !slices.Contains(r.Agents, c1.ID) {
		t.Errorf("stopped %v: no c1", r.Agents)
	}
	t.Logf("%d spawned through, %d refused, %d stopped", len(made), len(refused), len(r.Agents))
}

// Per-session Stop does not cascade (docs/sessions.md "The cascade"): the
// root's engine stopped (dun session <id> stop) or its turn interrupted
// leaves its child running, unmarked.
func TestStopTree_StopEngineDoesNotCascade(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	c1 := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "c1 at work", 0, func() bool { return briefStarted(sp, c1.ID, "slow") })
	if err := svc.StopEngine(alice, root.id); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "stop "+root.id)
	s1, _ := svc.Get(alice, c1.ID)
	if !s1.loaded() || recIndex(sp, "stop "+c1.ID) >= 0 || recIndex(sp, "control "+c1.ID+": stop-all") >= 0 {
		t.Fatal("the root's stop reached its child")
	}
	s1.actMu.Lock()
	paused := s1.spend.Paused
	s1.actMu.Unlock()
	if paused != "" {
		t.Fatalf("the child is paused %q", paused)
	}
}
