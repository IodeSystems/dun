package plansvc

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Correcting a proposal (docs/decisions.md "Correcting a proposal: revise,
// withdraw, versions", Carl 2026-12-22). A pending proposal is edited in
// place, never re-proposed beside itself:
//   - revise: its step's title, use, why, briefing and artifacts are
//     rewritten (ReviseStep) and its ask, kept by the host, takes the new
//     face under the same id at the next version (Asks.Put with Revises);
//     the edit is kept on the ask (StepAsk.Edits) and emitted (Asks.Edited);
//   - withdraw: the step is dropped "withdrawn: <reason>" (WithdrawStep)
//     and the host keeps the proposal as withdrawn (Asks.Withdraw);
//   - an approval names the version it was shown: another is refused, with
//     what changed since (Asks.Answer);
//   - a proposal matching one pending is refused, naming it (DuplicateOf);
//   - an import --replace is refused while a step waits on the person
//     (CheckReplace), and the steps it removes are kept dropped (KeepDropped).

// ErrStale: the approval names a version of the proposal that is not the
// one pending.
var ErrStale = errors.New("the proposal changed since it was shown")

// WithdrawnPrefix starts a withdrawn proposal step's why.
const WithdrawnPrefix = "withdrawn: "

// AskVersion is ask's version (0 reads as 1).
func AskVersion(a proto.StepAsk) int {
	if a.Version < 1 {
		return 1
	}
	return a.Version
}

// Face is what the person reads of proposal ask a.
func Face(a proto.StepAsk) proto.ProposalFace {
	f := proto.ProposalFace{Title: a.StepTitle, Use: a.Use, Why: a.Why, Artifacts: a.Artifacts}
	if a.Brief != nil {
		f.TLDR, f.Risks = a.Brief.TLDR, a.Brief.Risks
	}
	if len(a.Artifacts) == 0 { // a question: its text and its options
		f.Question = a.Question
		for _, o := range a.Options {
			f.Options = append(f.Options, o.Label)
		}
	}
	return f
}

// FaceDiff is what changed from b to a, in words, one clause a field:
// `title "old" → "new"; artifacts: text 1 changed`. "" when nothing did.
func FaceDiff(b, a proto.ProposalFace) string {
	var out []string
	field := func(name, x, y string) {
		if strings.TrimSpace(x) != strings.TrimSpace(y) {
			out = append(out, fmt.Sprintf("%s %q → %q", name, x, y))
		}
	}
	field("title", b.Title, a.Title)
	field("use", b.Use, a.Use)
	field("why", b.Why, a.Why)
	field("tldr", b.TLDR, a.TLDR)
	field("risks", b.Risks, a.Risks)
	field("question", b.Question, a.Question)
	field("options", strings.Join(b.Options, ", "), strings.Join(a.Options, ", "))
	if un := Uncovered(b.Artifacts, a.Artifacts); len(un) > 0 || len(b.Artifacts) != len(a.Artifacts) {
		s := fmt.Sprintf("artifacts %d → %d", len(b.Artifacts), len(a.Artifacts))
		if len(un) > 0 {
			s += ", new or changed: " + strings.Join(un, ", ")
		}
		out = append(out, s)
	} else {
		for i, x := range a.Artifacts {
			if y := b.Artifacts[i]; x.Link == "" && x.Mime != y.Mime {
				field("mime of "+x.Label(i), y.Mime, x.Mime)
			}
		}
	}
	return strings.Join(out, "; ")
}

// EditLine is edit e in one line, as the parent is told it and the desk's
// row reads.
func EditLine(e proto.ProposalEdit) string {
	what := "proposal"
	if e.After != nil && e.After.Question != "" {
		what = "question"
	}
	switch e.Kind {
	case proto.EditWithdrawn:
		return fmt.Sprintf("proposal %s (step %s) withdrawn by %s at v%d: %s", e.ID, e.Step, e.By, e.Version, e.Reason)
	}
	d := ""
	if e.Before != nil && e.After != nil {
		d = FaceDiff(*e.Before, *e.After)
	}
	if d == "" {
		d = "no visible change"
	}
	return fmt.Sprintf("%s %s (step %s) revised by %s, v%d → v%d: %s", what, e.ID, e.Step, e.By, e.Version-1, e.Version, d)
}

// editsSince is the edits of a after version v, in words.
func editsSince(a proto.StepAsk, v int) string {
	var out []string
	for _, e := range a.Edits {
		if e.Kind == proto.EditRevised && e.Version > v {
			out = append(out, EditLine(e))
		}
	}
	if len(out) == 0 {
		return "it was revised"
	}
	return strings.Join(out, "\n")
}

// staleErr is the refusal of an approval of version v of a.
func staleErr(a proto.StepAsk, v int) error {
	return fmt.Errorf("%w: you were shown version %d of proposal %s and it is at version %d now. What changed:\n%s\nRead it again and answer the version you see.",
		ErrStale, v, a.ID, AskVersion(a), editsSince(a, v))
}

// PutAsk is Put, for an ask that may revise an open one (ask.Revises, its
// id or its step's): that one's id is kept, its version bumped and the
// edit kept and emitted. A Revises that names no open ask of the same
// session, step and sort (a proposal for a proposal, a question for a
// question) is refused.
func (a *Asks) PutAsk(owner string, ask proto.StepAsk) (proto.StepAsk, error) {
	if strings.TrimSpace(ask.Revises) == "" {
		ask.Version, ask.Edits = 0, nil
		return a.Put(owner, ask), nil
	}
	a.mu.Lock()
	i := slices.IndexFunc(a.asks, func(r Rec) bool {
		return (r.ID == ask.Revises || r.Step == ask.Revises) && r.Session == ask.Session && r.Step == ask.Step && (len(r.Artifacts) > 0) == (len(ask.Artifacts) > 0)
	})
	what := "proposal"
	if len(ask.Artifacts) == 0 {
		what = "question"
	}
	if i < 0 {
		a.mu.Unlock()
		return proto.StepAsk{}, fmt.Errorf("revise: %s is no pending %s of step %s: it was answered or withdrawn; ask anew if it is still wanted", ask.Revises, what, ask.Step)
	}
	old := a.asks[i]
	if old.Owner != owner {
		a.mu.Unlock()
		return proto.StepAsk{}, fmt.Errorf("revise: %s %s is not yours to revise", what, ask.Revises)
	}
	before, after := Face(old.StepAsk), Face(ask)
	ask.ID, ask.Kind = old.ID, proto.AskKind(ask.Kind)
	ask.Version = AskVersion(old.StepAsk) + 1
	by := ask.RevisedBy
	if by == "" {
		by = "agent"
	}
	e := proto.ProposalEdit{ID: ask.ID, Session: ask.Session, Step: ask.Step, Kind: proto.EditRevised, Version: ask.Version,
		By: by, At: time.Now().UTC().Format(time.RFC3339), Before: &before, After: &after}
	ask.Edits = append(slices.Clone(old.Edits), e)
	ask.Revises, ask.RevisedBy = "", ""
	ask.To, ask.ToName, ask.ToWhy = old.To, old.ToName, old.ToWhy // a revision waits where its ask did
	a.asks[i] = Rec{Owner: owner, StepAsk: ask}
	a.saveLocked()
	edited := a.Edited
	a.mu.Unlock()
	if edited != nil {
		edited(e)
	}
	return ask, nil
}

// Withdraw takes back session's pending proposal id (or its step's; by: who, "agent",
// "parent" or "person"), with a reason: it is kept as withdrawn, with its
// edits, and the edit emitted. The step is its owner's to drop
// (WithdrawStep).
func (a *Asks) Withdraw(session, id, by, reason string) (proto.ProposalEdit, error) {
	return a.withdraw(session, id, by, reason, nil)
}

// withdraw is Withdraw, with tell run once the proposal is taken and
// before it is kept withdrawn: an error from it puts the proposal back,
// pending, and nothing is emitted.
func (a *Asks) withdraw(session, id, by, reason string, tell func(Rec) error) (proto.ProposalEdit, error) {
	reason = oneLine(reason)
	if reason == "" {
		return proto.ProposalEdit{}, errors.New("withdraw needs --reason: one line, for the person and the others told")
	}
	a.mu.Lock()
	i := slices.IndexFunc(a.asks, func(r Rec) bool { return (r.ID == id || r.Step == id) && r.Session == session && len(r.Artifacts) > 0 })
	if i < 0 {
		a.mu.Unlock()
		return proto.ProposalEdit{}, fmt.Errorf("withdraw: %s is no pending proposal of this session (answered, withdrawn already, or not a proposal)", id)
	}
	r := a.asks[i]
	a.asks = slices.Delete(a.asks, i, i+1)
	if tell != nil {
		a.mu.Unlock()
		if err := tell(r); err != nil {
			a.Restore(r)
			return proto.ProposalEdit{}, err
		}
		a.mu.Lock()
	}
	e := proto.ProposalEdit{ID: r.ID, Session: r.Session, Step: r.Step, Kind: proto.EditWithdrawn, Version: AskVersion(r.StepAsk),
		By: by, At: time.Now().UTC().Format(time.RFC3339), Reason: reason}
	d := ProposalDecision{ID: r.ID, Session: r.Session, Owner: r.Owner, Status: proto.ProposalWithdrawn, Note: reason,
		Use: r.Use, Artifacts: r.Artifacts, Edits: append(slices.Clone(r.Edits), e), At: e.At}
	a.decided = slices.DeleteFunc(a.decided, func(x ProposalDecision) bool { return x.ID == d.ID })
	a.decided = append(a.decided, d)
	r.Edits = d.Edits
	a.closeLocked(r, proto.ProposalWithdrawn)
	a.saveLocked()
	edited := a.Edited
	a.mu.Unlock()
	if edited != nil {
		edited(e)
	}
	return e, nil
}

// pendingProposal: n is a proposal still waiting on the person.
func pendingProposal(n *taskgraph.Node) bool {
	return n != nil && planfile.IsProposal(n) && n.Status == taskgraph.Blocked
}

// DuplicateOf is the pending proposal step of g that o matches (nil
// none), skipping step except: the same use or one near-identical, or the
// same target (i_1mamp6s8kc36majc684sc4, sim S9: a changed note proposed
// again as "0.5 release note (revised)" with a reworded use): an
// artifact's name near-identical. A one-word name ("post", "reply")
// names no target of its own.
func DuplicateOf(g *taskgraph.Graph, o ProposeOpts, except string) *taskgraph.Node {
	want := words(oneLine(o.Use))
	for i := range g.Nodes {
		n := g.Nodes[i]
		if n.ID == except || !pendingProposal(n) {
			continue
		}
		if near(want, words(planfile.Use(n))) || sameTarget(o.Artifacts, n) {
			return n
		}
	}
	return nil
}

// sameTarget: an artifact of as is named as one of proposal step n's, by
// a name of two words or more near-identical to it. A link is not a
// target: one draft may be proposed for two uses (mark it ready, reply
// about it).
func sameTarget(as []proto.Artifact, n *taskgraph.Node) bool {
	have, err := planfile.Artifacts(n)
	if err != nil {
		return false
	}
	for _, a := range as {
		name := words(oneLine(a.Name))
		if len(name) < 2 {
			continue
		}
		for _, h := range have {
			if near(name, words(h.Name)) {
				return true
			}
		}
	}
	return false
}

// DupError is the refusal of a proposal matching pending step Step
// (DuplicateOf): the change is a revision of it. ID is its proposal's id
// when the host knows it ("" names it by its step).
type DupError struct {
	Step, Title, ID string
}

func (e *DupError) Error() string {
	ref, what := e.Step, "step "+e.Step
	if e.ID != "" {
		ref, what = e.ID, e.ID+" (step "+e.Step+")"
	}
	return fmt.Sprintf("%s is pending for this (%q), waiting on the person: a change to it is a revision, not a second proposal. "+
		"Change it with dunctl revise %s and the new artifacts, use, why, tldr and risks; or take it back, dunctl withdraw %s --reason \"…\", and propose anew",
		what, e.Title, ref, ref)
}

// dupErr is the refusal of a proposal matching pending step n.
func dupErr(n *taskgraph.Node) error {
	return &DupError{Step: n.ID, Title: n.Title}
}

// NameDup gives err's DupError, if it is one, the id of its proposal
// (idOf its step: "" not known).
func NameDup(err error, idOf func(step string) string) error {
	var d *DupError
	if errors.As(err, &d) && d.ID == "" && idOf != nil {
		d.ID = idOf(d.Step)
	}
	return err
}

// words are s's words, lower case, without punctuation.
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

// near: two titles' words are the same, or nearly (at least 4 in 5 of
// the words of both shared).
func near(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	sa := map[string]bool{}
	for _, w := range a {
		sa[w] = true
	}
	sb := map[string]bool{}
	for _, w := range b {
		sb[w] = true
	}
	both := 0
	for w := range sa {
		if sb[w] {
			both++
		}
	}
	all := len(sa) + len(sb) - both
	return both*5 >= all*4
}

// ReviseStep is the edit that rewrites pending proposal step id with o
// (checked): its title, body and fields, as ProposalStep writes them. A
// step that is no pending proposal is refused; so is a revision matching
// another pending one.
func ReviseStep(id string, o ProposeOpts) func(*taskgraph.Graph) error {
	return func(g *taskgraph.Graph) error {
		n := g.Get(id)
		if n == nil {
			return fmt.Errorf("revise: the plan has no step %s", id)
		}
		if !pendingProposal(n) {
			return fmt.Errorf("revise: step %s is no pending proposal (%s): only a proposal waiting on the person is revised; propose anew", id, StatusWord(n.Status))
		}
		if d := DuplicateOf(g, o, id); d != nil {
			return dupErr(d)
		}
		use := oneLine(o.Use)
		n.Title = proposalTitle(use)
		as := planArtifacts(o.Artifacts)
		n.Details = planfile.ProposeBody(as)
		planfile.SetMeta(n, planfile.MetaPropose, planfile.ProposeLine(as))
		planfile.SetMeta(n, planfile.MetaUse, use)
		planfile.SetMeta(n, planfile.MetaWhy, oneLine(o.Why))
		planfile.SetMeta(n, planfile.MetaTLDR, oneLine(o.TLDR))
		planfile.SetMeta(n, planfile.MetaRisks, oneLine(o.Risks))
		if ps := planfile.MoreAskProblems(n); len(ps) > 0 {
			return errors.New(ps[0])
		}
		return nil
	}
}

// WithdrawStep is the edit that drops pending proposal step id as
// withdrawn, with the reason: kept, not erased.
func WithdrawStep(id, reason string) func(*taskgraph.Graph) error {
	return func(g *taskgraph.Graph) error {
		n := g.Get(id)
		if n == nil {
			return fmt.Errorf("withdraw: the plan has no step %s", id)
		}
		if !pendingProposal(n) {
			return fmt.Errorf("withdraw: step %s is no pending proposal (%s)", id, StatusWord(n.Status))
		}
		if strings.TrimSpace(reason) == "" {
			return errors.New("withdraw needs --reason: one line, for the person and the others told")
		}
		return planfile.SetStatus(g, id, taskgraph.Dropped, WithdrawnPrefix+oneLine(reason))
	}
}

// QuestionOpts is a question's revision (dunctl revise <step>
// --question, --option): its new text, its new options (nil: as they
// are), its recommended option.
type QuestionOpts struct {
	Question  string
	Options   []string
	Recommend string
}

// PendingQuestion: n is a question still waiting on the person (an ask:
// blocked by you), not a proposal.
func PendingQuestion(n *taskgraph.Node) bool {
	return n != nil && !planfile.IsProposal(n) && n.Status == taskgraph.Blocked && planfile.Ask(n) != "" &&
		planfile.OnPerson(planfile.BlockedBy(n))
}

// ReviseQuestionStep is the edit that rewrites pending question step id
// with o (Carl 2026-12-28: a question's discussion modifies the
// question): its ask: (and an ask node's title, which is its question),
// its options: and recommend:. A step that is no pending question is
// refused.
func ReviseQuestionStep(id string, o QuestionOpts) func(*taskgraph.Graph) error {
	return func(g *taskgraph.Graph) error {
		n := g.Get(id)
		if n == nil {
			return fmt.Errorf("revise: the plan has no step %s", id)
		}
		if !PendingQuestion(n) {
			return fmt.Errorf("revise: step %s is no question waiting on the person (%s)", id, StatusWord(n.Status))
		}
		q := oneLine(o.Question)
		if q == "" && o.Options == nil {
			return errors.New(`revise: a question is revised with --question "<new question>" and/or --option, once per option`)
		}
		for _, op := range o.Options {
			if strings.Contains(op, ",") {
				return fmt.Errorf("option %q holds a comma: a plan's options: is a comma list, so name it without one", op)
			}
		}
		if q != "" {
			was := planfile.Ask(n)
			if n.Title == askTitle(oneLine(was)) {
				n.Title = askTitle(q)
			}
			if n.Why == was {
				n.Why = q
			}
			planfile.SetMeta(n, planfile.MetaAsk, q)
		}
		if o.Options != nil {
			ops := make([]string, 0, len(o.Options))
			for _, op := range o.Options {
				if op = oneLine(op); op != "" {
					ops = append(ops, op)
				}
			}
			planfile.SetMeta(n, planfile.MetaOptions, strings.Join(ops, ", "))
		}
		if r := oneLine(o.Recommend); r != "" {
			planfile.SetMeta(n, planfile.MetaRecommend, r)
		}
		if r, ops := planfile.Meta(n, planfile.MetaRecommend), planfile.List(planfile.Meta(n, planfile.MetaOptions)); r != "" && len(ops) > 0 && !slices.Contains(ops, r) {
			return fmt.Errorf("revise: the recommended %q is none of the options now: give --recommend, one of %s", r, strings.Join(ops, ", "))
		}
		if ps := planfile.MoreAskProblems(n); len(ps) > 0 {
			return errors.New(ps[0])
		}
		return nil
	}
}

// waitingOnPerson are g's steps waiting on the person: a pending proposal
// or an ask (blocked by you), each "N (title)".
func waitingOnPerson(g *taskgraph.Graph) []string {
	var out []string
	for i := range g.Nodes {
		n := g.Nodes[i]
		if n.Status == taskgraph.Blocked && (planfile.IsProposal(n) || planfile.Meta(n, planfile.MetaBlockedBy) == proto.PlanOwnerOf) {
			out = append(out, fmt.Sprintf("%s (%q)", n.ID, n.Title))
		}
	}
	return out
}

// KeepDropped is next with every step of stored that next does not have
// kept as dropped ("removed by a plan import --replace"), its history
// with it, so a replace loses no step's chat. A step closed already stays
// as it was.
func KeepDropped(stored, next *taskgraph.Graph) {
	for _, s := range stored.Nodes {
		if next.Get(s.ID) != nil {
			continue
		}
		c := *s
		c.Needs, c.Meta = slices.Clone(s.Needs), maps.Clone(s.Meta)
		n := &c
		if n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
			n.Status, n.Why = taskgraph.Dropped, "removed by a plan import --replace"
		}
		next.Nodes = append(next.Nodes, n)
	}
}

