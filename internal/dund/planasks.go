package dund

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
// from each session's sidecar) and the delivery (session.send, which starts
// an engine asleep: planHost.WriteCommands). Discussing an ask is talking
// to the session that asked: it has no session of its own.

// errNoAsk: the ask was answered or cancelled already.
var errNoAsk = plansvc.ErrNoAsk

// planDirOf is a session's plan dir (harness planDir).
func planDirOf(workspace, id string) string {
	return strings.TrimSuffix(harness.SessionFile(workspace, id), ".jsonl") + ".plan"
}

// askRoots are where a session's ask files may be: its folder and its plan
// dir, as dund knows them (not as the engine says).
func askRoots(workspace, id string) []string {
	return plansvc.Roots(workspace, planDirOf(workspace, id), plansvc.DunSessionDir("", id))
}

// planAsk keeps an engine's ask on a step of its session's plan,
// addressed owner first (askup.go): to its spawner, past the hops that
// are gone, else the person; an ask that makes acts, the person. A revision waits where its ask did; an ask
// step's owner's (Owner set) asks the person: handing it the step was its
// spawner's forward.
func (s *Service) planAsk(from *session, ask *proto.StepAsk) (proto.PeerReply, error) {
	a, err := plansvc.Engine(ask, from.id, askRoots(from.workspace, from.id), time.Now())
	if err != nil {
		return proto.PeerReply{}, err
	}
	if err := s.askSubject(from, a); err != nil {
		return proto.PeerReply{}, err
	}
	a.To, a.ToName, a.ToWhy = "", "", ""
	// An ask that makes acts waits on the person only (plansvc.MakesActs):
	// no session answers it, owner first or not.
	if strings.TrimSpace(a.Revises) == "" && a.Owner == nil && !plansvc.MakesActs(a) {
		a.To, a.ToWhy = s.askHop(from.id)
	}
	got, err := s.asks.PutAsk(from.owner, a)
	if err != nil {
		return proto.PeerReply{}, err
	}
	if got.To != "" {
		got.ToName = nameOr(s.sessionNames(from.owner)[got.To], got.To)
		s.tellAsk(plansvc.Rec{Owner: from.owner, StepAsk: got})
	}
	s.modelNow(from.owner) // the question, in the model as it is kept (model.go)
	return proto.PeerReply{ID: got.ID, Asked: &got}, nil
}

// askSubject checks ask a's subject (nil none) against dund's record: on
// an approve ask with a document, or a proposal, only; an item of the
// asking session's, its folder the item's (Folder, else its session's
// folder). dund copies it onto its decision at the person's answer: what
// the approval is for (docs/notes/improve-process.md "What is trusted").
func (s *Service) askSubject(from *session, a proto.StepAsk) error {
	sub := a.Subject
	if sub == nil {
		return nil
	}
	it, ok := s.yours.Get(from.owner, sub.Item)
	switch {
	case !(a.Kind == proto.AskApprove && a.Doc != "") && len(a.Artifacts) == 0:
		return fmt.Errorf("plan_ask: a subject is an approval's: an approve ask with a document, or a proposal; this is a %s ask with neither", a.Kind)
	case !ok:
		return fmt.Errorf("plan_ask: its subject ask:%s is no item of yours", sub.Item)
	case it.Session != from.id:
		return fmt.Errorf("plan_ask: its subject ask:%s is another session's", sub.Item)
	case filepath.Clean(nameOr(it.Folder, it.Workspace)) != filepath.Clean(sub.Folder):
		return fmt.Errorf("plan_ask: its subject's folder %s is not ask:%s's (%s)", sub.Folder, sub.Item, nameOr(it.Folder, it.Workspace))
	}
	switch want := actsOf[sub.Acts]; {
	case sub.Acts == "":
	case want == "":
		return fmt.Errorf("plan_ask: acts %q: %s, %s or %s", sub.Acts, proto.ActsPick, proto.ActsLesson, proto.ActsIntake)
	case it.Kind != want:
		return fmt.Errorf("plan_ask: acts %s are a %s's; ask:%s is a %s", sub.Acts, want, sub.Item, it.Kind)
	case sub.Acts != proto.ActsIntake && len(it.Findings) == 0:
		return fmt.Errorf("plan_ask: acts %s are of findings; ask:%s has none", sub.Acts, sub.Item)
	}
	return nil
}

