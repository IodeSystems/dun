package harness

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

// Sub-agents (docs/sessions.md "Sub-agents"): `dunctl agent run --step N`
// starts a child whose brief is step N's section. It works with bash, read
// and write, a short system prompt, the workspace's rules off unless the
// step says rules: workspace, at the step's effort. Its final message comes
// to the parent as a notice; the PARENT checks it and closes the step: dun
// never closes a step from a report.

// stepSpawn rides the stepSpawn's ctx to childConfig: the step, and whether the
// child reads the workspace's rules.
type stepSpawn struct {
	step   string
	rules  bool
	effort string   // the call's own level (dunctl agent run --effort): "" none
	skills []string // the skills it starts wearing (dunctl agent run --skill)
	// sandbox is the sandbox the call narrows it to (dunctl agent run
	// --sandbox): "" the session's (sandbox.go).
	sandbox string
	// budget is its spend budget (dunctl agent run --budget); 0 none.
	budget float64
	// wall is its time budget (--budget time 20m); 0 none.
	wall time.Duration
	// noted closes once the parent has recorded and announced the dispatch
	// (agentRunWith); the child's done waits for it, so a fast child never
	// reports before its run is on record. Nil: no wait.
	noted chan struct{}
}

type spawnKey struct{}

// agentRun starts a child on step id: a first attempt, in the
// conduct isolation (agentRunWith, conduct.go).
func (h *Harness) agentRun(id string) (string, error) {
	return h.agentRunWith(id, stepDispatch{})
}

// agentRunBrief starts a child on a brief, with no plan step, as a
// session of its own (6c; docs/sessions.md "Sub-agents are sessions"):
// dund registers it by the one spawn request (PlanSpawnReq.Brief), with
// an id of its own, SpawnedBy this session, a grant clamped to this one's
// (--sandbox narrows it), the model the call's tier, model and provider
// resolve to, its effort and skills, and the workspace's rules left out
// (the brief names them, rulesNoticeIn). Its budget is --budget's cost,
// else dund's plans.budget; --budget time is its deadline. dund queues it
// (plans.running, agents.max) and sends its last reply here at each turn's
// end, as a message: "<child> finished: …". No in-process child.
func (h *Harness) agentRunBrief(briefText string, d stepDispatch) (string, error) {
	if h.noSpawn() {
		return "", errors.New(h.spawnRefusal())
	}
	if strings.TrimSpace(briefText) == "" {
		return "", errors.New("--brief: a brief is needed (give it as --brief \"…\" or on stdin; --step N works a plan step)")
	}
	if err := checkCall(d); err != nil {
		return "", err
	}
	link, _ := h.cfg.Peers.(PlanOwnerLink)
	if link == nil {
		return "", errors.New("agent run --brief needs dund: a brief's child is a session dund starts, and this session runs without it")
	}
	var skills []string
	for _, n := range d.skills {
		if n = strings.TrimSpace(n); n == "" || slices.Contains(skills, n) {
			continue
		}
		if _, err := h.wearable(n); err != nil {
			return "", fmt.Errorf("--skill %s: %w", n, err)
		}
		skills = append(skills, n)
	}
	ctx := context.Background()
	provider, model, err := h.briefModel(ctx, d)
	if err != nil {
		return "", err
	}
	req := PlanSpawnRequest{Brief: strings.TrimSpace(briefText) + rulesNoticeIn(h.Workspace()), Folder: h.Workspace(),
		Sandbox: d.sandbox, Model: model, Provider: provider, Effort: strings.TrimSpace(d.effort), Skills: skills}
	// Its cost budget is --budget's, else none of its own (not plans.budget,
	// a plan's): its spend counts against its spawner's tree's budgets.
	b := max(d.budget, 0)
	req.Budget = &b
	if d.wall > 0 {
		req.Args = append(req.Args, "--deadline", d.wall.String())
	}
	got, err := link.SpawnOwner(ctx, req)
	if err != nil {
		return "", fmt.Errorf("agent run --brief: %w", err)
	}
	out := fmt.Sprintf("Started child %s (%s) on a brief: a session of its own. Its report arrives as a message from it (\"%s finished: …\"); check it when it comes. "+
		"Reach it with dunctl msg %s; dunctl q %s?depth=1 lists your children.", got.Name, got.ID, got.Name, got.ID, h.SessionID())
	if len(skills) > 0 {
		out += " It wears the skill " + strings.Join(skills, ", ") + "."
		if h.cfg.OnSkillNote != nil {
			h.cfg.OnSkillNote(fmt.Sprintf("child %s on a brief wears the skill %s", got.Name, strings.Join(skills, ", ")))
		}
	}
	if got.Note != "" {
		out += " " + got.Note
	}
	return out, nil
}

