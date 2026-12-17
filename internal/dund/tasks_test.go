package dund

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/tasksvc"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// The task tools on dund, the real host (Service as tasksvc.TaskHost): a
// task create registers an owner of a one-goal plan as the person's, its
// first commands with the task's step in plan-owner and the task's
// kickoff; task_show lists it from PlanList; task_answer is PlanAnswer.
func TestTaskHost_CreateShowAnswer(t *testing.T) {
	planCaps(t, 3, 2)
	svc, sp, _ := planSvc(t)
	ctx := context.Background()
	folder := t.TempDir()
	args, _ := json.Marshal(map[string]any{"title": "Answer the vendor", "folder": folder, "budget": "$1.50"})
	out, err := tasksvc.Call(ctx, svc, alice, "task_create", args)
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
		return slices.ContainsFunc(sp.received(), func(r string) bool { return strings.HasPrefix(r, "user "+id+": [task owner]") })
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
	show, err := tasksvc.Call(ctx, svc, alice, "task_show", json.RawMessage(`{"id":"`+id+`"}`))
	if err != nil || !strings.Contains(show, id) || !strings.Contains(show, "1 [todo] Build") {
		t.Fatalf("%q %v", show, err)
	}
	if _, err := tasksvc.Call(ctx, svc, alice, "task_answer", json.RawMessage(`{"id":"pa99","choice":"x"}`)); err == nil {
		t.Fatal("no such ask")
	}
	if _, err := tasksvc.Call(ctx, svc, alice, "task_create", json.RawMessage(`{"title":"x","folder":"`+folder+`","budget":"lots"}`)); err == nil {
		t.Fatal("a bad budget")
	}
	if _, err := tasksvc.Call(ctx, svc, alice, "task_create", json.RawMessage(`{"title":"x","folder":"`+folder+`","agent":"claude"}`)); err == nil || !strings.Contains(err.Error(), "dun-acp") {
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
	if err := h.WakeSession(alice, from.id, rep.ID, "[plan] done"); err != nil {
		t.Fatal(err)
	}
	if err := h.WakeSession(alice, "gone", rep.ID, "x"); err == nil {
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
