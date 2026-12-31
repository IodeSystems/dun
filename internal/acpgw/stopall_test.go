package acpgw

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/std/testwait"
)

// fakeStopAll is the fake's _dun/session/stop_all, as dun's bridge answers
// it (internal/acp stopall.go): for the session, its turn, its sub-agent
// 2, its two commands and a call (a session in a folder named owner: its
// turn alone); for a sub-agent (agent n), that one's command; a session
// opened in a folder named nostop has no such method.
func fakeStopAll(send func(map[string]any), id json.RawMessage, params json.RawMessage, opened map[string]json.RawMessage) {
	var p struct {
		SessionID string `json:"sessionId"`
		Agent     int    `json:"agent"`
	}
	_ = json.Unmarshal(params, &p)
	if strings.Contains(string(opened[p.SessionID]), "nostop") {
		send(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "no such method"}})
		return
	}
	res := map[string]any{"turn": true, "agents": []string{}, "jobs": []string{}, "calls": []string{}}
	switch {
	case p.Agent > 0:
		res["turn"], res["jobs"] = false, []string{"job #1 killed by the user after 3s, with everything it started — `npm run build`"}
	case !strings.Contains(string(opened[p.SessionID]), "owner"):
		res["agents"] = []string{"#2 Write the parser"}
		res["jobs"] = []string{"job #3 killed — `go test ./...`", "job #1 killed — `npm run build`"}
		res["calls"] = []string{"bash"}
	}
	send(map[string]any{"id": id, "result": res})
}