// briefModel is the model a brief's child runs on, as the call's tier,
// model and provider resolve it (the child role, roles.go): "" "" for this
// session's own. A move to a costlier model waits on the person, as an
// in-process child's did (modelgate.go).
func (h *Harness) briefModel(ctx context.Context, d stepDispatch) (provider, model string, err error) {
	tier, prov, model, eff := h.spawnChoice("", d)
	if tier == "" && eff != "" {
		tier, _, _ = parseScale(eff)
	}
	if tier == "" && prov == "" && model == "" {
		return "", "", nil // the session's model, as dund gives it (the spawner's --model and --url)
	}
	role := h.resolver(ctx).Resolve(ChildRole(tier), RoleArg{Provider: prov, Model: model})
	if role.Model == "" || (role.Model == h.cfg.Endpoint.Model && (role.Provider == "" || role.Provider == h.cfg.Provider)) {
		return "", "", nil
	}
	if err := h.approveMove(ctx, moveReq{who: "The main agent", what: "a sub-agent on a brief", why: role.Note,
		provider: role.Provider, model: role.Model}); err != nil {
		return "", "", err
	}
	return role.Provider, role.Model, nil
}

// artifactRunBrief starts an artifact chat's child in this engine, on the
// in-process path, until artifact chats move to spawned sessions (6e).
// The brief is its whole first message; its report arrives as a notice.
func (h *Harness) artifactRunBrief(briefText string) (string, error) {
	if h.noSpawn() {
		return "", errors.New(h.spawnRefusal())
	}
	iso := h.conductIso()
	mode, err := conductSpawnMode(iso)
	if err != nil {
		return "", err
	}
	e := &queuedSpawn{what: "artifact chat", step: "",
		start: func(ctx context.Context, _ bool) (string, error) {
			return h.artifactStartBrief(ctx, strings.TrimSpace(briefText), mode)
		}}
	out, _, err := h.spawnGated(e)
	return out, err
}

// artifactStartBrief starts the artifact chat's child (the slot is the
// caller's). No plan edit, owner line, step registry or step note.
func (h *Harness) artifactStartBrief(ctx context.Context, briefText, mode string) (string, error) {
	tier, prov, model, spawnEff := h.spawnChoice("", stepDispatch{})
	noted := make(chan struct{})
	defer close(noted) // the child's done may proceed once this returns
	ctx = context.WithValue(ctx, spawnKey{}, stepSpawn{rules: false, effort: spawnEff, noted: noted})
	sa, err := h.spawnAgentFor(ctx, briefText, tier, prov, model, spawnEff, mode, "")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Started child %d on a brief. Its report arrives as a notice; check it when it comes.", sa.num), nil
}

