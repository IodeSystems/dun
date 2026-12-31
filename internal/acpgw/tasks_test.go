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

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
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
	s.SessionRoot = t.TempDir()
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

// The built-in server: offered to an agent that is not dun, with the task
// instructions and the proposals' two tools and nothing else (no plan tool,
// no task tool), the session's own plan kept in the gateway's home and
// rendered; switched off by a scope entry, never defined by one; and not
// offered to dun.
func TestSysServer_OfferedWithPlanTools(t *testing.T) {
	t.Parallel()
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
	id := "fake:" + sid
	path := filepath.Join(plansvc.SessionDir(s.SessionRoot, "fake", sid), plansvc.PlanName)
	if json.Unmarshal(body, &init) != nil || !strings.Contains(init.Result.Instructions, path) || !strings.Contains(init.Result.Instructions, "contents block") {
		t.Fatalf("instructions: %s", body)
	}
	// The plan is a file, so the server carries no plan tool and no task
	// tool: its tools/list is the proposals' four (propose, proposal_status, revise, withdraw) and nothing beyond them.
	names := toolNames(t, url, auth)
	if len(names) != 4 || !contains(names, "propose") || !contains(names, "proposal_status") || !contains(names, "revise") || !contains(names, "withdraw") {
		t.Fatalf("the server's tools are not the proposals' four: %v", names)
	}
	// A call of a tool it does not carry is refused, and the refusal says
	// what the server is for.
	if text, isErr := callStruct(t, url, auth, "plan_show", nil); !isErr || !strings.Contains(text, "propose") || !strings.Contains(text, "proposal_status") {
		t.Fatalf("plan_show: %v %s", isErr, text)
	}
	// The plan is the file: a save applies, and its done-when check runs
	// in the session's folder.
	testwait.Until(t, "the plan file", 0, func() bool { _, err := os.Stat(path); return err == nil })
	plan := "# Plan: notes\n\n## 1 [x] Write the notes\naccount: wrote it\ndone when: `test -f notes.txt` passes\n"
	if err := os.WriteFile(path, []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the failing check's note", 0, func() bool {
		b, _ := os.ReadFile(path)
		return strings.Contains(string(b), "Note from step 1 (done-when check)") && strings.Contains(string(b), "errors: 1")
	})
	if err := os.WriteFile(filepath.Join(cwd, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	b0, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(b0), "## 1 [ ] Write the notes", "## 1 [x] Write the notes\naccount: wrote notes.txt", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "closed", 0, func() bool {
		d, _ := s.tasks.store.Load(context.Background(), id)
		return len(d.Graph.Nodes) == 1 && d.Graph.Nodes[0].Status == "done"
	})
	if _, err := os.Stat(s.tasks.planFile(id)); err != nil {
		t.Fatalf("the plan's record is not in the gateway's home: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "plan.md")); err == nil {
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
	t.Parallel()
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

// The ask route is the mcpx socket's, not the built-in dun server's:
// a non-dun session's built-in server carries no ask tool (its two
// tools are the proposals'), a call of one is refused, and the same
// session's dunctl ask is answered on the mcpx socket and recorded.
func TestSysServer_AskRouteIsNotATool(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	url, auth := sysServer(t, d, sid)
	if !strings.HasSuffix(url, "/sys/mcp") || !strings.HasPrefix(auth, "Bearer ") {
		t.Fatalf("not offered: %q %q", url, auth)
	}
	names := toolNames(t, url, auth)
	for _, n := range names {
		if strings.Contains(strings.ToLower(n), "ask") {
			t.Fatalf("the built-in dun server carries an ask tool: %v", names)
		}
	}
	if len(names) != 4 || !contains(names, "propose") || !contains(names, "proposal_status") || !contains(names, "revise") || !contains(names, "withdraw") {
		t.Fatalf("the built-in dun server's tools are not the proposals' two: %v", names)
	}
	if text, isErr := callStruct(t, url, auth, "ask", nil); !isErr || !strings.Contains(text, "propose") || !strings.Contains(text, "proposal_status") {
		t.Fatalf("ask on the built-in server: %v %s", isErr, text)
	}
	// The same session's ask goes over the mcpx socket instead.
	rep := mcpxAskCall(t, s, sid, mcpxAskBriefed())
	if rep.Error != nil {
		t.Fatalf("dunctl ask on the mcpx socket refused: %+v", rep.Error)
	}
	if !bytes.Contains(rep.Result, []byte("Waiting on you")) || !bytes.Contains(rep.Result, []byte(sid)) {
		t.Fatalf("the mcpx ask was not told where it went: %s", rep.Result)
	}
	asks := s.tasks.asks.All()
	if len(asks) != 1 || asks[0].StepAsk.Question != "Which cache store?" {
		t.Fatalf("asks recorded on the mcpx socket: %+v", asks)
	}
	if asks[0].StepAsk.Owner == nil || asks[0].StepAsk.Owner.Session != sid {
		t.Fatalf("ask not owned by the same session: %+v", asks[0].StepAsk.Owner)
	}
}

func TestSysOn(t *testing.T) {
	t.Parallel()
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

// A task on the gateway, the real host (taskHub as plansvc's Engines,
// Feed, Writer and Waker): a delegated step from a session makes an
// owner of the caller's agent in the caller's folder, its plan in the
// gateway's store; the owner's session starts on a running slot with its
// kickoff in the tools' words; the turn bound sends it on while its plan
// is open, and stops it when two turns change nothing; with
// plans.running 1 a second task is queued, and starts when the first
// gives its slot back.
func TestTasks_CreateQueueAndTurnBound(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 1)
	h := s.tasks
	d := dial(t, hs)
	d.init()
	folder := t.TempDir()
	caller := "fake:" + d.newSessionIn(folder)
	ctx := context.Background()
	out, err := createJSON(ctx, h, caller, `{"title":"Tidy the notes","budget":"$1"}`)
	if err != nil || !strings.Contains(out, `"Tidy the notes" (owner-1)`) || !strings.Contains(out, "new fake session in "+folder) {
		t.Fatalf("%q %v", out, err)
	}
	var sid1 string
	testwait.Until(t, "owner-1's session", 0, func() bool { sid1 = h.owner("owner-1").SID; return sid1 != "" })
	testwait.Until(t, "owner-1's kickoff", 0, func() bool { return logHas(s, sid1, "[dun] your plan step 1: delegated to you by its originator") })
	owned := filepath.Join(plansvc.SessionDir(s.SessionRoot, "fake", "owner-1"), plansvc.PlanName)
	if logHas(s, sid1, "$DUN_PLAN") || !logHas(s, sid1, owned) {
		t.Fatal("the kickoff does not name the plan file")
	}
	if b, _ := os.ReadFile(owned); !bytes.Contains(b, []byte("Tidy the notes")) || !bytes.HasPrefix(b, []byte("<!-- dun: contents")) {
		t.Fatalf("the owner's plan file: %q", b)
	}
	if _, err := os.Stat(filepath.Join(folder, "plan.md")); err == nil {
		t.Fatal("plan.md was written into the owner's folder")
	}
	if h.planOf("fake", sid1) != "owner-1" {
		t.Fatalf("the owner's plan: %s", h.planOf("fake", sid1))
	}
	out, err = createJSON(ctx, h, caller, `{"title":"Second one"}`)
	if err != nil || !strings.Contains(out, "It is queued") {
		t.Fatalf("not queued: %q %v", out, err)
	}
	l := h.listing()
	if len(l.Plans) != 2 {
		t.Fatalf("plans: %+v", l.Plans)
	}
	for _, p := range l.Plans {
		if p.Session == "owner-2" && !p.Queued {
			t.Fatalf("owner-2 is not queued: %+v", p)
		}
	}
	// The fake answers "hi" and changes nothing: two continuations, then
	// the run stops, the owner is idle and gives its slot to owner-2.
	testwait.Until(t, "owner-1's run stopping", 0, func() bool { return !h.owner("owner-1").UntilOn })
	if !logHas(s, sid1, "Your plan is still open (0 of 1 steps closed)") {
		t.Fatal("no continuation")
	}
	testwait.Until(t, "owner-2's kickoff", 0, func() bool {
		o := h.owner("owner-2")
		return o.SID != "" && logHas(s, o.SID, "[dun] your plan step 1: delegated to you")
	})
	o := h.owner("owner-1")
	if o.running || !o.SpendUnknown {
		t.Fatalf("owner-1 after yielding: running %v spend unknown %v", o.running, o.SpendUnknown)
	}
	// Close it: the check runs in its folder; then it is no open plan.
	if _, err := h.service("owner-1").Verbs("owner-1", "owner-1", "close").SetStatus(ctx, plansvc.StatusArgs{ID: "1", To: "done", Why: "x"}); err == nil {
		t.Fatal("a task with no command closed without the person's approval")
	}
	if _, err := createJSON(ctx, h, caller, `{"title":"x","agent":"nobody"}`); err == nil {
		t.Fatal("an agent this host does not serve")
	}
	if _, err := createJSON(ctx, h, caller, `{"title":"x","worktree":true}`); err == nil {
		t.Fatal("a worktree")
	}
}

// An ask on an owner's step, through the desk: /plans lists it beside its
// plan, a choose of the owner's session (discussing it is that session's
// chat), /plans/answer delivers the answer to the owner's session, the step is unblocked with the answer in its body.
func TestTasks_AskAnswerThroughDesk(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 1)
	h := s.tasks
	d := dial(t, hs)
	d.init()
	folder := t.TempDir()
	caller := "fake:" + d.newSessionIn(folder)
	ctx := context.Background()
	if _, err := createJSON(ctx, h, caller, `{"title":"Pick a name","done_when":"`+"`true`"+` passes"}`); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the run stopping", 0, func() bool { o := h.owner("owner-1"); return o.SID != "" && !o.UntilOn && !o.turning })
	// The ask as the owner writes it: fields on its step in the plan file.
	owned := h.ensureFile("owner-1")
	b, _ := os.ReadFile(owned)
	asked := strings.Replace(string(b), "## 1 [ ] Pick a name\n", "## 1 [!] Pick a name\nreason: Which name?\nblocked by: you\nask: Which name?\noptions: Alpha, Beta\nrecommend: Alpha\n", 1)
	if asked == string(b) {
		t.Fatalf("the task's step: %s", b)
	}
	if err := os.WriteFile(owned, []byte(asked), 0o600); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the ask kept", 0, func() bool { return len(h.listing().Asks) == 1 })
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
	if len(rows.Asks) != 1 || rows.Asks[0].ID != "pag1" || rows.Asks[0].Kind != proto.AskChoose || rows.Asks[0].Agent != "fake" || rows.Asks[0].SessionID != h.owner("owner-1").SID {
		t.Fatalf("asks: %+v", rows.Asks)
	}
	if len(rows.Plans) != 1 || rows.Plans[0].Session != "owner-1" || rows.Plans[0].Asks != 1 {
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
	if code := post("/plans/answer", map[string]any{"id": "pag1", "choice": "Gamma"}); code != http.StatusBadRequest {
		t.Fatalf("an option that is not one: %d", code)
	}
	if code := post("/plans/answer", map[string]any{"id": "pag1", "choice": "Beta"}); code != http.StatusOK {
		t.Fatalf("answer: %d", code)
	}
	sid := h.owner("owner-1").SID
	testwait.Until(t, "the answer in the owner's session", 0, func() bool {
		return logHas(s, sid, `[dun] step 1 (\"Which name?\") answered by you\nyou chose \"Beta\"`)
	})
	g := h.view("owner-1").Graph
	if n := g.Get("1"); n == nil || n.Status == "blocked" || !strings.Contains(n.Details, "Beta") {
		t.Fatalf("the step: %+v", n)
	}
	if code := post("/plans/answer", map[string]any{"id": "pag1", "choice": "Beta"}); code != http.StatusNotFound && code != http.StatusServiceUnavailable {
		t.Fatalf("answered twice: %d", code)
	}
}

// The budget ask: its answer stops the plan, or lets it go on.
func TestTasks_BudgetAnswer(t *testing.T) {
	t.Parallel()
	s, _ := tasksServer(t, 3)
	h := s.tasks
	h.mu.Lock()
	h.owners["owner-9"] = &gwOwner{ID: "owner-9", Agent: "fake", Folder: t.TempDir(), By: plansvc.Person, Root: "1",
		Budget: plansvc.Budget{Limit: 1, Add: 1, Paused: plansvc.PausedBudget}}
	h.mu.Unlock()
	if _, err := h.service("owner-9").Import(context.Background(), "owner-9", "", "# Plan: x\n\n## 1 [ ] x\ndone when: `true`\n", false); err != nil {
		t.Fatal(err)
	}
	b := h.owner("owner-9").Budget
	ask := h.asks.AskPerson("", b.Ask("owner-9", "x", time.Now()))
	if _, err := h.answer(proto.PlanAnswer{ID: ask.ID, Choice: "Spend more"}); err == nil {
		t.Fatal("a choice that is not one")
	}
	got, err := h.answer(proto.PlanAnswer{ID: ask.ID, Choice: plansvc.BudgetStop})
	if err != nil || !strings.Contains(got.Sent, "Stop the plan") || h.owner("owner-9").Paused != plansvc.PausedStopped {
		t.Fatalf("%+v %v %+v", got, err, h.owner("owner-9"))
	}
	for _, p := range h.listing().Plans {
		if p.Session == "owner-9" && p.Paused != plansvc.PausedStopped {
			t.Fatalf("listing: %+v", p)
		}
	}
}

// The Waker and the plans' notices (Tell): one that needs action is a
// prompt to an idle session at once; one that does not waits for the
// session's next prompt and rides it; what comes in a busy turn is one
// message at its end.
func TestTasks_Tell(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	id := "fake:" + sid
	if err := s.tasks.Tell("", id, "owner-1", plansvc.ReportNotice("owner-1", "[plan] done")); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the word", 0, func() bool { return logHas(s, sid, `[dun] owner-1: report by its owner\ndone`) })
	// Quiet: not sent until the next prompt, which it rides.
	if err := s.tasks.Tell("", id, "", plansvc.Notice{Plan: "p", Step: "1", Event: "changed", By: "you"}); err != nil {
		t.Fatal(err)
	}
	if logHas(s, sid, "[dun] p step 1: changed by you") {
		t.Fatal("a notice that needs no action started a turn")
	}
	pid := d.request("session/prompt", prompt(sid, "hello"))
	d.until("the answer", isResponse(pid))
	if !logHas(s, sid, "[dun] p step 1: changed by you") {
		t.Fatal("the quiet notice did not ride the prompt")
	}
	// Busy: two that need action, one message at the turn's end.
	pid = d.request("session/prompt", prompt(sid, "slow 1"))
	testwait.Until(t, "the turn", 0, func() bool { return s.tasks.turning(id) })
	for _, step := range []string{"3", "4"} {
		if err := s.tasks.Tell("", id, "", plansvc.Notice{Plan: "p", Step: step, Event: "need met", By: "q", Wake: true}); err != nil {
			t.Fatal(err)
		}
	}
	d.until("the slow turn's end", isResponse(pid))
	testwait.Until(t, "one message", 0, func() bool {
		return logHas(s, sid, `[dun] p step 3: need met by q\n\n[dun] p step 4: need met by q`)
	})
	if err := s.tasks.Tell("", "nobody", "owner-1", plansvc.Notice{Event: "x"}); err == nil {
		t.Fatal("a session that is gone")
	}
}

// The check runner: in its folder, its exit code, killed at its deadline.
func TestRunCheck(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if r := runCheck(context.Background(), dir, "pwd"); r.Failed || strings.TrimSpace(r.Output) != dir {
		t.Fatalf("%+v", r)
	}
	if r := runCheck(context.Background(), dir, "echo no; exit 3"); !r.Failed || r.Code != 3 || !strings.Contains(r.Output, "no") {
		t.Fatalf("%+v", r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond) // testlint:timer the deadline runCheck must honour (kill sleep 30) is what is tested
	defer cancel()
	if r := runCheck(ctx, dir, "sleep 30"); !r.Failed || r.Code != -1 {
		t.Fatalf("%+v", r)
	}
}

// The real host types the task layer runs on in the gateway: taskHub as
// plansvc's Engines, Feed, Writer and Waker.
func TestTaskHub_RealTypes(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	var hub *taskHub = s.tasks
	var (
		eng  plansvc.Engines = hub
		feed plansvc.Feed    = hub
		wr   plansvc.Writer  = hub
		wake plansvc.Waker   = hub
	)
	d := dial(t, hs)
	d.init()
	folder := t.TempDir()
	caller := "fake:" + d.newSessionIn(folder)
	if _, _, err := hub.delegateSpawn(context.Background(), caller, plansvc.DelegateOpts{Title: "One"}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the owner in the feed, started", 0, func() bool {
		for _, o := range feed.OwnersNow() {
			if o.ID == "owner-1" && o.Loaded {
				return true
			}
		}
		return false
	})
	testwait.Until(t, "its run over", 0, func() bool { return !hub.owner("owner-1").UntilOn && !hub.owner("owner-1").turning })
	if err := wr.WriteCommands("owner-1", proto.NewCommand("", &proto.User{Content: "echo written"})); err != nil {
		t.Fatal(err)
	}
	sid := hub.owner("owner-1").SID
	testwait.Until(t, "the written prompt", 0, func() bool { return logHas(s, sid, "echo written") })
	eng.StopOwner("owner-1", plansvc.YieldQueued)
	testwait.Until(t, "the slot given back", 0, func() bool { return !hub.owner("owner-1").running })
	if err := eng.StartOwner("owner-1"); err != nil {
		t.Fatal(err)
	}
	if err := eng.StartOwner("owner-99"); err == nil {
		t.Fatal("no such owner")
	}
	if err := wake.Tell("", caller, "owner-1", plansvc.ReportNotice("owner-1", "hello")); err != nil {
		t.Fatal(err)
	}
	if l := hub.listing(); len(l.Plans) != 1 {
		t.Fatalf("%+v", l)
	}
	if _, err := hub.answer(proto.PlanAnswer{ID: "pag99", Choice: "x"}); err == nil {
		t.Fatal("no such ask")
	}
	testwait.Until(t, "its turns over", 0, func() bool { o := hub.owner("owner-1"); return !o.turning && !o.UntilOn })
}

// /plans with both hosts: dund's plans and asks and the gateway's, each
// once; an answer goes to the host whose ask it is.
func TestPlansRoutes_BothHosts(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	l := proto.PlanListing{
		Plans: []proto.OpenPlan{{Session: "d-own", Name: "site · hero", Workspace: "/w", Goal: "launch", Closed: 0, Total: 1, Asks: 1,
			Steps: []proto.OpenPlanStep{{ID: "1", Title: "Hero", Status: "blocked", BlockedBy: "you", Ask: proto.AskChoose}}}},
		Asks: []proto.StepAsk{{ID: "pa1", Session: "d-own", Step: "1", Kind: proto.AskChoose, Question: "Which?",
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
	if _, err := s.tasks.service(id).Ask(ctx, id, id, plansvc.AskOpts{Step: "1", Question: "Which name?", Options: []string{"X", "Y"}, Recommend: "Y"}); err != nil {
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
			if a.Agent != "fake" || a.SessionID != sid {
				t.Fatalf("the gateway's ask: %+v", a)
			}
		case "pa1":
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

func createJSON(ctx context.Context, h *taskHub, caller, args string) (string, error) {
	var o struct {
		Title, DoneWhen, Agent, Budget string
		Worktree                       bool
	}
	var raw map[string]any
	_ = json.Unmarshal([]byte(args), &raw)
	o.Title, _ = raw["title"].(string)
	o.DoneWhen, _ = raw["done_when"].(string)
	o.Agent, _ = raw["agent"].(string)
	o.Budget, _ = raw["budget"].(string)
	o.Worktree, _ = raw["worktree"].(bool)
	_, out, err := h.delegateSpawn(ctx, caller, plansvc.DelegateOpts{Title: o.Title, DoneWhen: o.DoneWhen, Agent: o.Agent, Budget: o.Budget, Worktree: o.Worktree})
	return out, err
}

// /plans lists each plan's tracked steps: a step with track:, and a
// delegated one under its title with its owner as its worker (opened as
// the desk opens it); the owner's own tracked steps nest under it.
func TestPlans_TrackedRows(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	h := s.tasks
	d := dial(t, hs)
	d.init()
	caller := "fake:" + d.newSessionIn(t.TempDir())
	ctx := context.Background()
	if _, err := createJSON(ctx, h, caller, `{"title":"Write the hero copy","done_when":"`+"`true`"+` passes"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service(caller).Import(ctx, caller, "", "# Plan: site\n\n## 1 [!] Fix the login redirect\ntrack: Login\nblocked by: you\nreason: which page?\ndone when: `true`\n\n"+
		"## 2 [ ] Write the hero copy\ndelegate: owner-1\ndone when: `true`\n", false); err != nil {
		t.Fatal(err)
	}
	if err := h.service("owner-1").Plan("owner-1", "").Edit(ctx, func(g *taskgraph.Graph) error {
		planfile.SetMeta(g.Get("1"), planfile.MetaTrack, "Hero")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", hs.URL+"/plans", nil)
	req.Header.Set("Authorization", "Bearer tok")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var rows struct {
		Plans []planRow `json:"plans"`
	}
	if err := json.NewDecoder(res.Body).Decode(&rows); err != nil {
		t.Fatal(err)
	}
	by := map[string]planRow{}
	for _, p := range rows.Plans {
		by[p.Session] = p
	}
	mine := by[caller].Tracked
	if len(mine) != 2 || mine[0] != (trackedRow{Step: "1", Title: "Login", Status: "blocked", Move: "you", Worker: caller, WorkerSession: mine[0].WorkerSession}) ||
		mine[0].WorkerSession == nil || mine[0].WorkerSession.Agent != "fake" {
		t.Fatalf("caller's: %+v", mine)
	}
	if w := mine[1]; w.Step != "2" || w.Title != "Write the hero copy" || w.Move != "agent" || w.Worker != "owner-1" || w.WorkerSession == nil || w.WorkerSession.Agent != "fake" {
		t.Fatalf("the delegated step: %+v", w)
	}
	if o := by["owner-1"].Tracked; len(o) != 1 || o[0].Title != "Hero" || o[0].Parent != caller+"#2" || o[0].Worker != "owner-1" {
		t.Fatalf("the owner's: %+v", o)
	}
	// The gateway's side of the listing, the real type: its plans with
	// their sessions, the owner's run, no asks, no loop.
	var src plansvc.ListingSource = &gwListing{h}
	var owned *plansvc.ListedPlan
	for _, p := range src.ListedPlans() {
		if p.Session == "owner-1" {
			owned = &p
		}
	}
	if owned == nil || !owned.Owner || owned.Name != "Write the hero copy" || owned.SpawnedBy != plansvc.Person ||
		len(src.ListedAsks()) != 0 || src.ScheduledIdle(caller) {
		t.Fatalf("source: %+v", owned)
	}
}

// A task owner whose session holds a question open (a live ask) is not
// idle: the yield rule stopped its process to give the slot back, the
// question was withdrawn with it, and nothing asked it again (Carl
// 2026-12-17: an ask_user shown running, nothing in Waiting on you).
func TestTaskHub_OwnerWithLiveAskIsNotIdle(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	hub := s.tasks
	d := dial(t, hs)
	d.init()
	caller := "fake:" + d.newSessionIn(t.TempDir())
	if _, _, err := hub.delegateSpawn(context.Background(), caller, plansvc.DelegateOpts{Title: "One"}); err != nil {
		t.Fatal(err)
	}
	idle := func() (bool, bool) {
		for _, o := range hub.OwnersNow() {
			if o.ID == "owner-1" {
				return o.Loaded, o.Idle
			}
		}
		return false, false
	}
	testwait.Until(t, "the owner started and idle", 0, func() bool {
		loaded, idle := idle()
		return loaded && idle && !hub.owner("owner-1").turning && !hub.owner("owner-1").UntilOn
	})
	o := hub.owner("owner-1")
	a := s.agent(o.Agent)
	a.mu.Lock()
	m := msg{f: fields{"jsonrpc": rawString("2.0"), "id": json.RawMessage(`"q1"`), "method": rawString(methodElicit), "params": json.RawMessage(`{"sessionId":"` + o.SID + `","message":"which?"}`)}}
	a.in[idKey(m.get("id"))] = &inReq{sid: o.SID, m: m, at: time.Now()}
	a.mu.Unlock()
	if _, idle := idle(); idle {
		t.Fatal("an owner with a question open is idle: its process would be stopped under it")
	}
}

// A Close while the task store opens (its first use, e.g. the push scan's)
// reads the queue the open sets under the hub's lock: under -race the
// read and the write were a race (2026-12-31).
func TestTaskHub_CloseWhileTheStoreOpens(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t)
	s.Home = t.TempDir()
	opened := make(chan struct{})
	go func() {
		defer close(opened)
		s.tasks.enabled()
	}()
	s.Close()
	<-opened
}
