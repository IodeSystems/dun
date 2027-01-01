package dund

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// briefCaps sets plans.running and agents.max for a test.
func briefCaps(t *testing.T, running, perSpawner int) {
	t.Helper()
	planCaps(t, running, 0)
	old := agentsMax
	agentsMax = func() int { return perSpawner }
	t.Cleanup(func() { agentsMax = old })
}

// spawnBrief is from's `dunctl agent run --brief`, as its engine asks dund.
func spawnBrief(t *testing.T, svc *Service, from *session, req proto.PlanSpawnReq) proto.PeerReply {
	t.Helper()
	if req.Folder == "" {
		req.Folder = from.workspace
	}
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &req})
	if rep.Error != "" {
		t.Fatalf("brief spawn: %+v", rep)
	}
	return rep
}

// briefStarted: id's engine got brief as its first message.
func briefStarted(sp *fakeSpawner, id, brief string) bool {
	return slices.Contains(sp.received(), "user "+id+": "+brief)
}

// A brief's child is a spawned session: an id of its own (not <parent>.<n>),
// SpawnedBy its spawner, its brief its one first message, its start
// settings flags at each start (not in its registry args, so an older dund
// starts it without them). Its turn's end reaches its spawner as a message
// by the one message verb: "<child> finished: <its last reply>".
func TestBriefChild_IsASpawnedSessionAndReportsItsFinish(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	rep := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "fix it", Effort: "2.5", Skills: []string{"review"}})
	if _, _, shaped := proto.ParseChildSession(rep.ID); shaped || rep.ID == root.id {
		t.Fatalf("id %q: want an opaque id of its own", rep.ID)
	}
	if sum := summaryOf(t, svc, rep.ID); sum.SpawnedBy != root.id {
		t.Fatalf("summary: %+v", sum)
	}
	testwait.Until(t, "its brief", 0, func() bool { return briefStarted(sp, rep.ID, "fix it") })
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "control "+rep.ID+":") {
			t.Fatalf("a brief's child got a control: %q", r)
		}
	}
	var args []string
	for _, a := range sp.spawnArgs() {
		if i := slices.Index(a, "--resume"); i >= 0 && a[i+1] == rep.ID {
			args = a
		}
	}
	for _, want := range [][]string{{"--effort", "2.5"}, {"--skill", "review"}} {
		if i := slices.Index(args, want[0]); i < 0 || args[i+1] != want[1] {
			t.Fatalf("start args %q: no %v", args, want)
		}
	}
	if !slices.Contains(args, "--workspace-rules=off") {
		t.Fatalf("start args %q: its rules are not left out", args)
	}
	ses, _ := svc.Get(alice, rep.ID)
	if slices.Contains(ses.args, "--effort") {
		t.Fatalf("registry args %q carry a start setting", ses.args)
	}
	got := waitRecord(t, sp, "peer "+root.id+": ")
	if !strings.HasSuffix(got, "wake=true: "+rep.Name+" finished: re: fix it") {
		t.Fatalf("the report: %q", got)
	}
}

// dunctl q's run word: a child that reported and whose engine then ended
// is done, one waiting with no engine is idle, and stopped is the
// person's Stop (and Stop all's, stoptree_test). Until 2026-12-29 every
// session with no engine read stopped.
func TestBriefChild_RunWords(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	facts := func(id string) string { return (sessionTree{svc, alice}).Facts(id).Run }
	done := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "fix it"})
	waitRecord(t, sp, "peer "+root.id+": ")
	ds, _ := svc.Get(alice, done.ID)
	ds.stop() // its engine ends on its own (a yield, the reaper)
	testwait.Until(t, "done", 0, func() bool { return facts(done.ID) == "done" })

	waiting := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "its start", 0, func() bool { return briefStarted(sp, waiting.ID, "slow") })
	ws, _ := svc.Get(alice, waiting.ID)
	ws.stop()
	testwait.Until(t, "idle", 0, func() bool { return facts(waiting.ID) == proto.SessionIdle })

	stopped := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "its start", 0, func() bool { return briefStarted(sp, stopped.ID, "slow") })
	if err := svc.StopEngine(alice, stopped.ID); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "stopped", 0, func() bool { return facts(stopped.ID) == "stopped" })
}