// actsOf is the item kind each kind of acts is of (proto.AskSubject.Acts).
var actsOf = map[string]string{proto.ActsPick: proto.YoursInvestigation, proto.ActsLesson: proto.YoursInvestigation, proto.ActsIntake: proto.YoursMeeting}

// askRecord is op ask_record: from's asks as a close reads them. It
// reads no plans (a close is frequent): the step being closed is open, so
// an ask kept on it still waits.
func (s *Service) askRecord(from *session) proto.AskRecord {
	rec := s.asks.Record(from.id)
	names := s.sessionNames(from.owner)
	for i := range rec.Open {
		if to := rec.Open[i].To; to != "" {
			rec.Open[i].ToName = nameOr(names[to], to)
		}
	}
	return rec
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

// PlanList is principal's open plans and their open asks (proto.PlanList),
// as plansvc.Listing builds it for both hosts; dund gives its sessions and
// asks (dundListing). An ask no longer open (plansvc.StillOpen) is dropped
// here.
func (s *Service) PlanList(principal string) proto.PlanListing {
	return s.planList(principal, readPlan)
}

// planRead is a session's plan as read from its sidecar: the graph (ok
// false: none), and the file's time.
type planRead struct {
	g  taskgraph.Graph
	ok bool
	at time.Time
}

// readPlan reads session ses's plan from disk (PlanList's).
func readPlan(ses *session) planRead {
	f := harness.SessionFile(ses.workspace, ses.id)
	var p planRead
	p.g, p.ok = harness.PlanOf(f)
	if st, err := os.Stat(harness.PlanFile(f)); err == nil {
		p.at = st.ModTime()
	}
	return p
}

// planList is PlanList with its read of a session's plan given (the
// model's is kept, model.go).
func (s *Service) planList(principal string, read func(*session) planRead) proto.PlanListing {
	names := s.sessionNames(principal)
	type planOf struct {
		ses    *session
		g      taskgraph.Graph
		ok     bool
		at     time.Time
		paused string
	}
	// The asks put before the plans are read: only these are judged by
	// the reads below (plansvc.PlanView Newer). One put meanwhile was put
	// after what opened it (a step blocked, Over's pause), which a read
	// made before may not show.
	judged := map[string]bool{}
	for _, r := range s.asks.All() {
		judged[r.ID] = true
	}
	plans := map[string]*planOf{}
	var mine []*session
	for _, ses := range s.all() {
		if !ses.isMember(principal) {
			continue
		}
		mine = append(mine, ses)
		ses.actMu.Lock()
		paused := ses.spend.Paused
		ses.actMu.Unlock()
		rd := read(ses)
		p := &planOf{ses: ses, g: rd.g, ok: rd.ok, at: rd.at, paused: paused}
		if !p.ok { // an owner queued before its plan reached it
			p.g, p.ok = ses.queuedPlan()
		}
		plans[ses.id] = p
	}
	all := map[string]bool{}
	for _, ses := range s.all() {
		all[ses.id] = true
	}
	s.asks.Prune(func(r plansvc.Rec) plansvc.PlanView {
		v := plansvc.PlanView{Known: all[r.Session], Newer: !judged[r.ID]}
		if p := plans[r.Session]; p != nil {
			v.Mine, v.Paused = true, p.paused
			if p.ok {
				v.Graph = &p.g
			}
		}
		return v
	})
	src := &dundListing{s: s}
	for _, r := range s.asks.All() {
		if r.Owner == principal && plans[r.Session] != nil {
			if r.To != "" { // waiting on a session: listed so, never unseen
				r.ToName = nameOr(names[r.To], r.To)
			}
			src.asks = append(src.asks, r.StepAsk)
		}
	}
	for _, ses := range mine {
		p := plans[ses.id]
		if !p.ok {
			continue
		}
		ses.actMu.Lock()
		by, spend := ses.spawnedBy, ses.spend
		ses.actMu.Unlock()
		lp := plansvc.ListedPlan{Session: ses.id, Name: names[ses.id], Workspace: ses.workspace, Graph: p.g, At: p.at, SpawnedBy: by,
			Dir: plansvc.DunSessionDir("", ses.id), PlanDir: harness.PlanDirOf(harness.SessionFile(ses.workspace, ses.id))}
		if by != "" && by != proto.PlanOwnerOf {
			lp.SpawnedByName = names[by]
			if o := plans[by]; o != nil {
				lp.SpawnedByWorkspace = o.ses.workspace
			}
		}
		if by != "" {
			lp.Owner, lp.Budget, lp.Queued = true, spend, s.planQueued(ses.id)
		}
		src.plans = append(src.plans, lp)
	}
	l := plansvc.Listing(src)
	for _, r := range s.asks.Closed() {
		if p := plans[r.Session]; r.Owner == principal && p != nil {
			if p.ok {
				r.Outcome = plansvc.Outcome(r.StepAsk, &p.g) // what happened after: its step now
			}
			l.Closed = append(l.Closed, r.StepAsk)
		}
	}
	l.Decisions = s.decisionsOf(principal)
	return l
}

// dundListing is dund's side of a listing (plansvc.ListingSource): one
// principal's sessions' plans and asks, gathered by PlanList.
type dundListing struct {
	s     *Service
	plans []plansvc.ListedPlan
	asks  []proto.StepAsk
}

var _ plansvc.ListingSource = (*dundListing)(nil)

func (l *dundListing) ListedPlans() []plansvc.ListedPlan { return l.plans }
func (l *dundListing) ListedAsks() []proto.StepAsk       { return l.asks }
func (l *dundListing) ScheduledIdle(id string) bool      { return l.s.scheduledIdle(id) }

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

// ── the answer ─────────────────────────────────────────────────────────

// PlanAnswerFrom is PlanAnswer for a client whose process is pid: an
// answer from inside a session to any ask that waits on the person is
// refused (insession.go): only the person answers it, and a session's
// answer would be recorded as theirs. An ask that waits on a session is
// that session's to answer, over the peer op ask_answer (askup.go).
func (s *Service) PlanAnswerFrom(principal string, pid int, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	if r, ok := s.asks.Get(principal, p.ID); ok && r.To == "" && pid > 0 && s.inSession(pid) {
		return proto.PlanAnswered{}, errInSession
	}
	return s.PlanAnswer(principal, p)
}

// PlanAnswer delivers the person's answer to their ask p.ID (plansvc's
// Asks.Answer): the control that records it and unblocks the step, then
// the message that tells the model, through send. A budget ask's answer is
// dund's to act on (budgetAnswer), as is a deadline ask's (deadlineAnswer).
func (s *Service) PlanAnswer(principal string, p proto.PlanAnswer) (proto.PlanAnswered, error) {
	s.PlanList(principal) // the step must still wait on it: PlanList drops what does not
	r, ok := s.asks.Get(principal, p.ID)
	if !ok {
		return proto.PlanAnswered{}, errNoAsk
	}
	if r.Budget {
		return s.budgetAnswer(principal, r, p)
	}
	if r.Deadline {
		return s.deadlineAnswer(principal, r, p) // live.go
	}
	if r.Kind == proto.AskModel {
		return s.modelAnswer(principal, r, p) // modelask.go
	}
	if r.To != "" {
		return proto.PlanAnswered{}, fmt.Errorf("ask:%s waits on %s, not on you: it answers it, or forwards it to you", r.ID, nameOr(s.sessionNames(principal)[r.To], r.To))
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
		Name:    func(id string) string { return s.sessionNames(principal)[id] },
		Person:  true, // the person's own client: the gateway, the TUI (PlanAnswerFrom refuses one inside a session)
		Decided: s.decidedFor(principal),
	})
}

