package harness

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

// Lean sub-agents (docs/lean.md "Sub-agents"): `dun agent run --step N`
// starts a child whose brief is step N's section. It works with bash, read
// and write, a short system prompt, the workspace's rules off unless the
// step says rules: workspace, at the step's effort. Its final message comes
// to the parent as a notice; the PARENT checks it and closes the step: dun
// never closes a step from a report.

// leanSpawn rides the spawn's ctx to childConfig: the step, and whether the
// child reads the workspace's rules.
type leanSpawn struct {
	step  string
	rules bool
}

type leanSpawnKey struct{}

// leanAgentRun starts a child on step id.
func (h *Harness) leanAgentRun(id string) (string, error) {
	if h.parent != nil {
		return "", fmt.Errorf("a sub-agent does not start agents")
	}
	pl := h.leanPlanNow()
	s := pl.Get(id)
	if s == nil {
		return "", fmt.Errorf("no step %s: dun plan show lists them", id)
	}
	switch s.Status {
	case taskgraph.Done, taskgraph.Dropped:
		return "", fmt.Errorf("step %s is [%s]: nothing to work", id, leanplan.Box(s.Status))
	}
	h.lean.mu.Lock()
	if num, ok := h.lean.steps[id]; ok {
		if sa := h.agentByID(num); sa != nil && !sa.isDismissed() {
			h.lean.mu.Unlock()
			return "", fmt.Errorf("step %s already has child %d; dun agent tell %s \"…\" or dun agent stop %s", id, num, id, id)
		}
	}
	h.lean.mu.Unlock()
	if s.Status != taskgraph.Doing {
		if err := h.leanPlanEdit(func(p *taskgraph.Graph) error { return leanplan.SetStatus(p, id, taskgraph.Doing, "") }); err != nil {
			return "", err
		}
		pl = h.leanPlanNow() // the brief shows it [>]
	}
	ctx := context.WithValue(context.Background(), leanSpawnKey{}, leanSpawn{step: id, rules: leanplan.Rules(s) == "workspace"})
	sa, err := h.spawnAgentFor(ctx, leanBrief(pl, id), "", "", "", s.Effort, "", "", "")
	if err != nil {
		return "", err
	}
	// The step shows who works it: "owner: child N" (agentkit v0.44.1).
	_ = h.leanPlanEdit(func(p *taskgraph.Graph) error {
		if n := p.Get(id); n != nil {
			n.Owner = leanChildOwner(sa.num)
		}
		return nil
	})
	h.lean.mu.Lock()
	if h.lean.steps == nil {
		h.lean.steps = map[string]int{}
	}
	h.lean.steps[id] = sa.num
	h.lean.mu.Unlock()
	eff := ""
	if sa.effective != "" {
		eff = " at effort " + sa.effective
	}
	return fmt.Sprintf("Started child %d on step %s%s. Its report arrives as a notice; then check it and close the step "+
		"(dun plan close %s --account \"…\"). Meanwhile do other work, or end your turn: its report wakes you.", sa.num, id, eff, id), nil
}

// leanAgentOn is the child working step id.
func (h *Harness) leanAgentOn(id string) (*subAgent, error) {
	h.lean.mu.Lock()
	num, ok := h.lean.steps[id]
	h.lean.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("no child on step %s (dun agent run --step %s starts one)", id, id)
	}
	sa := h.agentByID(num)
	if sa == nil || sa.isDismissed() {
		return nil, fmt.Errorf("the child on step %s (%d) is gone", id, num)
	}
	return sa, nil
}

// LeanChildrenRunning is how many lean children are working: a driver with
// no person waits for their reports (cmd/dun engine.go drainStep). 0 when
// lean is off.
func (h *Harness) LeanChildrenRunning() int {
	if !h.cfg.Lean {
		return 0
	}
	n := 0
	for _, sa := range h.agentList() {
		if st, _, _, _ := sa.snapshot(); st == agentRunning && sa.leanStep != "" {
			n++
		}
	}
	return n
}

// leanStepEnded forgets the step's child (not the child itself), and the
// step's owner line.
func (h *Harness) leanStepEnded(id string) {
	h.lean.mu.Lock()
	num, ok := h.lean.steps[id]
	delete(h.lean.steps, id)
	h.lean.mu.Unlock()
	if ok {
		_ = h.leanPlanEdit(func(p *taskgraph.Graph) error {
			if n := p.Get(id); n != nil && n.Owner == leanChildOwner(num) {
				n.Owner = ""
			}
			return nil
		})
	}
}

