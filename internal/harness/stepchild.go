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
	"github.com/iodesystems/dun/proto"
)

// A step's child is a spawned session (6d; docs/sessions.md "Sub-agents",
// "Plan hand-off and conductor"; docs/notes/coordinators-and-asks.md).
//
//   - Dispatch: `dunctl agent run --step N`, plan go, a loop's firing and
//     the conductor send dund the one spawn request (PlanSpawnRequest)
//     with the step's brief and Step `<session>#N`. dund starts the child
//     in its queue (plans.running, agents.max per spawner). The step's
//     owner line names it: `owner: child <id>`.
//   - Its engine counts its own run (--step-of: Config.StepOf; the
//     session's stepTrack): tokens, rounds, reads, rereads, the files it
//     read and wrote. Its turn's end carries the run (proto.Done.Step);
//     dund sends it here with its last reply as its settle report
//     (proto.StepReport, by the one message verb).
//   - Here the report is checked (done when's command: a failure sends the
//     child back, up to doneRetries), recorded (the step's stats), saved
//     (the step's result:), crossed against the other running steps'
//     files: (crossWrite), and joined under conduct (join).
//   - Its end follows the plan: dund stops it when its step is closed,
//     dropped or gone, or its owner line names it no more (agent stop, a
//     reopen; dund briefchild.go stepChildSync).
//
// Lost against the in-process child: the parent's live view of a running
// child's measures (agent ls's cost and rounds, a result file written
// mid-run): they arrive with its report.

// stepKid is a step's spawned child as this session records it.
type stepKid struct {
	id, name string
	// running: no report since its dispatch, or since dun sent it back.
	running bool
	// sentBack is how often its done-when check sent it back this run.
	sentBack int
	// passed: done when's check passed at its last report (checkBeforeDone,
	// or the join's): a close of the step runs it no more (closeRuns).
	passed bool
	// told are the files its brief listed with their hash
	// (step+notes+files): reading one still at that hash is a reread.
	told map[string]string
	// reviews is how many critics this child's reports have had (critic.go).
	reviews int
	// nudged: a turn of its ended without a report and dun asked it once
	// for one (noReport); its next such turn goes to the parent.
	nudged bool
	at     time.Time
}

// ownerChild is the spawned child an owner line names ("child <id>", an
// id that is no in-process child's number).
func ownerChild(owner string) (string, bool) {
	id, ok := strings.CutPrefix(owner, "child ")
	if !ok || id == "" {
		return "", false
	}
	if _, err := strconv.Atoi(id); err == nil {
		return "", false
	}
	return id, true
}

// childOwner is a step's owner line for its spawned child id.
func childOwner(id string) string { return "child " + id }

// kidOn is the child recorded on step id, nil none. Caller does not hold
// control.mu.
func (h *Harness) kidOn(id string) *stepKid {
	r := h
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	return r.control.steps[id]
}

// kidsRunning is how many step children have not reported, and critics
// that have not answered.
func (h *Harness) kidsRunning() int {
	r := h
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	n := len(r.control.critics) // a critic is a child too (critic.go)
	for _, k := range r.control.steps {
		if k.running {
			n++
		}
	}
	return n
}

// stepSlotFree: one more step child would run now within agents.max (dund
// queues past it; go and a loop's firing start none past it).
func (h *Harness) stepSlotFree() bool { return h.kidsRunning() < h.agentsMax() }

