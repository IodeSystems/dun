package plansvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// shRunner runs a check with sh, as a host's sandbox would.
var shRunner = RunnerFunc(func(ctx context.Context, cmd string) ExecResult {
	out, err := exec.CommandContext(ctx, "sh", "-c", cmd).CombinedOutput()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		return ExecResult{Output: string(out), Code: -1, Err: err.Error(), Failed: true}
	}
	return ExecResult{Output: string(out), Code: code, Failed: code != 0}
})

type events struct {
	mu sync.Mutex
	ev []Event
}

func (e *events) PlanEvent(ev Event) { e.mu.Lock(); e.ev = append(e.ev, ev); e.mu.Unlock() }

func (e *events) all() []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Event(nil), e.ev...)
}

// call runs a verb by its old tool name: the verbs as a host's dunctl
// reaches them.
func call(t *testing.T, s *Service, plan, name string, args map[string]any) (string, error) {
	t.Helper()
	str := func(k string) string { v, _ := args[k].(string); return v }
	list := func(k string) []string { v, _ := args[k].([]string); return v }
	ctx := context.Background()
	v := s.Verbs(plan, plan, strings.TrimPrefix(name, "plan_"))
	status := func(to taskgraph.Status, why string) (string, error) {
		return v.SetStatus(ctx, StatusArgs{ID: str("id"), To: to, Why: str(why), BlockedBy: str("blocked_by"), ReadyWhen: str("ready_when")})
	}
	switch name {
	case "plan_show":
		return v.Show(str("id"))
	case "plan_add":
		// A step added as an edit adds it (the plan file's new section).
		var added *taskgraph.Node
		err := v.Plan.Edit(ctx, func(g *taskgraph.Graph) error {
			n, err := planfile.Add(g, str("title"), "", list("needs"), str("done_when"), "", "")
			added = n
			return err
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Added step %s [ ] %s.", added.ID, added.Title), nil
	case "plan_start":
		return status(taskgraph.Doing, "")
	case "plan_close":
		return status(taskgraph.Done, "account")
	case "plan_block":
		return status(taskgraph.Blocked, "reason")
	case "plan_drop":
		return status(taskgraph.Dropped, "reason")
	case "plan_needs":
		err := v.Plan.Edit(ctx, func(g *taskgraph.Graph) error { return planfile.SetNeeds(g, str("id"), list("needs")) })
		return "", err
	case "plan_reopen":
		return v.Reopen(ctx, str("id"), str("reason"))
	case "plan_ask":
		return s.Ask(ctx, plan, plan, AskOpts{Step: str("id"), Question: str("question"), Options: list("options"), Recommend: str("recommend")})
	case "plan_import":
		r, _ := args["replace"].(bool)
		return s.Import(ctx, plan, plan, str("text"), r)
	}
	t.Fatalf("no verb %s", name)
	return "", nil
}

func mustCall(t *testing.T, s *Service, plan, name string, args map[string]any) string {
	t.Helper()
	out, err := call(t, s, plan, name, args)
	if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	return out
}

// The verbs through the MCP surface, on a file store: add, start, close
// with a passing check, a failing check refused, the ratchet's account.
func TestService_CloseRatchet(t *testing.T) {
	dir := t.TempDir()
	s := &Service{Store: DirStore(dir), Runner: shRunner}
	if out := mustCall(t, s, "p", "plan_add", map[string]any{"title": "pass", "done_when": "`true` exits 0"}); !strings.Contains(out, "Added step 1 [ ] pass.") {
		t.Errorf("add: %q", out)
	}
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "fail", "done_when": "`echo nope; exit 1` exits 0", "needs": []string{"1"}})
	if _, err := call(t, s, "p", "plan_close", map[string]any{"id": "1"}); err == nil {
		t.Error("closed with no account")
	}
	if out := mustCall(t, s, "p", "plan_close", map[string]any{"id": "1", "account": "true passed"}); !strings.Contains(out, "Step 1 is [x] done.") ||
		!strings.Contains(out, "Ready: 2.") {
		t.Errorf("close: %q", out)
	}
	_, err := call(t, s, "p", "plan_close", map[string]any{"id": "2", "account": "it does"})
	if err == nil || !strings.Contains(err.Error(), "step 2 stays open") || !strings.Contains(err.Error(), "nope") ||
		!strings.Contains(err.Error(), "block step 2 ([!] with reason:)") {
		t.Errorf("a failing check: %v", err)
	}
	d, ok := ReadFile(filepath.Join(dir, "p.plan.json"))
	if !ok || d.Graph.Get("1").Status != taskgraph.Done || d.Graph.Get("2").Status == taskgraph.Done {
		t.Errorf("stored: %+v", d.Graph)
	}
}