// ProposalWithdrawFrom is the person's withdrawal of their proposal p.ID
// (plansvc's Asks.PersonWithdraw), from a client whose process is pid:
// from inside a session it is refused, as an answer is (insession.go).
func (s *Service) ProposalWithdrawFrom(principal string, pid int, p proto.ProposalWithdraw) (proto.PlanAnswered, error) {
	s.PlanList(principal) // the step must still wait on it
	r, ok := s.asks.Get(principal, p.ID)
	if !ok {
		return proto.PlanAnswered{}, errNoAsk
	}
	if pid > 0 && s.inSession(pid) {
		return proto.PlanAnswered{}, errInSession
	}
	if _, err := s.Get(principal, r.Session); err != nil {
		return proto.PlanAnswered{}, errNoAsk
	}
	return s.asks.PersonWithdraw(principal, p.ID, p.Reason, plansvc.AnswerTo{
		Writer: planHost{s},
		Name:   func(id string) string { return s.sessionNames(principal)[id] },
	})
}

// proposalEdited is told each revision and withdrawal of a proposal
// (Asks.Edited): the edit goes out on its session's log, which its
// clients take (the gateway's bridge says it to the desk, which reads
// the asks again: no reload, no wait for the next poll).
func (s *Service) proposalEdited(e proto.ProposalEdit) {
	if ses := s.byID(e.Session); ses != nil {
		ses.log.Append(proto.NewEvent(&proto.ProposalEdited{Edit: e}))
	}
}

