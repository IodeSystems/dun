package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// pullRig is an engine on pull over pipes, on the session file in home:
// a second rig on the same home is the engine after a crash.
type pullRig struct {
	*engineRig
	stop func()
}

func newPullRig(t *testing.T, home string, r interface {
	ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error)
}) *pullRig {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("DUN_HOME", filepath.Join(home, ".dun"))
	enginePull = newPuller()
	enginePull.on.Store(true)
	t.Cleanup(func() { enginePull = newPuller() })
	ctx, cancel := context.WithCancel(context.Background())
	evR, evW := io.Pipe()
	em := &emitter{w: evW}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	h, err := harness.Start(ctx, harness.Config{Workspace: home, Servers: []mcpserver.Server{}, Client: r,
		SessionFile: filepath.Join(home, "s.jsonl")})
	if err != nil {
		t.Fatal(err)
	}
	em.turn.h = func() *harness.Harness { return h }
	inR, inW := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runProgrammatic(ctx, h, em, newInputStreamFrom(inR), nil, firstTurn{}, closeCtx{})
	}()
	g := &engineRig{t: t, h: h, inW: inW, events: make(chan map[string]any, 512)}
	go func() {
		sc := bufio.NewScanner(evR)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				g.events <- ev
			}
		}
	}()
	stopped := false
	stop := func() { // the engine gone, as a crash leaves it: no flush, no close of the record
		if stopped {
			return
		}
		stopped = true
		cancel()
		inW.Close()
		<-done
		h.Close()
		evW.Close()
	}
	t.Cleanup(stop)
	return &pullRig{engineRig: g, stop: stop}
}

// item sends payload as dund's work item id.
func (g *pullRig) item(id string, payload any) {
	g.t.Helper()
	c := proto.NewCommand("", payload)
	c.WorkItem = id
	b, _ := json.Marshal(c)
	if _, err := g.inW.Write(append(b, '\n')); err != nil {
		g.t.Fatal(err)
	}
}

// next waits for the engine's Next that matches.
func (g *pullRig) next(what string, match func(n map[string]any) bool) map[string]any {
	g.t.Helper()
	return g.waitFor(what, func(ev map[string]any) bool { return ev["type"] == "next" && match(ev) })
}

func anyNext(map[string]any) bool { return true }

// recordItems is the work ids the session record's lines carry, in order
// (no record: none).
func recordItems(home string) (ids []string, lines []string) {
	b, _ := os.ReadFile(filepath.Join(home, "s.record.jsonl"))
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, "dunItems") || strings.Contains(l, `"dunRecord":"item"`) {
			lines = append(lines, l)
			var x struct {
				Items []string `json:"dunItems"`
				Item  string   `json:"item"`
			}
			_ = json.Unmarshal([]byte(l), &x)
			ids = append(ids, x.Items...)
			if x.Item != "" {
				ids = append(ids, x.Item)
			}
		}
	}
	return ids, lines
}

// The engine on pull asks for work at its idle, runs the item it is
// given, commits its id on the entry's own record line (one write: no
// ledger after the entry, so no crash between them runs it twice), and
// names it in its next Next; the same id again is dropped.
func TestPull_AnItemIsCommittedOnItsEntry(t *testing.T) {
	home := t.TempDir()
	r := &recordingRunner{}
	g := newPullRig(t, home, r)
	g.next("the first Next", anyNext)
	g.item("w1", &proto.User{Content: "do the thing"})
	g.waitFor("its turn's end", isType("done"))
	g.next("the Next naming w1", func(n map[string]any) bool { return n["last"] == "w1" })
	ids, lines := recordItems(home)
	if len(ids) != 1 || ids[0] != "w1" || !strings.Contains(lines[0], `"Content":"do the thing"`) {
		t.Fatalf("the ledger: %v %v", ids, lines)
	}
	g.item("w1", &proto.User{Content: "do the thing"}) // a resend
	g.next("the Next after the duplicate", func(n map[string]any) bool { return n["last"] == "w1" })
	r.mu.Lock()
	calls := len(r.calls)
	r.mu.Unlock()
	if calls != 1 {
		t.Fatalf("the model was called %d times, want 1: the duplicate ran", calls)
	}
}

// A turn of its own (a waking notice that is no item) waits for dund's
// grant; the grant runs it.
func TestPull_AnOwnWakeWaitsForTheGrant(t *testing.T) {
	home := t.TempDir()
	r := &recordingRunner{}
	g := newPullRig(t, home, r)
	g.next("the first Next", anyNext)
	g.h.ServiceNotice("a job of yours ended")
	g.next("the Next asking a grant", func(n map[string]any) bool { return n["own_wake"] == true })
	r.mu.Lock()
	calls := len(r.calls)
	r.mu.Unlock()
	if calls != 0 {
		t.Fatal("its own turn ran before the grant")
	}
	g.send(&proto.ControlCmd{ID: proto.NextCtl, Action: proto.NextGrant})
	g.waitFor("its own turn", isType("done"))
	g.next("the Next after it, ending the slot", func(n map[string]any) bool { return n["own_wake"] != true })
}