// stepStart sends dund the spawn of step id's child, as d says.
func (h *Harness) stepStart(id string, d stepDispatch) (string, error) {
	link, _ := h.cfg.Peers.(PlanOwnerLink)
	if link == nil {
		return "", errors.New("agent run --step needs dund: a step's child is a session dund starts, and this session runs without it")
	}
	pl := h.currentPlan()
	s := pl.Get(id)
	if s == nil {
		return "", fmt.Errorf("no step %s: dunctl plan show lists them", id)
	}
	switch s.Status {
	case taskgraph.Done, taskgraph.Dropped:
		return "", fmt.Errorf("step %s is [%s]: nothing to work", id, planfile.Box(s.Status))
	}
	if k := h.kidOn(id); k != nil {
		return "", fmt.Errorf("step %s already has child %s; dunctl msg %s \"…\" or dunctl agent stop %s", id, k.name, k.id, id)
	}
	// The step's own isolation names it, else the session's conduct
	// isolation (F17).
	if d.iso = planfile.Isolation(s); d.iso == "" {
		d.iso = h.conductIso()
	}
	mode, err := conductSpawnMode(d.iso)
	if err != nil {
		return "", err
	}
	prior, priorWhy := s.Status, s.Why
	if s.Status != taskgraph.Doing {
		if err := h.planEdit(func(p *taskgraph.Graph) error { return planfile.SetStatus(p, id, taskgraph.Doing, "") }); err != nil {
			return "", err
		}
		pl = h.currentPlan() // the brief shows it [>]
	}
	h.control.mu.Lock()
	st := h.stat(id)
	d.attempt = len(st.runs) + 1
	st.pending = nil
	h.control.mu.Unlock()
	ctxMode := h.subContext()
	brief, told := h.briefFor(pl, id, ctxMode, d)
	rules := planfile.Rules(s) == "workspace"
	if !rules {
		brief += RulesNoticeIn(h.Workspace())
	}
	ctx := context.Background()
	if d.unattended {
		ctx = context.WithValue(ctx, unattendedKey{}, true)
	}
	who, err := h.childModel(ctx, s.Effort, d, StepAsker(id))
	if err != nil {
		h.stepUnstart(id, prior, priorWhy)
		return "", err
	}
	req := PlanSpawnRequest{Brief: brief, Folder: h.Workspace(), Step: h.SessionID() + "#" + id, Sandbox: d.sandbox,
		Model: who.ask.Model, Provider: who.ask.Provider, Effort: who.Effort, Skills: d.skills}
	if rules {
		req.Rules = "workspace"
	}
	// Its cost budget is --budget's, else none of its own: its spend counts
	// against this session's tree's budgets (dund briefchild.go).
	b := max(d.budget, 0)
	req.Budget = &b
	if d.wall > 0 {
		req.Args = append(req.Args, "--deadline", d.wall.String())
	}
	if mode == IsoWorktree {
		req.Args = append(req.Args, "--worktree")
	}
	// The plan's files: entries: the child stamps them around each bash
	// call, so its bash writes into them are files it changed (stepwatch.go).
	if fs := planFiles(pl); len(fs) > 0 {
		req.Args = append(req.Args, "--step-files="+strings.Join(fs, ","))
	}
	got, err := link.SpawnOwner(ctx, req)
	if err != nil {
		h.stepUnstart(id, prior, priorWhy)
		return "", fmt.Errorf("agent run --step %s: %w", id, err)
	}
	// The step shows who works it: "owner: child <id>"; dund stops the
	// child once it names it no more.
	_ = h.planEdit(func(p *taskgraph.Graph) error {
		if n := p.Get(id); n != nil {
			n.Owner = childOwner(got.ID)
			planfile.SetMeta(n, planfile.MetaWorkedBy, "") // a new dispatch: no stale closer
		}
		return nil
	})
	h.control.mu.Lock()
	if h.control.steps == nil {
		h.control.steps = map[string]*stepKid{}
	}
	h.control.steps[id] = &stepKid{id: got.ID, name: nameOr(got.Name, got.ID), running: true, told: told, at: time.Now()}
	nr := &stepRun{Session: got.ID, Attempt: d.attempt, Context: ctxMode, Isolation: d.iso, Started: time.Now().UTC()}
	nr.setWho(who.StepWho)
	st.runs = append(st.runs, nr)
	h.control.mu.Unlock()
	kind := stepDispatched
	if d.reason != "" {
		kind = stepReopened
	}
	h.stepNote(PlanStepNote{Kind: kind, Step: id, Session: got.ID, Attempt: d.attempt, Context: ctxMode, Isolation: d.iso, Who: who.StepWho, Reason: d.reason})
	eff := ""
	if who.Effort != "" {
		eff = " at effort " + who.Effort
	}
	if len(d.skills) > 0 {
		eff += ", wearing the skill " + strings.Join(d.skills, ", ")
		if h.cfg.OnSkillNote != nil {
			h.cfg.OnSkillNote(fmt.Sprintf("child %s on step %s wears the skill %s", got.Name, id, strings.Join(d.skills, ", ")))
		}
	}
	note := ""
	if got.Note != "" {
		note = " " + got.Note
	}
	if h.conductOn() {
		return fmt.Sprintf("%s on step %s%s (attempt %d): a session of its own. Its report and dun's check of it arrive as a notice.%s",
			startedChild(got.Name, got.ID), id, eff, d.attempt, note), nil
	}
	return fmt.Sprintf("%s on step %s%s: a session of its own. Its report arrives as a notice; then check it and close the step "+
		"([x] with account: on step %s in $DUN_PLAN). Reach it with dunctl msg %s. Meanwhile do other work, or end your turn: its report wakes you.%s",
		startedChild(got.Name, got.ID), id, eff, id, got.ID, note), nil
}

