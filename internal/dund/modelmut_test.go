package dund

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/hostmodel"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// The model changes where a change is made, with no timer (docs/model.md
// "Pending and loading", "When"; docs/product.md phase 0 step 8). Nothing
// here waits on a tick: there is none.

// stream applies a model subscription's batches as a reader does, and
// keeps every version of every record it was shown, in order.
type stream struct {
	t     *testing.T
	sub   *hostmodel.Sub
	recs  map[string]proto.Record
	epoch string
	seq   uint64
	seen  map[string][]proto.Record // a record's versions as drawn; a zero Record: gone
	n     int                       // batches applied
}

func watchModel(t *testing.T, svc *Service) *stream {
	t.Helper()
	first, sub := svc.ModelSubscribe(alice, proto.ModelSubscribe{}, 1024)
	t.Cleanup(sub.Close)
	st := &stream{t: t, sub: sub, recs: map[string]proto.Record{}, seen: map[string][]proto.Record{}}
	st.apply(first)
	return st
}

func (st *stream) apply(rep proto.ModelReply) {
	st.t.Helper()
	if !hostmodel.Apply(st.recs, &st.epoch, &st.seq, rep) {
		st.t.Fatalf("a gap in a live subscription: %+v", rep)
	}
	st.n++
	for _, r := range rep.Records {
		st.seen[r.ID] = append(st.seen[r.ID], r)
	}
	for _, d := range rep.Deltas {
		if d.Put != nil {
			st.seen[d.Put.ID] = append(st.seen[d.Put.ID], *d.Put)
		} else {
			st.seen[d.Gone] = append(st.seen[d.Gone], proto.Record{})
		}
	}
}

// until applies batches until ok holds of the records.
func (st *stream) until(what string, ok func(map[string]proto.Record) bool) {
	st.t.Helper()
	deadline := testwait.After(st.t)
	for !ok(st.recs) {
		select {
		case b, open := <-st.sub.C():
			if !open {
				st.t.Fatalf("%s: the subscription ended: %v", what, st.sub.Err())
			}
			st.apply(b)
		case <-deadline:
			st.t.Fatalf("%s: not within %s", what, testwait.Limit)
		}
	}
}

func chatOf(t *testing.T, recs map[string]proto.Record, id string) *proto.Chat {
	t.Helper()
	r, ok := recs[id]
	if !ok {
		return nil
	}
	c, err := r.Chat()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// An answer is in the model as it is asked: its question pending (what,
// by whom), then confirmed in one change (the question no longer open),
// never drawn open again between the two; a refused answer leaves the
// question failed in place with the reason, and asking again (a retry)
// makes it pending, then confirmed.
func TestModelAnswerPendingThenConfirmedOrFailed(t *testing.T) {
	svc, sp, from := planSvc(t)
	writePlan(t, from.workspace, from.id, "blocked")
	st := watchModel(t, svc)
	ask := askOn(t, svc, from, answerAsk) // kept: in the model as it is (no settle, no tick)
	q := "q:" + ask
	if _, ok := st.recs[q]; !ok {
		st.until("the question", func(r map[string]proto.Record) bool { _, ok := r[q]; return ok })
	}

	// Refused: a choice that is not an option.
	if _, err := svc.planAnswerModeled(alice, 0, proto.PlanAnswer{ID: ask, Choice: "C"}); err == nil {
		t.Fatal("a wrong choice went")
	}
	st.until("failed in place", func(r map[string]proto.Record) bool { return r[q].State == proto.RecFailed })
	if p := st.recs[q].Pending; p == nil || p.Kind != proto.PendAnswer || p.What != "C" || !p.By.IsPerson() || !strings.Contains(p.Error, "not one of the options") || !strings.Contains(string(p.Op), `"choice":"C"`) {
		t.Fatalf("the failure: %+v", p)
	}
	vs := st.seen[q]
	if len(vs) < 3 || vs[len(vs)-2].State != proto.RecPending || vs[len(vs)-1].State != proto.RecFailed {
		t.Fatalf("pending, then failed: %+v", states(vs))
	}

	// Retried, and it holds.
	before := len(st.seen[q])
	if _, err := svc.planAnswerModeled(alice, 0, proto.PlanAnswer{ID: ask, Choice: "B"}); err != nil {
		t.Fatal(err)
	}
	st.until("confirmed", func(r map[string]proto.Record) bool { x, ok := r[q]; return !ok || x.State == "" })
	after := st.seen[q][before:]
	if len(after) < 2 || after[0].State != proto.RecPending || after[0].Pending.What != "B" {
		t.Fatalf("pending first: %v", states(after))
	}
	open := string(vs[len(vs)-1].Body) // the question as it was, before it was answered
	for _, v := range after[1:] {
		if v.State != "" {
			t.Fatalf("after its confirmation, pending or failed again: %v", states(after))
		}
		if v.ID != "" && string(v.Body) == open {
			t.Fatalf("drawn open again between pending and confirmed: %v", states(after))
		}
	}
	if len(after) > 2 {
		t.Fatalf("pending → confirmed is one change, not %d: %v", len(after)-1, states(after))
	}
	waitRecord(t, sp, "control "+from.id+": plan-answer")
}

func states(vs []proto.Record) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		switch {
		case v.ID == "":
			out[i] = "gone"
		case v.State == "":
			out[i] = "v" + strconv.Itoa(v.Version)
		default:
			out[i] = v.State
		}
	}
	return out
}