// agentTarget resolves a tell/stop's address: a step (--step) or a
// child number (--child, for a brief's child, which has no step).
// Not a "#N" form: '#' in an address is a step (proto.ParseAddress).
func (h *Harness) agentTarget(step, child string) (*subAgent, error) {
	if step != "" && child != "" {
		return nil, fmt.Errorf("give --step %s or --child %s, not both", step, child)
	}
	if child != "" {
		n, err := strconv.Atoi(strings.TrimSpace(child))
		if err != nil {
			return nil, fmt.Errorf("--child %s: want a child number (dunctl agent ls lists them)", child)
		}
		sa := h.agentByID(n)
		if sa == nil || sa.isDismissed() {
			return nil, fmt.Errorf("no child %d (dunctl agent ls lists them)", n)
		}
		return sa, nil
	}
	if step == "" {
		return nil, errors.New("give --step N or --child N (dunctl agent ls lists children)")
	}
	return h.agentOn(step)
}

// agentOn is the child working step id.
func (h *Harness) agentOn(id string) (*subAgent, error) {
	h.control.mu.Lock()
	num, ok := h.control.steps[id]
	h.control.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("no child on step %s (dunctl agent run --step %s starts one)", id, id)
	}
	sa := h.agentByID(num)
	if sa == nil || sa.isDismissed() {
		return nil, fmt.Errorf("the child on step %s (%d) is gone", id, num)
	}
	return sa, nil
}

// ChildrenRunning is how many sub-agents are working: a driver with
// no person waits for their reports (cmd/dun engine.go drainStep).
func (h *Harness) ChildrenRunning() int {
	h.control.mu.Lock()
	n := h.control.joining // a join in flight ends in a notice (conduct.go)
	h.control.mu.Unlock()
	for _, sa := range h.agentList() {
		if st, _, _, _ := sa.snapshot(); st == agentRunning {
			n++
		}
	}
	return n
}

// stepEnded forgets the step's child (not the child itself), and the
// step's owner line.
func (h *Harness) stepEnded(id string) {
	h.control.mu.Lock()
	num, ok := h.control.steps[id]
	delete(h.control.steps, id)
	h.control.mu.Unlock()
	if ok {
		_ = h.planEdit(func(p *taskgraph.Graph) error {
			if n := p.Get(id); n != nil && n.Owner == childOwner(num) {
				n.Owner = ""
			}
			return nil
		})
	}
}