// startedChild is how `dunctl agent run` says it started a child: "Started
// child <name> (<id>)", first in its answer, on a step or a brief. The
// desk no longer reads it: a sub-agent has no card of its own in its
// parent's chat (docs/product.md "The person works with plan nodes, asks,
// proposals and watches").
func startedChild(name, id string) string {
	return fmt.Sprintf("Started child %s (%s)", name, id)
}

// planFiles are the files: entries of pl's steps, each once, in plan order.
func planFiles(pl *taskgraph.Graph) []string {
	var out []string
	for _, n := range pl.Nodes {
		for _, f := range planfile.Files(n) {
			if !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out
}

// childWho is what a step's child runs on: asked, the model and provider
// sent to dund ("" the session's own); StepWho, the same named for the
// step's record (the session's model and provider where none was asked).
type childWho struct {
	StepWho
	ask struct{ Model, Provider string }
}

// childModel is the model a spawned child runs on, as the call's tier,
// model and provider and the step's effort resolve it (the child role,
// roles.go), and the effort it runs at. A move to a costlier model is
// dund's ask, the call returning "waiting on the person" at once
// (modelask.go); asker is the step's (StepAsker); a loop's firing refuses
// it.
func (h *Harness) childModel(ctx context.Context, stepEffort string, d stepDispatch, asker string) (childWho, error) {
	tier, prov, model, eff := h.spawnChoice(stepEffort, d)
	if tier == "" && eff != "" {
		tier, _, _ = parseScale(eff)
	}
	w := childWho{StepWho: StepWho{Model: h.cfg.Endpoint.Model, Provider: h.cfg.Provider, Tier: tier, Effort: eff}}
	if tier == "" && prov == "" && model == "" {
		return w, nil // the session's model, as dund gives it (the spawner's --model and --url)
	}
	role := h.resolver(ctx).Resolve(ChildRole(tier), RoleArg{Provider: prov, Model: model})
	if role.Model == "" || (role.Model == h.cfg.Endpoint.Model && (role.Provider == "" || role.Provider == h.cfg.Provider)) {
		return w, nil
	}
	if err := h.approveMove(ctx, moveReq{who: "The main agent", what: "a sub-agent", why: role.Note,
		provider: role.Provider, model: role.Model, spawn: true, asker: asker}); err != nil {
		return w, err
	}
	w.ask.Model, w.ask.Provider = role.Model, role.Provider
	w.Model = role.Model
	if role.Provider != "" {
		w.Provider = role.Provider
	}
	return w, nil
}

// stepEnded forgets step id's child and its owner line: dund stops the
// child once the line names it no more (stepChildSync). Its session
// stays: dunctl msg reaches it.
func (h *Harness) stepEnded(id string) *stepKid {
	r := h
	r.control.mu.Lock()
	k := r.control.steps[id]
	delete(r.control.steps, id)
	r.control.mu.Unlock()
	if k != nil {
		_ = r.planEdit(func(p *taskgraph.Graph) error {
			if n := p.Get(id); n != nil && n.Owner == childOwner(k.id) {
				n.Owner = ""
			}
			return nil
		})
	}
	return k
}

// stepRelease is a step closed or dropped: its child is forgotten, and
// dund stops it (its step left it). The closing worker stays on the step
// as worked by (in the form its owner line had it), so the step says who
// worked it after the owner is cleared. The answer's tail says so; ""
// when the step had no child.
func (h *Harness) stepRelease(id string) string {
	workedBy := ""
	if n := h.currentPlan().Get(id); n != nil && strings.HasPrefix(n.Owner, "child ") {
		workedBy = n.Owner // an in-process child: no stepKid names it
	}
	k := h.stepEnded(id)
	if k != nil {
		workedBy = childOwner(k.id)
	} else if workedBy == "" {
		return ""
	}
	_ = h.planEdit(func(p *taskgraph.Graph) error {
		if n := p.Get(id); n != nil {
			planfile.SetMeta(n, planfile.MetaWorkedBy, workedBy)
			// stepEnded clears the owner only for a stepKid; an
			// in-process child ("child N", no stepKid) leaves it.
			// The step is closed or dropped, so release it here.
			if n.Owner == workedBy {
				n.Owner = ""
			}
		}
		return nil
	})
	if k == nil {
		return ""
	}
	return fmt.Sprintf(" Its child %s (%s) stops: dund ends a step's child when its step leaves it. Its session stays (dunctl msg %s reaches it).", k.name, k.id, k.id)
}

// stepStop is `dunctl agent stop N`: the step's child is forgotten and
// dund stops it; the step stays [>], the parent's.
func (h *Harness) stepStop(id string) (string, error) {
	k := h.stepEnded(id)
	if k == nil {
		return "", fmt.Errorf("no child on step %s (dunctl agent run --step %s starts one)", id, id)
	}
	h.settlePlan()
	return fmt.Sprintf("Child %s (%s) on step %s stops: its step no longer names it, and dund ends it. Step %s stays as it is.", k.name, k.id, id, id), nil
}

// msgChild sends a step's child words by the one message verb, waking
// it; false when it could not be sent (said as an aside).
func (h *Harness) msgChild(k *stepKid, words string) bool {
	r := h
	if r.cfg.Peers == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), msgWait)
	defer cancel()
	if _, err := r.cfg.Peers.Send(ctx, 0, k.id, words, true); err != nil {
		r.AsideWith(fmt.Sprintf("[agents] child %s was not told: %v", k.name, err), AsideOpts{Key: "step-child-msg", Tag: "agents"})
		return false
	}
	return true
}

