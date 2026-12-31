package acpgw

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/iodesystems/dun/internal/dund"
	"github.com/iodesystems/dun/internal/hostmodel"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// noEngines is a dund spawner that starts none: the model test's dund
// runs no session of its own.
type noEngines struct{}

func (noEngines) Spawn(string, []string) (dund.Engine, error) {
	return nil, errors.New("no engines here")
}

// realDund serves an in-process dund on a socket in a short temp dir (a
// unix socket's path is short), until the test ends or stop is called.
func realDund(t *testing.T, sock string) (stop func()) {
	t.Helper()
	svc, err := dund.New(t.TempDir(), noEngines{})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	go dund.NewServer(svc, dund.UnixPeer).Serve(ln)
	done := false
	stop = func() {
		if !done {
			done = true
			ln.Close()
			svc.Close()
		}
	}
	t.Cleanup(stop)
	return stop
}

// modelNote reads the desk's messages until a _dun/model push ok accepts.
func modelNote(t *testing.T, d *desk, ok func(modelPush) bool) modelPush {
	t.Helper()
	for range 400 {
		g := d.next()
		if g.Method != noteModel {
			continue
		}
		var a modelPush
		if err := json.Unmarshal(g.Params, &a); err != nil {
			t.Fatal(err)
		}
		if ok(a) {
			return a
		}
	}
	t.Fatalf("no %s push", noteModel)
	return modelPush{}
}

func putsChat(a modelPush, id string, state string) bool {
	for _, d := range a.Deltas {
		if d.Put != nil && d.Put.ID == id {
			c, _ := d.Put.Chat()
			return c.Ask != nil && (state == "" || c.Ask.State == state)
		}
	}
	return false
}

// The gateway's own tasks reach dund's model as its second source
// (model_put), the model's changes are pushed to the desk on its
// connection (_dun/model), /model serves it whole, and a dund restart (a
// new epoch) is pushed as a reset.
func TestModelServedPushedAndTheGatewaySource(t *testing.T) {
	oldPut := modelPutDelay
	modelPutDelay = 10 * time.Millisecond
	t.Cleanup(func() { modelPutDelay = oldPut })
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	stop := realDund(t, sock)

	s, hs := tasksServer(t, 1)
	s.Home = t.TempDir()
	s.msg.dund = func() string { return sock }
	d := dial(t, hs)
	g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}})))
	if g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	s.startModel()
	caller := "fake:" + d.newSessionIn(t.TempDir())
	if _, err := createJSON(context.Background(), s.tasks, caller, `{"title":"Tidy the notes"}`); err != nil {
		t.Fatal(err)
	}
	s.modelMark()
	a := modelNote(t, d, func(a modelPush) bool { return putsChat(a, "owner-1", "") })
	if a.Host != s.Name || a.Epoch == "" || a.Seq == 0 {
		t.Fatalf("the push: %+v", a)
	}
	for _, x := range a.Deltas {
		if x.Put != nil && x.Put.Host != s.Name {
			t.Fatalf("a record not stamped with its host: %+v", x.Put)
		}
	}

	// The snapshot and a read since it, taken again until no change came
	// between them: owner-1's run still moves the gateway source.
	var snap, since ModelAnswer
	var body string
	testwait.Until(t, "/model and /model since at one seq", 0, func() bool {
		var code int
		code, _, body = get(t, hs, "/model", nil)
		snap = ModelAnswer{}
		if code != 200 || json.Unmarshal([]byte(body), &snap) != nil {
			t.Fatalf("/model: %d %s", code, body)
		}
		code, _, b := get(t, hs, "/model?since="+itoa(snap.Seq)+"&epoch="+snap.Epoch, nil)
		since = ModelAnswer{}
		if code != 200 || json.Unmarshal([]byte(b), &since) != nil || since.Snapshot {
			t.Fatalf("/model since: %d %s", code, b)
		}
		return since.Seq == snap.Seq
	})
	ids := map[string]proto.Record{}
	for _, r := range snap.Records {
		ids[r.ID] = r
	}
	if !snap.Snapshot || ids["owner-1"].Source != "gateway" || ids["plan:owner-1"].Kind != proto.ArtPlan || ids["owner-1#1"].Type != proto.RecTask {
		t.Fatalf("/model: %s", body)
	}

	// dund restarts: a new epoch, pushed as a reset; the gateway puts its
	// source again, so its tasks are back. On a reset a desk reads /model
	// again (desk/src/model/store.ts) and applies the pushes after it, and
	// so does this: the tasks are in that snapshot or in a push after it.
	// Only a push would miss them: a put on modelMark's timer may reach the
	// new dund before the follower subscribes, so they are in the
	// subscription's snapshot, and the follower's own put after it changes
	// nothing and pushes nothing.
	stop()
	realDund(t, sock)
	r := modelNote(t, d, func(a modelPush) bool { return a.Reset })
	if r.Epoch == a.Epoch {
		t.Fatalf("a restarted dund keeps its epoch: %+v", r)
	}
	code, _, body := get(t, hs, "/model", nil)
	var again ModelAnswer
	if code != 200 || json.Unmarshal([]byte(body), &again) != nil || !again.Snapshot || again.Epoch != r.Epoch {
		t.Fatalf("/model after the reset: %d %s", code, body)
	}
	for _, x := range again.Records {
		if x.ID == "owner-1" && x.Source == "gateway" {
			return
		}
	}
	modelNote(t, d, func(x modelPush) bool { return x.Epoch == r.Epoch && putsChat(x, "owner-1", "") })
}

