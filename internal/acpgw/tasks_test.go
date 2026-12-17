package acpgw

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/tasksvc"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// sysServer is the built-in dun server a session was offered: its URL and
// its Authorization header ("" none offered).
func sysServer(t *testing.T, d *desk, sid string) (endpoint, auth string) {
	t.Helper()
	var params struct {
		MCPServers []struct {
			Name    string `json:"name"`
			URL     string `json:"url"`
			Headers []struct{ Name, Value string }
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(reply(d.promptAll(sid, "opened"))), &params); err != nil {
		t.Fatal(err)
	}
	for _, m := range params.MCPServers {
		if m.Name == sysServerName {
			for _, h := range m.Headers {
				if h.Name == "Authorization" {
					auth = h.Value
				}
			}
			return m.URL, auth
		}
	}
	return "", ""
}

// tasksServer is a gateway with a home and the fake agent, its own URL
// known (so its servers are offered), plans.running at running, and no
// wait before an idle owner yields.
func tasksServer(t *testing.T, running int) (*Server, *httptest.Server) {
	t.Helper()
	s, hs := mcpServer(t, nil)
	s.SetSelfURL(hs.URL)
	s.tasks.knobs = func() (int, float64) { return running, 2 }
	s.tasks.noYieldWait = true
	if !s.tasks.enabled() {
		t.Fatal("no task host")
	}
	return s, hs
}

// logHas reports whether session sid's log has text in it.
func logHas(s *Server, sid, text string) bool {
	for _, m := range sessionLog(s, "fake", sid) {
		if bytes.Contains(m.bytes(), []byte(text)) {
			return true
		}
	}
	return false
}

// The built-in server: offered to an agent that is not dun, with the
// task instructions, the plan and task tools from the packages, the
// session's own plan kept in the gateway's home and rendered; switched
// off by a scope entry, never defined by one; and not offered to dun.
func TestSysServer_OfferedWithPlanTools(t *testing.T) {
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	sid := d.newSessionIn(cwd)
	url, auth := sysServer(t, d, sid)
	if !strings.HasSuffix(url, "/sys/mcp") || !strings.HasPrefix(auth, "Bearer ") {
		t.Fatalf("not offered: %q %q", url, auth)
	}
	if code, _, _ := mcpCall(url, "Bearer tok", "tools/list", nil); code != http.StatusUnauthorized {
		t.Fatalf("the gateway's token opened it: %d", code)
	}
	_, body, _ := mcpCall(url, auth, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	var init struct {
		Result struct {
			Instructions string `json:"instructions"`
		} `json:"result"`
	}
	if json.Unmarshal(body, &init) != nil || init.Result.Instructions != tasksvc.Instructions {
		t.Fatalf("instructions: %s", body)
	}
	_, body, _ = mcpCall(url, auth, "tools/list", nil)
	for _, name := range append(plansvc.ToolNames(), tasksvc.ToolNames()...) {
		if !strings.Contains(string(body), `"name":"`+name+`"`) {
			t.Errorf("tools/list lacks %s", name)
		}
	}
	r, err := callTool(url, auth, "plan_add", map[string]any{"title": "Write the notes", "done_when": "`test -f notes.txt` passes"})
	if err != nil || r.IsError || !strings.Contains(r.text(), "1") {
		t.Fatalf("plan_add: %+v %v", r, err)
	}
	r, _ = callTool(url, auth, "plan_close", map[string]any{"id": "1", "account": "wrote it"})
	if !r.IsError || !strings.Contains(r.text(), "test -f notes.txt") {
		t.Fatalf("a failing check closed it: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(cwd, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, _ = callTool(url, auth, "plan_close", map[string]any{"id": "1", "account": "wrote notes.txt"}); r.IsError {
		t.Fatalf("the check ran elsewhere than the session's folder: %s", r.text())
	}
	id := "fake:" + sid
	if _, err := os.Stat(s.tasks.planFile(id)); err != nil {
		t.Fatalf("the plan is not in the gateway's home: %v", err)
	}
	md, _ := os.ReadFile(s.tasks.mdPath(id))
	if !strings.Contains(string(md), "[x] Write the notes") {
		t.Fatalf("plan.md: %s", md)
	}
	if _, err := os.Stat(filepath.Join(cwd, planMirror)); err == nil {
		t.Fatal("a session's own plan was written into its folder")
	}

	// Switched off at a scope: not offered to a new session.
	putJSON(t, hs, "/mcp/global", map[string]any{"servers": []any{map[string]any{"id": sysServerName, "on": false}}})
	if url, _ := sysServer(t, d, d.newSessionIn(cwd)); url != "" {
		t.Fatalf("offered while off: %s", url)
	}
	b, _ := json.Marshal(map[string]any{"servers": []any{map[string]any{"id": sysServerName, "command": "x"}}})
	req, _ := http.NewRequest("PUT", hs.URL+"/mcp/global", bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer tok")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("a definition of the built-in server: %d", res.StatusCode)
	}
}

// dun has the plan tools natively and its tasks through dund: it is
// offered no built-in server.
func TestSysServer_NotForDun(t *testing.T) {
	yes := true
	s, hs := mcpServer(t, func(c *AgentConfig) { c.Dun = &yes })
	s.tasks.knobs = func() (int, float64) { return 3, 2 }
	s.SetSelfURL(hs.URL)
	d := dial(t, hs)
	d.init()
	if url, _ := sysServer(t, d, d.newSessionIn(t.TempDir())); url != "" {
		t.Fatalf("offered to dun: %s", url)
	}
}

func TestSysOn(t *testing.T) {
	off, on := false, true
	if !sysOn(nil, nil, nil) {
		t.Error("on by default")
	}
	g := &ScopeConfig{Servers: []ServerEntry{{ID: sysServerName, On: &off}}}
	if sysOn(g, nil, nil) {
		t.Error("off globally")
	}
	if !sysOn(g, nil, &ScopeConfig{Servers: []ServerEntry{{ID: sysServerName, On: &on}}}) {
		t.Error("on again for the session")
	}
}

// A task on the gateway, the real host (taskHub as tasksvc's Engines,
// Feed, Writer, Waker and TaskHost): task_create from a session makes an
// owner of the caller's agent in the caller's folder, its plan in the
// gateway's store; the owner's session starts on a running slot with its
// kickoff in the tools' words; the turn bound sends it on while its plan
// is open, and stops it when two turns change nothing; with
// plans.running 1 a second task is queued, and starts when the first
// gives its slot back.
func TestTasks_CreateQueueAndTurnBound(t *testing.T) {
	s, hs := tasksServer(t, 1)
	h := s.tasks
	d := dial(t, hs)
	d.init()
	folder := t.TempDir()
	caller := "fake:" + d.newSessionIn(folder)
	ctx := context.Background()
	out, err := tasksvc.Call(ctx, h, caller, "task_create", json.RawMessage(`{"title":"Tidy the notes","budget":"$1"}`))
	if err != nil || !strings.Contains(out, `"Tidy the notes" (task-1)`) || !strings.Contains(out, "new fake session in "+folder) {
		t.Fatalf("%q %v", out, err)
	}
	var sid1 string
	testwait.Until(t, "task-1's session", 0, func() bool { sid1 = h.owner("task-1").SID; return sid1 != "" })
	testwait.Until(t, "task-1's kickoff", 0, func() bool { return logHas(s, sid1, "[task owner] Your task is step 1") })
	if logHas(s, sid1, "$DUN_PLAN") || !logHas(s, sid1, "plan_show") {
		t.Fatal("the kickoff is not in the tools' words")
	}
	if b, _ := os.ReadFile(filepath.Join(folder, planMirror)); !bytes.HasPrefix(b, []byte(mirrorMark)) || !bytes.Contains(b, []byte("Tidy the notes")) {
		t.Fatalf("plan.md in the owner's folder (no repository): %q", b)
	}
	if h.planOf("fake", sid1) != "task-1" {
		t.Fatalf("the owner's plan: %s", h.planOf("fake", sid1))
	}
	out, err = tasksvc.Call(ctx, h, caller, "task_create", json.RawMessage(`{"title":"Second one"}`))
	if err != nil || !strings.Contains(out, "It is queued") {
		t.Fatalf("not queued: %q %v", out, err)
	}
	l := h.listing()
	if len(l.Plans) != 2 {
		t.Fatalf("plans: %+v", l.Plans)
	}
	for _, p := range l.Plans {
		if p.Session == "task-2" && !p.Queued {
			t.Fatalf("task-2 is not queued: %+v", p)
		}
	}
	// The fake answers "hi" and changes nothing: two continuations, then
	// the run stops, the owner is idle and gives its slot to task-2.
	testwait.Until(t, "task-1's run stopping", 0, func() bool { return !h.owner("task-1").UntilOn })
	if !logHas(s, sid1, "Your plan is still open (0 of 1 steps closed)") {
		t.Fatal("no continuation")
	}
	testwait.Until(t, "task-2's kickoff", 0, func() bool {
		o := h.owner("task-2")
		return o.SID != "" && logHas(s, o.SID, "[task owner]")
	})
	o := h.owner("task-1")
	if o.running || !o.SpendUnknown {
		t.Fatalf("task-1 after yielding: running %v spend unknown %v", o.running, o.SpendUnknown)
	}
	// Close it: the check runs in its folder; then it is no open plan.
	if _, err := h.service("task-1").Call(ctx, "task-1", "task-1", "plan_close", json.RawMessage(`{"id":"1","account":"x"}`)); err == nil {
		t.Fatal("a task with no command closed without the person's approval")
	}
	if _, err := tasksvc.Call(ctx, h, caller, "task_create", json.RawMessage(`{"title":"x","agent":"nobody"}`)); err == nil {
		t.Fatal("an agent this host does not serve")
	}
	if _, err := tasksvc.Call(ctx, h, caller, "task_create", json.RawMessage(`{"title":"x","worktree":true}`)); err == nil {
		t.Fatal("a worktree")
	}
}

// An ask on an owner's step, through the desk: /plans lists it beside its
// plan with no discussion (the owner is not dun), /plans/fork refuses it,
// /plans/answer delivers the answer to the owner's session, the step is unblocked with the answer in its body.
func TestTasks_AskAnswerThroughDesk(t *testing.T) {
	s, hs := tasksServer(t, 1)
	h := s.tasks
	d := dial(t, hs)
	d.init()
	folder := t.TempDir()
	caller := "fake:" + d.newSessionIn(folder)
	ctx := context.Background()
	if _, err := tasksvc.Call(ctx, h, caller, "task_create", json.RawMessage(`{"title":"Pick a name","done_when":"`+"`true`"+` passes"}`)); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the run stopping", 0, func() bool { o := h.owner("task-1"); return o.SID != "" && !o.UntilOn && !o.turning })
	if _, err := h.service("task-1").Call(ctx, "task-1", "task-1", "plan_ask", json.RawMessage(`{"id":"1","question":"Which name?","options":["Alpha","Beta"],"recommend":"Alpha"}`)); err != nil {
		t.Fatal(err)
	}
	get := func() (rows struct {
		Plans []planRow `json:"plans"`
		Asks  []askRow  `json:"asks"`
	}) {
		req, _ := http.NewRequest("GET", hs.URL+"/plans", nil)
		req.Header.Set("Authorization", "Bearer tok")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		_ = json.NewDecoder(res.Body).Decode(&rows)
		return rows
	}
	rows := get()
	if len(rows.Asks) != 1 || rows.Asks[0].ID != "pag1" || rows.Asks[0].NoFork == "" || rows.Asks[0].Agent != "fake" || rows.Asks[0].SessionID != h.owner("task-1").SID {
		t.Fatalf("asks: %+v", rows.Asks)
	}
	if len(rows.Plans) != 1 || rows.Plans[0].Session != "task-1" || rows.Plans[0].Asks != 1 {
		t.Fatalf("plans: %+v", rows.Plans)
	}
	post := func(path string, v any) int {
		b, _ := json.Marshal(v)
		req, _ := http.NewRequest("POST", hs.URL+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer tok")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := post("/plans/fork", map[string]string{"id": "pag1"}); code != http.StatusConflict {
		t.Fatalf("fork: %d", code)
	}
	if code := post("/plans/answer", map[string]any{"id": "pag1", "choice": "Gamma"}); code != http.StatusBadRequest {
		t.Fatalf("an option that is not one: %d", code)
	}
	if code := post("/plans/answer", map[string]any{"id": "pag1", "choice": "Beta"}); code != http.StatusOK {
		t.Fatalf("answer: %d", code)
	}
	sid := h.owner("task-1").SID
	testwait.Until(t, "the answer in the owner's session", 0, func() bool { return logHas(s, sid, `[plan ask] step 1 (\"Which name?\"): you chose \"Beta\"`) })
	g := h.view("task-1").Graph
	if n := g.Get("1"); n == nil || n.Status == "blocked" || !strings.Contains(n.Details, "Beta") {
		t.Fatalf("the step: %+v", n)
	}
	if code := post("/plans/answer", map[string]any{"id": "pag1", "choice": "Beta"}); code != http.StatusNotFound && code != http.StatusServiceUnavailable {
		t.Fatalf("answered twice: %d", code)
	}
}

// The budget ask: its answer stops the plan, or lets it go on.
func TestTasks_BudgetAnswer(t *testing.T) {
	s, _ := tasksServer(t, 3)
	h := s.tasks
	h.mu.Lock()
	h.owners["task-9"] = &gwOwner{ID: "task-9", Agent: "fake", Folder: t.TempDir(), By: tasksvc.Person, Task: "1",
		Budget: tasksvc.Budget{Limit: 1, Add: 1, Paused: tasksvc.PausedBudget}}
	h.mu.Unlock()
	if _, err := h.service("task-9").Import(context.Background(), "task-9", "", "# Plan: x\n\n## 1 [ ] x\ndone when: `true`\n", false); err != nil {
		t.Fatal(err)
	}
	b := h.owner("task-9").Budget
	ask := h.asks.AskPerson("", b.Ask("task-9", "x", time.Now()))
	if _, err := h.answer(proto.PlanAnswer{ID: ask.ID, Choice: "Spend more"}); err == nil {
		t.Fatal("a choice that is not one")
	}
	got, err := h.answer(proto.PlanAnswer{ID: ask.ID, Choice: tasksvc.BudgetStop})
	if err != nil || !strings.Contains(got.Sent, "Stop the plan") || h.owner("task-9").Paused != tasksvc.PausedStopped {
		t.Fatalf("%+v %v %+v", got, err, h.owner("task-9"))
	}
	for _, p := range h.listing().Plans {
		if p.Session == "task-9" && p.Paused != tasksvc.PausedStopped {
			t.Fatalf("listing: %+v", p)
		}
	}
}

// The Waker: a prompt to the originator's session.
func TestTasks_WakeSession(t *testing.T) {
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	if err := s.tasks.WakeSession("", "fake:"+sid, "task-1", "[plan] done"); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the word", 0, func() bool { return logHas(s, sid, "[from task owner task-1] [plan] done") })
	if err := s.tasks.WakeSession("", "fake:nobody", "task-1", "x"); err == nil {
		t.Fatal("a session that is gone")
	}
}

// The check runner: in its folder, its exit code, killed at its deadline.
func TestRunCheck(t *testing.T) {
	dir := t.TempDir()
	if r := runCheck(context.Background(), dir, "pwd"); r.Failed || strings.TrimSpace(r.Output) != dir {
		t.Fatalf("%+v", r)
	}
	if r := runCheck(context.Background(), dir, "echo no; exit 3"); !r.Failed || r.Code != 3 || !strings.Contains(r.Output, "no") {
		t.Fatalf("%+v", r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if r := runCheck(ctx, dir, "sleep 30"); !r.Failed || r.Code != -1 {
		t.Fatalf("%+v", r)
	}
}

// plan.md goes into an owner's folder only outside a repository, and
// never over a plan.md the gateway did not write.
func TestMirrorable(t *testing.T) {
	plain := t.TempDir()
	if !mirrorable(plain) {
		t.Fatal("a plain folder")
	}
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(repo, "sub")
	_ = os.Mkdir(sub, 0o700)
	if mirrorable(sub) {
		t.Fatal("a folder in a repository")
	}
	theirs := t.TempDir()
	_ = os.WriteFile(filepath.Join(theirs, planMirror), []byte("# my plan\n"), 0o600)
	if mirrorable(theirs) {
		t.Fatal("over the person's own plan.md")
	}
	_ = os.WriteFile(filepath.Join(theirs, planMirror), []byte(mirrorMark+"\n\nold"), 0o600)
	if !mirrorable(theirs) {
		t.Fatal("over the gateway's own")
	}
}

// The real host types the task layer runs on in the gateway: taskHub as
// tasksvc's Engines, Feed, Writer, Waker and TaskHost.
func TestTaskHub_RealTypes(t *testing.T) {
	s, hs := tasksServer(t, 3)
	var hub *taskHub = s.tasks
	var (
		eng  tasksvc.Engines  = hub
		feed tasksvc.Feed     = hub
		wr   tasksvc.Writer   = hub
		wake tasksvc.Waker    = hub
		th   tasksvc.TaskHost = hub
	)
	d := dial(t, hs)
	d.init()
	folder := t.TempDir()
	caller := "fake:" + d.newSessionIn(folder)
	if _, err := th.CreateTask(context.Background(), caller, tasksvc.CreateOpts{TaskSpec: tasksvc.TaskSpec{Title: "One"}}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the owner in the feed, started", 0, func() bool {
		for _, o := range feed.OwnersNow() {
			if o.ID == "task-1" && o.Loaded {
				return true
			}
		}
		return false
	})
	testwait.Until(t, "its run over", 0, func() bool { return !hub.owner("task-1").UntilOn && !hub.owner("task-1").turning })
	if err := wr.WriteCommands("task-1", proto.NewCommand("", &proto.User{Content: "echo written"})); err != nil {
		t.Fatal(err)
	}
	sid := hub.owner("task-1").SID
	testwait.Until(t, "the written prompt", 0, func() bool { return logHas(s, sid, "echo written") })
	eng.StopOwner("task-1", tasksvc.YieldQueued)
	testwait.Until(t, "the slot given back", 0, func() bool { return !hub.owner("task-1").running })
	if err := eng.StartOwner("task-1"); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartOwner("task-99"); err == nil {
		t.Fatal("no such owner")
	}
	if err := wake.WakeSession("", caller, "task-1", "hello"); err != nil {
		t.Fatal(err)
	}
	if l, err := th.ListTasks(context.Background(), caller); err != nil || len(l.Plans) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err := th.AnswerTask(context.Background(), caller, proto.PlanAnswer{ID: "pag99", Choice: "x"}); err == nil {
		t.Fatal("no such ask")
	}
	testwait.Until(t, "its turns over", 0, func() bool { o := hub.owner("task-1"); return !o.turning && !o.UntilOn })
}

// /plans with both hosts: dund's plans and asks and the gateway's, each
// once; an answer goes to the host whose ask it is.
func TestPlansRoutes_BothHosts(t *testing.T) {
	s, hs := tasksServer(t, 3)
	l := proto.PlanListing{
		Plans: []proto.OpenPlan{{Session: "d-own", Name: "site · hero", Workspace: "/w", Goal: "launch", Closed: 0, Total: 1, Asks: 1,
			Steps: []proto.OpenPlanStep{{ID: "1", Title: "Hero", Status: "blocked", BlockedBy: "you", Ask: proto.AskAnswer}}}},
		Asks: []proto.StepAsk{{ID: "pa1", Session: "d-own", Step: "1", Kind: proto.AskAnswer, Question: "Which?",
			Options: []proto.StepAskOption{{Label: "A"}, {Label: "B"}}}},
	}
	var mu sync.Mutex
	var answers []proto.PlanAnswer
	sock := fakeDundPlans(t, l, &answers, &mu)
	s.msg.dund = func() string { return sock }
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	id := "fake:" + sid
	ctx := context.Background()
	if _, err := s.tasks.service(id).Import(ctx, id, "", "# Plan: notes\n\n## 1 [ ] Name it\ndone when: `true`\n", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.tasks.service(id).Call(ctx, id, id, "plan_ask", json.RawMessage(`{"id":"1","question":"Which name?","options":["X","Y"],"recommend":"Y"}`)); err != nil {
		t.Fatal(err)
	}
	c, out := call(t, hs, "GET", "/plans", nil)
	b, _ := json.Marshal(out)
	var got struct {
		Plans []planRow `json:"plans"`
		Asks  []askRow  `json:"asks"`
	}
	if c != 200 || json.Unmarshal(b, &got) != nil || len(got.Plans) != 2 || len(got.Asks) != 2 {
		t.Fatalf("/plans: %d %s", c, b)
	}
	for _, a := range got.Asks {
		switch a.ID {
		case "pag1":
			if a.Agent != "fake" || a.SessionID != sid || a.NoFork == "" {
				t.Fatalf("the gateway's ask: %+v", a)
			}
		case "pa1":
			if a.NoFork != "" {
				t.Fatalf("dund's ask: %+v", a)
			}
		default:
			t.Fatalf("an ask: %+v", a)
		}
	}
	if c, _ := call(t, hs, "POST", "/plans/answer", map[string]any{"id": "pag1", "choice": "Y"}); c != 200 {
		t.Fatalf("the gateway's answer: %d", c)
	}
	testwait.Until(t, "the answer in the session", 0, func() bool { return logHas(s, sid, `you chose \"Y\"`) })
	if c, _ := call(t, hs, "POST", "/plans/answer", map[string]any{"id": "pa1", "choice": "A"}); c != 200 {
		t.Fatalf("dund's answer: %d", c)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(answers) != 1 || answers[0].ID != "pa1" {
		t.Fatalf("dund got: %+v", answers)
	}
}
