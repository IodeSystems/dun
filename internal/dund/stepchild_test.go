package dund

import (
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// recordWith waits for a record that starts with prefix and holds every
// one of has.
func recordWith(t *testing.T, sp *fakeSpawner, prefix string, has ...string) string {
	t.Helper()
	var got string
	testwait.Until(t, prefix+" with "+strings.Join(has, ", "), 0, func() bool {
		for _, r := range sp.received() {
			if !strings.HasPrefix(r, prefix) {
				continue
			}
			ok := true
			for _, h := range has {
				ok = ok && strings.Contains(r, h)
			}
			if ok {
				got = r
				return true
			}
		}
		return false
	})
	return got
}

// planEvent is from's engine saying its plan is rows (proto.Plan).
func planEvent(t *testing.T, svc *Service, from *session, rows string) {
	t.Helper()
	if err := svc.Send(alice, from.id, proto.NewCommand("", &proto.User{Content: "plan " + rows})); err != nil {
		t.Fatal(err)
	}
}

// A step's child (6d) is a brief's child with its step: started with
// --step-of <spawner>#<step>; its turn's end carries its run (Done.Step),
// and its settle report to the spawner carries the step and the run
// (proto.StepReport) beside the text. A step of another session's plan is
// refused.
func TestStepChild_ReportCarriesTheRun(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	rep := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "work step 1", Step: root.id + "#1"})
	testwait.Until(t, "its brief", 0, func() bool { return briefStarted(sp, rep.ID, "work step 1") })
	var args []string
	for _, a := range sp.spawnArgs() {
		if i := slices.Index(a, "--resume"); i >= 0 && a[i+1] == rep.ID {
			args = a
		}
	}
	if i := slices.Index(args, "--step-of"); i < 0 || args[i+1] != root.id+"#1" {
		t.Fatalf("start args %q: no --step-of %s#1", args, root.id)
	}
	if err := svc.Send(alice, rep.ID, proto.NewCommand("", &proto.User{Content: "steprun"})); err != nil {
		t.Fatal(err)
	}
	got := recordWith(t, sp, "stepreport "+root.id+": ", `"rounds":7`)
	for _, want := range []string{`"step":"1"`, `"reply":"re: steprun"`, `"tokens_in":900`, `"written":["a.txt"]`} {
		if !strings.Contains(got, want) {
			t.Errorf("the report %s: no %s", got, want)
		}
	}
	recordWith(t, sp, "peer "+root.id+": ", "finished: re: steprun")

	r := svc.peerOp(root, nil, proto.PeerRequest{Op: "plan_spawn", Spawn: &proto.PlanSpawnReq{Brief: "x", Step: "20990101-000000#1", Folder: root.workspace}})
	if !strings.Contains(r.Error, "a step of its spawner's plan") {
		t.Errorf("another plan's step: %+v", r)
	}
}

// A child's turn that ends on an error brings no report: its spawner is
// told so anyway (Carl's beta 2026-12-30: children waiting on a parent
// never told). A step's child's goes as its step report with ended and no
// reply (its last turn's reply is not this one's); a brief's child's as
// the words.
func TestStepChild_AFailedTurnTellsTheSpawner(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	rep := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "work step 1", Step: root.id + "#1"})
	testwait.Until(t, "its brief", 0, func() bool { return briefStarted(sp, rep.ID, "work step 1") })
	if err := svc.Send(alice, rep.ID, proto.NewCommand("", &proto.User{Content: "steprun"})); err != nil {
		t.Fatal(err)
	}
	recordWith(t, sp, "stepreport "+root.id+": ", `"reply":"re: steprun"`)
	if err := svc.Send(alice, rep.ID, proto.NewCommand("", &proto.User{Content: "turnfail"})); err != nil {
		t.Fatal(err)
	}
	got := recordWith(t, sp, "stepreport "+root.id+": ", `"ended":"its turn failed: max rounds (40) reached"`)
	if !strings.Contains(got, `"reply":""`) || !strings.Contains(got, `"step":"1"`) {
		t.Errorf("the failed turn's report: %s", got)
	}
	recordWith(t, sp, "peer "+root.id+": ", "ended its turn without a report: its turn failed: max rounds (40) reached")

	brief := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "look into it"})
	testwait.Until(t, "the brief", 0, func() bool { return briefStarted(sp, brief.ID, "look into it") })
	if err := svc.Send(alice, brief.ID, proto.NewCommand("", &proto.User{Content: "turnfail"})); err != nil {
		t.Fatal(err)
	}
	recordWith(t, sp, "peer "+root.id+": ", "("+brief.ID+")", "ended its turn without a report: its turn failed")
}

// 6d test 4: dund stops a step's child when its step leaves it, read from
// the spawner's plan event: closed ([x]), dropped, or its owner line no
// longer naming it (agent stop, a reopen). A child its owner line never
// named yet is left to run.
func TestStepChild_StepLeavingStopsItsChild(t *testing.T) {
	briefCaps(t, 16, 4)
	svc, sp, root := planSvc(t)
	var kids []string
	for _, n := range []string{"1", "2", "3", "4"} {
		r := spawnBrief(t, svc, root, proto.PlanSpawnReq{Brief: "work step " + n, Step: root.id + "#" + n})
		testwait.Until(t, "step "+n+"'s brief", 0, func() bool { return briefStarted(sp, r.ID, "work step "+n) })
		kids = append(kids, r.ID)
	}
	own := func(n int, status, owner string) string {
		return `{"id":"` + string(rune('1'+n)) + `","title":"s","status":"` + status + `","owner":"` + owner + `"}`
	}
	planEvent(t, svc, root, "["+own(0, "doing", "child "+kids[0])+","+own(1, "doing", "child "+kids[1])+","+
		own(2, "doing", "child "+kids[2])+","+own(3, "doing", "")+"]")
	testwait.Until(t, "the owner lines read", 0, func() bool {
		for _, id := range kids[:3] {
			c, _ := svc.Get(alice, id)
			c.actMu.Lock()
			owned := c.child != nil && c.child.Owned
			c.actMu.Unlock()
			if !owned {
				return false
			}
		}
		return true
	})
	// 1 closed, 2 dropped, 3's owner line cleared (agent stop); 4, never
	// named, still has none.
	planEvent(t, svc, root, "["+own(0, "done", "child "+kids[0])+","+own(1, "dropped", "child "+kids[1])+","+
		own(2, "doing", "")+","+own(3, "doing", "")+"]")
	for _, id := range kids[:3] {
		waitRecord(t, sp, "stop "+id)
	}
	c, _ := svc.Get(alice, kids[3])
	c.actMu.Lock()
	ended := c.child.Ended
	c.actMu.Unlock()
	if ended {
		t.Error("a child its owner line never named was stopped")
	}
	// A stopped child's end is no report.
	for _, r := range sp.received() {
		for _, id := range kids[:3] {
			if strings.HasPrefix(r, "peer "+root.id+": ") && strings.Contains(r, "("+id+")") && strings.Contains(r, "stopped") {
				t.Errorf("a stop reported: %q", r)
			}
		}
	}
}