// With no runner a step whose done when names a command is not closed:
// nothing could check it.
func TestService_NoRunnerNoClose(t *testing.T) {
	s := &Service{Store: &MapStore{}}
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "a", "done_when": "`true` exits 0"})
	if _, err := call(t, s, "p", "plan_close", map[string]any{"id": "1", "account": "x"}); err == nil || !strings.Contains(err.Error(), "runs no done-when checks") {
		t.Errorf("closed unchecked: %v", err)
	}
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "b", "done_when": "the person says so"})
	mustCall(t, s, "p", "plan_close", map[string]any{"id": "2", "account": "they did"})
}

// Reopen needs a reason, sends a done step back to todo, and past
// MaxReopens blocks it; the count is kept in the store.
func TestService_ReopenCapped(t *testing.T) {
	s := &Service{Store: DirStore(t.TempDir()), Runner: shRunner}
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "a", "done_when": "`true` exits 0"})
	if _, err := call(t, s, "p", "plan_reopen", map[string]any{"id": "1"}); err == nil || !strings.Contains(err.Error(), "a reason") {
		t.Errorf("no reason: %v", err)
	}
	for i := range MaxReopens {
		mustCall(t, s, "p", "plan_close", map[string]any{"id": "1", "account": "ok"})
		if out := mustCall(t, s, "p", "plan_reopen", map[string]any{"id": "1", "reason": "wrong"}); !strings.Contains(out, "sent back") {
			t.Errorf("reopen %d: %q", i, out)
		}
		if st := s.Plan("p", "").Stored().Get("1").Status; st != taskgraph.Todo {
			t.Errorf("reopen %d: %s", i, st)
		}
	}
	mustCall(t, s, "p", "plan_close", map[string]any{"id": "1", "account": "ok"})
	if out := mustCall(t, s, "p", "plan_reopen", map[string]any{"id": "1", "reason": "still wrong"}); !strings.Contains(out, "[!] blocked") {
		t.Errorf("capped: %q", out)
	}
	n := s.Plan("p", "").Stored().Get("1")
	if n.Status != taskgraph.Blocked || !strings.Contains(n.Why, "sent back 2 times") {
		t.Errorf("capped step: %s %q", n.Status, n.Why)
	}
}

// Block takes blocked by and ready when; a start clears them. Needs
// replaces; a cycle is refused.
func TestService_BlockAndNeeds(t *testing.T) {
	s := &Service{Store: &MapStore{}}
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "a", "done_when": "x"})
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "b", "done_when": "x"})
	mustCall(t, s, "p", "plan_block", map[string]any{"id": "2", "reason": "the deploy", "blocked_by": "ci", "ready_when": "`gh run view` says success"})
	if sec := mustCall(t, s, "p", "plan_show", map[string]any{"id": "2"}); !strings.Contains(sec, "blocked by: ci") || !strings.Contains(sec, "ready when:") {
		t.Errorf("blocked section: %q", sec)
	}
	mustCall(t, s, "p", "plan_start", map[string]any{"id": "2"})
	if sec := mustCall(t, s, "p", "plan_show", map[string]any{"id": "2"}); strings.Contains(sec, "blocked by") {
		t.Errorf("started section keeps the blocker: %q", sec)
	}
	mustCall(t, s, "p", "plan_needs", map[string]any{"id": "1", "needs": []string{"2"}})
	if _, err := call(t, s, "p", "plan_needs", map[string]any{"id": "2", "needs": []string{"1"}}); err == nil {
		t.Error("a cycle was kept")
	}
	mustCall(t, s, "p", "plan_needs", map[string]any{"id": "1", "needs": []string{}})
	if out := mustCall(t, s, "p", "plan_show", map[string]any{"id": "1"}); strings.Contains(out, "needs:") {
		t.Errorf("needs none: %q", out)
	}
}