// parentWithdraw is from's withdrawal of r, a proposal of another session:
// only the session that spawned r's owner may (docs/decisions.md
// "Correcting a proposal", decision 3), by "parent": the owner's step is
// dropped and its model told (plansvc's Asks.WithdrawFor).
func (s *Service) parentWithdraw(from *session, r plansvc.Rec, reason string) error {
	child := s.byID(r.Session)
	if child == nil || len(r.Artifacts) == 0 {
		return fmt.Errorf("withdraw: %s is no pending proposal of this session", r.ID)
	}
	if from.owner != child.owner {
		return fmt.Errorf("withdraw: proposal %s is another person's session's", r.ID)
	}
	if err := plansvc.MayChange(from.id, r.Session, s.parentOf); err != nil {
		var e *plansvc.NotYoursError
		if errors.As(err, &e) && r.Step != "" {
			e.Steps = []string{r.Step}
		}
		return fmt.Errorf("withdraw: proposal %s: %w", r.ID, err)
	}
	return s.asks.WithdrawFor(r, "parent", reason, plansvc.AnswerTo{
		Writer: planHost{s},
		Name:   func(id string) string { return s.sessionNames(from.owner)[id] },
	})
}

// interpret keeps a proposal's or a question's chat's reading of the
// person's words (plansvc's Asks.Interpret; docs/product.md "A proposal's
// answer is read by its own chat"): only when the words are among what
// the person said to this session from their own clients (heard), so an
// approval is never made without a real message of theirs. Approved or answered, it is
// their answer to it, through the one answer path. What was sent or kept.
func (s *Service) interpret(from *session, id string, in proto.Interpretation) (string, error) {
	if !s.heard.Said(from.id, in.Words) && !s.heardInDiscussion(from.id, id, in.Words) {
		return "", fmt.Errorf("interpret: %q is not among what the person said in this session's chats (as dund heard it, since it started): "+
			"quote their own words, or ask them in the item's chat", in.Words)
	}
	principal := from.owner
	if in.As == proto.InterpretApproved || in.As == proto.InterpretAnswered {
		s.PlanList(principal) // the step must still wait on it
		if r, ok := s.asks.Get(principal, id); ok && r.To != "" {
			return "", fmt.Errorf("interpret: ask:%s waits on %s, not on the person: it answers it, or forwards it to them", r.ID, nameOr(s.sessionNames(principal)[r.To], r.To))
		}
	}
	return s.asks.Interpret(principal, from.id, id, in, plansvc.AnswerTo{
		Writer: planHost{s},
		PlanDir: func(id string) string {
			if ses, err := s.Get(principal, id); err == nil {
				return planDirOf(ses.workspace, ses.id)
			}
			return ""
		},
		Name:    func(id string) string { return s.sessionNames(principal)[id] },
		Decided: s.decidedFor(principal),
	})
}