// Each change dund makes reaches a reader of the model with no timer:
// the person's first words (before the engine says anything of them), a
// session made, a source's put, a plan edited on disk, an ask kept.
func TestModelEachMutationReachesAReader(t *testing.T) {
	svc, sp, _ := newSvc(t)
	ws := t.TempDir()
	id, err := svc.Create(alice, ws, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	st := watchModel(t, svc)
	if chatOf(t, st.recs, id) == nil {
		t.Fatalf("a session made: no chat record in %v", keys(st.recs))
	}
	// The person's words: in the model as dund passes them on.
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "fix the login page"})); err != nil {
		t.Fatal(err)
	}
	st.until("the words", func(r map[string]proto.Record) bool {
		c := chatOf(t, r, id)
		return c != nil && c.Words == "fix the login page"
	})
	if c := chatOf(t, st.recs, id); c.Title != "fix the login page" || c.Ask == nil {
		t.Fatalf("its ask, titled by its words: %+v", c)
	}
	waitRecord(t, sp, "user "+id+": fix the login page")

	// A source's put (the gateway's: a rename), derived at once.
	in := proto.ModelInput{Sessions: []proto.ModelSession{{ID: id, Workspace: ws, Title: "Login fix"}}}
	if err := svc.ModelPut(alice, proto.ModelPut{Source: "gateway", Input: in}); err != nil {
		t.Fatal(err)
	}
	if c := chatOf(t, st.recs, id); c == nil || c.Title != "Login fix" {
		st.until("the rename", func(r map[string]proto.Record) bool { c := chatOf(t, r, id); return c != nil && c.Title == "Login fix" })
	}

	// A plan edited on disk, by no code path: the file watch.
	writePlan(t, ws, id, "doing")
	st.until("the plan from disk", func(r map[string]proto.Record) bool { _, ok := r["plan:"+id]; return ok })
	writePlan(t, ws, id, "done")
	st.until("its step marked on disk", func(r map[string]proto.Record) bool {
		tk, ok := r[id+"#1"]
		if !ok {
			return false
		}
		b, _ := tk.Task()
		return b.Mark == "done"
	})

	// A transcript on disk dund does not run (another tool's session in the
	// workspace): the listing's watch.
	other := "20261223-120000"
	f := harness.SessionFile(ws, other)
	if err := os.WriteFile(f, []byte(`{"Kind":"user","Content":"an old one","CreatedAt":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st.until("a transcript made on disk", func(r map[string]proto.Record) bool { return chatOf(t, r, other) != nil })
}

// A model with readers and nothing changing does no work: no derivation,
// no read of a session or a file. The window is two changes the test
// makes and waits on (each a plan edited on disk, seen by the file
// watch), with what changes nothing between them: a session event of a
// kind the model does not read, files in the session directory it does
// not read. The second change costs one derivation and one read: its
// plan's, and nothing else is read again.
func TestModelIdleDoesNoWork(t *testing.T) {
	svc, _, _ := newSvc(t)
	var wss []string
	var ids []string
	for range 3 {
		ws := t.TempDir()
		id, err := svc.Create(alice, ws, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		writePlan(t, ws, id, "doing")
		wss, ids = append(wss, ws), append(ids, id)
	}
	st := watchModel(t, svc)
	mark := func(st1 string) func(map[string]proto.Record) bool {
		return func(r map[string]proto.Record) bool {
			tk, ok := r[ids[0]+"#1"]
			if !ok {
				return false
			}
			b, _ := tk.Task()
			return b.Status == st1
		}
	}
	dirOf := harness.RootDir(wss[1])
	busy := filepath.Join(dirOf, ids[1]+".jsonl") // its transcript, there before the window (a session dund runs writes it)
	if err := os.WriteFile(busy, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writePlan(t, wss[0], ids[0], "blocked")
	st.until("the first change", mark("blocked"))
	derives, reads, batches := svc.models.derives.Load(), svc.models.diskReads.Load(), st.n

	// What changes nothing the model reads.
	ses, _ := svc.Get(alice, ids[1])
	for range 50 {
		ses.log.Append(proto.NewEvent(&proto.Token{Text: "streaming…"}))
	}
	for _, name := range []string{"notes.txt", ids[1] + ".timings.jsonl"} {
		if err := os.WriteFile(filepath.Join(dirOf, name), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.OpenFile(busy, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	for range 20 { // a turn's transcript, appended to
		if _, err := f.WriteString("{}\n"); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()

	writePlan(t, wss[0], ids[0], "done")
	st.until("the second change", mark("done"))
	if d := svc.models.derives.Load() - derives; d != 1 {
		t.Fatalf("%d derivations in the window, want the second change's one", d)
	}
	if r := svc.models.diskReads.Load() - reads; r != 1 {
		t.Fatalf("%d reads in the window, want 1 (the plan edited)", r)
	}
	if b := st.n - batches; b != 1 {
		t.Fatalf("%d batches pushed in the window, want 1", b)
	}
}

// A mutation and a derivation racing never land out of order: while
// derivations run without pause from other goroutines, a reader sees a
// title put ten times only in the order put, never an older one after a
// newer; a pending mark stays until its settlement, and none after.
func TestModelMutationAndDerivationRacing(t *testing.T) {
	svc, _, _ := newSvc(t)
	ws := t.TempDir()
	id, _ := svc.Create(alice, ws, nil, "")
	if err := svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "race it"})); err != nil {
		t.Fatal(err)
	}
	st := watchModel(t, svc)
	m := svc.model(alice)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					svc.deriveModel(alice, m)
				}
			}
		}()
	}
	for i := 1; i <= 10; i++ {
		in := proto.ModelInput{Sessions: []proto.ModelSession{{ID: id, Workspace: ws, Title: "Title " + strconv.Itoa(i)}}}
		if err := svc.ModelPut(alice, proto.ModelPut{Source: "gateway", Input: in}); err != nil {
			t.Fatal(err)
		}
		if i == 5 {
			svc.modelPending(alice, id, proto.PendRename, "Title 6", nil)
		}
		if i == 6 {
			svc.modelSettled(alice, id, nil)
		}
	}
	close(stop)
	wg.Wait()
	st.until("the last title", func(r map[string]proto.Record) bool { c := chatOf(t, r, id); return c != nil && c.Title == "Title 10" })
	last, pendingSeen, settled := 0, false, false
	for _, v := range st.seen[id] {
		c, _ := v.Chat()
		t1, ok := strings.CutPrefix(c.Title, "Title ")
		n, err := strconv.Atoi(t1)
		if !ok || err != nil {
			continue // before the first put: its folder's name
		}
		if n < last {
			var ts []string
			for _, w := range st.seen[id] {
				cw, _ := w.Chat()
				ts = append(ts, cw.Title+"/"+w.State+"/"+strconv.Itoa(w.Version))
			}
			t.Fatalf("title %d after %d: %v", n, last, ts)
		}
		last = n
		switch {
		case v.State == proto.RecPending:
			if settled {
				t.Fatalf("pending after its settlement, at title %d", n)
			}
			pendingSeen = true
		case pendingSeen && !settled:
			settled = true
			if n < 6 {
				t.Fatalf("settled before its change: title %d", n)
			}
		}
	}
	if !pendingSeen || !settled {
		t.Fatalf("pending %v, settled %v: %v", pendingSeen, settled, states(st.seen[id]))
	}
}

// A failure with no record pending (asked of a record no source has) puts
// nothing.
func TestModelSettledWithNothingPending(t *testing.T) {
	svc, _, _ := newSvc(t)
	st := watchModel(t, svc)
	n := st.n
	svc.modelSettled(alice, "q:none", errors.New("no such ask"))
	if b := svc.ModelGet(alice, proto.ModelGet{Since: st.seq, Epoch: st.epoch}); len(b.Deltas) != 0 || st.n != n {
		t.Fatalf("%+v", b)
	}
}

// The person's first words to a session over the socket (how the desk's
// gateway sends them) are in the model as dund passes them on: the ask is
// titled by them at once, never by its folder meanwhile.
func TestModelFirstWordsOverTheSocket(t *testing.T) {
	svc, _, _ := newSvc(t)
	sock := filepath.Join(t.TempDir(), "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go NewServer(svc, UnixPeer).Serve(ln)
	me := "unix:" + strconv.Itoa(os.Getuid())

	a := dial(t, sock)
	ws := t.TempDir()
	a.send("c1", "", &proto.Create{Workspace: ws})
	id := a.until(ackOf("c1")).Session
	first, sub := svc.ModelSubscribe(me, proto.ModelSubscribe{}, 256)
	defer sub.Close()
	st := &stream{t: t, sub: sub, recs: map[string]proto.Record{}, seen: map[string][]proto.Record{}}
	st.apply(first)
	a.send("c2", id, &proto.User{Content: "slow"})
	a.until(ackOf("c2"))
	st.until("the words", func(r map[string]proto.Record) bool {
		c := chatOf(t, r, id)
		return c != nil && c.Ask != nil && c.Title == "slow"
	})
	asked := false
	for _, v := range st.seen[id] {
		c, _ := v.Chat()
		if c.Ask == nil {
			continue
		}
		if c.Title != "slow" {
			t.Fatalf("an ask titled %q before its words", c.Title)
		}
		if !asked && c.Ask.State == proto.AskDone {
			var ss []string
			for _, w := range st.seen[id] {
				cw, _ := w.Chat()
				if cw.Ask != nil {
					ss = append(ss, cw.Ask.State+"/"+cw.Light.Run)
				}
			}
			t.Fatalf("an ask just asked drawn done before its turn began: %v", ss)
		}
		asked = true
	}
	if a := svc.models.reads.words(id); a != "slow" {
		t.Fatalf("kept words %q", a)
	}
	// A later message is not its first words.
	a.send("c3", id, &proto.User{Content: "finish"})
	a.until(ackOf("c3"))
	if a := svc.models.reads.words(id); a != "slow" {
		t.Fatalf("kept words %q", a)
	}
}

// A poke whose mark a derivation already read derives nothing: the file
// watch's mark of a plan lands while a derivation poked by something else
// runs, that derivation reads the plan, and the watch's own poke after it
// finds nothing to read again. A mark of an entry never read, a session
// made or an await still derives.
func TestModelPokeAfterItsMarkWasReadDerivesNothing(t *testing.T) {
	svc, _, _ := newSvc(t)
	ws := t.TempDir()
	id, err := svc.Create(alice, ws, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	watchModel(t, svc)
	r := &svc.models.reads
	// The session's start is in: its events marked what they change.
	settleModel(t, svc)
	r.dirtyPlan(id) // the watch's mark, before the derivation reads the plan
	svc.models.deriveAll()
	// The hub may still be deriving from an earlier poke, so
	// quiesce again before baselining: a mark a derivation read
	// must leave nothing for the watch's own poke to derive.
	settleModel(t, svc)
	base := svc.models.derives.Load()
	svc.modelPoke()
	pokeStart := time.Now()
	testwait.Until(t, "past the hub settle for the poke", 0, func() bool {
		return time.Since(pokeStart) >= 10*modelSettle && !r.stale()
	})
	if got := svc.models.derives.Load(); got != base {
		t.Fatalf("%d derivations for a poke whose mark was read, want 0", got-base)
	}
	r.dirtyPlan(id)
	if !r.stale() {
		t.Fatal("a plan marked and not read since is not stale")
	}
	svc.models.deriveAll()
	r.dirtyPlan("never-read")
	if !r.stale() {
		t.Fatal("a mark of an entry never read is not stale")
	}
	svc.models.deriveAll()
	r.await(id, true)
	if !r.stale() {
		t.Fatal("an await is not stale")
	}
}

// The person's first words and their turn's start are in the model as
// one change: a derivation between personSaidOf and the send (the
// engine's answer, a file's watch, the hub) draws the ask titled by the
// words, never by its folder. A send that fails takes both back.
func TestModelFirstWordsWithTheirAwait(t *testing.T) {
	svc, _, _ := newSvc(t)
	id, err := svc.Create(alice, t.TempDir(), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	st := watchModel(t, svc)
	settleModel(t, svc)
	ses := svc.byID(id)
	said := svc.personSaidOf(ses, proto.Command{Session: id, Payload: &proto.User{Content: "slow"}})
	svc.modelNow(alice) // a derivation before the send returns
	st.until("the ask", func(r map[string]proto.Record) bool { c := chatOf(t, r, id); return c != nil && c.Ask != nil })
	if c := chatOf(t, st.recs, id); c.Title != "slow" {
		t.Fatalf("an ask titled %q before its words", c.Title)
	}
	svc.modelSaid(alice, id, said, errors.New("not sent"))
	if w := svc.models.reads.words(id); w != "" {
		t.Fatalf("a failed send kept its words %q", w)
	}
}