// A crash after the commit and before the next Next: the next engine's
// first Next names the item (dund drops it), and a resend is dropped.
// Exactly once.
func TestPull_ACrashAfterTheCommitRunsItOnce(t *testing.T) {
	home := t.TempDir()
	r := &recordingRunner{}
	g := newPullRig(t, home, r)
	g.next("the first Next", anyNext)
	g.item("w1", &proto.User{Content: "do the thing"})
	g.waitFor("its turn's end", isType("done"))
	g.stop()
	g2 := newPullRig(t, home, r)
	g2.next("the next engine's first Next, naming w1", func(n map[string]any) bool { return n["last"] == "w1" })
	g2.item("w1", &proto.User{Content: "do the thing"}) // dund had not read that Next yet
	g2.next("the Next after the resend", func(n map[string]any) bool { return n["last"] == "w1" && n["n"] != float64(1) })
	r.mu.Lock()
	calls := len(r.calls)
	r.mu.Unlock()
	if ids, _ := recordItems(home); calls != 1 || len(ids) != 1 {
		t.Fatalf("model calls %d, ledger %v: want once", calls, ids)
	}
}

// An item taken mid-turn and only buffered (not yet in the conversation)
// when the engine crashes is not committed: the next engine's first Next
// does not name it, dund hands it again, and it runs. At least once.
func TestPull_ABufferedItemIsHandedAgainAfterACrash(t *testing.T) {
	home := t.TempDir()
	g := newPullRig(t, home, &hangRunner{})
	g.next("the first Next", anyNext)
	g.send(&proto.User{Content: "the person's long task"}) // the turn hangs in its model call
	g.waitFor("the turn under way", isType("turn"))
	g.item("w2", &proto.PeerMsg{From: "c1", FromName: "child", Text: "my report", Wake: true})
	g.waitFor("the report shown", func(ev map[string]any) bool { return ev["type"] == "notification" && ev["kind"] == "peer" })
	// A kill now: what is on disk is all the next engine has.
	crashed := t.TempDir()
	for _, f := range []string{"s.jsonl", "s.record.jsonl"} {
		if b, err := os.ReadFile(filepath.Join(home, f)); err == nil {
			if err := os.WriteFile(filepath.Join(crashed, f), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	g.stop()
	home = crashed
	if ids, _ := recordItems(home); len(ids) != 0 {
		t.Fatalf("a buffered item was committed: %v", ids)
	}
	r := &recordingRunner{}
	g2 := newPullRig(t, home, r)
	first := g2.next("the next engine's first Next", anyNext)
	if first["last"] == "w2" {
		t.Fatal("the first Next names an item never written")
	}
	g2.item("w2", &proto.PeerMsg{From: "c1", FromName: "child", Text: "my report", Wake: true})
	g2.next("the Next naming w2", func(n map[string]any) bool { return n["last"] == "w2" })
	if ids, _ := recordItems(home); fmt.Sprint(ids) != "[w2]" {
		t.Fatalf("the ledger: %v", ids)
	}
}

// A quiet item (a message that wakes nothing) runs no turn: it is
// committed when the engine queues it, and the next Next names it, so
// its slot goes back (trial s2d: a send-back the reply rule made quiet
// held the slot, and the engine asked for nothing more).
func TestPull_AQuietItemIsCommittedAtOnce(t *testing.T) {
	home := t.TempDir()
	r := &recordingRunner{}
	g := newPullRig(t, home, r)
	g.next("the first Next", anyNext)
	g.item("w3", &proto.PeerMsg{From: "p1", FromName: "parent", Text: "for later", Wake: false})
	g.next("the Next naming w3", func(n map[string]any) bool { return n["last"] == "w3" })
	r.mu.Lock()
	calls := len(r.calls)
	r.mu.Unlock()
	if ids, _ := recordItems(home); calls != 0 || fmt.Sprint(ids) != "[w3]" {
		t.Fatalf("model calls %d, ledger %v: want none, [w3]", calls, ids)
	}
}

// pullerRig is a puller on its own: its Nexts on a channel, no harness.
func pullerRig(t *testing.T) (*puller, <-chan proto.Next) {
	t.Helper()
	p := newPuller()
	ch := make(chan proto.Next, 16)
	p.emit = func(v any) {
		if n, ok := v.(*proto.Next); ok {
			ch <- *n
		}
	}
	p.on.Store(true)
	return p, ch
}

func nextOf(t *testing.T, ch <-chan proto.Next, what string) proto.Next {
	t.Helper()
	select {
	case n := <-ch:
		return n
	case <-testwait.After(t):
		t.Fatalf("no Next: %s", what)
		return proto.Next{}
	}
}

// A turn that took item X and then waits on a question gives its slot
// back (Next wait) though X is not written yet: the slot another session
// needs to answer the question is free. When the wait ends without the
// person (a timeout), it asks for its slot (own_wake); dund hands X again
// as its head, and that is the slot, not a second X.
func TestPuller_AQuestionsWaitGivesTheSlotBack(t *testing.T) {
	p, ch := pullerRig(t)
	p.at(true)
	nextOf(t, ch, "the idle one")
	p.at(false)
	if !p.take("X") {
		t.Fatal("X dropped")
	}
	p.turnRuns(true)
	done := p.waitsOnQuestion(context.Background())
	if n := nextOf(t, ch, "the wait's"); !n.Wait || n.OwnWake || n.Mid {
		t.Fatalf("the wait's Next: %+v", n)
	}
	back := make(chan struct{})
	go func() { done(); close(back) }()
	if n := nextOf(t, ch, "for its slot after the wait"); !n.OwnWake || n.Wait {
		t.Fatalf("after the wait: %+v", n)
	}
	if p.take("X") {
		t.Fatal("X handed again ran again")
	}
	select {
	case <-back:
	case <-testwait.After(t):
		t.Fatal("the turn did not get its slot back")
	}
}

// An item committed inside a turn asks for the next one (Mid): one queued
// after dund's answer and before dund saw the turn running got no due.
func TestPuller_ACommitInATurnAsksMid(t *testing.T) {
	p, ch := pullerRig(t)
	p.at(true)
	nextOf(t, ch, "the idle one")
	p.at(false)
	p.take("X")
	p.turnRuns(true)
	p.committed([]string{"X"})
	if n := nextOf(t, ch, "the Mid one"); !n.Mid || n.Last != "X" {
		t.Fatalf("after the commit: %+v", n)
	}
}

// An item whose turn writes no entry (an image that cannot be read) is
// committed at the turn's end: it does not stay in flight, holding the
// slot and every later Next.
func TestPull_AnItemWhoseTurnWritesNothingIsCommitted(t *testing.T) {
	home := t.TempDir()
	g := newPullRig(t, home, &recordingRunner{})
	g.next("the first Next", anyNext)
	g.item("w5", &proto.User{Content: "see this", Images: []proto.Image{{Path: filepath.Join(home, "none.png"), Label: "a"}}})
	g.next("the Next naming w5", func(n map[string]any) bool { return n["last"] == "w5" })
}

// A question that ends with no answer (its own timeout, or End) ends the
// ask's ctx, not the turn's: the turn goes on, so it waits for its slot
// on the turn's ctx and runs only once it holds one.
func TestPuller_AQuestionEndedUnansweredWaitsForItsSlot(t *testing.T) {
	p, ch := pullerRig(t)
	p.at(true)
	nextOf(t, ch, "the idle one")
	p.at(false)
	p.answered("", true) // the turn's slot
	p.turnRuns(true)
	tctx := withTurnCtx(context.Background())
	actx, cancel := context.WithCancel(tctx)
	done := p.waitsOnQuestion(actx)
	nextOf(t, ch, "the wait's")
	cancel() // the question's timeout
	back := make(chan struct{})
	go func() { done(); close(back) }()
	if n := nextOf(t, ch, "for its slot"); !n.OwnWake {
		t.Fatalf("after the question ended: %+v", n)
	}
	select {
	case <-back:
		t.Fatal("the turn went on with no slot")
	default:
	}
	p.control(proto.NextGrant)
	select {
	case <-back:
	case <-testwait.After(t):
		t.Fatal("the grant did not end the wait")
	}
	p.mu.Lock()
	slot := p.slot
	p.mu.Unlock()
	if !slot {
		t.Fatal("the turn goes on with no slot")
	}
}

// The link's attach line turns pull off where the engine reads it.
func TestPull_TheLinkAttachLineTurnsPullOff(t *testing.T) {
	enginePull.on.Store(true)
	t.Cleanup(func() { enginePull.on.Store(false) })
	in := newInputStreamFrom(strings.NewReader(linkAttachLine + "\n"))
	testwait.Until(t, "pull off", 0, func() bool { return !enginePull.on.Load() })
	_ = in
}