// StepReported is a step's child's settle report, as dund sent it
// (proto.PeerMsg.Step). A report from a child the step no longer names
// (it was stopped, or the step sent back) reaches the model as a plain
// message. Off the caller's goroutine: the check runs a command. item is
// dund's work item it is (items.go): committed by a mark when the join,
// the send-back or the critic's start is done, or with the message.
func (h *Harness) StepReported(from, fromName string, rep proto.StepReport, item string) {
	r := h
	n := r.currentPlan().Get(rep.Step)
	r.control.mu.Lock()
	k := r.control.steps[rep.Step]
	if k == nil {
		k = r.adoptKid(n, from, fromName)
	}
	if k != nil && k.id == from {
		k.running = false
	} else {
		k = nil
	}
	if k != nil {
		r.control.joining++ // its notice is to come: a driver waits for it
	}
	r.control.mu.Unlock()
	if k == nil {
		r.PeerMessageAs(from, fromName, nameOr(fromName, from)+" finished (step "+rep.Step+" is no longer its): "+rep.Reply, true, false, item)
		return
	}
	if !r.bg.Go(func() {
		defer RecoverSide("step_report")
		defer r.CommitItems(item)
		r.stepDone(rep.Step, k, rep)
	}) {
		r.control.mu.Lock()
		r.control.joining--
		r.control.mu.Unlock()
		r.CommitItems(item)
	}
}

// adoptKid is step n's child from, recorded again by a parent that
// restarted since it started it (control.steps is this process's): n is
// open and its owner line names from. nil: not its. control.mu held.
func (r *Harness) adoptKid(n *taskgraph.Node, from, fromName string) *stepKid {
	if n == nil || n.Status == taskgraph.Done || n.Status == taskgraph.Dropped || n.Owner != childOwner(from) {
		return nil
	}
	k := &stepKid{id: from, name: nameOr(fromName, from), running: true, at: time.Now()}
	r.control.steps[n.ID] = k
	return k
}

