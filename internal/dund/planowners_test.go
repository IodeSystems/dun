package dund

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// personSpawnCmd is the person's /plan spawn as a client sends it.
var personSpawnCmd = proto.NewCommand("", &proto.ControlCmd{ID: "plan", Action: "spawn p.md"})

// ticketOf is the person ticket dund put on a forwarded /plan spawn.
func ticketOf(c proto.Command) string { return c.Payload.(*proto.ControlCmd).Ticket }

const ownerPlan = "# Plan: ship it\n\n## 1 [ ] Build\ndone when: `true`\n"

// plan_spawn: a new session registered on a transcript of its own, at the
// spawner's grant (its --docker and --data, its model unless one is
// named; the sandbox asked when it is no looser), its engine started on it (--resume) with plan-owner,
// plan-import, until and the kickoff in that order, and recorded as
// spawned by the session (or "you"). Open plans have no cap: a third, a
// fourth spawn of one originator is taken.
func TestPlanSpawn_StartsAnOwner(t *testing.T) {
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
	spawn := func(ticket, folder string) proto.PeerReply {
		return svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{
			Text: ownerPlan, Folder: folder, Args: []string{"--sandbox", "secure"}, Until: "plan turns 20", Ticket: ticket}})
	}
	rep := spawn("", folder)
	if rep.Error != "" || rep.ID == "" || rep.Name == "" {
		t.Fatalf("spawn: %+v", rep)
	}
	if !strings.Contains(rep.Sent, "Its spend budget is $2") {
		t.Fatalf("the spawn's note: %q", rep.Sent)
	}
	waitRecord(t, sp, "user "+rep.ID+": [dun] your plan: yours")
	var args []string
	for _, a := range sp.spawnArgs() {
		if i := slices.Index(a, "--resume"); i >= 0 && a[i+1] == rep.ID {
			args = a
		}
	}
	for _, want := range [][]string{{"--sandbox", refOf(t, "secure")}, {"--docker", "img:1"}, {"--data", "zdr"}, {"--model", "m1"}} {
		if i := slices.Index(args, want[0]); i < 0 || args[i+1] != want[1] {
			t.Fatalf("args %q: want %q", args, want)
		}
	}
	var got []string
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "control "+rep.ID+":") || strings.HasPrefix(r, "user "+rep.ID+":") {
			got = append(got, r)
		}
	}
	if len(got) != 4 || !strings.Contains(got[0], `plan-owner {"by":"`+a1+`"`) || !strings.Contains(got[1], "plan-import {\"text\":\"# Plan: ship it") ||
		got[2] != "control "+rep.ID+": until plan turns 20" || got[3] != "user "+rep.ID+": "+plansvc.Kickoff(false) {
		t.Fatalf("the owner got:\n%s", strings.Join(got, "\n"))
	}
	if sum := summaryOf(t, svc, rep.ID); sum.SpawnedBy != a1 {
		t.Fatalf("summary: %+v", sum)
	}
	// No cap on open plans: more of the same originator are taken.
	for range 3 {
		if r := spawn("", t.TempDir()); r.Error != "" {
			t.Fatalf("another: %+v", r)
		}
	}
	if r := spawn(ticketOf(from.personTicket(0, personSpawnCmd)), t.TempDir()); r.Error != "" { // the person typed /plan spawn (grants.go)
		t.Fatalf("the person's: %+v", r)
	} else if sum := summaryOf(t, svc, r.ID); sum.SpawnedBy != proto.PlanOwnerOf {
		t.Fatalf("the person's summary: %+v", sum)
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

// plan_report is a message from the owner to its originator, by the one
// route (PeerSend: it wakes one, starting it if asleep), naming the owner
// and how to reply; for the person nothing is sent; a session that was not
// spawned has no originator.
func TestPlanReport_IsAMessage(t *testing.T) {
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
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Text: ownerPlan, Folder: t.TempDir(), Until: "plan"}})
	if rep.Error != "" {
		t.Fatal(rep.Error)
	}
	owner, _ := svc.Get(alice, rep.ID)
	r := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_report", Text: "[plan] done: ship it · 1 of 1 steps closed"})
	if r.Error != "" || r.ID != a1 {
		t.Fatalf("report: %+v", r)
	}
	got := waitRecord(t, sp, "peer "+a1+": ")
	if got != "peer "+a1+": from "+rep.Name+" ("+rep.ID+") wake=true: done: ship it · 1 of 1 steps closed" {
		t.Fatalf("delivered: %q", got)
	}

	tk := ticketOf(from.personTicket(0, personSpawnCmd)) // the person typed /plan spawn
	mine := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Text: ownerPlan, Folder: t.TempDir(), Until: "plan", Ticket: tk}})
	ses, _ := svc.Get(alice, mine.ID)
	if r := svc.peerOp(ses, nil, proto.PeerRequest{Op: "plan_report", Text: "[plan] done"}); r.Error != "" || r.ID != proto.PlanOwnerOf {
		t.Fatalf("the person's: %+v", r)
	}
	if n := len(svc.SchedList(alice)); n != 0 {
		t.Fatalf("scheduled for the person: %d", n)
	}
}

// summaryOf is session id's row. A registry session's is its own summary,
// taken to the end: List answers in listWait, wall time, and a summary
// late on a busy box is its lock-free stub, with no State or SpawnedBy.
func summaryOf(t *testing.T, svc *Service, id string) proto.SessionSummary {
	t.Helper()
	if ses := svc.byID(id); ses != nil {
		if !ses.isMember(alice) {
			t.Fatalf("session %s is not alice's", id)
		}
		return ses.summary()
	}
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