// One queue: agents.max caps one spawner's children running at once. Five
// at a cap of 4 in one folder: four start (a brief's child is not held by
// the folder lock), the fifth waits, says so in its spawn's answer and in
// its session row, and starts on the event that frees a slot (a child's
// engine stopped). No timer.
func TestBriefChild_FiveAtAgentsMaxFour(t *testing.T) {
	briefCaps(t, 16, 4)
	// The cap, not the yield: keep an idle first four from handing a slot
	// back before the fifth's row is read (the yield has its own tests).
	// planCaps set the yield to at once; planSvc reads it at construction,
	// and planCaps' cleanup restores the original.
	planYieldIdle = plansvc.DefaultYieldIdle
	svc, sp, root := planSvc(t)
	var ids []string
	var last proto.PeerReply
	for i := range 5 {
		last = spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow" + strings.Repeat(" ", i)})
		ids = append(ids, last.ID)
	}
	for _, id := range ids[:4] {
		testwait.Until(t, "a child's start", 0, func() bool {
			return slices.ContainsFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, "user "+id+": slow") })
		})
	}
	if !strings.Contains(last.Sent, "its spawner has 4 children running (agents.max 4)") {
		t.Fatalf("the fifth's answer: %q", last.Sent)
	}
	if st := summaryOf(t, svc, ids[4]).State; st != proto.StateQueued {
		t.Fatalf("the fifth's row: state %q", st)
	}
	if err := svc.StopEngine(alice, ids[0]); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the fifth's start", 0, func() bool {
		return slices.ContainsFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, "user "+ids[4]+": slow") })
	})
}

// startingStub holds StartOwner until released, so a row can be read
// while a start is under way.
type startingStub struct {
	id      string
	release chan struct{}
	entered chan string
}

func (s *startingStub) OwnersNow() []plansvc.OwnerNow {
	return []plansvc.OwnerNow{{ID: s.id, Folder: "/w", Owed: true}}
}

func (s *startingStub) StartOwner(id string) error {
	s.entered <- id
	<-s.release
	return nil
}

func (s *startingStub) StopOwner(string, string) {}

// A session whose start is under way reads queued in its row: the queue
// has admitted it (held, out of the wait set) but its engine has not
// started. Once the start returns it no longer reads queued.
func TestBriefChild_StartingReadsQueued(t *testing.T) {
	stub := &startingStub{release: make(chan struct{}), entered: make(chan string, 1)}
	q := &plansvc.Queue{Feed: stub, Engines: stub, Running: func() int { return 1 }}
	svc := &Service{plans: q}
	id := "starting-child"
	stub.id = id
	ses := &session{svc: svc, id: id, workspace: t.TempDir(), log: proto.NewLog(id, 16)}
	q.Kick()
	if !testwait.Eventually(t, func() bool { return svc.planStarting(id) }) {
		t.Fatalf("admitted %s is not starting: %s", id, q)
	}
	if q.Queued(id) {
		t.Fatalf("%s is held, not waiting: %s", id, q)
	}
	if sum := ses.summary(); sum.State != proto.StateQueued {
		t.Fatalf("a start under way: state %q, want %q", sum.State, proto.StateQueued)
	}
	close(stub.release)
	if !testwait.Eventually(t, func() bool { return !svc.planStarting(id) }) {
		t.Fatalf("starting did not clear when the start returned: %s", q)
	}
	if sum := ses.summary(); sum.State == proto.StateQueued {
		t.Fatalf("after the start returned: state %q", sum.State)
	}
}

// The budget is its tree's: dund sums the spend of a session and every
// session under it by SpawnedBy, from its sessions now. A child at a $1
// budget that spent $0.50 trips when its own child spends $0.60; then a
// spawn under it is refused.
func TestBriefChild_BudgetTripsOnTheSubtree(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	one := 1.0
	a := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "lead", Budget: &one})
	testwait.Until(t, "a's brief", 0, func() bool { return briefStarted(sp, a.ID, "lead") })
	as, _ := svc.Get(alice, a.ID)
	g := spawnBrief(t, svc, as, proto.PlanSpawnReq{Brief: "help"})
	testwait.Until(t, "g's brief", 0, func() bool { return briefStarted(sp, g.ID, "help") })
	if err := svc.Send(alice, a.ID, proto.NewCommand("", &proto.User{Content: "spend 0.5"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "a's spend noted", 0, func() bool { return svc.subtreeSpent(a.ID) >= 0.5 })
	if b := svc.budgetAbove(a.ID); b != nil {
		t.Fatalf("tripped at $0.50 of $1: %s", b.id)
	}
	if err := svc.Send(alice, g.ID, proto.NewCommand("", &proto.User{Content: "spend 0.6"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "a paused at its tree's spend", 0, func() bool {
		as.actMu.Lock()
		defer as.actMu.Unlock()
		return as.spend.Paused == plansvc.PausedBudget
	})
	if got := svc.subtreeSpent(a.ID); got < 1.1-1e-9 || got > 1.1+1e-9 {
		t.Fatalf("the tree's spend: %v, want 1.1", got)
	}
	r := svc.peerOp(as, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Brief: "more", Folder: as.workspace}})
	if !strings.Contains(r.Error, "budget is spent by its tree") {
		t.Fatalf("a spawn under the spent budget: %+v", r)
	}
}

// A root's budget counts its tree too: its engine's /budget cost comes
// with its spend event, and a child's spend trips it. Until 2026-12-29
// dund kept no budget for a root, and it went on spawning past it. Its
// /budget asks dund for the sessions under it (tree_spend). A new budget
// above the tree's spend re-arms it.
func TestBriefChild_RootBudgetTripsOnItsChildren(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "spend 0.01 budget 0.10"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the root's budget taken", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return root.spend.Limit == 0.10 && root.spend.Spent != nil
	})
	if b := svc.budgetAbove(root.id); b != nil {
		t.Fatalf("tripped at $0.01 of $0.10: %s", b.id)
	}
	a := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "lead"})
	testwait.Until(t, "a's brief", 0, func() bool { return briefStarted(sp, a.ID, "lead") })
	if err := svc.Send(alice, a.ID, proto.NewCommand("", &proto.User{Content: "spend 0.25"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the root paused at its tree's spend", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return root.spend.Paused == plansvc.PausedBudget
	})
	if r := svc.peerOp(root, nil, proto.PeerRequest{Op: "tree_spend"}); r.Spent == nil || *r.Spent != 0.25 {
		t.Fatalf("tree_spend %+v, want the child's $0.25", r)
	}
	r := svc.peerOp(root, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Brief: "more", Folder: root.workspace}})
	if !strings.Contains(r.Error, "budget is spent by its tree") {
		t.Fatalf("a spawn under the spent budget: %+v", r)
	}
	// The pause is set first; the budget ask to the person is recorded after it.
	testwait.Until(t, "the budget ask to the person", 0, func() bool {
		return slices.ContainsFunc(svc.asks.All(), func(x plansvc.Rec) bool { return x.Session == root.id && x.Step == proto.BudgetStep })
	})
	// The person raises /budget cost: the pause ends and its ask goes.
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "spend 0.01 budget 1"})); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the root re-armed", 0, func() bool {
		root.actMu.Lock()
		defer root.actMu.Unlock()
		return root.spend.Paused == "" && root.spend.Limit == 1
	})
	testwait.Until(t, "its ask dropped", 0, func() bool {
		return !slices.ContainsFunc(svc.asks.All(), func(x plansvc.Rec) bool { return x.Session == root.id && x.Step == proto.BudgetStep })
	})
}

