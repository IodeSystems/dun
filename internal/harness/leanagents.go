package harness

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

// Lean sub-agents (docs/lean.md "Sub-agents"): `dunctl agent run --step N`
// starts a child whose brief is step N's section. It works with bash, read
// and write, a short system prompt, the workspace's rules off unless the
// step says rules: workspace, at the step's effort. Its final message comes
// to the parent as a notice; the PARENT checks it and closes the step: dun
// never closes a step from a report.

// leanSpawn rides the spawn's ctx to childConfig: the step, and whether the
// child reads the workspace's rules.
type leanSpawn struct {
	step   string
	rules  bool
	effort string // the call's own level (dunctl agent run --effort): "" none
}

type leanSpawnKey struct{}

// leanAgentRun starts a child on step id: a first attempt, in the
// conduct isolation (leanAgentRunWith, leanconduct.go).
func (h *Harness) leanAgentRun(id string) (string, error) {
	return h.leanAgentRunWith(id, stepDispatch{})
}

// leanAgentOn is the child working step id.
func (h *Harness) leanAgentOn(id string) (*subAgent, error) {
	h.lean.mu.Lock()
	num, ok := h.lean.steps[id]
	h.lean.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("no child on step %s (dunctl agent run --step %s starts one)", id, id)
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
	h.lean.mu.Lock()
	n := h.lean.joining // a join in flight ends in a notice (leanconduct.go)
	h.lean.mu.Unlock()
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

// leanStepRelease is a step closed or dropped: its child is forgotten and
// dismissed, and a spawn queued for it dropped. Once the step is closed no
// dunctl verb names the child, so kept it would hold a harness and a held
// slot (agentlimits.go) that nothing could free. Its transcript stays, and
// a worktree with work in it (isolation.release). The answer's tail says
// so; "" when the step had no child.
func (h *Harness) leanStepRelease(id string) string {
	h.lean.mu.Lock()
	num, ok := h.lean.steps[id]
	h.lean.mu.Unlock()
	unqueued := h.unqueueStep(id)
	h.leanStepEnded(id)
	if unqueued {
		return " Its queued sub-agent will not start."
	}
	if !ok {
		return ""
	}
	sa := h.agentByID(num)
	if sa == nil || sa.isDismissed() {
		return ""
	}
	return " " + sa.quit()
}

// leanChildOwner is a step's owner line for child num.
func leanChildOwner(num int) string { return "child " + strconv.Itoa(num) }

// leanStepHasChild: a live child works step id, or one is queued for it
// (agentlimits.go).
func (h *Harness) leanStepHasChild(id string) bool {
	h.lean.mu.Lock()
	num, ok := h.lean.steps[id]
	h.lean.mu.Unlock()
	if !ok {
		return h.spawnQueuedFor(id, "")
	}
	sa := h.agentByID(num)
	return sa != nil && !sa.isDismissed()
}

// leanOverlapping is the busy steps (a live or queued child; not id) whose
// files: overlap step id's (scopesOverlap), in plan order. In a shared tree
// the conductor runs such steps one after the other (Carl 2026-11-28: "as
// soon as the stubs exist, both can be worked on").
func (h *Harness) leanOverlapping(pl *taskgraph.Graph, id string) []string {
	n := pl.Get(id)
	if n == nil {
		return nil
	}
	mine := leanplan.Files(n)
	var out []string
	for _, o := range pl.Nodes {
		if o.ID == id || o.Status == taskgraph.Done || o.Status == taskgraph.Dropped || !h.leanStepHasChild(o.ID) {
			continue
		}
		if scopesOverlap(mine, leanplan.Files(o)) {
			out = append(out, o.ID)
		}
	}
	return out
}

// scopesOverlap: two steps' files: may touch one file. A step with none
// touches everything. Two entries overlap when one is the other or a
// directory above it; a glob is compared by its part before the first
// wildcard (a bare "*.go" matches anywhere, so it overlaps every entry).
func scopesOverlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	for _, x := range a {
		for _, y := range b {
			if scopeEntriesOverlap(x, y) {
				return true
			}
		}
	}
	return false
}

func scopeEntriesOverlap(x, y string) bool {
	norm := func(s string) string {
		s = filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(s), "./"))
		s = strings.TrimSuffix(strings.TrimSuffix(s, "/**"), "/")
		if i := strings.IndexAny(s, "*?["); i >= 0 {
			s = s[:i]
			if j := strings.LastIndex(s, "/"); j >= 0 {
				s = s[:j]
			} else {
				s = "" // a glob with no dir: anywhere
			}
		}
		return s
	}
	x, y = norm(x), norm(y)
	if x == "" || y == "" || x == y {
		return true
	}
	return strings.HasPrefix(x, y+"/") || strings.HasPrefix(y, x+"/")
}

