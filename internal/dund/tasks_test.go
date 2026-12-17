package dund

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/tasksvc"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// The task host on dund (Service as tasksvc.TaskHost): a task create
// registers an owner of a one-goal plan as the person's, its first
// commands with the task's step in plan-owner and the task's kickoff;
// ListTasks lists it from PlanList (tasks.md's, ShowTasks'); AnswerTask is
// PlanAnswer.
func TestTaskHost_CreateShowAnswer(t *testing.T) {
	planCaps(t, 3, 2)
	svc, sp, _ := planSvc(t)
	ctx := context.Background()
	folder := t.TempDir()
	out, err := svc.CreateTask(ctx, alice, tasksvc.CreateOpts{TaskSpec: tasksvc.TaskSpec{Title: "Answer the vendor"}, Folder: folder, Budget: "$1.50"})
	if err != nil || !strings.Contains(out, `Created the task "Answer the vendor"`) || !strings.Contains(out, "Its spend budget is $1.50") {
		t.Fatalf("%q %v", out, err)
	}
	var id string
	for _, ses := range svc.all() {
		if ses.workspace == folder {
			id = ses.id
		}
	}
	if id == "" {
		t.Fatal("no owner registered")
	}
	if !testwait.Within(10*time.Second, func() bool {
		return slices.ContainsFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, "user "+id+": [dun] your plan step 1: your task") })
	}) {
		t.Fatalf("no kickoff: %q", sp.received())
	}
	var owner string
	for _, r := range sp.received() {
		if strings.HasPrefix(r, "control "+id+": plan-owner") {
			owner = r
		}
	}
	if !strings.Contains(owner, `"by":"you"`) || !strings.Contains(owner, `"task":"1"`) {
		t.Fatalf("plan-owner: %q", owner)
	}
	if sum := summaryOf(t, svc, id); sum.SpawnedBy != proto.PlanOwnerOf {
		t.Fatalf("summary: %+v", sum)
	}
	planOpen(t, folder, id)
	l, err := svc.ListTasks(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	show, err := tasksvc.ShowTasks(l, id)
	if err != nil || !strings.Contains(show, id) || !strings.Contains(show, "1 [todo] Build") {
		t.Fatalf("%q %v", show, err)
	}
	if _, err := svc.AnswerTask(ctx, alice, proto.PlanAnswer{ID: "pa99", Choice: "x"}); err == nil {
		t.Fatal("no such ask")
	}
	if _, err := svc.CreateTask(ctx, alice, tasksvc.CreateOpts{TaskSpec: tasksvc.TaskSpec{Title: "x"}, Folder: folder, Budget: "lots"}); err == nil {
		t.Fatal("a bad budget")
	}
	if _, err := svc.CreateTask(ctx, alice, tasksvc.CreateOpts{TaskSpec: tasksvc.TaskSpec{Title: "x"}, Folder: folder, Agent: "claude"}); err == nil || !strings.Contains(err.Error(), "dun-acp") {
		t.Fatalf("an ACP agent's owner from dund: %v", err)
	}
}

// The real host types the task layer runs on: dund's engines, feed,
// writer and waker (planHost), and its State (dundState).
func TestPlanHost_RealTypes(t *testing.T) {
	planCaps(t, 3, 0)
	svc, sp, from := planSvc(t)
	h := planHost{svc}
	rep := spawnOwner(t, svc, from, proto.PlanSpawnReq{Folder: t.TempDir()})
	if !testwait.Within(10*time.Second, func() bool { return kickedOff(sp, rep.ID) }) {
		t.Fatal("no kickoff")
	}
	var found bool
	for _, o := range h.OwnersNow() {
		if o.ID == rep.ID {
			found = o.Loaded
		}
	}
	if !found {
		t.Fatalf("feed: %+v", h.OwnersNow())
	}
	if err := h.WriteCommands(rep.ID, proto.NewCommand("", &proto.User{Content: "hello"})); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "user "+rep.ID+": hello")
	// The Waker: a notice that needs action wakes the session; one that
	// does not reaches a running engine quietly.
	if err := h.Tell(alice, rep.ID, from.id, plansvc.Notice{Plan: "p", Step: "1", Event: "need met", By: "q", Wake: true}); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "waking notice "+rep.ID+": [dun] p step 1: need met by q")
	if err := h.Tell(alice, rep.ID, from.id, plansvc.Notice{Plan: "p", Step: "2", Event: "changed", By: "you"}); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, sp, "notice "+rep.ID+": [dun] p step 2: changed by you")
	if err := h.Tell(alice, "gone", rep.ID, plansvc.Notice{Event: "x"}); err == nil {
		t.Fatal("a session that is gone")
	}
	h.StopOwner(rep.ID, tasksvc.YieldQueued)
	if !testwait.Within(10*time.Second, func() bool { ses, _ := svc.Get(alice, rep.ID); return !ses.loaded() }) {
		t.Fatal("not stopped")
	}
	if err := h.StartOwner(rep.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.StartOwner("nope"); err == nil {
		t.Fatal("no such owner")
	}
	st := dundState{t.TempDir()}
	if err := st.WriteState("x.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if b, err := st.ReadState("x.json"); err != nil || string(b) != "{}" {
		t.Fatalf("%q %v", b, err)
	}
	if b, err := st.ReadState("none.json"); err != nil || b != nil {
		t.Fatalf("missing: %q %v", b, err)
	}
}