// leanChildOwner is a step's owner line for child num.
func leanChildOwner(num int) string { return "child " + strconv.Itoa(num) }

// leanStepHasChild: a live child works step id.
func (h *Harness) leanStepHasChild(id string) bool {
	h.lean.mu.Lock()
	num, ok := h.lean.steps[id]
	h.lean.mu.Unlock()
	if !ok {
		return false
	}
	sa := h.agentByID(num)
	return sa != nil && !sa.isDismissed()
}

// leanBrief is the child's first message: the step's section, and what to
// do with it.
func leanBrief(pl *taskgraph.Graph, id string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Work step %s of your parent's plan:\n\n%s\n", id, strings.TrimSpace(leanplan.Section(pl, id)))
	b.WriteString("\nWhen it is done, end your turn with your report: your final message is saved as the step's report. " +
		"Your parent checks it and closes the step. If you cannot go on without an answer, run dun ask \"<question>\" and end your turn.")
	report := leanplan.Report(pl.Get(id))
	if report == "" {
		report = leanDefaultReport
	}
	b.WriteString("\nReport back: " + report)
	return b.String()
}

// leanDefaultReport is what a report contains when the step names nothing.
const leanDefaultReport = "what you changed (files), how you checked done when (the command and its result), what is left or uncertain"

// leanReportShort bounds the report's short form in the notice.
const (
	leanReportLines = 6
	leanReportChars = 600
)

// setReply keeps the run's whole final message.
func (s *subAgent) setReply(r string) {
	s.mu.Lock()
	s.reply = strings.TrimSpace(r)
	s.mu.Unlock()
}

// leanSaveReport writes the child's whole report to
// .dun/plans/<session>/<step>.report.md and sets the step's result: to it;
// the path as the plan writes it, "" when there is nothing to save.
func (s *subAgent) leanSaveReport(step, report string) string {
	if report == "" {
		return ""
	}
	root := s.parent.leanRoot()
	rel := filepath.Join(".dun", "plans", strings.TrimSuffix(filepath.Base(root.leanPlanPath()), ".md"), step+".report.md")
	abs := filepath.Join(root.Workspace(), rel)
	if writePlanFile(abs, report+"\n") != nil {
		return ""
	}
	_ = root.leanPlanEdit(func(p *taskgraph.Graph) error {
		if n := p.Get(step); n != nil {
			leanplan.SetMeta(n, leanplan.MetaResult, rel)
		}
		return nil
	})
	return rel
}

// shortReport is the report's first lines, capped.
func shortReport(r string) string {
	lines := strings.Split(r, "\n")
	cut := len(lines) > leanReportLines
	if cut {
		lines = lines[:leanReportLines]
	}
	out := strings.Join(lines, "\n")
	if len(out) > leanReportChars {
		out, cut = safeCut(out[:leanReportChars]), true
	}
	if cut {
		out += " …"
	}
	return out
}

// leanReport is what the parent reads when a lean child goes idle.
func (s *subAgent) leanReport(step string) string {
	state, _, final, since := s.snapshot()
	var b strings.Builder
	what := "done"
	if state != agentIdle {
		what = string(state)
	}
	if strings.HasPrefix(final, "FAILED") {
		what = "failed"
	}
	fmt.Fprintf(&b, "step %s: child %d %s after %s: ", step, s.num, what, roundDur(since))
	s.mu.Lock()
	report := s.reply
	s.mu.Unlock()
	if report == "" || strings.HasPrefix(final, "FAILED") {
		report = final
	}
	switch path := s.leanSaveReport(step, report); {
	case report == "":
		b.WriteString("(no report: it ended without a final message; dun agent tell " + step + " \"…\" asks it)")
	case path != "":
		b.WriteString(shortReport(report) + "\nThe whole report: " + path + " (the step's result).")
	default:
		b.WriteString(shortReport(report))
	}
	if pl := s.parent.leanPlanNow(); pl != nil {
		if st := pl.Get(step); st != nil && st.DoneWhen != "" {
			b.WriteString("\ndone when: " + st.DoneWhen)
		}
	}
	b.WriteString("\nCheck it against done when, then close the step: dun plan close " + step + " --account \"…\" " +
		"(or dun agent tell " + step + " \"…\" for more; dun agent stop " + step + " ends the child).")
	return b.String()
}

// leanChildConfig applies a lean spawn to a child's Config: its step, and
// the rules off unless the step says rules: workspace.
func leanChildConfig(cfg *Config, ls leanSpawn) {
	cfg.LeanStep = ls.step
	cfg.NoUserRules = true
	cfg.NoWorkspaceRules = !ls.rules
}