// Events: a status change names the step; the worker of a [>] step
// hears another's edit of it, and may not edit the plan itself (it is
// not the plan's owner or its parent: plansvc.MayChange); the plan's
// session agent hears everyone's but its own and the host's.
func TestService_Events(t *testing.T) {
	ev := &events{}
	s := &Service{Store: &MapStore{}, Sink: ev, Parent: func(string) string { return "boss" }}
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "a", "done_when": "x"})
	mustCall(t, s, "p", "plan_start", map[string]any{"id": "1"})
	all := ev.all()
	if len(all) != 2 || all[1].Verb != "start" || len(all[1].Status) != 1 || all[1].Status[0].To != taskgraph.Doing {
		t.Fatalf("events: %+v", all)
	}
	_ = s.Plan("p", "").Edit(context.Background(), func(g *taskgraph.Graph) error { g.Get("1").Owner = "worker"; return nil })
	n := len(ev.all())
	if err := s.Plan("p", "worker").Edit(context.Background(), func(g *taskgraph.Graph) error { g.Get("1").Details = "mine"; return nil }); err == nil || len(ev.all()) != n {
		t.Fatalf("the worker changed the plan: %v", err)
	}
	to := func(ev Event, who string) []Notice {
		var out []Notice
		for _, n := range ev.Notices {
			if n.To == who {
				out = append(out, n)
			}
		}
		return out
	}
	_ = s.Plan("p", "boss").Edit(context.Background(), func(g *taskgraph.Graph) error { g.Get("1").Details = "theirs"; return nil })
	last := ev.all()[len(ev.all())-1]
	if ns := to(last, ToSession); len(ns) != 1 || ns[0].Wake {
		t.Errorf("the session agent, of a step another works: %+v", ns)
	}
	if ns := to(last, "worker"); len(ns) != 1 || !ns[0].Wake || !strings.Contains(ns[0].Text(), "+ theirs") || !strings.HasPrefix(ns[0].Text(), "[dun] p step 1: changed while you work it by boss") {
		t.Errorf("the owner's change: %+v", ns)
	}
	_ = s.Plan("p", "p").Edit(context.Background(), func(g *taskgraph.Graph) error { g.Get("1").Details = "its own"; return nil })
	if last = ev.all()[len(ev.all())-1]; len(to(last, ToSession)) != 0 {
		t.Errorf("the session agent heard its own edit: %+v", last)
	}
}

type keeper struct {
	mu   sync.Mutex
	asks []Ask
	err  error
}

func (k *keeper) KeepAsk(_ context.Context, _ string, a Ask) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.asks = append(k.asks, a)
	return "a1", k.err
}

func (k *keeper) count() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.asks)
}