// noReport is how a step's child's turn ended without a report (docs/
// plan-format.md "A turn that ends without a report"): it failed (dund's
// Ended), its reply is empty, or its reply has no closing block. "" a
// report, or a turn that asked its parent (its report is the question).
func noReport(rep proto.StepReport) string {
	reply := strings.TrimSpace(rep.Reply)
	switch {
	case rep.Ended != "":
		return rep.Ended
	case rep.Run != nil && rep.Run.Asked:
		return ""
	case reply == "":
		return "its reply was empty"
	}
	if _, ok := parseStructured(reply); !ok {
		return "its reply has no closing block"
	}
	return ""
}

// stepDone is a step's child's report: checked, reviewed by a critic for
// a step with review: critic (critic.go), then stepJoin. A turn with no
// report sends the child back once (noReport); the next such turn goes to
// the parent as one, with rep.Ended set. control.joining was raised for it.
func (r *Harness) stepDone(step string, k *stepKid, rep proto.StepReport) {
	done := func() {
		r.control.mu.Lock()
		r.control.joining--
		r.control.mu.Unlock()
	}
	run := rep.Run
	if run == nil {
		run = &proto.StepRun{}
	}
	reply := strings.TrimSpace(rep.Reply)
	how := noReport(rep)
	if how != "" {
		r.control.mu.Lock()
		first := !k.nudged
		k.nudged, k.running = true, first
		r.control.mu.Unlock()
		if first && r.msgChild(k, fmt.Sprintf("[dun] Your turn ended without a report (%s). End your turn with your report on step %s: "+
			"its first line what was done and whether done when passed, or what is not done and why; then the closing block:\n%s\n"+
			"If something blocks you, say what in the report. If you need an answer, run dunctl ask \"<question>\" and end your turn.",
			how, step, structuredBlock)) {
			done()
			return
		}
		r.control.mu.Lock()
		k.running = false
		r.control.mu.Unlock()
		rep.Ended = how // to the parent as one: no check first, no critic
	}
	var extra string
	var back bool
	var pre *doneCheck
	if how == "" {
		extra, back, pre = r.checkBeforeDone(step, k, run)
	}
	if back {
		r.control.mu.Lock()
		k.passed = false
		r.control.mu.Unlock()
		done()
		return
	}
	reply += extra
	ws := r.Workspace()
	sr, _ := parseStructured(reply)
	files := map[string]bool{}
	var changed []string
	add := func(p string) {
		if p = strings.TrimSpace(p); p == "" {
			return
		}
		if filepath.IsAbs(p) {
			if rel, err := filepath.Rel(ws, p); err == nil && !strings.HasPrefix(rel, "..") {
				p = rel
			}
		}
		p = filepath.ToSlash(filepath.Clean(p))
		if !files[p] {
			files[p] = true
			changed = append(changed, p)
		}
	}
	for _, w := range run.Written {
		add(w)
	}
	for _, f := range sr.FilesChanged {
		add(f)
	}
	// A step for review: a critic reads the change before the join
	// (critic.go); its verdict resumes the report.
	verdict := ""
	if extra == "" && !run.Asked && how == "" {
		var held bool
		if held, verdict = r.criticStart(step, k, rep, reply, changed, pre); held {
			done()
			return
		}
	}
	r.stepJoin(step, k, rep, reply, changed, pre, verdict)
	done()
}