// leanCrossWrite: a child changed f outside its step's files, and f is in
// another busy step's files: a deviation for both. The join's notice says
// it (jc.problems), and the other step's child is told now.
func (r *Harness) leanCrossWrite(jc *joinCtx, f string) {
	pl := r.leanPlanNow()
	for _, o := range pl.Nodes {
		if o.ID == jc.step || !r.leanStepHasChild(o.ID) {
			continue
		}
		scope := leanplan.Files(o)
		if len(scope) == 0 || !inScope(f, scope) {
			continue
		}
		jc.problems = append(jc.problems, fmt.Sprintf("changed %s, which is in step %s's files (worked at the same time)", f, o.ID))
		jc.devs = append(jc.devs, fmt.Sprintf("changed %s, in step %s's files", f, o.ID))
		r.lean.mu.Lock()
		st, dev := r.leanStat(o.ID), "step "+jc.step+"'s child changed "+f+", in this step's files"
		if !slices.Contains(st.crossed, dev) {
			st.crossed = append(st.crossed, dev)
		}
		r.lean.mu.Unlock()
		if sa, err := r.leanAgentOn(o.ID); err == nil {
			sa.tell(fmt.Sprintf("[conduct] step %s's sub-agent changed %s, which is in your step's files. Read it again before you change it, "+
				"and name it in your report's deviations.", jc.step, f))
		}
	}
}

// leanBrief is the child's first message: the step's section, and what to
// do with it.
func leanBrief(pl *taskgraph.Graph, id string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Work step %s of your parent's plan:\n\n%s\n", id, strings.TrimSpace(leanplan.Section(pl, id)))
	b.WriteString("\nWhen it is done, end your turn with your report: your final message is saved as the step's report. " +
		"Your parent checks it and closes the step. If you cannot go on without an answer, run dunctl ask \"<question>\" and end your turn.")
	b.WriteString("\nEnd the report with this block, filled in (an empty list for none; a deviation is what differs from the step: " +
		"a file changed outside its files:, an interface changed, done when changed or not met):\n" + leanStructuredBlock)
	report := pl.Get(id).Report
	if report == "" {
		report = leanDefaultReport
	}
	b.WriteString("\nReport back: " + report)
	return b.String()
}

// leanStructuredBlock is the structured part of a report (parseStructured).
const leanStructuredBlock = "```json\n{\"files_changed\": [\"<path>\"], \"deviations\": [\"<what differs from the step>\"]}\n```"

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
// the plan dir's <step>.report.md and sets the step's result: to it (an
// absolute path); "" when there is nothing to save.
func (s *subAgent) leanSaveReport(step, report string) string {
	if report == "" {
		return ""
	}
	root := s.parent.leanRoot()
	abs := root.leanReportPath(step)
	if writePlanFile(abs, report+"\n") != nil {
		return ""
	}
	_ = root.leanPlanEdit(func(p *taskgraph.Graph) error {
		if n := p.Get(step); n != nil {
			n.Result = abs
		}
		return nil
	})
	return abs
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
	return s.leanReportBody(step) + leanReportTail(step)
}

// leanReportTail is how to close the step after a report (conduct says it
// after the join instead).
func leanReportTail(step string) string {
	return "\nCheck it against done when, then close the step: dunctl plan close " + step + " --account \"…\" " +
		"(or dunctl agent tell " + step + " \"…\" for more; dunctl agent stop " + step + " ends the child)."
}

// leanReportBody is the report's notice: its short form, the saved
// report's path and the step's done when.
func (s *subAgent) leanReportBody(step string) string {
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
		b.WriteString("(no report: it ended without a final message; dunctl agent tell " + step + " \"…\" asks it)")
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
	b.WriteString(s.jobsLeftNote(fmt.Sprintf("dunctl agent tell %s \"…\" can have it kill them; dunctl agent stop %s kills them.", step, step)))
	return b.String()
}

// leanChildConfig applies a lean spawn to a child's Config: its step, and
// the rules off unless the step says rules: workspace.
func leanChildConfig(cfg *Config, ls leanSpawn) {
	cfg.LeanStep = ls.step
	cfg.LeanEffort = ls.effort
	cfg.NoUserRules = true
	cfg.NoWorkspaceRules = !ls.rules
}