func itoa(n uint64) string { b, _ := json.Marshal(n); return string(b) }

// The person's rename reaches the host's model as it is made: the push
// with the new title comes before the rename's answer is needed, with the
// gateway's coalescing delay set far off (modelPutDelay; and no timer
// puts it: phase 0 step 8, "nothing polls").
func TestModelRenameIsPutAtOnce(t *testing.T) {
	oldPut := modelPutDelay
	modelPutDelay = time.Hour
	t.Cleanup(func() { modelPutDelay = oldPut })
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	realDund(t, sock)

	s, hs := tasksServer(t, 1)
	s.Home = t.TempDir()
	s.msg.dund = func() string { return sock }
	d := dial(t, hs)
	g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}})))
	if g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	sid := d.newSessionIn(t.TempDir())
	d.promptAll(sid, "hello there")
	s.startModel() // its first put: the session as it is
	id := "fake:" + sid
	modelNote(t, d, func(a modelPush) bool { return putsChat(a, id, "") })
	if code, b := postJSON(t, hs.URL+"/sessions/rename", `{"agent":"fake","sessionId":"`+sid+`","title":"Login fix"}`); code != 200 {
		t.Fatalf("rename: %d %s", code, b)
	}
	modelNote(t, d, func(a modelPush) bool {
		for _, x := range a.Deltas {
			if x.Put != nil && x.Put.ID == id {
				c, _ := x.Put.Chat()
				return c.Title == "Login fix"
			}
		}
		return false
	})
}