// An ask blocks its step by you; a refused one puts it back; the answer
// unblocks it and is recorded in its body.
func TestService_AskAndAnswer(t *testing.T) {
	k := &keeper{}
	s := &Service{Store: &MapStore{}, Asks: k}
	mustCall(t, s, "p", "plan_add", map[string]any{"title": "a", "done_when": "x"})
	if _, err := call(t, s, "p", "plan_ask", map[string]any{"id": "1", "question": "which?", "options": []string{"x", "y"}}); err == nil ||
		!strings.Contains(err.Error(), "recommend") {
		t.Errorf("no recommendation: %v", err)
	}
	out := mustCall(t, s, "p", "plan_ask", map[string]any{"id": "1", "question": "which?", "options": []string{"x", "y"}, "recommend": "x"})
	if !strings.Contains(out, "Asked the person on step 1") || len(k.asks) != 1 || k.asks[0].Kind != AskChoose || k.asks[0].StepTitle != "a" {
		t.Errorf("ask: %q %+v", out, k.asks)
	}
	n := s.Plan("p", "").Stored().Get("1")
	if n.Status != taskgraph.Blocked || n.Why != "which?" {
		t.Errorf("asked step: %s %q", n.Status, n.Why)
	}
	if out, err := s.Answer(context.Background(), "p", "1", "x"); err != nil || !strings.Contains(out, "unblocked") {
		t.Errorf("answer: %q %v", out, err)
	}
	if n := s.Plan("p", "").Stored().Get("1"); n.Status != taskgraph.Todo || !strings.Contains(n.Details, "x") {
		t.Errorf("answered step: %s %q", n.Status, n.Details)
	}
	k.err = errors.New("down")
	if _, err := call(t, s, "p", "plan_ask", map[string]any{"id": "1", "question": "really?"}); err == nil {
		t.Error("a refused ask")
	}
	if n := s.Plan("p", "").Stored().Get("1"); n.Status != taskgraph.Todo {
		t.Errorf("after a refused ask: %s", n.Status)
	}
}

// Import: every problem at once, nothing imported; a plan with steps is
// kept unless replace.
func TestService_Import(t *testing.T) {
	s := &Service{Store: &MapStore{}}
	if _, err := call(t, s, "p", "plan_import", map[string]any{"text": "# Plan: x\n\n## 1 [?] bad\n"}); err == nil || !strings.Contains(err.Error(), "nothing imported") {
		t.Errorf("bad plan: %v", err)
	}
	text := "# Plan: ship\n\n## 1 [ ] build\ndone when: `true` exits 0\n\n## 2 [ ] test\nneeds: 1\ndone when: it passes\n"
	if out := mustCall(t, s, "p", "plan_import", map[string]any{"text": text}); !strings.Contains(out, "Imported 2 step(s)") || !strings.Contains(out, "Ready: 1.") {
		t.Errorf("import: %q", out)
	}
	if _, err := call(t, s, "p", "plan_import", map[string]any{"text": text}); err == nil || !strings.Contains(err.Error(), "--replace") {
		t.Errorf("over a plan: %v", err)
	}
	mustCall(t, s, "p", "plan_import", map[string]any{"text": text, "replace": true})
}

// A sidecar dun wrote loads: the old goal and notes fields become
// details, and the archived steps are hidden from the view.
func TestFileStore_LoadsDunSidecars(t *testing.T) {
	dir := t.TempDir()
	sess := filepath.Join(dir, "s1.jsonl")
	old := `{"graph":{"nodes":[{"id":"1","title":"t","goal":"the goal","notes":"n","status":"done","account":"ok"},{"id":"2","title":"u","status":"todo"}]},"archived":["1"]}`
	if err := os.WriteFile(SessionFile(sess), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	fs := &FileStore{}
	d, err := fs.Load(context.Background(), sess)
	if err != nil || len(d.Graph.Nodes) != 2 || d.Graph.Get("1").Details != "the goal\n\nn" {
		t.Fatalf("load: %+v %v", d, err)
	}
	if v := d.Visible(); len(v.Nodes) != 1 || v.Nodes[0].ID != "2" {
		t.Errorf("visible: %+v", v.Nodes)
	}
	if !strings.Contains(Brief(SessionFile(sess)), "u") {
		t.Errorf("brief: %q", Brief(SessionFile(sess)))
	}
}
