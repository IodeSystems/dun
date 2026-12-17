package dund

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Asks on plan steps, dund's half (harness/planask.go; docs/sessions.md
// "Asks on plan steps"). The store and the answer's flow are plansvc's
// (Asks): each open ask, keyed by session and step, in <dir>/plan-asks.json,
// outliving the engine, dropped once its step moves on (plansvc.StillOpen)
// as dund lists, or with its forgotten session. dund gives the plans (read
// from each session's sidecar), the delivery (session.send, which starts an
// engine asleep: planHost.WriteCommands), and the discussion's session
// (PlanFork: Create on the forked transcript).

// errNoAsk: the ask was answered or cancelled already.
var errNoAsk = plansvc.ErrNoAsk

// planDirOf is a session's plan dir (harness planDir).
func planDirOf(workspace, id string) string {
	return strings.TrimSuffix(harness.SessionFile(workspace, id), ".jsonl") + ".plan"
}

// askRoots are where a session's ask files may be: its folder and its plan
// dir, as dund knows them (not as the engine says).
func askRoots(workspace, id string) []string {
	return plansvc.Roots(workspace, planDirOf(workspace, id))
}

// planAsk keeps an engine's ask on a step of its session's plan, and the
// conversation at it (its discussion is forked from there).
func (s *Service) planAsk(from *session, ask *proto.StepAsk) (proto.PeerReply, error) {
	a, err := plansvc.Engine(ask, from.id, askRoots(from.workspace, from.id), time.Now())
	if err != nil {
		return proto.PeerReply{}, err
	}
	kept := s.asks.Put(from.owner, a)
	s.asks.KeepTranscript(kept.ID, harness.SessionFile(from.workspace, from.id))
	return proto.PeerReply{ID: kept.ID}, nil
}

// statusWord is a step's status as the clients name it.
func statusWord(st taskgraph.Status) string {
	switch st {
	case taskgraph.Doing:
		return "doing"
	case taskgraph.Done:
		return "done"
	case taskgraph.Blocked:
		return "blocked"
	case taskgraph.Dropped:
		return "dropped"
	}
	return "todo"
}

// queuedPlan is the plan waiting in an owner's queue (its plan-import,
// not yet sent): what the plan list shows of an owner queued from its
// spawn.
func (ses *session) queuedPlan() (taskgraph.Graph, bool) {
	ses.actMu.Lock()
	q := slices.Clone(ses.queued)
	ses.actMu.Unlock()
	text, ok := plansvc.QueuedPlan(q)
	if !ok {
		return taskgraph.Graph{}, false
	}
	if g, _, probs := planfile.ParsePreamble(text); g != nil && len(probs) == 0 {
		return *g, true
	}
	return taskgraph.Graph{}, false
}

