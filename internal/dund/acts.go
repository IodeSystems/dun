package dund

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/acttext"
	"github.com/iodesystems/dun/internal/findings"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/yourasks"
	"github.com/iodesystems/dun/proto"
)

// dund's acts (docs/notes/improve-process.md "What is trusted"; the
// graph docs/graphs/improve-process.yaml). No session op makes an act:
// dund makes each one from the person's decision, the engine only
// proposes. The person's approval of an ask whose subject names a kind of
// acts (proto.AskSubject.Acts: a pick, a lesson, an intake list) reaches
// the answer path's hook (plansvc.AnswerTo.Decided, decidedFor):
//
//   - recordActs, under the Your asks store's lock, parses the text the
//     person was shown with that kind's parser (internal/acttext) and
//     records one act per line on the subject item, pending, with the ask
//     it makes (from the item, its done when the person's), then returns.
//     startActs skips a pending act. Once the answer's control went,
//     Start (armActs) marks them recorded; when it did not, Undo takes
//     them back. reopenPending, at dund's start before it takes an
//     answer, reopens the ask of each approval still pending (its step
//     still blocked), or records its acts (the engine took the control). A parse
//     error refuses every act, with the parser's reason, and the item
//     shows it (Refused): never a silent no-op.
//   - startActs, off the answer's call and outside every lock, spawns each
//     recorded act's child under the item's session (spawnOwner, the act's
//     key on the child's registry record in the same step), then marks the
//     act started or refused with a why.
//   - replayActs, at dund's start, starts each act still recorded: a child
//     with its key is the act's (started), none is started now. Unknown is
//     only for a key dund cannot check (the spawner gone from the
//     registry; a child made whose registry was not saved).

// actRuns keeps one startActs per item at a time: a call while one runs
// asks it to look again.
type actRuns struct {
	mu    sync.Mutex
	on    map[string]bool
	again map[string]bool
}

// claim: this call runs item's acts (false: one runs, asked to look again).
func (r *actRuns) claim(item string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.on == nil {
		r.on, r.again = map[string]bool{}, map[string]bool{}
	}
	if r.on[item] {
		r.again[item] = true
		return false
	}
	r.on[item] = true
	return true
}

// release ends a claim, unless a call asked to look again (true: look).
func (r *actRuns) release(item string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.again[item] {
		delete(r.again, item)
		return true
	}
	delete(r.on, item)
	return false
}

// decidedFor is the answer path's hook for principal's answers
// (plansvc.AnswerTo.Decided): it records the acts pending; Start, once the
// answer's control went, marks them recorded and spawns them off the
// caller; Undo takes them back when the control did not go. A startActs
// or a replay before Start skips a pending act.
func (s *Service) decidedFor(principal string) func(plansvc.ProposalDecision, string) (plansvc.DecidedActs, error) {
	return func(d plansvc.ProposalDecision, shown string) (plansvc.DecidedActs, error) {
		item, undo, err := s.recordActs(principal, d, shown)
		if err != nil {
			return plansvc.DecidedActs{}, err
		}
		out := plansvc.DecidedActs{Undo: func() {
			if err := s.yours.Undo(undo, d.ID); err != nil {
				log.Printf("dund: the acts of ask:%s not taken back (an answer again replaces them): %v", d.ID, err)
			}
		}}
		if item != "" {
			out.Start = func() {
				s.bg.Go(func() {
					s.armActs(principal, item, d.ID)
					s.startActs(principal, item)
				})
			}
		}
		return out, nil
	}
}

// actKind is each kind of acts' act kind for a refusal of the whole text.
var actKind = map[string]string{proto.ActsPick: proto.ActFix, proto.ActsLesson: proto.ActRule, proto.ActsIntake: proto.ActNew}