// A log no code path marks (a session the gateway does not hold, written
// by another process) reaches the model by the logs' watch, with no timer
// putting the gateway source: the log is another gateway's, copied in,
// and nothing on this one moves.
func TestModelALogWrittenOutsideIsWatched(t *testing.T) {
	oldPut := modelPutDelay
	modelPutDelay = 10 * time.Millisecond
	t.Cleanup(func() { modelPutDelay = oldPut })
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	realDund(t, sock)

	// Another gateway's log, made by a session there.
	o, ohs := tasksServer(t, 1)
	o.Home = t.TempDir()
	od := dial(t, ohs)
	od.init()
	sid := od.newSessionIn(t.TempDir())
	od.promptAll(sid, "hello there")
	b, err := os.ReadFile(filepath.Join(o.Home, "logs", "fake", logFileName(sid)))
	if err != nil {
		t.Fatal(err)
	}

	s, hs := tasksServer(t, 1)
	s.Home = t.TempDir()
	s.msg.dund = func() string { return sock }
	d := dial(t, hs)
	g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}})))
	if g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	if err := os.MkdirAll(filepath.Join(s.Home, "logs", "fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.startModel()
	if err := logsWatchErr(s); err != nil {
		t.Fatalf("the logs are not watched on this box (%v): this test is of the watch, not of its stand-in", err)
	}
	testwait.Until(t, "the gateway source's first put", 0, func() bool {
		s.model.mu.Lock()
		defer s.model.mu.Unlock()
		return s.model.lastPut != ""
	})
	if err := os.WriteFile(filepath.Join(s.Home, "logs", "fake", logFileName(sid)), b, 0o600); err != nil {
		t.Fatal(err)
	}
	modelNote(t, d, func(a modelPush) bool { return putsChat(a, "fake:"+sid, "") })
}

// logsWatchErr is why s does not watch its logs (armModelLogs).
func logsWatchErr(s *Server) error {
	s.model.mu.Lock()
	defer s.model.mu.Unlock()
	return s.model.logsErr
}

// With no inotify to be had, the logs are looked at every noWatchLook,
// and watched once a watch can be made: a log written outside still
// reaches the model, said, with no event.
func TestModelLogsWithNoWatchStillSeen(t *testing.T) {
	oldPut, oldLook, oldNew := modelPutDelay, noWatchLook, newFSWatcher
	modelPutDelay, noWatchLook = 10*time.Millisecond, 20*time.Millisecond
	var can atomic.Bool
	newFSWatcher = func() (*fsnotify.Watcher, error) {
		if !can.Load() {
			return nil, errors.New("too many open files")
		}
		return oldNew()
	}
	t.Cleanup(func() { modelPutDelay, noWatchLook, newFSWatcher = oldPut, oldLook, oldNew })
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	realDund(t, sock)

	o, ohs := tasksServer(t, 1)
	o.Home = t.TempDir()
	od := dial(t, ohs)
	od.init()
	sid := od.newSessionIn(t.TempDir())
	od.promptAll(sid, "hello there")
	b, err := os.ReadFile(filepath.Join(o.Home, "logs", "fake", logFileName(sid)))
	if err != nil {
		t.Fatal(err)
	}

	s, hs := tasksServer(t, 1)
	s.Home = t.TempDir()
	s.msg.dund = func() string { return sock }
	d := dial(t, hs)
	g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}})))
	if g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	if err := os.MkdirAll(filepath.Join(s.Home, "logs", "fake"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.startModel()
	if logsWatchErr(s) == nil {
		t.Fatal("the logs are watched with no watcher to be had")
	}
	if !strings.Contains(logsOf(s), "no watch of the logs") {
		t.Fatal("no watch of the logs, and not said")
	}
	testwait.Until(t, "the gateway source's first put", 0, func() bool {
		s.model.mu.Lock()
		defer s.model.mu.Unlock()
		return s.model.lastPut != ""
	})
	if err := os.WriteFile(filepath.Join(s.Home, "logs", "fake", logFileName(sid)), b, 0o600); err != nil {
		t.Fatal(err)
	}
	modelNote(t, d, func(a modelPush) bool { return putsChat(a, "fake:"+sid, "") })

	can.Store(true)
	testwait.Until(t, "the logs watched once a watch can be made", 0, func() bool { return logsWatchErr(s) == nil })
}

// chatPut is the chat record id's body in a's deltas, nil when a puts none.
func chatPut(a modelPush, id string) *proto.Chat {
	for _, d := range a.Deltas {
		if d.Put != nil && d.Put.ID == id {
			c, _ := d.Put.Chat()
			return c
		}
	}
	return nil
}

// bothNotes reads the desk's messages until a _dunacp/sessions row for sid
// that side accepts and a _dun/model push that model accepts have come, in
// either order: the gateway source can be put (a log's write marks it)
// before pushSide sends.
func bothNotes(t *testing.T, d *desk, sid string, side func(sidePatch, []sideLoop) bool, model func(modelPush) bool) (sidePatch, modelPush) {
	t.Helper()
	var r *sidePatch
	var m *modelPush
	for range 400 {
		g := d.next()
		switch g.Method {
		case noteSessions:
			var p struct {
				Rows  []sidePatch `json:"rows"`
				Loops []sideLoop  `json:"loops"`
			}
			if err := json.Unmarshal(g.Params, &p); err != nil {
				t.Fatal(err)
			}
			for _, x := range p.Rows {
				if x.SessionID == sid && r == nil && side(x, p.Loops) {
					r = &x
				}
			}
		case noteModel:
			var a modelPush
			if err := json.Unmarshal(g.Params, &a); err != nil {
				t.Fatal(err)
			}
			if m == nil && model(a) {
				m = &a
			}
		}
		if r != nil && m != nil {
			return *r, *m
		}
	}
	t.Fatalf("no %s and %s for %s (side %v, model %v)", noteSessions, noteModel, sid, r != nil, m != nil)
	return sidePatch{}, modelPush{}
}

// The side bar's facts are the gateway source's chat records (increment c
// of docs/notes/api-stack.md): an attached session's cost, line, activity
// and next firing, and its loops, reach the host's model and its pushes;
// /model answers sidebar: true; _dunacp/sessions still goes, as before, to
// a desk that asked (an old desk); and after a dund restart (a new epoch)
// the gateway puts them again.
func TestSideFactsInTheModel(t *testing.T) {
	oldPut, oldSide := modelPutDelay, sideDelay
	modelPutDelay, sideDelay = 10*time.Millisecond, time.Millisecond
	t.Cleanup(func() { modelPutDelay, sideDelay = oldPut, oldSide })
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	stop := realDund(t, sock)

	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	s.msg.dund = func() string { return sock }
	d := dial(t, hs)
	g, _ := d.until("initialize answer", isResponse(d.request("initialize", map[string]any{"protocolVersion": 1,
		"clientCapabilities": map[string]any{"_meta": map[string]any{capSessions: true}}})))
	if g.Error != nil {
		t.Fatalf("initialize: %s", g.Error)
	}
	s.startModel()
	sid := d.newSession()
	id := "fake:" + sid

	d.request("session/prompt", prompt(sid, "spend max_turn_requests"))
	stopped := func(c *proto.Chat) bool { return c != nil && c.Attached && c.Activity == actStopped }
	r, a := bothNotes(t, d, sid, func(r sidePatch, _ []sideLoop) bool { return r.Activity == actStopped },
		func(a modelPush) bool { return stopped(chatPut(a, id)) })
	if r.Cost == nil || r.Cost.Amount != 1.84 || r.Line != "Running the e2e suite" {
		t.Errorf("the push, unchanged: %+v", r)
	}
	c := chatPut(a, id)
	if c.Cost == nil || *c.Cost != *r.Cost || c.Line != r.Line || c.Next != nil || len(c.Loops) != 0 {
		t.Errorf("the chat's facts: %+v %+v", c, c.Cost)
	}

	// A loop: the chat's next firing and its loops.
	if _, err := s.loops.set("fake", sid, "check CI", "10m", 0); err != nil {
		t.Fatal(err)
	}
	looped := func(c *proto.Chat) bool {
		return c != nil && c.Next != nil && len(c.Loops) == 1 && c.Loops[0].Prompt == "check CI" && c.Loops[0].From == "gateway"
	}
	_, a = bothNotes(t, d, sid, func(r sidePatch, loops []sideLoop) bool { return r.Next != nil && len(loops) == 1 },
		func(a modelPush) bool { return looped(chatPut(a, id)) })
	if c := chatPut(a, id); c.Next.Every != "10m" || c.Next.At.IsZero() || !c.Next.At.Equal(c.Loops[0].At) || c.Activity != actStopped {
		t.Errorf("the loop on the chat: %+v %+v", c.Next, c.Loops)
	}

	code, _, body := get(t, hs, "/model", nil)
	var snap ModelAnswer
	if code != 200 || json.Unmarshal([]byte(body), &snap) != nil || !snap.Snapshot || !snap.Sidebar {
		t.Fatalf("/model: %d %s", code, body)
	}

	// dund restarts: a new epoch, a reset; the gateway puts its source
	// again, so the facts are in the snapshot read after it or in a push
	// after that (TestModelServedPushedAndTheGatewaySource says why).
	stop()
	realDund(t, sock)
	reset := modelNote(t, d, func(a modelPush) bool { return a.Reset })
	code, _, body = get(t, hs, "/model", nil)
	var again ModelAnswer
	if code != 200 || json.Unmarshal([]byte(body), &again) != nil || !again.Snapshot || again.Epoch != reset.Epoch || !again.Sidebar {
		t.Fatalf("/model after the reset: %d %s", code, body)
	}
	for _, x := range again.Records {
		if x.ID == id {
			if c, _ := x.Chat(); looped(c) && c.Attached {
				return
			}
		}
	}
	modelNote(t, d, func(x modelPush) bool { c := chatPut(x, id); return x.Epoch == reset.Epoch && looped(c) && c.Attached })
}

// What the side bar shows of a session no listing names stays in the
// model: an attached session whose log is past the newest maxListed, and
// a loop on a session with no log, each get a FactsOnly row, so a chat
// record with the facts and no ask.
func TestSideFactsOfSessionsNoListingNames(t *testing.T) {
	old := maxListed
	maxListed = 1
	t.Cleanup(func() { maxListed = old })
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	d := dial(t, hs)
	d.init()
	older := d.newSession()
	d.promptAll(older, "spend max_turn_requests")
	newer := d.newSession()
	d.promptAll(newer, "hello there")
	// The newer log is the one listed; make the order certain.
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(s.Home, "logs", "fake", logFileName(newer)), future, future); err != nil {
		t.Fatal(err)
	}
	if _, err := s.loops.set("fake", "ghost", "check CI", "10m", 0); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.loggedSessions()
	if len(rows) != 1 || rows[0].SessionID != newer {
		t.Fatalf("the listing: %+v", rows)
	}
	derive := func(in proto.ModelInput) map[string]*proto.Chat {
		chats := map[string]*proto.Chat{}
		for _, r := range hostmodel.Derive(map[string]proto.ModelInput{"gateway": in}, hostmodel.Options{}) {
			if r.Type == proto.RecChat {
				chats[r.ID], _ = r.Chat()
			}
		}
		return chats
	}
	// An older dund (no ReadsFactsOnly): no FactsOnly row, so the two are
	// not in the model, as before; the desk keeps the push there (the
	// answer has no sidebar: TestSideFactsAnOlderDundGetsNone).
	in := s.modelSource(t.Context())
	for _, ms := range in.Sessions {
		if ms.FactsOnly {
			t.Fatalf("a FactsOnly row for an older dund: %+v", ms)
		}
	}
	if old := derive(in); old["fake:"+older] != nil || old["fake:ghost"] != nil {
		t.Fatalf("an older dund's chats: %+v", old)
	}
	s.model.mu.Lock()
	s.model.factsOnly = true // the dund followed reads them
	s.model.mu.Unlock()
	chats := derive(s.modelSource(t.Context()))
	o := chats["fake:"+older]
	if o == nil || !o.Attached || o.Ask != nil || o.Activity != actStopped || o.Cost == nil || o.Cost.Amount != 1.84 || o.OpenID != older || o.Agent != "fake" {
		t.Fatalf("the attached session past the listing: %+v", o)
	}
	if n := chats["fake:"+newer]; n == nil || n.Ask == nil {
		t.Fatalf("the listed one is an ask, as before: %+v", n)
	}
	g := chats["fake:ghost"]
	if g == nil || g.Ask != nil || g.Attached || len(g.Loops) != 1 || g.Loops[0].Prompt != "check CI" || g.OpenID != "ghost" {
		t.Fatalf("the loop's session: %+v", g)
	}
}