// stepJoin is the rest of a step's report once checked (and reviewed):
// recorded, saved, crossed with the other running steps, joined under
// conduct, then told to the model. verdict is the critic's line ("" no
// critic). The caller holds control.joining raised for it.
func (r *Harness) stepJoin(step string, k *stepKid, rep proto.StepReport, reply string, changed []string, pre *doneCheck, verdict string) {
	run := rep.Run
	if run == nil {
		run = &proto.StepRun{}
	}
	sr, _ := parseStructured(reply)
	// A file its brief listed, read while still at that hash, needed no
	// reread (step+notes+files): counted against the hash now.
	rereads := run.Rereads
	for _, f := range run.Read {
		if hash, ok := k.told[f]; ok && hash == fileHash(f) {
			rereads++
		}
	}
	cost := StepCost{Amount: run.Cost, Currency: run.Currency, Rounds: run.CostRounds}
	tokens := StepTokens{In: run.TokensIn, Cached: run.TokensCached, Out: run.TokensOut}
	var node *taskgraph.Node
	if pl := r.currentPlan(); pl != nil {
		node = pl.Get(step)
	}
	path := r.saveStepReport(step, reply)
	if rep.Ended != "" {
		// No report: its outcome's line says so, the desk's "Not done: …".
		_ = plansvc.WriteOutcome(r.planDir(), step, proto.StepOutcome{Summary: k.name + " ended its turn without a report: " + rep.Ended})
	}
	cross := r.crossWrite(step, k, changed, node)
	r.control.mu.Lock()
	st := r.stat(step)
	var sr2 *stepRun
	for _, x := range st.runs {
		if x.Session == k.id {
			sr2 = x
		}
	}
	if sr2 == nil { // a child from before this process (a resume)
		sr2 = &stepRun{Session: k.id, Attempt: len(st.runs) + 1, Started: k.at.UTC()}
		st.runs = append(st.runs, sr2)
	}
	sr2.Tokens, sr2.Rounds, sr2.Reads, sr2.Rereads = tokens, run.Rounds, run.Reads, rereads
	sr2.setCost(cost)
	sr2.FilesChanged = changed
	sr2.Deviations = append(append(sr.Deviations, st.crossed...), cross.devs...)
	st.crossed = nil
	sr2.Ended = time.Now().UTC()
	sr2.reportText = reply
	sr2.Report = path
	sr2.Summary = headLine(reply, 200)
	snap := *sr2
	r.control.mu.Unlock()
	r.stepNote(PlanStepNote{Kind: stepDone, Step: step, Session: k.id, Attempt: snap.Attempt, Context: snap.Context,
		Isolation: snap.Isolation, Tokens: snap.Tokens, Rounds: snap.Rounds, Reads: snap.Reads, Rereads: snap.Rereads,
		Who: StepWho{Model: snap.Model, Provider: snap.Provider, Tier: snap.Tier, Effort: snap.Effort}, Cost: cost,
		FilesChanged: changed, Deviations: snap.Deviations})
	body := r.stepReportBody(step, k, reply, path, rep.Ended)
	if verdict != "" {
		body += "\n" + verdict
	}
	r.control.mu.Lock()
	k.passed = pre != nil && pre.Problem == ""
	r.control.mu.Unlock()
	if !r.conductOn() {
		if len(snap.Deviations) > 0 {
			body += "\ndeviations: " + strings.Join(snap.Deviations, "; ")
		}
		r.notifyEnded(body + stepReportTail(step, k))
		return
	}
	jc := &joinCtx{r: r, step: step, node: node, run: &snap, report: reply, cross: cross, pre: pre}
	r.join(jc)
	if jc.check.Command != "" && jc.check.Exit != nil && *jc.check.Exit == 0 {
		r.control.mu.Lock()
		k.passed = true
		r.control.mu.Unlock()
	}
	r.notifyEnded(body + jc.notice())
	r.settlePlan()
}

// doneRetries is how many times a step's child is sent back to its step
// by its failing done-when check before its report goes anyway.
const doneRetries = 2

