package acpgw

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

func mcpxAskCall(t *testing.T, s *Server, sid string, params map[string]any) ctl.Reply {
	t.Helper()
	a := s.agents["fake"]
	a.mu.Lock()
	tok := a.sessions[sid].proc.token
	a.mu.Unlock()
	if tok == "" {
		t.Fatalf("no token for session %s", sid)
	}
	raw, _ := json.Marshal(params)
	rep, err := ctl.Call(context.Background(), s.mcpx.listen(), ctl.Request{ID: 1, Method: "ask", Token: tok, Params: raw})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func mcpxAskBriefed() map[string]any {
	return map[string]any{
		"question":    "Which cache store?",
		"options":     []string{"SQLite", "Postgres"},
		"pros":        []string{"one file, no server", "scales"},
		"cons":        []string{"one writer", "a server to run"},
		"risks":       []string{"none", "a new dependency in CI"},
		"recommended": []string{"SQLite"},
		"tldr":        "The cache needs a store; SQLite keeps it one file.",
		"why":         "one writer is all the cache has",
		"files":       []string{"internal/cache/store.go"},
	}
}

func TestMCPXAsk_RecordsTheAskAndTellsWhereItWent(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	rep := mcpxAskCall(t, s, sid, mcpxAskBriefed())
	if rep.Error != nil {
		t.Fatalf("ask refused: %+v", rep.Error)
	}
	var txt ctl.Text
	if err := json.Unmarshal(rep.Result, &txt); err != nil {
		t.Fatalf("result: %s: %v", rep.Result, err)
	}
	if !strings.Contains(txt.Text, "Waiting on you") || !strings.Contains(txt.Text, sid) {
		t.Fatalf("the agent was not told where it went: %q", txt.Text)
	}
	asks := s.tasks.asks.All()
	if len(asks) != 1 {
		t.Fatalf("%d asks recorded", len(asks))
	}
	r := asks[0]
	if r.StepAsk.Question != "Which cache store?" || r.StepAsk.Kind != proto.AskChoose || r.StepAsk.Session != s.tasks.planOf("fake", sid) {
		t.Fatalf("ask: %+v", r.StepAsk)
	}
	if r.StepAsk.Owner == nil || r.StepAsk.Owner.Session != sid {
		t.Fatalf("ask not owned by the agent's session: %+v", r.StepAsk.Owner)
	}
	if r.StepAsk.Brief == nil || r.StepAsk.Brief.TLDR == "" {
		t.Fatalf("briefing not kept: %+v", r.StepAsk.Brief)
	}
	if !strings.Contains(txt.Text, r.ID) {
		t.Fatalf("the reply names no ask id %s: %q", r.ID, txt.Text)
	}
	// It survives a prune: a step-less ask while its session is held.
	s.tasks.prune()
	if got := s.tasks.asks.All(); len(got) != 1 || got[0].ID != r.ID {
		t.Fatalf("prune dropped the ask: %+v", got)
	}
}

func TestMCPXAsk_NoBriefingIsRefused(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	rep := mcpxAskCall(t, s, sid, map[string]any{
		"question":    "Which cache store?",
		"options":     []string{"SQLite", "Postgres"},
		"recommended": []string{"SQLite"},
	})
	if rep.Error == nil {
		t.Fatalf("an ask with no briefing was recorded: %s", rep.Result)
	}
	if !strings.Contains(rep.Error.Message, "briefing") || !strings.Contains(rep.Error.Message, "dunctl ask") {
		t.Fatalf("refusal does not name a briefing: %q", rep.Error.Message)
	}
	if got := s.tasks.asks.All(); len(got) != 0 {
		t.Fatalf("%d asks recorded on refusal", len(got))
	}
}

func TestMCPXAsk_AskStepOwnerSurvivesPrune(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	sid := d.newSessionIn(cwd)
	id := "fake:" + sid
	path := filepath.Join(plansvc.SessionDir(s.SessionRoot, "fake", sid), plansvc.PlanName)
	s.tasks.ensureFile(id)
	testwait.Until(t, "the plan file", 0, func() bool { _, err := os.Stat(path); return err == nil })
	// An ask step's owner's plan as DelegatedPlan makes it: root `## 1 [ ]`,
	// done when the person decided — not blocked yet.
	plan := "# Plan: Cache store\n\n## 1 [ ] Cache store\ndone when: " + planfile.AskStepDoneWhen + "\n"
	if err := os.WriteFile(path, []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the plan in the store", 0, func() bool {
		dd, err := s.tasks.store.Load(context.Background(), id)
		return err == nil && len(dd.Graph.Nodes) == 1 && dd.Graph.Get("1").Status == taskgraph.Todo
	})
	rep := mcpxAskCall(t, s, sid, mcpxAskBriefed())
	if rep.Error != nil {
		t.Fatalf("an ask-step owner's ask was refused: %+v", rep.Error)
	}
	asks := s.tasks.asks.All()
	if len(asks) != 1 {
		t.Fatalf("%d asks recorded", len(asks))
	}
	if asks[0].StepAsk.Step != "1" || asks[0].StepAsk.Session != id {
		t.Fatalf("ask not on its ask root: %+v", asks[0].StepAsk)
	}
	s.tasks.prune()
	if got := s.tasks.asks.All(); len(got) != 1 || got[0].ID != asks[0].ID {
		t.Fatalf("prune dropped the ask-step owner's ask: %+v", got)
	}
}

