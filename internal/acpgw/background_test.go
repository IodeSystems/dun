package acpgw

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"
)

// fakeBackground is the fake agent's "background": a command that runs
// (no end), a sub-agent's call, a call that ends at once, and dun's job
// list (one running, one done); the turn is left running.
func fakeBackground(send func(map[string]any), sid, text string) bool {
	if text != "background" {
		return false
	}
	up := func(u map[string]any) {
		send(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c1", "title": "make e2e", "kind": "execute", "name": "bash", "status": "in_progress",
		"rawInput": map[string]any{"command": "make e2e\n  -j4"}})
	up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c2", "title": "Task", "status": "in_progress",
		"rawInput": map[string]any{"subagent_type": "explore", "title_for_user": "Find the list code"}})
	up(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c3", "title": "Read go.mod", "status": "in_progress"})
	up(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "c3", "status": "completed"})
	up(map[string]any{"sessionUpdate": "session_info_update", "_meta": map[string]any{"dun": map[string]any{"jobs": []any{
		map[string]any{"id": 3, "cmd": "go test ./...", "state": "running", "started": "2026-12-17T10:00:00Z", "owner": "main"},
		map[string]any{"id": 1, "cmd": "npm run build", "state": "running", "started": "2026-12-17T10:01:00Z", "owner": "child 2", "step": "3.1"},
		map[string]any{"id": 2, "cmd": "true", "state": "done", "started": "2026-12-17T09:00:00Z", "ended": "2026-12-17T09:00:01Z", "exit": 0, "owner": "main"},
	}}}})
	return true
}

type bgGot struct {
	Host  string   `json:"host"`
	Items []bgItem `json:"items"`
	Dund  *bgDund  `json:"dund"`
}

func getBackground(t *testing.T, hs *httptest.Server) bgGot {
	t.Helper()
	code, _, body := get(t, hs, "/background", nil)
	if code != 200 {
		t.Fatalf("/background: %d %s", code, body)
	}
	var a bgGot
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func itemOf(a bgGot, key string) (bgItem, bool) {
	for _, it := range a.Items {
		if it.Key == key {
			return it, true
		}
	}
	return bgItem{}, false
}

// /background lists each kind: a held session's running jobs (each
// owner's), its sub-agent's call, a call only once past the threshold,
// dund's running engines and the sub-agents it hosts (a held session's
// engine under the gateway's id), and nothing ended or saved.
func TestBackgroundListsEachKind(t *testing.T) {
	dundTTL = 0
	t.Cleanup(func() { dundTTL = 5 * time.Second; bgCallMin.Store(int64(30 * time.Second)) })
	bgCallMin.Store(int64(time.Hour))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	rowsFile := filepath.Join(dir, "rows.json")
	yes := true
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Dun: &yes,
		Env: map[string]string{fakeAgentEnv: "1", fakeDunSessionsEnv: rowsFile}}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dial(t, hs)
	d.init()
	ws := t.TempDir()
	sid := d.newSessionIn(ws)
	now := time.Now().UTC()
	writeRows(t, rowsFile, dundRowsT{
		{"id": "eng-1", "workspace": ws, "status": "running", "last_active": now.Add(-time.Hour).Format(time.RFC3339),
			"last_event_at": now.Add(-2 * time.Minute).Format(time.RFC3339), "last_request": "fix the\nbuild", "state": "busy"},
		{"id": "eng-1.2", "workspace": ws, "status": "running", "last_active": now.Format(time.RFC3339), "parent": "eng-1", "title": "Write the parser", "state": "busy"},
		{"id": sid, "workspace": ws, "status": "running", "last_active": now.Format(time.RFC3339), "state": "busy"},
		{"id": "old-1", "workspace": ws, "status": "saved", "last_active": now.Add(-48 * time.Hour).Format(time.RFC3339)},
	})

	d.request("session/prompt", prompt(sid, "background"))
	var a bgGot
	testwait.Until(t, "the jobs and the sub-agent", 0, func() bool {
		a = getBackground(t, hs)
		_, j := itemOf(a, "job:fake:"+sid+":main:3")
		_, g := itemOf(a, "agent:fake:"+sid+":c2")
		return j && g
	})
	if a.Host != s.Name || a.Dund == nil || !a.Dund.Up {
		t.Errorf("host %q dund %+v", a.Host, a.Dund)
	}
	j, _ := itemOf(a, "job:fake:"+sid+":main:3")
	if j.Kind != "job" || j.Title != "go test ./..." || j.Job == nil || j.Job.ID != 3 || j.Job.Owner != "main" || j.Cwd != ws || j.Owner != filepath.Base(ws) ||
		!j.Started.Equal(time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("job: %+v", j)
	}
	if c, ok := itemOf(a, "job:fake:"+sid+":child 2:1"); !ok || c.Step != "3.1" || c.Job.Owner != "child 2" {
		t.Errorf("a child's job: %+v", c)
	}
	if _, ok := itemOf(a, "job:fake:"+sid+":main:2"); ok {
		t.Error("an ended job is listed")
	}
	if g, _ := itemOf(a, "agent:fake:"+sid+":c2"); g.Title != "Find the list code" || g.Parent != sid || g.Call == nil || g.Call.ID != "c2" {
		t.Errorf("sub-agent call: %+v", g)
	}
	if _, ok := itemOf(a, "call:fake:"+sid+":c1"); ok {
		t.Error("a call under the threshold is listed")
	}
	if _, ok := itemOf(a, "call:fake:"+sid+":c3"); ok {
		t.Error("an ended call is listed")
	}
	e, ok := itemOf(a, "engine:fake:eng-1")
	if !ok || !e.Dund || e.State != "busy" || e.Title != "fix the build" || e.SessionID != "eng-1" || !e.Started.Equal(now.Add(-2*time.Minute).Truncate(time.Second)) {
		t.Errorf("engine: %+v", e)
	}
	if g, ok := itemOf(a, "agent:fake:eng-1.2"); !ok || g.Parent != "eng-1" || g.Title != "Write the parser" {
		t.Errorf("hosted sub-agent: %+v", g)
	}
	if m, ok := itemOf(a, "engine:fake:"+sid); !ok || m.Dund || m.SessionID != sid {
		t.Errorf("the held session's engine: %+v", m)
	}
	if _, ok := itemOf(a, "engine:fake:old-1"); ok {
		t.Error("a saved session is listed")
	}

	// Past the threshold, the running call is listed with its command.
	bgCallMin.Store(0)
	a = getBackground(t, hs)
	c, ok := itemOf(a, "call:fake:"+sid+":c1")
	if !ok || c.Title != "make e2e" || c.Call.Args != "make e2e -j4" || c.Call.Name != "bash" || c.Call.Kind != "execute" || c.Started.IsZero() {
		t.Errorf("call: %+v %+v", c, c.Call)
	}
}