// checkBeforeDone runs step's done-when check before the child's report
// goes to the model; on a failure it sends the child back with the
// check's output (back), up to doneRetries times; then the report goes
// with the failure in it (extra). A child reported done while its check
// failed (a package that did not exist), and another ended mid-write
// (Carl 2026-12-15, i_1m9y3zg98ayyyngwwbqx6k). Only in the shared tree (a
// worktree's check is the join's, after the merge); not for a child that
// asked this turn (its report is the question), nor a step with no
// command in done when. ran is the check that ran (nil none): the join
// uses it, and runs no second one.
func (r *Harness) checkBeforeDone(step string, k *stepKid, run *proto.StepRun) (extra string, back bool, ran *doneCheck) {
	n := r.currentPlan().Get(step)
	if run.Asked || n == nil || planfile.CheckCommand(n.DoneWhen) == "" {
		return "", false, nil
	}
	if iso := planfile.Isolation(n); iso != "" && iso != ConductShared {
		return "", false, nil
	}
	c := r.runDoneCheck(context.Background(), n, checkTimeoutDefault())
	r.control.mu.Lock()
	if c.Problem == "" {
		k.sentBack = 0
		r.control.mu.Unlock()
		return "", false, &c
	}
	tries := k.sentBack
	if tries < doneRetries {
		k.sentBack++
		k.running = true
	} else {
		k.sentBack = 0
	}
	r.control.mu.Unlock()
	out := ""
	if c.Output != "" {
		out = "\n" + c.Output
	}
	if tries == doneRetries {
		return fmt.Sprintf("\n\n[dun] Step %s's done-when check still fails after %d tries: %s.%s", step, doneRetries, c.Problem, out), false, &c
	}
	if !r.msgChild(k, fmt.Sprintf("[dun] Before your report goes to your parent, dun ran step %s's done-when check: %s.%s\n\n"+
		"The step is not done. Fix what the check says and finish again; if it cannot pass, say why in your report.", step, c.Problem, out)) {
		r.control.mu.Lock()
		k.running = false
		r.control.mu.Unlock()
		return fmt.Sprintf("\n\n[dun] Step %s's done-when check fails: %s.%s", step, c.Problem, out), false, &c
	}
	return "", true, &c
}

// saveStepReport writes a step's child's whole report to the plan dir's
// <step>.report.md and sets the step's result: to it (an absolute path);
// "" when there is nothing to save.
func (r *Harness) saveStepReport(step, report string) string {
	if report == "" {
		return ""
	}
	abs := r.reportPath(step)
	if writePlanFile(abs, report+"\n") != nil {
		return ""
	}
	// Its outcome beside it, a new report's: its line; its check comes at the join (noteCheck).
	_ = plansvc.WriteOutcome(r.planDir(), step, proto.StepOutcome{Summary: plansvc.ReportSummary(report)})
	_ = r.planEdit(func(p *taskgraph.Graph) error {
		if n := p.Get(step); n != nil {
			n.Result = abs
		}
		return nil
	})
	return abs
}

// noteCheck keeps done when's check c in step's outcome
// (plansvc.WriteOutcome), for the listing: a command's exit, or "no
// check" (Command "") when done when names none. A command that did not
// run (no exit) changes nothing.
func (r *Harness) noteCheck(step string, c stepCheck) {
	if c.Command != "" && c.Exit == nil {
		return
	}
	pc := &proto.StepCheck{Command: c.Command, OK: c.OK}
	if c.Exit != nil {
		pc.Exit = *c.Exit
	}
	o, _ := plansvc.ReadOutcome(r.planDir(), step)
	o.Check = pc
	_ = plansvc.WriteOutcome(r.planDir(), step, o)
}

// noteClosed completes step's outcome at its close: a step with no
// report's line is the close's account; with no check recorded, its
// last check (a close's, a join's), else "no check" when done when names
// no command. A step every check of which ran elsewhere keeps what it has.
func (r *Harness) noteClosed(step string) {
	o, _ := plansvc.ReadOutcome(r.planDir(), step)
	n := r.currentPlan().Get(step)
	if o.Summary == "" && n != nil {
		o.Summary = plansvc.ReportSummary(n.Account)
	}
	if o.Check == nil {
		r.control.mu.Lock()
		c := r.stat(step).check
		r.control.mu.Unlock()
		switch {
		case c != nil && c.Exit != nil:
			o.Check = &proto.StepCheck{Command: c.Command, Exit: *c.Exit, OK: c.OK}
		case c != nil && c.Command == "", c == nil && n != nil && planfile.CheckCommand(n.DoneWhen) == "":
			o.Check = &proto.StepCheck{} // done when names no command: no check
		}
	}
	_ = plansvc.WriteOutcome(r.planDir(), step, o)
}

