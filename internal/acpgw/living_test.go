package acpgw

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

func getText(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("Authorization", "Bearer tok")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

// A session's plan's watches and artifacts in the gateway: the plan's
// change renders its scripted artifact and plan.mmd in the session
// directory; the routes list them, poke a watch (its change wakes the
// session with on change), keep its runs, edit its inline script through
// the plan, pause it, and write a raw artifact as the person's (the owner
// told; an edit from an old version refused); the same at /h/<host>/; and
// a dund session's are dund's.
func TestLiving_GatewayRoutes(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	var mu sync.Mutex
	var answers []proto.PlanAnswer
	sock := fakeDundPlans(t, proto.PlanListing{}, &answers, &mu)
	s.msg.dund = func() string { return sock }
	d := dial(t, hs)
	d.init()
	folder := t.TempDir()
	sid := d.newSessionIn(folder)
	id := "fake:" + sid
	if err := os.WriteFile(filepath.Join(folder, "state.txt"), []byte("red\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	plan := "# Plan: ship\nartifact: status.md · render: echo \"# $(cat state.txt)\" · on: plan change\n\n" +
		"## 1 [ ] wait for green\nwatch: cat state.txt · every: 1h\non change: when it is green, close this\nartifact: notes.md\ndone when: `grep -q green state.txt`\n"
	if _, err := s.tasks.service(id).Import(ctx, id, "", plan, false); err != nil {
		t.Fatal(err)
	}
	s.tasks.ensureFile(id)
	dir := s.tasks.sessionDir(id)
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
	testwait.Until(t, "status.md rendered", 0, func() bool { return read("status.md") == "# red\n" })
	testwait.Until(t, "plan.mmd written", 0, func() bool { return strings.Contains(read("plan.mmd"), `s1["1 · wait for green"]:::agent`) })

	list := func() map[string]plansvc.LiveItem {
		c, body, _ := getText(t, hs.URL+"/plans/living?session="+id)
		var out struct{ Items []plansvc.LiveItem }
		if c != 200 || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("list: %d %s", c, body)
		}
		m := map[string]plansvc.LiveItem{}
		for _, it := range out.Items {
			m[it.Key] = it
		}
		return m
	}
	items := list()
	if len(items) != 4 || items["status.md"].Mode != "scripted" || items["notes.md"].Mode != "raw" || items["step-1"].Mode != "watch" || items["plan.mmd"].Mode != "derived" {
		t.Fatalf("items: %+v", items)
	}
	testwait.Until(t, "the watch's baseline", 0, func() bool { return list()["step-1"].Checked != "" })

	// Poke the watch after the state changed: the session is woken. The
	// write is atomic, as an editor saves: a render's cat never reads a
	// half-written state.txt.
	if err := fsutil.WriteAtomic(filepath.Join(folder, "state.txt"), []byte("green\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if c, out := call(t, hs, "POST", "/plans/living/poke", map[string]string{"session": id, "key": "step-1"}); c != 200 || out["key"] != "step-1" {
		t.Fatalf("poke: %d %v", c, out)
	}
	testwait.Until(t, "the change told to the session", 0, func() bool {
		return logHas(s, sid, "watch changed by dun") && logHas(s, sid, "when it is green, close this")
	})
	var body string
	t.Cleanup(func() {
		if t.Failed() { // CI missed the poke once (run 52190278771): the runs it read last
			t.Logf("the runs last read: %s", body)
		}
	})
	// One run is the poke, by you; the others are dun's. The change to
	// green is seen by exactly one run, the poke's or a plan change's. The
	// plan change's sync (Import, ensureFile) may come late: before the
	// start's run began it fires the watch again, after the write it may
	// be the run that sees green (live.go: a watch not in flight with no
	// run yet, or whose spec changed). Under load, 3 runs in 40 parallel
	// copies, 2026-12-31. Every run before the poke is dun's.
	var changed plansvc.LiveRun
	testwait.Until(t, "the poke in the history", 0, func() bool {
		var c int
		c, body, _ = getText(t, hs.URL+"/plans/living/runs?session="+id+"&key=step-1")
		var runs struct{ Runs []plansvc.LiveRun }
		if c != 200 || json.Unmarshal([]byte(body), &runs) != nil || len(runs.Runs) < 2 {
			return false
		}
		pokes, n := 0, 0
		for _, r := range runs.Runs {
			switch {
			case r.By == "you" && r.Trigger == "poke":
				pokes++
			case r.By != "dun" || (r.Trigger != "start" && r.Trigger != "plan change"):
				return false
			}
			if r.Changed {
				changed, n = r, n+1
			}
		}
		return pokes == 1 && n == 1
	})
	if c, body, _ := getText(t, hs.URL+"/plans/living/run?session="+id+"&key=step-1&n="+strconv.Itoa(changed.N)); c != 200 || body != "green\n" {
		t.Fatalf("the run that saw the change, %d: %d %q", changed.N, c, body)
	}
	// A plan change since (the woken session's) may have rendered it again.
	if c, body, h := getText(t, hs.URL+"/plans/living/file?session="+id+"&key=status.md"); c != 200 || (body != "# red\n" && body != "# green\n") || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("file: %d %q %v", c, body, h)
	}

	// The inline script, edited: the plan holds the new command.
	if c, out := call(t, hs, "GET", "/plans/living/script?session="+id+"&key=step-1", nil); c != 200 || out["text"] != "cat state.txt" || out["field"] != "watch" {
		t.Fatalf("script: %d %v", c, out)
	}
	if c, out := call(t, hs, "POST", "/plans/living/script", map[string]string{"session": id, "key": "step-1", "text": "cat state.txt | tr a-z A-Z"}); c != 200 {
		t.Fatalf("edit script: %d %v", c, out)
	}
	if n := s.tasks.view(id).Graph.Get("1"); planfile.Meta(n, planfile.MetaWatch) != "cat state.txt | tr a-z A-Z" {
		t.Fatalf("the plan's watch: %+v", n)
	}
	if c, out := call(t, hs, "POST", "/plans/living/pause", map[string]any{"session": id, "key": "step-1", "paused": true}); c != 200 || out["paused"] != true {
		t.Fatalf("pause: %d %v", c, out)
	}

	// A raw artifact, edited by the person.
	if c, out := call(t, hs, "POST", "/plans/living/raw", map[string]string{"session": id, "key": "notes.md", "text": "my notes\n"}); c != 200 {
		t.Fatalf("raw: %d %v", c, out)
	}
	if read("notes.md") != "my notes\n" {
		t.Fatalf("notes.md: %q", read("notes.md"))
	}
	testwait.Until(t, "the owner told of the edit", 0, func() bool { return logHas(s, sid, "artifact notes.md edited by you") })
	if c, _ := call(t, hs, "POST", "/plans/living/raw", map[string]string{"session": id, "key": "notes.md", "text": "x", "version": "old"}); c != http.StatusConflict {
		t.Fatalf("an edit from an old version: %d", c)
	}
	if c, _ := call(t, hs, "POST", "/plans/living/raw", map[string]string{"session": id, "key": "status.md", "text": "x"}); c != http.StatusBadRequest {
		t.Fatalf("a scripted artifact as a file: %d", c)
	}
	if c, _ := call(t, hs, "GET", "/plans/living/item?session="+id+"&key=nope", nil); c != http.StatusNotFound {
		t.Fatalf("no such item: %d", c)
	}
	// The mutations: the same writes, the item as the route answers it,
	// the refusals the route's (apiops.go).
	liveOp := func(name string, b map[string]any) (json.RawMessage, string, int) {
		return op(t, hs, `mutation($b: dun_LiveWriteArgsInput!) { dun { v1 { `+name+`(body: $b) { key kind mode step file format command script every onChange on fields paused running fails checked changed next version handEdited } } } }`, map[string]any{"b": b}, name)
	}
	if v, msg, c := liveOp("pauseLiving", map[string]any{"session": id, "key": "step-1", "paused": false}); c != 200 || !strings.Contains(string(v), `"key":"step-1"`) || !strings.Contains(string(v), `"paused":null`) {
		t.Fatalf("pauseLiving: %d %s %s", c, msg, v)
	}
	if list()["step-1"].Paused {
		t.Fatal("pauseLiving did not resume it")
	}
	if v, msg, c := liveOp("pokeLiving", map[string]any{"session": id, "key": "step-1"}); c != 200 || !strings.Contains(string(v), `"mode":"watch"`) {
		t.Fatalf("pokeLiving: %d %s %s", c, msg, v)
	}
	if _, msg, c := liveOp("editLivingScript", map[string]any{"session": id, "key": "step-1", "text": "cat state.txt"}); c != 200 {
		t.Fatalf("editLivingScript: %d %s", c, msg)
	}
	if n := s.tasks.view(id).Graph.Get("1"); planfile.Meta(n, planfile.MetaWatch) != "cat state.txt" {
		t.Fatalf("the plan's watch after the op: %+v", n)
	}
	v, msg, c := liveOp("writeLivingRaw", map[string]any{"session": id, "key": "notes.md", "text": "op notes\n"})
	if c != 200 || read("notes.md") != "op notes\n" {
		t.Fatalf("writeLivingRaw: %d %s %s; notes.md %q", c, msg, v, read("notes.md"))
	}
	_, routeItem, _ := getText(t, hs.URL+"/plans/living/item?session="+id+"&key=notes.md")
	var ri map[string]any
	_ = json.Unmarshal([]byte(routeItem), &ri)
	delete(ri, "last") // not selected
	rb, _ := json.Marshal(ri)
	sameJSON(t, "writeLivingRaw's item", rb, v)
	for _, bad := range []struct {
		body map[string]any
		path string
	}{
		{map[string]any{"session": id, "key": "notes.md", "text": "x", "version": "old"}, "/plans/living/raw"},
		{map[string]any{"session": id, "key": "status.md", "text": "x"}, "/plans/living/raw"},
		{map[string]any{"session": "d-own", "key": "a.md", "text": "x"}, "/plans/living/raw"},
		{map[string]any{"session": id}, "/plans/living/raw"},
	} {
		rc, _ := call(t, hs, "POST", bad.path, bad.body)
		if _, _, oc := liveOp("writeLivingRaw", bad.body); oc != rc || rc == 200 {
			t.Fatalf("writeLivingRaw %v: op %d, route %d", bad.body, oc, rc)
		}
	}

	// At /h/<host>/ too.
	if c, out := call(t, hs, "GET", "/h/"+s.Name+"/plans/living/item?session="+id+"&key=notes.md", nil); c != 200 || out["mode"] != "raw" {
		t.Fatalf("/h/: %d %v", c, out)
	}

	// A dun session's: dund's.
	if c, out := call(t, hs, "GET", "/plans/living?session=d-own", nil); c != 200 || !strings.Contains(toJSON(out), "plan.mmd") {
		t.Fatalf("dund's list: %d %v", c, out)
	}
	if c, body, _ := getText(t, hs.URL+"/plans/living/file?session=d-own&key=plan.mmd"); c != 200 || body != "flowchart TD\n" {
		t.Fatalf("dund's file: %d %q", c, body)
	}
	if c, _ := call(t, hs, "POST", "/plans/living/raw", map[string]string{"session": "d-own", "key": "a.md", "text": "x"}); c != http.StatusConflict {
		t.Fatalf("dund's conflict: %d", c)
	}
	if c, _ := call(t, hs, "GET", "/plans/living?session=d-gone", nil); c != http.StatusNotFound {
		t.Fatalf("dund's unknown session: %d", c)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