// Downstream and Stop all of a session: its jobs (each owner's), its
// calls (no threshold), its sub-agent call, the sub-agent dund hosts for
// it (an idle one not), the task owner of its plan's step; a sub-agent's
// own downstream is its jobs. Stop all is the agent's stop all on the
// session (a sub-agent's on its parent's, agent n), then the task owner
// the same way, paused and let go; the session is told what ended. An
// agent without the method has its turn stopped.
func TestStopAllDownstream(t *testing.T) {
	dundTTL = 0
	t.Cleanup(func() { dundTTL = 5 * time.Second })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rowsFile := filepath.Join(dir, "rows.json")
	yes := true
	no := false
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Dun: &yes,
		Env: map[string]string{fakeAgentEnv: "1", fakeDunSessionsEnv: rowsFile}},
		"other": {Command: exe, Dun: &no, Env: map[string]string{fakeAgentEnv: "1"}}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dial(t, hs)
	d.init()
	ws := t.TempDir()
	sid := d.newSessionIn(ws)
	do := dialAgent(t, hs, "other")
	do.init()
	owner := do.newSessionIn(filepath.Join(t.TempDir(), "owner"))
	now := time.Now().UTC().Format(time.RFC3339)
	writeRows(t, rowsFile, dundRowsT{
		{"id": sid, "workspace": ws, "status": "running", "last_active": now, "state": "busy"},
		{"id": sid + ".2", "workspace": ws, "status": "running", "last_active": now, "parent": sid, "title": "Write the parser", "state": "busy"},
		{"id": sid + ".5", "workspace": ws, "status": "running", "last_active": now, "parent": sid, "title": "Done", "state": "idle"},
		{"id": "eng-9", "workspace": ws, "status": "running", "last_active": now, "state": "busy"},
	})
	if !s.tasks.enabled() {
		t.Fatal("no tasks")
	}
	s.tasks.mu.Lock()
	s.tasks.owners["owner-1"] = &gwOwner{ID: "owner-1", Agent: "other", SID: owner, Folder: ws, By: "fake:" + sid, Title: "Ship the docs", running: true}
	s.tasks.mu.Unlock()

	d.request("session/prompt", prompt(sid, "background"))
	var seen []got
	ask := func(method, sid string) got {
		t.Helper()
		id := d.request(method, map[string]any{"sessionId": sid})
		g, before := d.until(method, isResponse(id))
		seen = before
		if g.Error != nil {
			t.Fatalf("%s: %s", method, g.Error)
		}
		return g
	}
	var ds downstream
	testwait.Until(t, "the jobs and the calls", 0, func() bool {
		_ = json.Unmarshal(ask(methodDownstream, sid).Result, &ds)
		return ds.Commands == 2 && ds.Calls == 1
	})
	if ds.Count != 6 || ds.Agents != 2 || ds.Tasks != 1 {
		t.Errorf("downstream %+v", ds)
	}
	for _, it := range ds.Items {
		if it.SessionID == "eng-9" || it.SessionID == sid+".5" {
			t.Errorf("not downstream: %+v", it)
		}
	}
	// The query downstream answers what the method does (apiops.go).
	down := `query($a: String!, $s: String!) { dun { v1 { downstream(agent: $a, sessionId: $s) { count agents commands calls tasks
	  items { kind key agent sessionId cwd title owner parent step state started dund job { id owner } call { id name kind args } } } } } }`
	sameJSON(t, "the query downstream", ask(methodDownstream, sid).Result, mustFields(t, hs, down, map[string]any{"a": "fake", "s": sid})["downstream"])
	var dc downstream
	_ = json.Unmarshal(ask(methodDownstream, sid+".2").Result, &dc)
	if dc.Count != 1 || dc.Commands != 1 || dc.Items[0].Job.Owner != "child 2" {
		t.Errorf("the sub-agent's downstream %+v", dc)
	}

	var r stopResult
	_ = json.Unmarshal(ask(methodStopAllGw, sid).Result, &r)
	want := "Stopped: the turn, 1 sub-agent, 2 commands, 1 tool call and 1 task."
	if r.Message != want || len(r.Failed) != 0 || len(r.Tasks) != 1 || r.Tasks[0] != "Ship the docs" {
		t.Errorf("stop all %+v", r)
	}
	var g got
	for _, m := range seen {
		if m.Method == noteSessionStopped {
			g = m
		}
	}
	if !strings.Contains(string(g.Params), want) || !strings.Contains(string(g.Params), `"sessionId":"`+sid+`"`) {
		t.Errorf("note %s", g.Params)
	}
	if o := s.tasks.owner("owner-1"); o.Paused != plansvc.PausedStopped || o.UntilOn {
		t.Errorf("the task owner is not paused: %+v", o)
	}

	_ = json.Unmarshal(ask(methodStopAllGw, sid+".2").Result, &r)
	if r.Message != "Stopped: 1 command." {
		t.Errorf("a sub-agent's stop all: %+v", r)
	}

	other := d.newSessionIn(filepath.Join(t.TempDir(), "nostop"))
	_ = json.Unmarshal(ask(methodStopAllGw, other).Result, &r)
	if r.Message != "Nothing else was running." || len(r.Failed) != 0 {
		t.Errorf("an agent without stop all: %+v", r)
	}
	// The mutation stopAll: the same stop, and the session's desks told.
	v := mustFields(t, hs, `mutation($b: dun_SessionRefInput!) { dun { v1 { stopAll(body: $b) { turn agents commands calls tasks failed message } } } }`,
		map[string]any{"b": map[string]any{"agent": "fake", "sessionId": other}})["stopAll"]
	if !strings.Contains(string(v), `"message":"Nothing else was running."`) {
		t.Errorf("the mutation stopAll: %s", v)
	}
	if n, _ := d.until("the stop's note", isMethod(noteSessionStopped)); !strings.Contains(string(n.Params), `"sessionId":"`+other+`"`) {
		t.Errorf("the mutation's note: %s", n.Params)
	}
}

func TestStopAllLine(t *testing.T) {
	t.Parallel()
	r := stopResult{Turn: true, Commands: []string{"a", "b", "c"}, Failed: []string{"job #2 has not exited yet"}}
	if got := r.line(); got != "Stopped: the turn and 3 commands. Not ended: job #2 has not exited yet." {
		t.Errorf("line %q", got)
	}
}