// The owners the gateway runs for plan steps, with a running slot.
func TestBackgroundTasks(t *testing.T) {
	t.Parallel()
	h := &taskHub{owners: map[string]*gwOwner{
		"owner-1": {ID: "owner-1", Agent: "claude", SID: "s1", Folder: "/w/app", Title: "Ship the\nparser", Root: "2.1", Created: "2026-12-17T10:00:00Z", running: true},
		"owner-2": {ID: "owner-2", Agent: "claude", SID: "s2", Folder: "/w/app", Title: "idle", running: false},
		"owner-3": {ID: "owner-3", Agent: "claude", Folder: "/w/app", Title: "not started", running: true},
	}}
	got := h.background()
	if len(got) != 1 {
		t.Fatalf("tasks: %+v", got)
	}
	it := got[0]
	if it.Kind != "task" || it.Key != "task:owner-1" || it.SessionID != "s1" || it.Title != "Ship the parser" || it.Step != "2.1" || it.Owner != "app" || it.Started.IsZero() {
		t.Errorf("task: %+v", it)
	}
}

// Stop engine runs the host's `dun session <id> stop`, an id the gateway
// does not hold too (a dund engine row's).
func TestStopEngineRunsDun(t *testing.T) {
	t.Parallel()
	d, argsFile, _ := restartServer(t, "")
	id := d.request(methodStopEngine, map[string]any{"sessionId": "eng-1"})
	g, _ := d.until("the stop's answer", isResponse(id))
	if g.Error != nil || !strings.Contains(string(g.Result), `"stopped":true`) {
		t.Fatalf("answer %s %s", g.Result, g.Error)
	}
	b, _ := os.ReadFile(argsFile)
	if got := strings.TrimSpace(string(b)); got != "session eng-1 stop" {
		t.Fatalf("ran dun %q", got)
	}
}