// The cascade: forget takes the sessions under it by SpawnedBy, every
// level, deepest first, and Descendants lists them for the person's
// confirmation. An interrupt does not cascade: the parent's turn stops,
// its child's does not.
func TestBriefChild_ForgetCascadesInterruptDoesNot(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	a := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "slow"})
	testwait.Until(t, "a's brief", 0, func() bool { return briefStarted(sp, a.ID, "slow") })
	as, _ := svc.Get(alice, a.ID)
	g := spawnBrief(t, svc, as, proto.PlanSpawnReq{Brief: "help"})
	b := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "other"})
	got, err := svc.Descendants(alice, root.id)
	if err != nil || !slices.Equal(got, []string{g.ID, a.ID, b.ID}) && !slices.Equal(got, []string{b.ID, g.ID, a.ID}) {
		t.Fatalf("descendants %v (%v), want g before a, and b", got, err)
	}

	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.User{Content: "slow"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+root.id+": slow")
	if err := svc.Send(alice, root.id, proto.NewCommand("", &proto.Interrupt{})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "interrupt "+root.id+":")
	if slices.ContainsFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, "interrupt "+a.ID) }) {
		t.Fatal("the interrupt reached the child")
	}

	if err := svc.Forget(alice, root.id); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{root.id, a.ID, g.ID, b.ID} {
		if _, err := svc.Get(alice, id); err == nil {
			t.Errorf("%s is still there", id)
		}
	}
}

// MCP: a tree instance is one upstream in dund
// per coordinator's tree: two children of one root share it, another
// root's tree gets its own. An engine's own Tree is not believed.
func TestBriefChild_OneUpstreamPerTree(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	ts, inits := gwUpstream(t)
	c1 := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "one"})
	c2 := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "two"})
	other, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{c1.ID, c2.ID} {
		testwait.Until(t, "a child's start", 0, func() bool {
			return slices.ContainsFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, "user "+id+": ") })
		})
	}
	share := func(id string) proto.McpShareRep {
		t.Helper()
		ses, _ := svc.Get(alice, id)
		req, _ := json.Marshal(harness.ShareRequest{Spec: harness.ShareSpec{ID: "tree-srv", URL: ts.URL},
			Instance: mcpserver.InstanceTree, Tree: "made-up"})
		rep := svc.peerOp(ses, nil, proto.PeerRequest{Op: "mcp_share", Share: &proto.McpShareReq{Request: string(req)}})
		if rep.Error != "" || rep.Share == nil {
			t.Fatalf("share for %s: %+v", id, rep)
		}
		return *rep.Share
	}
	g1, g2, g3 := share(c1.ID), share(c2.ID), share(other)
	if g1.Key != g2.Key || g1.Bearer == g2.Bearer {
		t.Fatalf("one tree, two upstreams: %+v %+v", g1, g2)
	}
	if g3.Key == g1.Key {
		t.Fatal("another tree shares the first tree's upstream")
	}
	if n := inits.Load(); n != 2 {
		t.Fatalf("%d handshakes, want 2 (one per tree)", n)
	}
	if svc.treeRoot(c2.ID) != root.id {
		t.Fatalf("c2's tree root %q", svc.treeRoot(c2.ID))
	}
}
