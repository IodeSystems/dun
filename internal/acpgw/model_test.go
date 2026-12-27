package acpgw

import (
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
func modelNote(t *testing.T, d *desk, ok func(modelAnswer) bool) modelAnswer {
	t.Helper()
	for range 400 {
		g := d.next()
		if g.Method != noteModel {
			continue
		}
		var a modelAnswer
		if err := json.Unmarshal(g.Params, &a); err != nil {
			t.Fatal(err)
		}
		if ok(a) {
			return a
		}
	}
	t.Fatalf("no %s push", noteModel)
	return modelAnswer{}
}

func putsChat(a modelAnswer, id string, state string) bool {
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
	a := modelNote(t, d, func(a modelAnswer) bool { return putsChat(a, "owner-1", "") })
	if a.Host != s.Name || a.Epoch == "" || a.Seq == 0 {
		t.Fatalf("the push: %+v", a)
	}
	for _, x := range a.Deltas {
		if x.Put != nil && x.Put.Host != s.Name {
			t.Fatalf("a record not stamped with its host: %+v", x.Put)
		}
	}

	code, _, body := get(t, hs, "/model", nil)
	if code != 200 {
		t.Fatalf("/model: %d %s", code, body)
	}
	var snap modelAnswer
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		t.Fatal(err)
	}
	ids := map[string]proto.Record{}
	for _, r := range snap.Records {
		ids[r.ID] = r
	}
	if !snap.Snapshot || ids["owner-1"].Source != "gateway" || ids["plan:owner-1"].Kind != proto.ArtPlan || ids["owner-1#1"].Type != proto.RecTask {
		t.Fatalf("/model: %s", body)
	}
	code, _, body = get(t, hs, "/model?since="+itoa(snap.Seq)+"&epoch="+snap.Epoch, nil)
	var since modelAnswer
	if code != 200 || json.Unmarshal([]byte(body), &since) != nil || since.Snapshot || since.Seq != snap.Seq {
		t.Fatalf("/model since: %d %s", code, body)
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
	r := modelNote(t, d, func(a modelAnswer) bool { return a.Reset })
	if r.Epoch == a.Epoch {
		t.Fatalf("a restarted dund keeps its epoch: %+v", r)
	}
	code, _, body = get(t, hs, "/model", nil)
	var again modelAnswer
	if code != 200 || json.Unmarshal([]byte(body), &again) != nil || !again.Snapshot || again.Epoch != r.Epoch {
		t.Fatalf("/model after the reset: %d %s", code, body)
	}
	for _, x := range again.Records {
		if x.ID == "owner-1" && x.Source == "gateway" {
			return
		}
	}
	modelNote(t, d, func(x modelAnswer) bool { return x.Epoch == r.Epoch && putsChat(x, "owner-1", "") })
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
	modelNote(t, d, func(a modelAnswer) bool { return putsChat(a, id, "") })
	if code, b := postJSON(t, hs.URL+"/sessions/rename", `{"agent":"fake","sessionId":"`+sid+`","title":"Login fix"}`); code != 200 {
		t.Fatalf("rename: %d %s", code, b)
	}
	modelNote(t, d, func(a modelAnswer) bool {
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
	modelNote(t, d, func(a modelAnswer) bool { return putsChat(a, "fake:"+sid, "") })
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
	modelNote(t, d, func(a modelAnswer) bool { return putsChat(a, "fake:"+sid, "") })

	can.Store(true)
	testwait.Until(t, "the logs watched once a watch can be made", 0, func() bool { return logsWatchErr(s) == nil })
}