// PlanList is principal's open plans and their open asks (proto.PlanList).
// An ask no longer open (plansvc.StillOpen) is dropped here.
func (s *Service) PlanList(principal string) proto.PlanListing {
	out := proto.PlanListing{Plans: []proto.OpenPlan{}, Asks: []proto.StepAsk{}}
	names := s.sessionNames(principal)
	type planOf struct {
		ses    *session
		g      taskgraph.Graph
		ok     bool
		at     time.Time
		paused string
	}
	plans := map[string]*planOf{}
	var mine []*session
	for _, ses := range s.all() {
		if !ses.isMember(principal) {
			continue
		}
		mine = append(mine, ses)
		f := harness.SessionFile(ses.workspace, ses.id)
		p := &planOf{ses: ses}
		p.g, p.ok = harness.PlanOf(f)
		if !p.ok { // an owner queued before its plan reached it
			p.g, p.ok = ses.queuedPlan()
		}
		if st, err := os.Stat(harness.PlanFile(f)); err == nil {
			p.at = st.ModTime()
		}
		ses.actMu.Lock()
		p.paused = ses.spend.Paused
		ses.actMu.Unlock()
		plans[ses.id] = p
	}
	all := map[string]bool{}
	for _, ses := range s.all() {
		all[ses.id] = true
	}
	s.asks.Drop(func(r plansvc.Rec) bool {
		v := plansvc.PlanView{Known: all[r.Session]}
		if p := plans[r.Session]; p != nil {
			v.Mine, v.Paused = true, p.paused
			if p.ok {
				v.Graph = &p.g
			}
		}
		return !plansvc.StillOpen(r, v)
	})
	byStep := map[string]map[string]string{} // session -> step -> kind
	for _, r := range s.asks.All() {
		if r.Owner != principal || plans[r.Session] == nil {
			continue
		}
		if byStep[r.Session] == nil {
			byStep[r.Session] = map[string]string{}
		}
		byStep[r.Session][r.Step] = r.Kind
		out.Asks = append(out.Asks, s.asks.Shown(r))
	}
	for _, ses := range mine {
		p := plans[ses.id]
		if !p.ok || len(p.g.Nodes) == 0 {
			continue
		}
		ses.actMu.Lock()
		by := ses.spawnedBy
		ses.actMu.Unlock()
		op := proto.OpenPlan{Session: ses.id, Name: names[ses.id], Workspace: ses.workspace, SpawnedBy: by, Goal: p.g.Goal,
			Total: len(p.g.Nodes), Asks: len(byStep[ses.id])}
		if by != "" && by != proto.PlanOwnerOf {
			op.SpawnedByName = names[by]
			if o := plans[by]; o != nil {
				op.SpawnedByWorkspace = o.ses.workspace
			}
		}
		if !p.at.IsZero() {
			op.At = p.at.UTC().Format(time.RFC3339)
		}
		if by != "" {
			ses.actMu.Lock()
			b := ses.spend
			ses.actMu.Unlock()
			op.Paused, op.Budget, op.SpendUnknown = b.Paused, b.Limit, b.SpendUnknown
			if b.Spent != nil {
				v := *b.Spent
				op.Spend = &v
			}
			op.Queued = op.Paused == "" && s.planQueued(ses.id)
		}
		for _, n := range p.g.Nodes {
			if n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
				op.Closed++
			}
			st := proto.OpenPlanStep{ID: n.ID, Title: n.Title, Status: statusWord(n.Status), Needs: slices.Clone(n.Needs),
				Owner: n.Owner, Ask: byStep[ses.id][n.ID]}
			if n.Status == taskgraph.Blocked {
				st.BlockedBy, st.ReadyWhen, st.Reason = planfile.BlockedBy(n), planfile.ReadyWhen(n), n.Why
			}
			st.DoneWhen, st.Body, st.Files, st.Result = n.DoneWhen, n.Details, planfile.Files(n), n.Result
			st.XNeeds = openXNeeds(n)
			if !strings.HasPrefix(st.Owner, "child ") {
				st.Owner = "" // the parent's own marks are bookkeeping
			}
			op.Steps = append(op.Steps, st)
		}
		if op.Closed == op.Total {
			continue // done: not an open plan
		}
		op.WaitingOn = plansvc.WaitingOn(&p.g)
		op.Tracked = plansvc.Tracked(&p.g, plansvc.TrackOpts{Plan: ses.id, Asks: byStep[ses.id], Scheduled: s.scheduledIdle})
		out.Plans = append(out.Plans, op)
	}
	plansvc.NestTracked(out.Plans)
	sort.SliceStable(out.Plans, func(i, j int) bool {
		a, b := out.Plans[i], out.Plans[j]
		if (a.Asks > 0) != (b.Asks > 0) {
			return a.Asks > 0
		}
		return a.At > b.At
	})
	sort.SliceStable(out.Asks, func(i, j int) bool { return out.Asks[i].At > out.Asks[j].At })
	return out
}

// scheduledIdle reports whether session id waits on something scheduled
// into it (a message or a loop) with nothing running: a tracked step it
// works is the schedule's move then (proto.MoveScheduled).
func (s *Service) scheduledIdle(id string) bool {
	if s.sched == nil || !s.sched.has(id) {
		return false
	}
	ses := s.byID(id)
	if ses == nil {
		return false
	}
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return !ses.occupied()
}

// ── the discussion: a fork of the owner at the ask ───────────────────