// recordActs records the acts of decision d on the text shown, on its
// subject item: the item, when one waits to start ("" none), and what it
// changed, to take back. Only the person's own answer makes acts (the
// answer path refuses any other first: plansvc.MakesActs).
func (s *Service) recordActs(principal string, d plansvc.ProposalDecision, shown string) (string, *yourasks.Undo, error) {
	sub := d.Subject
	if sub == nil || sub.Acts == "" {
		return "", nil, nil
	}
	if d.By != "" || !d.Person {
		return "", nil, fmt.Errorf("ask:%s: only the person's own answer, from their client, makes acts", d.ID)
	}
	starts := false
	undo, err := s.yours.ActsUndo(principal, func(t *yourasks.Tx) error {
		it := t.Find(sub.Item)
		if it == nil {
			return fmt.Errorf("ask:%s, what the approval is for, is not in Your asks", sub.Item)
		}
		if d.Status != proto.ProposalApproved {
			if sub.Acts == proto.ActsLesson {
				lessonsRejected(t, it, d)
			}
			return nil
		}
		if slices.ContainsFunc(it.Acts, func(a proto.Act) bool {
			return a.Approval == d.ID && (a.State == proto.ActStarted || a.State == proto.ActSent || a.State == proto.ActUnknown)
		}) {
			starts = true // begun at an answer whose acts were not taken back: this answer goes on with them
			return nil
		}
		dropActs(t, it, d.ID) // left by an answer not taken back, none begun: this answer's text makes its own
		var acts []proto.Act
		var err error
		switch sub.Acts {
		case proto.ActsPick:
			acts, err = pickActs(t, it, *sub, shown)
		case proto.ActsLesson:
			acts, err = lessonActs(t, it, *sub, d)
		case proto.ActsIntake:
			acts, err = intakeActs(t, it, *sub, shown)
		default:
			err = fmt.Errorf("acts %q: %s, %s or %s", sub.Acts, proto.ActsPick, proto.ActsLesson, proto.ActsIntake)
		}
		if err != nil {
			acts = []proto.Act{{Kind: actKind[sub.Acts], State: proto.ActRefused, Why: err.Error()}}
			it.Refused = clipLine("nothing started: "+err.Error(), 400)
		}
		for i := range acts {
			acts[i].Approval, acts[i].At = d.ID, t.At
			if acts[i].State == proto.ActRecorded {
				acts[i].State, starts = proto.ActPending, true // recorded at Start (armActs)
			}
		}
		it.Acts = append(it.Acts, acts...)
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	if !starts {
		return "", undo, nil
	}
	return sub.Item, undo, nil
}

// dropActs takes approval's acts off it, none begun, with the asks they
// made (no child on them yet) and the refusal they set.
func dropActs(t *yourasks.Tx, it *proto.YourAsk, approval string) {
	for _, a := range it.Acts {
		if a.Approval != approval || a.Ask == "" || !spawns(a.Kind) {
			continue
		}
		if x := t.Find(a.Ask); x != nil && len(x.Agents) == 0 {
			t.Remove(a.Ask)
			it.Items = slices.DeleteFunc(it.Items, func(addr string) bool { return addr == proto.KindAsk+":"+a.Ask })
		}
	}
	if n := len(it.Acts); n > 0 {
		it.Acts = slices.DeleteFunc(it.Acts, func(a proto.Act) bool { return a.Approval == approval })
		if len(it.Acts) < n {
			it.Refused = ""
		}
	}
}

// liveAct is it's act of kind on line not refused, nil none: a finding has
// one fix, a lesson one rule, whatever approval asked for it again.
func liveAct(it *proto.YourAsk, kind, line string) *proto.Act {
	for i := range it.Acts {
		if a := &it.Acts[i]; a.Kind == kind && a.Line == line && a.State != proto.ActRefused {
			return a
		}
	}
	return nil
}

// textNames checks that the text approved names its subject (the engine
// writes acttext.SubjectLines into it): what the person read it was for.
func textNames(text string, sub proto.AskSubject) error {
	if !strings.Contains(text, acttext.SubjectLines(sub)) {
		return fmt.Errorf("the text approved does not name ask:%s in %s", sub.Item, sub.Folder)
	}
	return nil
}

// pickActs are a pick's acts: one per ticked finding, its fix ask made
// (from the investigation, fixing the finding, its done when the fix and
// measure approved). An error refuses the whole pick.
func pickActs(t *yourasks.Tx, it *proto.YourAsk, sub proto.AskSubject, shown string) ([]proto.Act, error) {
	if err := textNames(shown, sub); err != nil {
		return nil, err
	}
	picks := acttext.ParsePicks(shown)
	if len(picks) == 0 {
		return nil, errors.New("the text approved has no finding line (- [x] f1: <claim> | fix: <fix> | measure: `<command>`)")
	}
	if err := acttext.CheckPicks(picks); err != nil {
		return nil, err
	}
	var acts []proto.Act
	for _, p := range picks {
		if !p.Picked {
			continue
		}
		a := proto.Act{Line: p.Finding, Kind: proto.ActFix, Text: p.Finding + ": " + p.Fix, Folder: sub.Folder}
		had := liveAct(it, proto.ActFix, p.Finding)
		switch {
		case !slices.ContainsFunc(it.Findings, func(f proto.Finding) bool { return f.ID == p.Finding }):
			a.State, a.Why = proto.ActRefused, "ask:"+it.ID+" has no finding "+p.Finding
		case p.Fix == "":
			a.State, a.Why = proto.ActRefused, "no fix"
		case p.Measure == "":
			a.State, a.Why = proto.ActRefused, "no measure: a command in backticks"
		case had != nil:
			a.State, a.Why = proto.ActRefused, "its fix is ask:"+had.Ask+" already"
		default:
			a.State = proto.ActRecorded
			a.Ask = t.Add(proto.YourAsk{Session: it.Session, Chain: slices.Clone(it.Chain), Name: it.Name, Workspace: sub.Folder,
				Kind: proto.YoursRequest, Words: acttext.FixWords(p, *it), Message: proto.YourQuote{Text: shown},
				From: it.ID, Fixes: p.Finding, DoneWhen: acttext.FixDoneWhen(p.Fix, p.Measure)})
			a.Task = acttext.FixTask(p, *it, sub.Folder) + acttext.Tail(a.Ask, false, findings.Format)
		}
		acts = append(acts, a)
	}
	if len(acts) == 0 {
		return nil, errors.New("no finding is picked")
	}
	return acts, nil
}

// lessonActs are a lesson's acts: one per lesson artifact approved, its
// fix ask made (from the investigation, its done when the line in the
// file), the lesson's outcome started.
func lessonActs(t *yourasks.Tx, it *proto.YourAsk, sub proto.AskSubject, d plansvc.ProposalDecision) ([]proto.Act, error) {
	var acts []proto.Act
	for _, ar := range d.Artifacts {
		key := acttext.LessonKey(ar.Name)
		if key == "" {
			continue
		}
		a := proto.Act{Line: key, Kind: proto.ActRule, Folder: sub.Folder}
		fi := slices.IndexFunc(it.Findings, func(f proto.Finding) bool { return f.Lesson == key })
		file, line, perr := acttext.ParseLesson(ar.Text, sub.Folder)
		had := liveAct(it, proto.ActRule, key)
		switch {
		case textNames(ar.Text, sub) != nil:
			a.State, a.Why = proto.ActRefused, textNames(ar.Text, sub).Error()
		case fi < 0:
			a.State, a.Why = proto.ActRefused, "ask:"+it.ID+" has no finding with the lesson "+key
		case perr != nil:
			a.State, a.Why = proto.ActRefused, perr.Error()
		case had != nil:
			a.State, a.Why = proto.ActRefused, "its rule's fix is ask:"+had.Ask+" already"
		default:
			a.State, a.Text = proto.ActRecorded, line
			a.Ask = t.Add(proto.YourAsk{Session: it.Session, Chain: slices.Clone(it.Chain), Name: it.Name, Workspace: sub.Folder,
				Kind: proto.YoursRequest, Words: acttext.RuleWords(key, line), Message: proto.YourQuote{Text: ar.Text},
				From: it.ID, DoneWhen: acttext.RuleDoneWhen(file, line)})
			a.Task = acttext.RuleTask(key, file, line, sub.Folder, *it) + acttext.Tail(a.Ask, false, findings.Format)
			t.Lesson(it, proto.LessonOutcome{Key: key, Finding: it.Findings[fi].ID, Proposal: d.ID, State: proto.LessonStarted,
				File: file, Line: line, Item: proto.KindAsk + ":" + a.Ask})
		}
		acts = append(acts, a)
	}
	if len(acts) == 0 {
		return nil, errors.New("the proposal approved has no lesson (lesson-<key>.md)")
	}
	return acts, nil
}

// lessonsRejected records the person's rejection of a lesson's proposal
// on its investigation: its key is proposed again only with another fix.
func lessonsRejected(t *yourasks.Tx, it *proto.YourAsk, d plansvc.ProposalDecision) {
	for _, ar := range d.Artifacts {
		key := acttext.LessonKey(ar.Name)
		if fi := slices.IndexFunc(it.Findings, func(f proto.Finding) bool { return key != "" && f.Lesson == key }); fi >= 0 {
			t.Lesson(it, proto.LessonOutcome{Key: key, Finding: it.Findings[fi].ID, Proposal: d.ID, State: proto.LessonRejected})
		}
	}
}

// intakeActs are an intake list's acts, one per line: a new or
// investigate line's ask (from the meeting, in the line's folder); an
// extend or refine line's refinement of its ask, told to the ask's session
// once recorded (startActs). The meeting's items are the asks they made or
// changed.
func intakeActs(t *yourasks.Tx, it *proto.YourAsk, sub proto.AskSubject, shown string) ([]proto.Act, error) {
	if err := textNames(shown, sub); err != nil {
		return nil, err
	}
	var open []proto.YourAsk
	for _, x := range t.Items() {
		if x.Archived == nil {
			open = append(open, *x)
		}
	}
	lines := acttext.Resolve(acttext.ParseIntakeFile(shown), open, it.Session)
	if len(lines) == 0 {
		return nil, errors.New("the text approved has no line (1. <kind> <target> | <title> | done when: <check>)")
	}
	notes := proto.YourQuote{Text: it.Message.Text}
	var acts []proto.Act
	for k, ln := range lines {
		a := proto.Act{Line: strconv.Itoa(k + 1), Kind: ln.Kind, Text: ln.Text(it.Session)}
		switch {
		case ln.Fix != "":
			if !slices.Contains([]string{proto.ActNew, proto.ActInvestigate, proto.ActExtend, proto.ActRefine}, a.Kind) {
				a.Kind = proto.ActNew // a line of no kind
			}
			a.State, a.Why = proto.ActRefused, ln.Fix
		case ln.Spawns():
			kind := proto.YoursRequest
			if ln.Kind == proto.ActInvestigate {
				kind = proto.YoursInvestigation
			}
			a.State, a.Folder = proto.ActRecorded, ln.Target
			a.Ask = t.Add(proto.YourAsk{Session: it.Session, Chain: slices.Clone(it.Chain), Name: it.Name, Workspace: ln.Target,
				Kind: kind, Words: clipLine(ln.Title, 1000), Message: notes, From: it.ID, DoneWhen: ln.DoneWhen})
			a.Task = acttext.IntakeTask(it.Words, ln) + acttext.Tail(a.Ask, kind == proto.YoursInvestigation, findings.Format)
		default: // extend, refine: the ask's refinement, then a tell to its session
			target, _ := acttext.AskOf(ln.Target, open)
			x := t.Find(target.ID)
			x.More = append(x.More, notes)
			x.History = append(x.History, proto.YourAskChange{At: t.At, State: x.State, By: proto.YoursByAgent, What: "refined by your approved list: " + ln.Kind + ": " + ln.Title})
			a.State, a.Ask, a.To = proto.ActRecorded, x.ID, ln.Owner
			a.Task = acttext.IntakeDelta(it.Words, ln) + " It is your ask: you decide how it changes, and the person reads it on the ask."
		}
		if a.Ask != "" && !slices.Contains(it.Items, proto.KindAsk+":"+a.Ask) {
			it.Items = append(it.Items, proto.KindAsk+":"+a.Ask)
		}
		acts = append(acts, a)
	}
	if len(it.Items) > 0 && it.State == proto.YoursHeard {
		it.State = proto.YoursWorking
		it.History = append(it.History, proto.YourAskChange{At: t.At, State: it.State, By: proto.YoursByAgent, What: "your list approved: dund starts its lines"})
	}
	return acts, nil
}

// tellAct tells an extend or refine act's ask's session (a.To, the line's
// owner) the line approved: sent, or refused with why.
func (s *Service) tellAct(principal string, it proto.YourAsk, a proto.Act) (state, why string) {
	n := plansvc.Notice{Event: "intake", By: "dun", Body: []string{a.Task}, Wake: true}
	if err := (planHost{s}).Tell(principal, a.To, it.Session, n); err != nil {
		return proto.ActRefused, "not sent to " + a.To + ": " + err.Error()
	}
	return proto.ActSent, ""
}

// spawns: an act of kind starts a child.
func spawns(kind string) bool {
	return kind == proto.ActFix || kind == proto.ActRule || kind == proto.ActNew || kind == proto.ActInvestigate
}

// startActs starts item's recorded acts, one at a time, outside every
// lock: each act's child, then its state.
func (s *Service) startActs(principal, item string) {
	if !s.actRuns.claim(item) {
		return
	}
	for {
		if it, ok := s.yours.Get(principal, item); ok {
			for _, a := range it.Acts {
				switch {
				case a.State == proto.ActRecorded && !s.asks.Known(a.Approval): // its decision pruned (plansvc decidedKeep)
					s.setAct(principal, item, a, proto.ActRefused, "", "the approval expired before it started")
				case a.State != proto.ActRecorded || !s.asks.Approved(a.Approval):
				case spawns(a.Kind):
					state, child, why := s.spawnAct(principal, it, a)
					s.setAct(principal, item, a, state, child, why)
				case a.Kind == proto.ActExtend || a.Kind == proto.ActRefine:
					state, why := s.tellAct(principal, it, a)
					s.setAct(principal, item, a, state, "", why)
				}
			}
		}
		if !s.actRuns.release(item) {
			return
		}
	}
}

// spawnAct spawns act a's child under item it's session, by its key: the
// child dund has for the key already, or a new one. Its state, child and
// why.
func (s *Service) spawnAct(principal string, it proto.YourAsk, a proto.Act) (state, child, why string) {
	if had := s.actChild(a.Key()); had != "" {
		return proto.ActStarted, had, ""
	}
	from := s.byID(it.Session)
	if from == nil {
		return proto.ActUnknown, "", "its session " + it.Session + " is not in dund's registry, so its child cannot be checked: see whether it started"
	}
	if err := spawnEnded(from); err != nil {
		return proto.ActRefused, "", err.Error()
	}
	g := s.grantOf(from)
	if !g.MaySpawn {
		return proto.ActRefused, "", errNoSpawn.Error()
	}
	if b := s.budgetAbove(from.id); b != nil {
		return proto.ActRefused, "", errBudgetSpent(b).Error()
	}
	from.mu.Lock()
	args := slices.Clone(from.args)
	from.mu.Unlock()
	zero := 0.0
	req := &proto.PlanSpawnReq{Brief: a.Task + harness.RulesNoticeIn(a.Folder), Folder: a.Folder, Budget: &zero}
	if err := plansvc.CheckSpawn(req); err != nil {
		return proto.ActRefused, "", err.Error()
	}
	if actSpawning != nil {
		actSpawning()
	}
	rep, err := s.spawnOwner(principal, from.id, g, args, req, a.Key())
	switch {
	case err != nil && rep.ID != "":
		return proto.ActUnknown, rep.ID, "its child " + rep.ID + " was made and dund's registry was not saved: see whether it runs"
	case err != nil:
		return proto.ActRefused, "", "not started: " + err.Error()
	}
	return proto.ActStarted, rep.ID, ""
}

// actSpawning is called before each act's spawn (nil none): a test
// slows the spawn with it.
var actSpawning func()

// actChild is the session spawned for act key, "" none.
func (s *Service) actChild(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ses := s.actChildLocked(key); ses != nil {
		return ses.id
	}
	return ""
}

// actChildLocked is the session spawned for act key (childRec.Act), nil
// none or key "". s.mu held.
func (s *Service) actChildLocked(key string) *session {
	if key == "" {
		return nil
	}
	for _, ses := range s.sessions {
		ses.actMu.Lock()
		c := ses.child
		ses.actMu.Unlock()
		if c != nil && c.Act == key {
			return ses
		}
	}
	return nil
}

// setAct puts act a's outcome on item: a recorded act only. Started, its
// ask is working and its agent the child.
func (s *Service) setAct(principal, item string, a proto.Act, state, child, why string) {
	err := s.yours.Acts(principal, func(t *yourasks.Tx) error {
		it := t.Find(item)
		if it == nil {
			return nil
		}
		x := yourasks.Act(it, a.Approval, a.Line)
		if x == nil || x.State != proto.ActRecorded {
			return nil
		}
		x.State, x.Child, x.Why, x.At = state, child, why, t.At
		if ask := t.Find(x.Ask); ask != nil && spawns(x.Kind) && child != "" && !slices.Contains(ask.Agents, child) {
			ask.Agents = append(ask.Agents, child)
			if state == proto.ActStarted && ask.State == proto.YoursHeard {
				ask.State = proto.YoursWorking
				ask.History = append(ask.History, proto.YourAskChange{At: t.At, State: ask.State, By: proto.YoursByAgent, What: "dund started its child " + child})
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("dund: act %s on ask:%s: %s not kept: %v", a.Key(), item, state, err)
	}
}

// armActs marks approval's pending acts on item recorded: the answer's
// control went (DecidedActs.Start).
func (s *Service) armActs(principal, item, approval string) {
	err := s.yours.Acts(principal, func(t *yourasks.Tx) error {
		if it := t.Find(item); it != nil {
			for i := range it.Acts {
				if a := &it.Acts[i]; a.Approval == approval && a.State == proto.ActPending {
					a.State = proto.ActRecorded
				}
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("dund: the acts of ask:%s on ask:%s not marked recorded: %v", approval, item, err)
	}
}

// reopenPending, at dund's start and before it takes an answer, settles
// each approval whose acts are still pending: dund stopped between the
// decision and Start. Its step still blocked in the session's plan, the
// control did not reach the engine: the acts and the asks they made go,
// the decision is taken back, the ask is open again as it was shown
// (plansvc.Asks.Reopen), and the item says so once (Refused, and one
// refused act), so the person answers again. Its step closed, the engine
// took the control: the acts are recorded, and replayActs starts them.
func (s *Service) reopenPending() {
	for _, it := range s.yours.WithActs(proto.ActPending) {
		seen := map[string]bool{}
		for _, a := range it.Acts {
			if a.State != proto.ActPending || seen[a.Approval] {
				continue
			}
			seen[a.Approval] = true
			if s.controlTaken(a.Approval) {
				s.armActs(it.Owner, it.ID, a.Approval)
				continue
			}
			s.reopenActs(it.Owner, it.ID, a)
		}
	}
}

// controlTaken: the engine took approval's control: its decision is kept
// and its step, in its session's plan on disk, is no longer blocked.
func (s *Service) controlTaken(approval string) bool {
	d, ok := s.asks.DecisionOn(approval)
	if !ok || d.Step == "" {
		return false
	}
	ses := s.byID(d.Session)
	if ses == nil {
		return false
	}
	p := readPlan(ses)
	if !p.ok {
		return false
	}
	n := p.g.Get(d.Step)
	return n != nil && n.Status != taskgraph.Blocked
}

// reopenActs takes approval a's acts on item back and reopens its ask
// (reopenPending).
func (s *Service) reopenActs(owner, item string, a proto.Act) {
	why := "dund stopped before your answer to " + proto.KindAsk + ":" + a.Approval + " went: nothing started; it waits on you again"
	err := s.yours.Acts(owner, func(t *yourasks.Tx) error {
		it := t.Find(item)
		if it == nil {
			return nil
		}
		dropActs(t, it, a.Approval)
		it.Acts = append(it.Acts, proto.Act{Approval: a.Approval, Kind: a.Kind, State: proto.ActRefused, Why: why, At: t.At})
		it.Refused = clipLine("nothing started: "+why, 400)
		return nil
	})
	if err != nil {
		log.Printf("dund: the pending acts of ask:%s on ask:%s not taken back: %v", a.Approval, item, err)
		return
	}
	if _, ok := s.asks.Reopen(a.Approval); !ok {
		log.Printf("dund: ask:%s not reopened: no record of it as answered", a.Approval)
	}
}

// replayActs, at dund's start, starts each act still recorded.
func (s *Service) replayActs() {
	for _, it := range s.yours.WithActs(proto.ActRecorded) {
		s.startActs(it.Owner, it.ID)
	}
}