// The pins: kept per gateway home across a restart, refused when one
// lacks its section or key or is pinned twice.
func TestPinnedKept(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	put := func(hs *httptest.Server, body string) int {
		req, _ := http.NewRequest("PUT", hs.URL+"/pinned", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	s1, hs1 := newTestServer(t)
	s1.Home = home
	if code, _, body := get(t, hs1, "/pinned", nil); code != 200 || strings.TrimSpace(body) != `{"pinned":[]}` {
		t.Fatalf("none yet: %d %s", code, body)
	}
	if c := put(hs1, `{"pinned":[{"section":"background","key":"job:fake:s:main:3","host":"hz","title":"go test"},{"section":"asks","key":"a1"}]}`); c != 200 {
		t.Fatalf("put: %d", c)
	}
	for what, body := range map[string]string{
		"twice":      `{"pinned":[{"section":"asks","key":"a1"},{"section":"asks","key":"a1"}]}`,
		"no key":     `{"pinned":[{"section":"asks"}]}`,
		"no section": `{"pinned":[{"key":"a1"}]}`,
		"not json":   `pins`,
	} {
		if c := put(hs1, body); c != 400 {
			t.Errorf("%s: %d", what, c)
		}
	}
	s2, hs2 := newTestServer(t)
	s2.Home = home
	code, _, body := get(t, hs2, "/pinned", nil)
	var f pinnedFile
	if code != 200 || json.Unmarshal([]byte(body), &f) != nil || len(f.Pinned) != 2 || f.Pinned[0].Key != "job:fake:s:main:3" || f.Pinned[0].Host != "hz" || f.Pinned[1].Section != "asks" {
		t.Fatalf("after a restart: %d %s", code, body)
	}
}

// A sub-agent dund hosts is in Background while it works, and only then:
// busy or asking, not once it has ended (idle, its parent's engine still
// running). Its parent is named as the desk holds it: a held parent's
// gateway id, so its row's owner link opens the parent's own window.
func TestBackgroundSubAgentWhileItWorks(t *testing.T) {
	dundTTL = 0
	t.Cleanup(func() { dundTTL = 5 * time.Second })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rowsFile := filepath.Join(t.TempDir(), "rows.json")
	yes := true
	s := NewServer(Config{Agents: map[string]AgentConfig{"fake": {Command: exe, Dun: &yes,
		Env: map[string]string{fakeAgentEnv: "1", fakeDunSessionsEnv: rowsFile}}}}, "tok", t.Logf)
	s.Home = t.TempDir()
	hs := httptest.NewServer(s)
	t.Cleanup(func() { hs.Close(); s.Close() })
	d := dial(t, hs)
	d.init()
	ws := t.TempDir()
	sid := d.newSessionIn(ws)
	now := time.Now().UTC().Format(time.RFC3339)
	writeRows(t, rowsFile, dundRowsT{
		{"id": sid, "workspace": ws, "status": "running", "last_active": now, "state": "busy"},
		{"id": sid + ".2", "workspace": ws, "status": "running", "last_active": now, "parent": sid, "title": "Write the parser", "state": "busy"},
		{"id": sid + ".3", "workspace": ws, "status": "running", "last_active": now, "parent": sid, "title": "Asks a question", "state": "asking"},
		{"id": sid + ".1", "workspace": ws, "status": "running", "last_active": now, "parent": sid, "title": "Read the docs", "state": "idle"},
	})
	a := getBackground(t, hs)
	g, ok := itemOf(a, "agent:fake:"+sid+".2")
	if !ok || g.SessionID != sid+".2" || g.Parent != sid || g.Title != "Write the parser" || g.Owner != filepath.Base(ws) {
		t.Errorf("the working sub-agent: %+v (%v)", g, ok)
	}
	if _, ok := itemOf(a, "agent:fake:"+sid+".3"); !ok {
		t.Error("a sub-agent asking is not listed")
	}
	if g, ok := itemOf(a, "agent:fake:"+sid+".1"); ok {
		t.Errorf("an ended sub-agent is listed: %+v", g)
	}
}

// An engine's row is not titled by what dun-acp or dund sent in the
// person's place (the first desk round, 2026-12-19: the rename nudge
// showed under Background as if it were a question for the person).
func TestEngineTitleNotAnAutoPrompt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ last, want string }{
		{"fix the login bug", "fix the login bug"},
		{nudgeText, "greet"},
		{"[dun] step 1 (\"Which?\") answered by you\nyou chose \"A\".", "greet"},
	} {
		if got := engineTitle(c.last, "greet"); got != c.want {
			t.Errorf("engineTitle(%q) = %q, want %q", c.last, got, c.want)
		}
	}
}