// stepRelease is a step closed or dropped: its child is forgotten and
// dismissed, and a spawn queued for it dropped. Once the step is closed no
// dunctl verb names the child, so kept it would hold a harness and a held
// slot (agentlimits.go) that nothing could free. Its transcript stays, and
// a worktree with work in it (isolation.release). The answer's tail says
// so; "" when the step had no child.
func (h *Harness) stepRelease(id string) string {
	h.control.mu.Lock()
	num, ok := h.control.steps[id]
	h.control.mu.Unlock()
	unqueued := h.unqueueStep(id)
	h.stepEnded(id)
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

// childOwner is a step's owner line for child num.
func childOwner(num int) string { return "child " + strconv.Itoa(num) }

// stepHasChild: a live child works step id, or one is queued for it
// (agentlimits.go).
func (h *Harness) stepHasChild(id string) bool {
	h.control.mu.Lock()
	num, ok := h.control.steps[id]
	h.control.mu.Unlock()
	if !ok {
		return h.spawnQueuedFor(id) || h.startingFor(id) != nil
	}
	sa := h.agentByID(num)
	return sa != nil && !sa.isDismissed() || h.startingFor(id) != nil
}

// overlapping is the busy steps (a live or queued child; not id) whose
// files: overlap step id's (scopesOverlap), in plan order. In a shared tree
// the conductor runs such steps one after the other (Carl 2026-11-28: "as
// soon as the stubs exist, both can be worked on").
func (h *Harness) overlapping(pl *taskgraph.Graph, id string) []string {
	n := pl.Get(id)
	if n == nil {
		return nil
	}
	mine := planfile.Files(n)
	var out []string
	for _, o := range pl.Nodes {
		if o.ID == id || o.Status == taskgraph.Done || o.Status == taskgraph.Dropped || !h.stepHasChild(o.ID) {
			continue
		}
		if scopesOverlap(mine, planfile.Files(o)) {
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

// crossWrite: a child changed f outside its step's files, and f is in
// another busy step's files: a deviation for both. The join's notice says
// it (jc.problems), and the other step's child is told now.
func (r *Harness) crossWrite(jc *joinCtx, f string) {
	pl := r.currentPlan()
	for _, o := range pl.Nodes {
		if o.ID == jc.step || !r.stepHasChild(o.ID) {
			continue
		}
		scope := planfile.Files(o)
		if len(scope) == 0 || !inScope(f, scope) {
			continue
		}
		jc.problems = append(jc.problems, fmt.Sprintf("changed %s, which is in step %s's files (worked at the same time)", f, o.ID))
		jc.devs = append(jc.devs, fmt.Sprintf("changed %s, in step %s's files", f, o.ID))
		r.control.mu.Lock()
		st, dev := r.stat(o.ID), "step "+jc.step+"'s child changed "+f+", in this step's files"
		if !slices.Contains(st.crossed, dev) {
			st.crossed = append(st.crossed, dev)
		}
		r.control.mu.Unlock()
		if sa, err := r.agentOn(o.ID); err == nil {
			sa.tell(fmt.Sprintf("[conduct] step %s's sub-agent changed %s, which is in your step's files. Read it again before you change it, "+
				"and name it in your report's deviations.", jc.step, f))
		}
	}
}

// rulesNotice is what a sub-agent is told, after its brief, about the
// rules files in its workspace (Carl 2026-12-10): a step's child has them
// off unless the step says rules: workspace, and did not know they were
// there. It names them and says to read them unless the brief says
// otherwise; "" when its rules are on (they are in its prompt) or its
// workspace has none. In a worktree they are the worktree's copies.
func rulesNotice(child *Harness) string {
	if !child.cfg.NoWorkspaceRules {
		return ""
	}
	return rulesNoticeIn(child.Workspace())
}

// rulesNoticeIn is rulesNotice for a child working in ws with its rules
// off: a brief's child, whose rules dund leaves out (--workspace-rules=off).
func rulesNoticeIn(ws string) string {
	set := loadRulesAdded(ws, false, true, nil)
	var paths []string
	for _, d := range set.Roots {
		if d.User || d.UserDefault || d.Path == "" {
			continue
		}
		for _, p := range []string{d.Path, d.Also} {
			if p != "" && !filepath.IsAbs(p) {
				p = filepath.Join(filepath.Dir(d.Path), filepath.Base(p))
			}
			if p != "" && !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
	}
	if len(paths) == 0 {
		return ""
	}
	return "\n\n[rules] Your workspace has rules files: " + strings.Join(paths, ", ") +
		". Read them before you start, unless your brief says otherwise."
}

// brief is the child's first message: the step's section, the plan's goal
// and the steps it needs by name, and what to do with it. It is all a
// sub-agent is given (Carl 2026-12-17, fixed: never its parent's memory or
// conversation; a memory with too much detail once poisoned sub-agents'
// tasks).
func brief(pl *taskgraph.Graph, id string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Work step %s of your parent's plan:\n\n%s\n", id, strings.TrimSpace(planfile.Section(pl, id)))
	if g := strings.TrimSpace(pl.Goal); g != "" {
		b.WriteString("\nThe plan's goal: " + g + "\n")
	}
	if n := pl.Get(id); n != nil && len(n.Needs) > 0 {
		var named []string
		for _, d := range n.Needs {
			if m := pl.Get(d); m != nil {
				named = append(named, fmt.Sprintf("step %s (%s, %s)", d, m.Title, plansvc.StepStatus(m.Status)))
			}
		}
		if len(named) > 0 {
			b.WriteString("It needs: " + strings.Join(named, "; ") + ".\n")
		}
	}
	b.WriteString("\nWhen it is done, end your turn with your report: your final message is saved as the step's report. " +
		"Your parent checks it and closes the step. If you cannot go on without an answer, run dunctl ask \"<question>\" and end your turn.")
	b.WriteString("\nEnd the report with this block, filled in (an empty list for none; a deviation is what differs from the step: " +
		"a file changed outside its files:, an interface changed, done when changed or not met):\n" + structuredBlock)
	report := pl.Get(id).Report
	if report == "" {
		report = defaultReport
	}
	b.WriteString("\nReport back: " + report)
	return b.String()
}

// structuredBlock is the structured part of a report (parseStructured).
const structuredBlock = "```json\n{\"files_changed\": [\"<path>\"], \"deviations\": [\"<what differs from the step>\"]}\n```"

// defaultReport is what a report contains when the step names nothing.
const defaultReport = "what you changed (files), how you checked done when (the command and its result), what is left or uncertain"

// reportLines and reportChars bound the report's short form in the notice.
const (
	reportLines = 6
	reportChars = 600
)

// setReply keeps the run's whole final message.
func (s *subAgent) setReply(r string) {
	s.mu.Lock()
	s.reply = strings.TrimSpace(r)
	s.mu.Unlock()
}

// replyText is the run's final message as kept (setReply).
func (s *subAgent) replyText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reply
}

// saveReport writes the child's whole report to
// the plan dir's <step>.report.md and sets the step's result: to it (an
// absolute path); "" when there is nothing to save.
func (s *subAgent) saveReport(step, report string) string {
	if report == "" {
		return ""
	}
	root := s.parent.root()
	abs := root.reportPath(step)
	if writePlanFile(abs, report+"\n") != nil {
		return ""
	}
	_ = root.planEdit(func(p *taskgraph.Graph) error {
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
	cut := len(lines) > reportLines
	if cut {
		lines = lines[:reportLines]
	}
	out := strings.Join(lines, "\n")
	if len(out) > reportChars {
		out, cut = safeCut(out[:reportChars]), true
	}
	if cut {
		out += " …"
	}
	return out
}

// stepReport is what the parent reads when a sub-agent goes idle.
func (s *subAgent) stepReport(step string) string {
	return s.reportBody(step) + s.reportTail(step)
}

// reportTail is how to close the step after a report (conduct says it
// after the join instead).
func (s *subAgent) reportTail(step string) string {
	return "\nCheck it against done when, then close the step: [x] with account: on step " + step + " in $DUN_PLAN " +
		"(or dunctl msg " + s.address() + " \"…\" for more; dunctl agent stop " + step + " ends the child)."
}

// reportBody is the report's notice: its short form, the saved
// report's path and the step's done when.
func (s *subAgent) reportBody(step string) string {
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
	switch path := s.saveReport(step, report); {
	case report == "":
		b.WriteString("(no report: it ended without a final message; dunctl msg " + s.address() + " \"…\" asks it)")
	case path != "":
		b.WriteString(shortReport(report) + "\nThe whole report: " + path + " (the step's result).")
	default:
		b.WriteString(shortReport(report))
	}
	if pl := s.parent.currentPlan(); pl != nil {
		if st := pl.Get(step); st != nil && st.DoneWhen != "" {
			b.WriteString("\ndone when: " + st.DoneWhen)
		}
	}
	b.WriteString(s.jobsLeftNote(fmt.Sprintf("dunctl msg %s \"…\" can have it kill them; dunctl agent stop %s kills them.", s.address(), step)))
	return b.String()
}

// stepChildConfig applies a step spawn to a child's Config: its step, and
// the rules off unless the step says rules: workspace.
func stepChildConfig(cfg *Config, ls stepSpawn) {
	cfg.Step = ls.step
	cfg.SpawnEffort = ls.effort
	cfg.WearSkills = ls.skills
	cfg.NoUserRules = true
	cfg.NoWorkspaceRules = !ls.rules
}
