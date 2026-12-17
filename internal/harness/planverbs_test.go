package harness

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

// planDo makes the change a removed dunctl plan verb made (add, start,
// close, block, drop, needs, reopen) the one way a plan's content changes
// now: an edit of the plan file, through the write tool's path
// (planWrite), as the model's own edit would. out is what the write
// answers (the moves' words included); msg is the refusal, or a move the
// verbs refused ("[plan] step N stays …").
func planDo(t *testing.T, h *Harness, verb string, p map[string]any) (out, msg string) {
	t.Helper()
	str := func(k string) string { s, _ := p[k].(string); return s }
	list := func(k string) []string {
		switch v := p[k].(type) {
		case []string:
			return v
		case []any:
			var out []string
			for _, x := range v {
				s, _ := x.(string)
				out = append(out, s)
			}
			return out
		case string:
			return planfile.List(v)
		}
		return nil
	}
	r := h.root()
	verb = strings.TrimPrefix(verb, "plan.")
	id := str("id")
	// The edit is made on the plan as it is under the root's lock (the
	// write tool's old/new path), so a change not yet checked is taken in
	// first.
	edit := func(g *taskgraph.Graph) error {
		n := g.Get(id)
		if n == nil && verb != "add" {
			return errors.New("no step " + id)
		}
		switch verb {
		case "add":
			s, err := planfile.Add(g, str("title"), str("effort"), list("needs"), str("done_when"), str("report"), str("body"))
			if err != nil {
				return err
			}
			planfile.SetMeta(s, planfile.MetaAgent, strings.ToLower(str("agent")))
			planfile.SetMeta(s, planfile.MetaIsolation, strings.ToLower(str("isolation")))
			planfile.SetMeta(s, planfile.MetaFiles, strings.Join(planfile.List(strings.Join(list("files"), ",")), ", "))
			planfile.SetMeta(s, planfile.MetaRisks, strings.Join(strings.Fields(str("risks")), " "))
			var skills []string
			for _, k := range planfile.List(strings.Join(list("skills"), ",")) {
				if !slices.Contains(skills, k) {
					skills = append(skills, k)
				}
			}
			planfile.SetMeta(s, planfile.MetaSkills, strings.Join(skills, ", "))
		case "start":
			n.Status = taskgraph.Doing
		case "close":
			n.Status, n.Account = taskgraph.Done, str("account")
		case "block":
			n.Status, n.Why = taskgraph.Blocked, str("reason")
			planfile.SetMeta(n, planfile.MetaBlockedBy, strings.TrimSpace(str("blocked_by")))
			planfile.SetMeta(n, planfile.MetaReadyWhen, strings.TrimSpace(str("ready_when")))
			planfile.SetMeta(n, planfile.MetaAsk, str("ask"))
		case "drop":
			n.Status, n.Why = taskgraph.Dropped, str("reason")
		case "reopen":
			n.Status, n.Why = taskgraph.Todo, str("reason")
		case "needs":
			set := list("set")
			if len(set) == 1 && set[0] == "none" {
				set = nil
			}
			if p["on"] != nil {
				if err := planfile.AddXNeeds(g, id, list("on")); err != nil {
					return err
				}
			} else if err := planfile.SetNeeds(g, id, set); err != nil {
				return err
			}
		default:
			return errors.New("planDo: no verb " + verb)
		}
		if n != nil && n.Status != taskgraph.Blocked {
			// The editor drops a blocked step's blocker lines as it moves it on.
			planfile.SetMeta(n, planfile.MetaBlockedBy, "")
			planfile.SetMeta(n, planfile.MetaReadyWhen, "")
			planfile.SetMeta(n, planfile.MetaAsk, "")
		}
		return nil
	}
	err := h.planWriteEdit(context.Background(), func(string) (string, error) {
		g := r.stored().Clone()
		if err := edit(&g); err != nil {
			return "", err
		}
		return planfile.MarkdownWith(&g, r.control.preamble), nil
	})
	if err != nil {
		return "", err.Error()
	}
	note := h.takeMoveNote()
	out = "Wrote the plan." + h.readyLine() + h.lint() + "\n" + note
	for _, l := range strings.Split(note, "\n") {
		if strings.HasPrefix(l, "[plan] step ") && strings.Contains(l, " stays ") {
			return out, note
		}
	}
	return out, ""
}

// The engine is a host of plansvc's verbs: enginePlan's edits are the plan
// file's (planEdit), engineHost's close runs the check on the session's
// backend (execRunner) and records it with the step.
func TestPlanVerbs_EngineHostsPlansvc(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	var v plansvc.Verbs = h.planVerbs()
	if _, ok := v.Plan.(enginePlan); !ok {
		t.Fatalf("plan: %T", v.Plan)
	}
	if _, ok := v.Host.(*engineHost); !ok {
		t.Fatalf("host: %T", v.Host)
	}
	ctx := context.Background()
	if _, msg := planDo(t, h, "plan.add", map[string]any{"title": "a", "done_when": "`false` exits 0"}); msg != "" {
		t.Fatalf("add: %s", msg)
	}
	if _, err := v.SetStatus(ctx, plansvc.StatusArgs{ID: "1", To: taskgraph.Done, Why: "ran it", CheckTimeout: time.Minute}); err == nil ||
		!strings.Contains(err.Error(), "stays open") {
		t.Fatalf("a failing check closed the step: %v", err)
	}
	h.control.mu.Lock()
	c := h.stat("1").check
	h.control.mu.Unlock()
	if c == nil || c.OK || c.Command != "false" {
		t.Errorf("the check's record: %+v", c)
	}
	if s := h.currentPlan().Get("1"); s.Status == taskgraph.Done {
		t.Error("closed")
	}
}

// execRunner is an ExecBackend as plansvc's Runner: the exit status and
// failure carry over.
func TestExecRunner_RunsOnTheBackend(t *testing.T) {
	parallel(t)
	var r plansvc.Runner = execRunner{HostExec{Dir: t.TempDir()}}
	if res := r.Run(context.Background(), "echo hi"); res.Failed || res.Code != 0 || !strings.Contains(res.Output, "hi") {
		t.Errorf("echo: %+v", res)
	}
	if res := r.Run(context.Background(), "exit 3"); !res.Failed || res.Code != 3 {
		t.Errorf("exit 3: %+v", res)
	}
}

// planOrCtl is planDo for a removed plan verb, else the socket's method.
func planOrCtl(t *testing.T, h *Harness, token, method string, p map[string]any) (string, string) {
	t.Helper()
	switch method {
	case "plan.add", "plan.start", "plan.close", "plan.block", "plan.drop", "plan.needs", "plan.reopen":
		return planDo(t, h, method, p)
	}
	return ctlCall(t, h, token, method, p)
}