// The sessions a session spawned (dund's rows by spawned_by, every level)
// are downstream while running or queued, and Stop all has dund stop them
// (`dun session <id> stop-tree --json`) after its own turn: the line
// counts them.
func TestStopAllSpawnedTree(t *testing.T) {
	dundTTL = 0
	t.Cleanup(func() { dundTTL = 5 * time.Second })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rowsFile, argsFile := filepath.Join(dir, "rows.json"), filepath.Join(dir, "args")
	yes := true
	tree := `{"agents":["c1","g1","c2"],"jobs":["job #1 killed — ` + "`make`" + `"]}`
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Dun: &yes,
		Env: map[string]string{fakeAgentEnv: "1", fakeDunSessionsEnv: rowsFile, fakeDunArgsEnv: argsFile, fakeDunTreeEnv: tree}}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dial(t, hs)
	d.init()
	ws := filepath.Join(t.TempDir(), "owner") // the fake's stop_all: its turn alone
	sid := d.newSessionIn(ws)
	now := time.Now().UTC().Format(time.RFC3339)
	writeRows(t, rowsFile, dundRowsT{
		{"id": sid, "workspace": ws, "status": "running", "last_active": now, "state": "busy"},
		{"id": "c1", "workspace": ws, "status": "running", "last_active": now, "spawned_by": sid, "state": "busy"},
		{"id": "g1", "workspace": ws, "status": "running", "last_active": now, "spawned_by": "c1", "state": "idle"},
		{"id": "c2", "workspace": ws, "status": "stopped", "last_active": now, "spawned_by": sid, "state": "queued"},
		{"id": "c3", "workspace": ws, "status": "stopped", "last_active": now, "spawned_by": sid},
		{"id": "x1", "workspace": ws, "status": "running", "last_active": now, "spawned_by": "other", "state": "busy"},
	})
	ask := func(method string) got {
		t.Helper()
		id := d.request(method, map[string]any{"sessionId": sid})
		g, _ := d.until(method, isResponse(id))
		if g.Error != nil {
			t.Fatalf("%s: %s", method, g.Error)
		}
		return g
	}
	var ds downstream
	_ = json.Unmarshal(ask(methodDownstream).Result, &ds)
	var under []string
	for _, it := range ds.Items {
		under = append(under, it.SessionID)
	}
	if ds.Agents != 3 || ds.Count != 3 || strings.Join(under, " ") != "g1 c1 c2" {
		t.Errorf("downstream %+v (%v), want g1, c1 and c2", ds, under)
	}
	var r stopResult
	_ = json.Unmarshal(ask(methodStopAllGw).Result, &r)
	if want := "Stopped: the turn, 3 sub-agents and 1 command."; r.Message != want || strings.Join(r.Agents, " ") != "c1 g1 c2" {
		t.Errorf("stop all %+v, want %q", r, want)
	}
	b, _ := os.ReadFile(argsFile)
	if ran := strings.Split(strings.TrimSpace(string(b)), "\n"); !slices.Contains(ran, "session "+sid+" stop-tree --json") {
		t.Errorf("ran dun %q", ran)
	}
}

// Close… of a coordinator whose children's engines run: dund stops them
// first (`stop-tree`, as Stop all), then each is archived with it. Before
// 2026-12-29 the archive marked them and left their engines running.
func TestArchiveStopsTheTreeFirst(t *testing.T) {
	dundTTL = 0
	t.Cleanup(func() { dundTTL = 5 * time.Second })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rowsFile, argsFile := filepath.Join(dir, "rows.json"), filepath.Join(dir, "args")
	yes := true
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Dun: &yes,
		Env: map[string]string{fakeAgentEnv: "1", fakeDunSessionsEnv: rowsFile, fakeDunArgsEnv: argsFile, fakeDunTreeEnv: `{"agents":["c1","g1"]}`}}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dial(t, hs)
	d.init()
	ws := filepath.Join(t.TempDir(), "owner")
	sid := d.newSessionIn(ws)
	now := time.Now().UTC().Format(time.RFC3339)
	writeRows(t, rowsFile, dundRowsT{
		{"id": sid, "workspace": ws, "status": "running", "last_active": now, "state": "idle"},
		{"id": "c1", "workspace": ws, "status": "running", "last_active": now, "spawned_by": sid, "state": "idle"},
		{"id": "g1", "workspace": ws, "status": "running", "last_active": now, "spawned_by": "c1", "state": "busy"},
	})
	id := d.request(methodArchive, map[string]any{"sessionId": sid, "reason": "done"})
	if g, _ := d.until(methodArchive, isResponse(id)); g.Error != nil {
		t.Fatalf("archive: %s", g.Error)
	}
	b, _ := os.ReadFile(argsFile)
	if ran := strings.Split(strings.TrimSpace(string(b)), "\n"); !slices.Contains(ran, "session "+sid+" stop-tree --json") {
		t.Errorf("ran dun %q, want stop-tree on %s", ran, sid)
	}
	for _, c := range []string{"c1", "g1", sid} {
		if s.marks.archived("fake", c) == nil {
			t.Errorf("%s not archived", c)
		}
	}
}