// PersonWithdraw is the person's withdrawal of their pending proposal id
// (proto.ProposalWithdraw), from a client: the owner's engine drops the
// step "withdrawn: <reason>" (the control plan-answer, Closes dropped) and
// its model is told, then the host keeps it withdrawn (Withdraw, by
// "person"), which emits the edit. When the engine cannot be told, the
// proposal stays pending.
func (a *Asks) PersonWithdraw(principal, id, reason string, to AnswerTo) (proto.PlanAnswered, error) {
	reason = oneLine(reason)
	if reason == "" {
		return proto.PlanAnswered{}, errors.New("withdraw needs a reason: one line, for the agent that proposed it")
	}
	r, ok := a.Get(principal, id)
	if !ok {
		return proto.PlanAnswered{}, ErrNoAsk
	}
	if len(r.Artifacts) == 0 || strings.TrimSpace(r.Step) == "" {
		return proto.PlanAnswered{}, fmt.Errorf("ask %s is no proposal: reject it instead", id)
	}
	if err := a.WithdrawFor(r, "person", reason, to); err != nil {
		return proto.PlanAnswered{}, err
	}
	return proto.PlanAnswered{Sent: "step " + r.Step + ": you withdrew it: " + reason}, nil
}

// WithdrawFor withdraws open proposal r for by, one who is not its
// owner's engine ("person", or "parent": the session that spawned its
// owner, decision 3): its owner's engine is sent WithdrawCommands (its
// step dropped, its model told), then the host keeps it withdrawn, which
// emits the edit. When the engine cannot be told, it stays pending.
func (a *Asks) WithdrawFor(r Rec, by, reason string, to AnswerTo) error {
	reason = oneLine(reason)
	if reason == "" {
		return errors.New("withdraw needs a reason: one line, for the agent that proposed it")
	}
	tell := func(r Rec) error {
		if err := to.Writer.WriteCommands(r.Session, WithdrawCommands(r, by, reason)...); err != nil {
			name := r.Session
			if to.Name != nil {
				if n := to.Name(r.Session); n != "" {
					name = n
				}
			}
			return fmt.Errorf("the withdrawal did not reach session %s (still pending, try again): %w", name, err)
		}
		return nil
	}
	// Taken first, as an answer is (Take): the control that drops the
	// step would otherwise have the ask pruned before it is kept withdrawn.
	_, err := a.withdraw(r.Session, r.ID, by, reason, tell)
	return err
}

// WithdrawCommands are what the owner of proposal r is sent when by
// ("person" or "parent") withdraws it: the control that drops its step,
// and the notice.
func WithdrawCommands(r Rec, by, reason string) []proto.Command {
	who := "the person"
	if by == "parent" {
		who = "the session that started you"
	}
	c := proto.PlanAnswerCtl{Step: r.Step, Line: WithdrawnPrefix + reason + " (" + who + " withdrew it)", Closes: string(taskgraph.Dropped)}
	ctl, _ := json.Marshal(c)
	msg := Resolution{Item: fmt.Sprintf("step %s (%q)", r.Step, r.Question), Event: "withdrawn",
		What: []string{strings.ToUpper(who[:1]) + who[1:] + " withdrew the proposal: " + reason + "."},
		Next: []string{fmt.Sprintf("Step %s, the proposal, is dropped: nothing of it is to be used. Propose anew only if it is still wanted, with what the reason asks.", r.Step)},
		Wake: true}.Notice().Text()
	return []proto.Command{
		proto.NewCommand("", &proto.ControlCmd{ID: "plan-answer", Action: string(ctl)}),
		proto.NewCommand("", &proto.User{Content: msg}),
	}
}