// PlanFork is the discussion of principal's ask id: the session forked
// from its owner at the ask, working in the ask's working copy, made on
// first asking. The working copy and the forked transcript are
// plansvc's; the session is dund's to create. dund confines nothing
// itself: it writes the fork's sidecar (proto.AskForkState), and the
// fork's engine holds it to its folder and to the person's word
// (harness/askfork.go).
func (s *Service) PlanFork(principal, id string) (proto.PlanForked, error) {
	s.PlanList(principal) // drops an ask whose step moved on
	r, ok := s.asks.Get(principal, id)
	if !ok {
		return proto.PlanForked{}, errNoAsk
	}
	if err := plansvc.Forkable(r); err != nil {
		return proto.PlanForked{}, err
	}
	names := s.sessionNames(principal)
	if r.Fork != "" {
		if f, err := s.Get(principal, r.Fork); err == nil {
			return proto.PlanForked{Session: f.id, Name: names[f.id], Workspace: f.workspace}, nil
		}
	}
	owner, err := s.Get(principal, r.Session)
	if err != nil {
		return proto.PlanForked{}, errNoAsk
	}
	work := s.asks.WorkDir(r.ID)
	if err := plansvc.WorkCopy(r, work); err != nil {
		return proto.PlanForked{}, fmt.Errorf("the ask's working copy: %w", err)
	}
	file, fid := harness.NewSessionFile(work)
	st := proto.AskForkState{Ask: r.ID, Owner: r.Session, Step: r.Step, Work: work}
	if err := plansvc.ForkTranscript(s.asks.Transcript(r.ID), file, harness.AskForkBrief(st, r.Question)); err != nil {
		_ = os.Remove(file)
		return proto.PlanForked{}, fmt.Errorf("forking the conversation: %w", err)
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := writeFileAtomic(harness.AskForkFile(file), b); err != nil {
		return proto.PlanForked{}, err
	}
	var args []string
	for _, name := range []string{"--model", "--url", "--data"} {
		args = append(args, copyFlag(owner.args, name)...)
	}
	sid, err := s.Create(principal, work, args, fid)
	if err != nil {
		return proto.PlanForked{}, err
	}
	s.asks.Forked(r.ID, sid, work)
	return proto.PlanForked{Session: sid, Name: s.sessionNames(principal)[sid], Workspace: work}, nil
}

// ── the answer ─────────────────────────────────────────────────────────

// PlanAnswer delivers the person's answer to their ask p.ID (plansvc's
// Asks.Answer): the control that records it and unblocks the step, then
// the message that tells the model, through send. A budget ask's answer is
// dund's to act on (budgetAnswer). Dry: what it would send, nothing sent.
func (s *Service) PlanAnswer(principal string, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	s.PlanList(principal) // the step must still wait on it: PlanList drops what does not
	r, ok := s.asks.Get(principal, p.ID)
	if !ok {
		return proto.PlanAnswered{}, errNoAsk
	}
	if r.Budget {
		return s.budgetAnswer(principal, r, p)
	}
	if _, err := s.Get(principal, r.Session); err != nil {
		return proto.PlanAnswered{}, errNoAsk
	}
	return s.asks.Answer(principal, r, p, plansvc.AnswerTo{
		Writer: planHost{s},
		PlanDir: func(id string) string {
			if ses, err := s.Get(principal, id); err == nil {
				return planDirOf(ses.workspace, ses.id)
			}
			return ""
		},
		Name: func(id string) string { return s.sessionNames(principal)[id] },
		TellFork: func(fork, text string) {
			if f, err := s.Get(principal, fork); err == nil {
				_ = f.sendIfRunning(proto.NewCommand("", &proto.ServiceNotice{Quiet: true, Text: text}))
			}
		},
	})
}

// planAnswerPeer is a discussion fork's answer (dunctl plan answer, which
// the person confirmed in the fork): it answers the fork's own ask only.
func (s *Service) planAnswerPeer(from *session, p *proto.PlanAnswer) (proto.PeerReply, error) {
	if p == nil {
		return proto.PeerReply{}, errors.New("plan_answer: no answer")
	}
	if r, ok := s.asks.OfFork(from.owner, from.id); ok {
		if err := ForkMayAnswer(r.StepAsk, *p); err != nil {
			return proto.PeerReply{}, err
		}
		a := *p
		a.ID = r.ID
		got, err := s.PlanAnswer(from.owner, a)
		return proto.PeerReply{Sent: got.Sent}, err
	}
	return proto.PeerReply{}, errors.New("the ask is closed: it was answered, or its step moved on. Nothing to send")
}

// errAgentApproves refuses an agent's approval of an outbox item: what goes
// out as the person is approved by the person, in the desk, never on an
// agent's word, not even one the person confirmed in a discussion (the
// approval is also what the publish gate checks, and only the gateway
// records it).
var errAgentApproves = errors.New("an outbox item is approved by the person, in the desk's Outbox, never from a discussion: " +
	"revise it here if they want a change, and they approve it there")

// ForkMayAnswer refuses what a discussion fork may not send for its ask:
// an outbox item's approval (a rejection is the fork's to pass on, on the
// person's word).
func ForkMayAnswer(a proto.StepAsk, p proto.PlanAnswer) error {
	if a.Kind == proto.AskOutbox && !plansvc.Rejected(p) {
		return errAgentApproves
	}
	if p.Item != "" || p.Text != "" {
		return errAgentApproves // an approval's fields are the gate's to set
	}
	return nil
}