func TestMCPXAsk_PlannedSessionIsToldToRaiseAStep(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	cwd := t.TempDir()
	sid := d.newSessionIn(cwd)
	id := "fake:" + sid
	path := filepath.Join(plansvc.SessionDir(s.SessionRoot, "fake", sid), plansvc.PlanName)
	s.tasks.ensureFile(id)
	testwait.Until(t, "the plan file", 0, func() bool { _, err := os.Stat(path); return err == nil })
	plan := "# Plan: notes\n\n## 1 [ ] Write the notes\naccount: not yet\ndone when: `true`\n"
	if err := os.WriteFile(path, []byte(plan), 0o600); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the plan in the store", 0, func() bool {
		dd, err := s.tasks.store.Load(context.Background(), id)
		return err == nil && len(dd.Graph.Nodes) == 1
	})
	rep := mcpxAskCall(t, s, sid, mcpxAskBriefed())
	if rep.Error == nil {
		t.Fatalf("a planned session's direct ask was recorded: %s", rep.Result)
	}
	if !strings.Contains(rep.Error.Message, "plan step") || !strings.Contains(rep.Error.Message, "delegate: spawn") {
		t.Fatalf("refusal does not tell the agent to raise a plan step: %q", rep.Error.Message)
	}
	if got := s.tasks.asks.All(); len(got) != 0 {
		t.Fatalf("%d asks recorded on refusal", len(got))
	}
}

// A step-less ask from a non-dun agent, answered from the desk: the
// answer is recorded on the ask (it leaves Waiting on you) and the
// asking session is woken with it, with no plan step to unblock.
// This is the composition: mcpx ask, desk /plans/answer, and the
// session's log — not any of those parts alone.
func TestMCPXAsk_AnswerWakesTheAgentThatAsked(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	rep := mcpxAskCall(t, s, sid, mcpxAskBriefed())
	if rep.Error != nil {
		t.Fatalf("ask refused: %+v", rep.Error)
	}
	asks := s.tasks.asks.All()
	if len(asks) != 1 {
		t.Fatalf("%d asks recorded", len(asks))
	}
	r := asks[0]
	if r.StepAsk.Step != "" || r.StepAsk.Session != s.tasks.planOf("fake", sid) {
		t.Fatalf("not a step-less ask of this session: %+v", r.StepAsk)
	}
	code, out := call(t, hs, "POST", "/plans/answer", map[string]any{"id": r.ID, "choice": "SQLite"})
	if code != http.StatusOK {
		t.Fatalf("answer: %d %v", code, out)
	}
	if sent, _ := out["sent"].(string); !strings.Contains(sent, `you chose "SQLite"`) || strings.HasPrefix(sent, "step :") {
		t.Fatalf("sent: %q", sent)
	}
	if got := s.tasks.asks.All(); len(got) != 0 {
		t.Fatalf("the ask is still waiting: %+v", got)
	}
	// logHas searches the log's JSON bytes, so the predicates avoid
	// quotes (escaped there).
	testwait.Until(t, "the answer in the asking session", 0, func() bool {
		return logHas(s, sid, `[dun] your ask`) &&
			logHas(s, sid, `answered by you`) &&
			logHas(s, sid, `you chose`) &&
			logHas(s, sid, `SQLite`) &&
			logHas(s, sid, "Your ask is answered: carry on with it.")
	})
	if code, _ := call(t, hs, "POST", "/plans/answer", map[string]any{"id": r.ID, "choice": "SQLite"}); code != http.StatusNotFound && code != http.StatusServiceUnavailable {
		t.Fatalf("answered twice: %d", code)
	}
}
