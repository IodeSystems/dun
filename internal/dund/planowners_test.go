package dund

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

const ownerPlan = "# Plan: ship it\n\n## 1 [ ] Build\ndone when: `true`\n"

// plan_spawn: a new session through Create, at the spawner's confinement
// (its --docker and --data, its model unless one is named), started with
// plan-owner, plan-import, until and the kickoff in that order, and
// recorded as spawned by the session (or "you"). agents.owners holds: an
// owner whose plan is open counts; one whose plan is done does not.
func TestPlanSpawn_StartsAnOwnerUnderTheCap(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws, folder := t.TempDir(), t.TempDir()
	a1, err := svc.Create(alice, ws, []string{"--model", "m1", "--docker", "img:1", "--data", "zdr"}, "")
	if err != nil {
		t.Fatal(err)
	}
	from, _ := svc.Get(alice, a1)
	spawn := func(person bool, max int) proto.PeerReply {
		return svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{
			Text: ownerPlan, Folder: folder, Args: []string{"--profile", "secure"}, Until: "plan turns 20", Max: max, Person: person}})
	}
	rep := spawn(false, 1)
	if rep.Error != "" || rep.ID == "" || rep.Name == "" {
		t.Fatalf("spawn: %+v", rep)
	}
	args := sp.spawnArgs()[len(sp.spawnArgs())-1]
	for _, want := range [][]string{{"--profile", "secure"}, {"--docker", "img:1"}, {"--data", "zdr"}, {"--model", "m1"}} {
		if i := slices.Index(args, want[0]); i < 0 || args[i+1] != want[1] {
			t.Fatalf("args %q: want %q", args, want)
		}
	}
	waitRecord(t, sp, "user "+rep.ID+": [plan owner]")
	var got []string
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "control "+rep.ID+":") || strings.HasPrefix(r, "user "+rep.ID+":") {
			got = append(got, r)
		}
	}
	if len(got) != 4 || !strings.Contains(got[0], `plan-owner {"by":"`+a1+`"`) || !strings.Contains(got[1], "plan-import {\"text\":\"# Plan: ship it") ||
		got[2] != "control "+rep.ID+": until plan turns 20" || !strings.Contains(got[3], "spawned by session ") || !strings.Contains(got[3], "nobody confirms a close") {
		t.Fatalf("the owner got:\n%s", strings.Join(got, "\n"))
	}
	if sum := summaryOf(t, svc, rep.ID); sum.SpawnedBy != a1 {
		t.Fatalf("summary: %+v", sum)
	}

	// The cap: its plan is open (not even imported here: the fake engine
	// keeps none), so a second is refused.
	if r := spawn(false, 1); !strings.Contains(r.Error, "agents.owners: 1 plan owners spawned by this session are open") {
		t.Fatalf("over the cap: %+v", r)
	}
	// The person's are counted apart.
	if r := spawn(true, 1); r.Error != "" {
		t.Fatalf("the person's: %+v", r)
	} else if sum := summaryOf(t, svc, r.ID); sum.SpawnedBy != proto.PlanOwnerOf {
		t.Fatalf("the person's summary: %+v", sum)
	}
	// The first owner's plan done: a place is free.
	planDone(t, folder, rep.ID)
	if r := spawn(false, 1); r.Error != "" {
		t.Fatalf("after one finished: %+v", r)
	}

	// Kept across a restart of dund.
	dir := svc.dir
	svc.Close()
	svc2, err := New(dir, &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	if sum := summaryOf(t, svc2, rep.ID); sum.SpawnedBy != a1 {
		t.Fatalf("after a restart: %+v", sum)
	}
}

// plan_report goes to the originator through the scheduler (it wakes one
// asleep), named from the owner; for the person nothing is sent; a session
// that was not spawned has no originator.
func TestPlanReport_ThroughTheScheduler(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_report", Text: "x"}); !strings.Contains(r.Error, "not spawned") {
		t.Fatalf("not an owner: %+v", r)
	}
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Text: ownerPlan, Folder: t.TempDir(), Until: "plan", Max: 2}})
	if rep.Error != "" {
		t.Fatal(rep.Error)
	}
	owner, _ := svc.Get(alice, rep.ID)
	r := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_report", Text: "[plan] done: ship it · 1 of 1 steps closed"})
	if r.Error != "" || r.ID != a1 {
		t.Fatalf("report: %+v", r)
	}
	got := waitRecord(t, sp, "user "+a1+": [scheduled")
	if !strings.Contains(got, "from session "+rep.Name) || !strings.HasSuffix(got, "] [plan] done: ship it · 1 of 1 steps closed") {
		t.Fatalf("delivered: %q", got)
	}

	mine := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Text: ownerPlan, Folder: t.TempDir(), Until: "plan", Max: 2, Person: true}})
	ses, _ := svc.Get(alice, mine.ID)
	if r := svc.peerOp(ses, nil, proto.PeerRequest{Op: "plan_report", Text: "[plan] done"}); r.Error != "" || r.ID != proto.PlanOwnerOf {
		t.Fatalf("the person's: %+v", r)
	}
	if n := len(svc.SchedList(alice)); n != 0 {
		t.Fatalf("scheduled for the person: %d", n)
	}
}

func summaryOf(t *testing.T, svc *Service, id string) proto.SessionSummary {
	t.Helper()
	for _, s := range svc.List(alice) {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no session %s", id)
	return proto.SessionSummary{}
}

// planDone writes session id's plan sidecar with every step done.
func planDone(t *testing.T, ws, id string) {
	t.Helper()
	f := harness.PlanFile(harness.SessionFile(ws, id))
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	js := `{"graph":{"goal":"ship it","nodes":[{"id":"1","title":"Build","status":"done","done_when":"true","account":"built"}]}}`
	if err := os.WriteFile(f, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
}
