package dund

import (
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// A brief's child (6c; docs/sessions.md "Sub-agents", "The queue";
// docs/notes/coordinators-and-asks.md): `dunctl agent run --brief` asks
// for a spawned session by the one spawn request (PlanSpawnReq.Brief).
// dund registers it as it does a plan owner (spawnOwner): an id of its
// own (newOwnerFile), SpawnedBy, its grant, a slot in the one queue. What
// differs:
//
//   - Its first command is its brief, nothing else (no plan-owner, no
//     until): the brief is its whole first message.
//   - Its start settings (childRec) are flags dund adds at each start
//     (spawnArgs), as the grant's new flags are: an older dund, which reads
//     no Child, starts it without them, on its spawner's model.
//   - Its turn's end is its report: dund sends its last reply to its
//     spawner by the one message verb (PeerSend), "<child> finished: …"
//     (settleReport). An engine's exit is no report.
//   - The queue does not hold it by the folder lock (OwnerNow.Beside): it
//     works beside its spawner, as an in-process child did. agents.max
//     caps one spawner's children running at once.
//
// A step's child (6d; docs/sessions.md "Plan hand-off and conductor") is a
// brief's child with Step set: the spawner's step it works, `S#N`. Its
// engine counts its run (--step-of; proto.StepRun on its Done), its
// settle report carries the run (proto.StepReport), and it is stopped when
// its step leaves it, read from its spawner's plan event (stepChildSync).

// childRec is a brief's child's start settings, kept in the registry
// (record.Child): flags at each start (flags). Nil: not a brief's child.
type childRec struct {
	// Effort is the call's effort on the scale ("" the saved /effort).
	Effort string `json:"effort,omitempty"`
	// Skills are the skills it starts wearing.
	Skills []string `json:"skills,omitempty"`
	// Rules: "workspace" loads its folder's rules files; "" leaves them
	// out (its brief names them).
	Rules string `json:"rules,omitempty"`
	// Step is the spawner's step it works, `S#N` (6d): "" a brief's child.
	// Owned: its spawner's plan has named it the step's owner ("child
	// <id>"); from then on an owner line that does not name it stops it.
	// Ended: dund stopped it because its step left it (stepChildSync).
	Step  string `json:"step,omitempty"`
	Owned bool   `json:"owned,omitempty"`
	Ended bool   `json:"ended,omitempty"`
	// Subject (6e; subject.go) is what a discussion or an artifact chat is
	// of, as its spawner keys it (proto.PlanSpawnReq.Subject): "" neither.
	// The engine gets it as --subject <spawner>#<key>. BriefFile is a
	// discussion's brief, its system prompt (--brief-file). Ending: its
	// spawner ended it with a report owed: its next turn's end is the
	// report, then it is Ended.
	Subject   string `json:"subject,omitempty"`
	BriefFile string `json:"brief_file,omitempty"`
	Ending    bool   `json:"ending,omitempty"`
	// Act is the key of dund's act it was spawned for (acts.go,
	// proto.Act.Key): "" none. A restart finds the act's child by it.
	Act string `json:"act,omitempty"`
}

// discussion: c is a discussion's (its Subject a discussion key).
func (c *childRec) discussion() bool { return c != nil && proto.IsDiscussion(c.Subject) }

// flags are c's engine flags; spawner is its SpawnedBy.
func (c *childRec) flags(spawner string) []string {
	if c == nil {
		return nil
	}
	var out []string
	if c.Subject != "" {
		out = append(out, "--subject", spawner+"#"+c.Subject)
	}
	if c.BriefFile != "" {
		out = append(out, "--brief-file", c.BriefFile)
	}
	if c.Effort != "" {
		out = append(out, "--effort", c.Effort)
	}
	if len(c.Skills) > 0 {
		out = append(out, "--skill", strings.Join(c.Skills, ","))
	}
	if c.Rules != "workspace" {
		out = append(out, "--workspace-rules=off")
	}
	if c.Step != "" {
		out = append(out, "--step-of", c.Step)
	}
	return out
}

// stepOfSpawner checks a step's child's spawn: Step names a step of the
// spawner's own plan (one dot: a session gives only its own steps), and
// the child has a brief.
func stepOfSpawner(spawner string, req *proto.PlanSpawnReq) error {
	if strings.TrimSpace(req.Step) == "" {
		return nil
	}
	a, err := proto.ParseAddress(req.Step)
	switch {
	case err != nil:
		return fmt.Errorf("plan_spawn: step %q: %w", req.Step, err)
	case a.Step == "" || a.PlanID() != spawner:
		return fmt.Errorf("plan_spawn: step %q: a step's child works a step of its spawner's plan (%s#<step>)", req.Step, spawner)
	case strings.TrimSpace(req.Brief) == "":
		return errors.New("plan_spawn: a step's child needs its brief")
	}
	return nil
}

// briefChild: ses is a brief's child. Takes actMu.
func (ses *session) briefChild() bool {
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return ses.child != nil
}

// providerArgs is the --url of a saved provider req names ("" none).
func providerArgs(provider string) ([]string, error) {
	if provider = strings.TrimSpace(provider); provider == "" {
		return nil, nil
	}
	p, ok := dunconfig.LoadConfig().Named(provider)
	if !ok {
		return nil, fmt.Errorf("plan_spawn: no saved provider %q", provider)
	}
	return []string{"--url", p.URL}, nil
}

// agentsMax is agents.max now: one session's children running at once
// (config.json's nudges and the env; harness.AgentsMax). Tests swap it.
var agentsMax = func() int { return harness.AgentsMax(dunconfig.LoadConfig().Nudges, os.Getenv) }

// noteReply keeps a brief's child's last reply, for its report. actMu
// held (track).
func (ses *session) noteReply(m *proto.Message) {
	if ses.child != nil && m.Role == "assistant" && strings.TrimSpace(m.Content) != "" {
		ses.lastReply = m.Content
	}
}

// noteSettle is a brief's child's turn end: its report goes to its
// spawner, off the event reader. An interrupted turn is no report: the
// person (or its spawner) stopped it, and says what next. actMu held.
func (ses *session) noteSettle(d *proto.Done) {
	if ses.child == nil || ses.child.Ended || ses.spawnedBy == "" || ses.spawnedBy == plansvc.Person || d.Reason == "interrupted" {
		return
	}
	reply, to := ses.lastReply, ses.spawnedBy
	ses.lastReply = ""
	if ses.child.discussion() {
		// A discussion's turns are the person's: only the turn after its
		// end reports (subject.go endSubject).
		if !ses.child.Ending {
			return
		}
		ses.child.Ending, ses.child.Ended = false, true
		ses.reporting++
		if !ses.svc.bg.Go(func() {
			ses.svc.settleReport(ses, to, reply, nil, "")
			ses.svc.subjectEnded(ses, "its discussion ended")
		}) {
			ses.reporting--
		}
		return
	}
	var rep *proto.StepReport
	if a, err := proto.ParseAddress(ses.child.Step); err == nil && a.Step != "" {
		rep = &proto.StepReport{Step: a.Step, Reply: strings.TrimSpace(reply), Run: d.Step}
	}
	// On its way from here until written to its spawner: a tree with a
	// report in flight is not settled (clientrun.go).
	ses.reporting++
	if !ses.svc.bg.Go(func() { ses.svc.settleReport(ses, to, reply, rep, "") }) {
		ses.reporting--
	}
}

// noteFailed is a brief's child's turn that ended on an error (max
// rounds, the endpoint's retries spent, the run's time limit): no report.
// Its spawner is told, as of a report, so nothing waits on a parent that
// was never told (Carl's beta 2026-12-30; docs/plan-format.md "A turn
// that ends without a report"). A step's child's goes as its report with
// Ended set: its spawner re-asks it once, then tells its model. A
// discussion's turns are the person's: nothing. actMu held.
func (ses *session) noteFailed(e *proto.Error) {
	if ses.child == nil || ses.child.Ended || ses.child.discussion() || ses.spawnedBy == "" || ses.spawnedBy == plansvc.Person {
		return
	}
	first, _, _ := strings.Cut(strings.TrimSpace(e.Error), "\n")
	how := "its turn failed: " + clipLine(first, 200)
	to := ses.spawnedBy
	ses.lastReply = "" // a reply from before this turn is not its report
	var rep *proto.StepReport
	if a, err := proto.ParseAddress(ses.child.Step); err == nil && a.Step != "" {
		rep = &proto.StepReport{Step: a.Step, Ended: how}
	}
	ses.reporting++
	if !ses.svc.bg.Go(func() { ses.svc.settleReport(ses, to, "", rep, how) }) {
		ses.reporting--
	}
}

// settleReport sends a brief's child's last reply to its spawner by the
// one message verb, waking it; a step's child's carries its run (rep).
// ended is how a turn with no report ended ("" a turn that ended on its
// own): the spawner reads that instead of a reply.
func (s *Service) settleReport(ses *session, to, reply string, rep *proto.StepReport, ended string) {
	name := nameOr(s.sessionNames(ses.owner)[ses.id], ses.id)
	if strings.TrimSpace(reply) == "" {
		reply = "(no reply)"
	}
	text := settleText(name, reply)
	if ended != "" {
		reply = "(no report: " + ended + ")"
		text = name + " ended its turn without a report: " + ended
	}
	first, _, _ := strings.Cut(strings.TrimSpace(reply), "\n")
	ses.actMu.Lock()
	ses.lastReport = clipLine(first, 200) // dunctl q's report line (sessionFacts)
	ses.actMu.Unlock()
	m := message{from: ses.id, fromName: name, src: ses, to: to, text: text, wake: true, step: rep}
	if _, err := s.deliver(ses.owner, m); err != nil {
		log.Printf("dund: %s's report to %s: %v", ses.id, to, err)
	} else {
		log.Printf("dund: report: %s -> %s delivered", ses.id, to)
	}
	// Written to the spawner's engine (its unread message now, write) or
	// queued for it (its queued commands), or lost and logged: no longer
	// in flight.
	ses.actMu.Lock()
	ses.reporting--
	ses.actMu.Unlock()
	s.treeChanged(ses)
}

// stepChildSync stops each step's child of spawner whose step has left
// it, read from the spawner's plan event (rows): the step is done,
// dropped or gone, or its owner line, which named the child, names it no
// more (the spawner stopped it, sent the step back, or gave it to
// another). Off the event reader. A stopped child keeps its transcript and
// row; its queued commands are dropped, so no slot starts it again.
func (s *Service) stepChildSync(spawner string, rows []proto.PlanNode) {
	byID := make(map[string]proto.PlanNode, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	changed := false
	for _, c := range s.children(spawner) {
		c.actMu.Lock()
		rec := c.child
		var step string
		if rec != nil && !rec.Ended {
			if a, err := proto.ParseAddress(rec.Step); err == nil && a.PlanID() == spawner {
				step = a.Step
			}
		}
		why := ""
		if step != "" {
			r, ok := byID[step]
			mine := r.Owner == "child "+c.id
			switch {
			case !ok:
				why = "its step " + step + " is gone from the plan"
			case r.Status == "done" || r.Status == "dropped":
				why = "its step " + step + " is " + r.Status
			case mine && !rec.Owned:
				rec.Owned, changed = true, true
			case !mine && rec.Owned:
				why = "its step " + step + " is no longer its (owner: " + nameOr(r.Owner, "none") + ")"
			}
			if why != "" {
				rec.Ended, changed = true, true
			}
		}
		c.actMu.Unlock()
		if why == "" {
			continue
		}
		s.stopStepChild(c, why)
	}
	if changed {
		if err := s.saveRegistry(); err != nil {
			log.Printf("dund: registry: %v", err)
		}
	}
}

// stopStepChild stops c, a step's child whose step left it: its queued
// commands go, it leaves the queue, and a running engine is stopped.
func (s *Service) stopStepChild(c *session, why string) {
	c.actMu.Lock()
	c.queued = nil
	c.actMu.Unlock()
	s.plans.Forget(c.id)
	c.log.Append(proto.NewEvent(&proto.EngineState{State: "stopping", Reason: "stopped by dund: " + why}))
	c.stop()
}

// settleText is a child's report as its spawner reads it.
func settleText(name, reply string) string { return name + " finished: " + strings.TrimSpace(reply) }

// ── the tree ───────────────────────────────────────────────────────────

// children is every session ses's id spawned, directly.
func (s *Service) children(id string) []*session {
	var out []*session
	for _, c := range s.all() {
		if c.spawner() == id {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b *session) int { return strings.Compare(a.id, b.id) })
	return out
}

// descendants is every session under id by SpawnedBy, deepest first (a
// cascade stops a child before its parent), bounded by maxGrantChain.
func (s *Service) descendants(id string) []*session {
	var out []*session
	var walk func(id string, depth int)
	walk = func(id string, depth int) {
		if depth >= maxGrantChain {
			return
		}
		for _, c := range s.children(id) {
			walk(c.id, depth+1)
			out = append(out, c)
		}
	}
	walk(id, 0)
	return out
}

// treeRoot is the root of id's tree by SpawnedBy: the first session up
// its chain that no session spawned.
func (s *Service) treeRoot(id string) string {
	for range maxGrantChain {
		up := s.parentOf(id)
		if up == "" || up == plansvc.Person || s.byID(up) == nil {
			return id
		}
		id = up
	}
	return id
}

// ── the budget over the subtree ────────────────────────────────────────

// subtreeSpent is the spend of id and every session under it, as their
// engines last reported it: summed from the sessions now, never stored.
func (s *Service) subtreeSpent(id string) float64 {
	sum := 0.0
	for _, ses := range append(s.descendants(id), s.byID(id)) {
		if ses == nil {
			continue
		}
		ses.actMu.Lock()
		if ses.spend.Spent != nil {
			sum += *ses.spend.Spent
		}
		ses.actMu.Unlock()
	}
	return sum
}

// underSpent is the spend of every session under id, as their engines
// last reported it; known false when none reported one (tree_spend).
func (s *Service) underSpent(id string) (sum float64, known bool) {
	for _, ses := range s.descendants(id) {
		ses.actMu.Lock()
		if ses.spend.Spent != nil {
			sum, known = sum+*ses.spend.Spent, true
		}
		ses.actMu.Unlock()
	}
	return sum, known
}

// budgetAbove is the first session at or up id's chain whose budget its
// subtree's spend has reached, or that is paused at it; nil none.
func (s *Service) budgetAbove(id string) *session {
	for range maxGrantChain {
		ses := s.byID(id)
		if ses == nil {
			return nil
		}
		ses.actMu.Lock()
		b, up := ses.spend, ses.spawnedBy
		ses.actMu.Unlock()
		if b.Paused != "" || (b.Limit > 0 && !b.Once && s.subtreeSpent(id) >= b.Limit) {
			return ses
		}
		if up == "" || up == plansvc.Person {
			return nil
		}
		id = up
	}
	return nil
}

// budgetCheckUp trips the budget of ses and of each session up its
// chain whose subtree's spend reached it: a child's spend counts against
// its spawner's budget too. Off the event reader (it takes each
// session's actMu in turn).
func (s *Service) budgetCheckUp(ses *session) {
	for up := ses.id; up != "" && up != plansvc.Person; {
		p := s.byID(up)
		if p == nil {
			return
		}
		sum := s.subtreeSpent(up)
		p.actMu.Lock()
		trip := !p.tripping && p.spend.Over(sum)
		if trip {
			p.tripping = true
		}
		next := p.spawnedBy
		paused, once := p.spend.Paused, p.spend.Once
		p.actMu.Unlock()
		if trip {
			if budgetTrace != nil {
				budgetTrace("checkUp-trip", p.id, paused, once, sum)
			}
			s.budgetTrip(p)
		}
		up = next
	}
}

// errBudgetSpent refuses a spawn under a budget its subtree has spent,
// or under a session the person stopped (stoptree.go errStopped).
func errBudgetSpent(ses *session) error {
	ses.actMu.Lock()
	stopped := ses.spend.Paused == plansvc.PausedStopped
	ses.actMu.Unlock()
	if stopped {
		return errStopped(ses.id)
	}
	return fmt.Errorf("plan_spawn: session %s's budget is spent by its tree (its own spend and its children's): no new session starts under it; the person decides (its budget ask)", ses.id)
}