// stepReportBody is a step's child's report as the model reads it: its
// short form, the saved report's path and the step's done when.
func (r *Harness) stepReportBody(step string, k *stepKid, report, path, ended string) string {
	var b strings.Builder
	if ended != "" {
		fmt.Fprintf(&b, "step %s: child %s (%s) ended its turn without a report (%s), after %s. "+
			"Its step is open and yours to check: close it, send it back, or dunctl msg %s \"…\" asks it again.", step, k.name, k.id, ended, roundDur(time.Since(k.at)), k.id)
		if report != "" {
			b.WriteString("\nIts last words: " + shortReport(report))
			if path != "" {
				b.WriteString("\nThe whole reply: " + path + ".")
			}
		}
		if n := r.currentPlan().Get(step); n != nil && n.DoneWhen != "" {
			b.WriteString("\ndone when: " + n.DoneWhen)
		}
		return b.String()
	}
	fmt.Fprintf(&b, "step %s: child %s (%s) done after %s: ", step, k.name, k.id, roundDur(time.Since(k.at)))
	switch {
	case report == "":
		b.WriteString("(no report: it ended without a final message; dunctl msg " + k.id + " \"…\" asks it)")
	case path != "":
		b.WriteString(shortReport(report) + "\nThe whole report: " + path + " (the step's result).")
	default:
		b.WriteString(shortReport(report))
	}
	if n := r.currentPlan().Get(step); n != nil && n.DoneWhen != "" {
		b.WriteString("\ndone when: " + n.DoneWhen)
	}
	return b.String()
}

// stepReportTail is how to close the step after a report (conduct says it
// after the join instead).
func stepReportTail(step string, k *stepKid) string {
	return "\nCheck it against done when, then close the step: [x] with account: on step " + step + " in $DUN_PLAN " +
		"(or dunctl msg " + k.id + " \"…\" for more; dunctl agent stop " + step + " ends the child)."
}

// crossHit is a report's writes into another running step's files:.
type crossHit struct {
	problems, devs []string
}

// crossWrite: step's child changed files outside its step's files:, and
// one is in another running step's files: a deviation for both. The
// other step's child is told now, by the one message verb ("re-read
// <file>: step <step> wrote it"), and its run records the deviation; the
// join (or the report's notice) names it for this one.
func (r *Harness) crossWrite(step string, k *stepKid, changed []string, n *taskgraph.Node) crossHit {
	var hit crossHit
	if n == nil {
		return hit
	}
	scope := planfile.Files(n)
	if len(scope) == 0 {
		return hit
	}
	pl := r.currentPlan()
	for _, f := range changed {
		if inScope(f, scope) {
			continue
		}
		for _, o := range pl.Nodes {
			if o.ID == step {
				continue
			}
			ok := r.kidOn(o.ID)
			if ok == nil {
				continue
			}
			theirs := planfile.Files(o)
			if len(theirs) == 0 || !inScope(f, theirs) {
				continue
			}
			hit.problems = append(hit.problems, fmt.Sprintf("changed %s, which is in step %s's files (worked at the same time)", f, o.ID))
			hit.devs = append(hit.devs, fmt.Sprintf("changed %s, in step %s's files", f, o.ID))
			r.control.mu.Lock()
			st, dev := r.stat(o.ID), "step "+step+"'s child changed "+f+", in this step's files"
			if !slices.Contains(st.crossed, dev) {
				st.crossed = append(st.crossed, dev)
			}
			r.control.mu.Unlock()
			r.msgChild(ok, fmt.Sprintf("[conduct] re-read %s: step %s wrote it, and it is in your step's files. Read it again before you change it, "+
				"and name it in your report's deviations.", f, step))
		}
	}
	return hit
}

// StepRun is this session's run as a step's child (Config.StepOf), for its
// turn's end (proto.Done.Step); nil for any other session. Asked is the
// last turn's: read once.
func (h *Harness) StepRun() *proto.StepRun {
	t := h.stepTrack
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	out := &proto.StepRun{TokensIn: t.usage.Processed, TokensCached: t.usage.Cached, TokensOut: t.usage.Generated,
		Rounds: t.rounds, Reads: t.reads, Rereads: t.rereads, Written: slices.Clone(t.written), Asked: t.asked}
	for f := range t.seen {
		out.Read = append(out.Read, f)
	}
	slices.Sort(out.Read)
	c := t.stepCost()
	out.Cost, out.Currency, out.CostRounds = c.Amount, c.Currency, c.Rounds
	t.asked = false
	return out
}
