package dund

import (
	"net"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/hostmodel"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// askOf is chat id's ask as recs say it, nil when it is no ask's.
func askOf(t *testing.T, recs map[string]proto.Record, id string) *proto.AskView {
	t.Helper()
	r, ok := recs[id]
	if !ok {
		return nil
	}
	c, err := r.Chat()
	if err != nil {
		t.Fatal(err)
	}
	return c.Ask
}

// follower applies a model subscription's batches as a reader does,
// recording every state the ask of chat id was ever drawn in.
type follower struct {
	t      *testing.T
	sub    *hostmodel.Sub
	recs   map[string]proto.Record
	epoch  string
	seq    uint64
	id     string
	states []string
}

func follow(t *testing.T, svc *Service, id string) *follower {
	first, sub := svc.ModelSubscribe(alice, proto.ModelSubscribe{}, 256)
	t.Cleanup(sub.Close)
	f := &follower{t: t, sub: sub, recs: map[string]proto.Record{}, id: id}
	f.apply(first)
	return f
}

func (f *follower) apply(rep proto.ModelReply) {
	f.t.Helper()
	if !hostmodel.Apply(f.recs, &f.epoch, &f.seq, rep) {
		f.t.Fatalf("a gap in a live subscription: %+v", rep)
	}
	if v := askOf(f.t, f.recs, f.id); v != nil && (len(f.states) == 0 || f.states[len(f.states)-1] != v.State) {
		f.states = append(f.states, v.State)
	}
}

// until applies batches until ok holds.
func (f *follower) until(what string, ok func(*proto.AskView) bool) {
	f.t.Helper()
	deadline := time.After(testwait.Limit)
	for !ok(askOf(f.t, f.recs, f.id)) {
		select {
		case b, open := <-f.sub.C():
			if !open {
				f.t.Fatalf("%s: the subscription ended: %v", what, f.sub.Err())
			}
			f.apply(b)
		case <-deadline:
			f.t.Fatalf("%s: not within %s; states %v", what, testwait.Limit, f.states)
		}
	}
}

// A turn that writes a plan with a step waiting on the person and ends:
// the ask goes from planning to needs you, and is never drawn done
// between the turn's end and the plan (the desk's "turn ended, plan not
// written": its lists read apart; docs/notes/asks-latency.md).
func TestModelTurnEndAndPlanWriteAreOneChange(t *testing.T) {
	svc, _, _ := newSvc(t)
	ws := t.TempDir()
	id, err := svc.Create(alice, ws, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	f := follow(t, svc, id)
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "slow"})); err != nil {
		t.Fatal(err)
	}
	f.until("the turn runs", func(v *proto.AskView) bool { return v != nil && v.State == proto.AskPlanning })
	writePlan(t, ws, id, "blocked") // the turn's plan, with no event of its own
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "finish"})); err != nil {
		t.Fatal(err)
	}
	f.until("the turn ends needing the person", func(v *proto.AskView) bool { return v != nil && v.State == proto.AskNeeds })
	// Done before the first message (nothing asked yet), then planning,
	// then needs you: never done again in between.
	if got := f.states[len(f.states)-2:]; got[0] != proto.AskPlanning || got[1] != proto.AskNeeds || slices.Contains(f.states[1:], proto.AskDone) {
		t.Fatalf("drawn done between the turn's end and its plan: %v", f.states)
	}
	v := askOf(t, f.recs, id)
	if v.Need != "answer" || len(v.Needs) != 1 || v.Needs[0] != id+"#1" {
		t.Fatalf("%+v", v)
	}
	if _, ok := f.recs["plan:"+id]; !ok {
		t.Fatal("no plan record")
	}
}

// A reader from another epoch (a dund restart) or from before what the
// model keeps reads a snapshot; one in step reads only the changes.
func TestModelGapOrNewEpochGivesASnapshot(t *testing.T) {
	svc, _, _ := newSvc(t)
	ws := t.TempDir()
	id, _ := svc.Create(alice, ws, nil, "")
	first := svc.ModelGet(alice, proto.ModelGet{})
	if !first.Snapshot || first.Epoch == "" {
		t.Fatalf("%+v", first)
	}
	if rep := svc.ModelGet(alice, proto.ModelGet{Since: first.Seq, Epoch: first.Epoch}); rep.Snapshot || len(rep.Deltas) != 0 {
		t.Fatalf("in step, nothing new: %+v", rep)
	}
	if rep := svc.ModelGet(alice, proto.ModelGet{Since: first.Seq, Epoch: "a-dund-before"}); !rep.Snapshot {
		t.Fatalf("another epoch: %+v", rep)
	}
	writePlan(t, ws, id, "doing") // on disk, no event of its own: the file watch sees it
	var rep proto.ModelReply
	testwait.Until(t, "the plan's changes", testwait.Limit, func() bool {
		rep = svc.ModelGet(alice, proto.ModelGet{Since: first.Seq, Epoch: first.Epoch})
		return !rep.Snapshot && len(rep.Deltas) > 0
	})
	if rep := svc.ModelGet(alice, proto.ModelGet{Since: rep.Seq + 10, Epoch: first.Epoch}); !rep.Snapshot {
		t.Fatalf("a seq not reached: %+v", rep)
	}
}

// The gateway's own tasks (agents that are not dun) register into dund's
// model as a second source, over the socket (model_put), and a follower
// (model_subscribe) gets them pushed.
func TestModelGatewayTasksAreASecondSource(t *testing.T) {
	svc, _, _ := newSvc(t)
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go NewServer(svc, UnixPeer).Serve(ln)

	follower := dial(t, sock)
	follower.send("m1", "", &proto.ModelSubscribe{})
	first := follower.until(func(ev proto.Event) bool { return ev.Re == "m1" }).Payload.(*proto.ModelReply)
	if !first.Snapshot {
		t.Fatalf("%+v", first)
	}
	gw := dial(t, sock)
	in := proto.ModelInput{
		Sessions: []proto.ModelSession{{ID: "owner-1", Agent: "claude", Workspace: "/w/site", Title: "Review the site", Activity: "working"}},
		Listing:  proto.PlanListing{Plans: []proto.OpenPlan{{Session: "owner-1", Workspace: "/w/site", Goal: "review", Total: 1, Steps: []proto.OpenPlanStep{{ID: "1", Title: "Read it", Status: "doing"}}}}},
	}
	gw.send("p1", "", &proto.ModelPut{Source: "gateway", Input: in})
	if a := gw.until(ackOf("p1")).Payload.(*proto.Ack); a.Error != "" {
		t.Fatal(a.Error)
	}
	recs := map[string]proto.Record{}
	epoch, seq := "", uint64(0)
	hostmodel.Apply(recs, &epoch, &seq, *first)
	for askOf(t, recs, "owner-1") == nil {
		b := follower.until(func(ev proto.Event) bool { return ev.Type == "model" && ev.Re == "" }).Payload.(*proto.ModelReply)
		if !hostmodel.Apply(recs, &epoch, &seq, *b) {
			t.Fatalf("a gap: %+v", b)
		}
	}
	if v := askOf(t, recs, "owner-1"); v.State != proto.AskWorking {
		t.Fatalf("%+v", v)
	}
	if r := recs["owner-1#1"]; r.Source != "gateway" || r.Type != proto.RecTask {
		t.Fatalf("its task: %+v", r)
	}
	gw.send("p2", "", &proto.ModelPut{Source: "dund", Input: in})
	if a := gw.until(ackOf("p2")).Payload.(*proto.Ack); a.Error == "" {
		t.Fatal("a source may not say it is dund")
	}
}