// oldModelDund is a dund from before ReadsFactsOnly: it answers model_get
// and model_subscribe with a reply that does not say it, and sends each
// model_put's input to puts.
func oldModelDund(t *testing.T) (sock string, puts <-chan proto.ModelInput) {
	t.Helper()
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock = filepath.Join(dir, "dund.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	ch := make(chan proto.ModelInput, 64)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				dec, enc := json.NewDecoder(bufio.NewReader(c)), json.NewEncoder(c)
				for {
					var cmd proto.Command
					if dec.Decode(&cmd) != nil {
						return
					}
					var ev proto.Event
					switch p := cmd.Payload.(type) {
					case *proto.ModelGet, *proto.ModelSubscribe:
						ev = proto.NewEvent(&proto.ModelReply{Schema: proto.ModelSchema, Epoch: "old", Seq: 0, Snapshot: true})
					case *proto.ModelPut:
						select {
						case ch <- p.Input:
						default:
						}
						ev = proto.NewEvent(&proto.Ack{})
					default:
						ev = proto.NewEvent(&proto.Ack{Error: cmd.Type + ": not here"})
					}
					ev.Re = cmd.CID
					if enc.Encode(ev) != nil {
						return
					}
				}
			}()
		}
	}()
	return sock, ch
}

// A dund that does not say ReadsFactsOnly gets no FactsOnly row from the
// gateway (it would derive one as an ask), and the model's answer has no
// sidebar, so the desk keeps applying _dunacp/sessions on that host
// (desk recent.test.ts "leaves an older gateway's host").
func TestSideFactsAnOlderDundGetsNone(t *testing.T) {
	oldPut := modelPutDelay
	modelPutDelay = time.Hour // only the follower's put on its first reply
	t.Cleanup(func() { modelPutDelay = oldPut })
	sock, puts := oldModelDund(t)
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	s.msg.dund = func() string { return sock }
	if _, err := s.loops.set("fake", "ghost", "check CI", "10m", 0); err != nil {
		t.Fatal(err)
	}
	d := dial(t, hs)
	d.init()
	d.newSession()
	s.startModel()
	in := testwait.Recv(t, "the gateway source's put", 0, puts)
	for _, ms := range in.Sessions {
		if ms.FactsOnly {
			t.Fatalf("a FactsOnly row to an older dund: %+v", ms)
		}
	}
	for _, l := range in.Loops {
		if l.Session == "fake:ghost" {
			t.Fatalf("a loop with no chat to an older dund: %+v", l)
		}
	}
	code, _, body := get(t, hs, "/model", nil)
	var a ModelAnswer
	if code != 200 || json.Unmarshal([]byte(body), &a) != nil || a.Sidebar {
		t.Fatalf("/model of an older dund: %d %s", code, body)
	}
}

// Close returns after the model's goroutines: the follower and the logs'
// watch read the package's knobs (modelPutDelay) and log to the test, so
// one still running races a test's cleanup.
func TestCloseEndsTheModelGoroutines(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	s.startModel()
	hs.Close()
	s.Close()
	select {
	case <-s.model.done:
	default:
		t.Fatal("Close returned with the model's goroutines running")
	}
}
