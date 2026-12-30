package plansvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// The durable ask store (docs/sessions.md "Asks on plan steps"): each open
// ask, keyed by session and step, kept in State (AsksState). It outlives
// the agent (an idle one is stopped; the host restarts), so the person
// answers when they can. An ask lives while its step is blocked: closed,
// dropped or unblocked, it goes (StillOpen), and a forgotten session's asks
// go with it. A budget ask (Budget) lives while its plan is paused for it.
//
// The answer goes to the session the way the host delivers its own words
// (Writer): first the control plan-answer, which records it in the step's
// body and unblocks the step (Service.Answer on the engine's
// side), then the message that tells the model, a Resolution ("[dun]
// step 5 ("…") answered by you", then "you chose …").
//
// This is the one ask store (docs/decisions.md "One ask"): every ask the
// person answers later, of any of the three kinds, is a Rec here, on dund
// for its sessions and on the gateway for its own. Discussing an ask is
// talking to the session that asked, in its chat: there is no fork.

// ErrNoAsk: the ask was answered or cancelled already.
var ErrNoAsk = errors.New("no such ask: it was answered, or its step is no longer blocked on you")

// AsksState is the asks' index's name in State.
const AsksState = "plan-asks.json"

// Rec is a kept ask and whose it is (the principal).
type Rec struct {
	Owner string `json:"owner"`
	proto.StepAsk
}

type askFile struct {
	Next int   `json:"next"`
	Asks []Rec `json:"asks"`
	// Decided are the proposals the person answered (propose.go): the
	// host's record, which Status answers from.
	Decided []ProposalDecision `json:"decided,omitempty"`
	// Closed are the proposals taken back (withdrawn, or dropped with
	// their step), as they were, with their edits: listed on their step,
	// never as waiting (closed.go).
	Closed []Rec `json:"closed,omitempty"`
}

// ProposalDecision is a proposal the person answered: approved or rejected, their
// note, and the artifacts as they were proposed (what the approval binds).
type ProposalDecision struct {
	ID      string `json:"id"`
	Session string `json:"session"`
	// Step is an approve ask's step; By who answered ("" the person, else
	// the session the ask waited on: owner first).
	Step      string           `json:"step,omitempty"`
	By        string           `json:"by,omitempty"`
	Owner     string           `json:"owner,omitempty"`
	Status    string           `json:"status"`
	Note      string           `json:"note,omitempty"`
	Use       string           `json:"use,omitempty"`
	Artifacts []proto.Artifact `json:"artifacts"`
	// DocHash is an approved document's hash, of the text shown (DocHash):
	// what an engine checks its copy of the approved version against.
	DocHash string `json:"doc_hash,omitempty"`
	// Subject is the ask's subject (StepAsk.Subject), as dund checked it
	// at the ask: the item the approval is for, and its folder.
	Subject *proto.AskSubject `json:"subject,omitempty"`
	// Person: the answer came from the person's own client (AnswerTo.Person),
	// never a session's: the only answer an ask that makes acts takes.
	Person bool `json:"person,omitempty"`
	// Edits are its revisions, and its withdrawal (revise.go).
	Edits []proto.ProposalEdit `json:"edits,omitempty"`
	// Interpreted is what its chat took the person's words to mean, each
	// citing their message (interpret.go): an approval made so has one, As
	// approved.
	Interpreted []proto.Interpretation `json:"interpreted,omitempty"`
	At          string                 `json:"at"`
}

// decidedKeep is how long a decision is kept: long enough for its owner to
// use it, or be told it was never approved.
const decidedKeep = 30 * 24 * time.Hour

// Asks keeps the open asks.
type Asks struct {
	st  State
	dir string
	// PrincipalOf is whose plan id is, for KeepAsk (nil: "").
	PrincipalOf func(plan string) string
	// Prefix starts each ask's id ("" is "pa"): a host whose asks are
	// listed beside another's gives its own, so the ids do not meet
	// (dun-acp's are "pag1", dund's "pa1").
	Prefix string
	// Edited is told each revision and withdrawal of a proposal (nil:
	// none), after it is kept: the host's event for the desk's rows and
	// the parent's notice (revise.go).
	Edited func(proto.ProposalEdit)

	mu      sync.Mutex
	next    int
	asks    []Rec
	decided []ProposalDecision
	closed  []Rec
	// decisions are the calls made for the person (decisions.go), not
	// the person's answers to proposals (decided); kept in their own
	// file (DecisionsState), numbered by decisionsNext, written when
	// decisionsDirty. reversing are the ones whose reversal is on its way
	// to their session (ClaimReversal).
	decisions      []DecisionRec
	decisionsNext  int
	decisionsDirty bool
	reversing      map[string]bool
}

var (
	_ Approver  = (*Asks)(nil)
	_ AskKeeper = (*Asks)(nil)
)

// OpenAsks reads the asks kept in st. An index that does not read is kept
// aside (.bad) and the store starts empty: an ask is the person's to
// answer, not the host's to stop starting for. An ask kept before the four
// kinds reads as its kind now (proto.AskKind); what its discussion kept
// (a fork, a working copy, their revisions) is no longer read. The files
// a fork left under dir/asks stay: a fork was a session, and its folder
// is its own.
func OpenAsks(st State, dir string) *Asks {
	a := &Asks{st: st, dir: dir}
	a.openDecisions()
	defer func() { a.next = max(a.next, a.decisionsNext) }() // one count for both files (decideLocked)
	b, err := st.ReadState(AsksState)
	if err != nil || len(b) == 0 {
		return a
	}
	var f askFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("tasks: plan asks: %s: %v (kept as %s.bad)", AsksState, err, AsksState)
		_ = st.WriteState(AsksState+".bad", b)
		_ = st.WriteState(AsksState, nil)
		return a
	}
	for i := range f.Asks {
		f.Asks[i].Kind = proto.AskKind(f.Asks[i].Kind)
	}
	// An ask of a kind gone (the outbox kind, before proposals) cannot be
	// answered: it goes, and its step's owner proposes again.
	f.Asks = slices.DeleteFunc(f.Asks, func(r Rec) bool {
		return r.Kind != proto.AskChoose && r.Kind != proto.AskApprove && r.Kind != proto.AskClarify && r.Kind != proto.AskModel
	})
	a.next, a.asks, a.decided, a.closed = f.Next, f.Asks, f.Decided, f.Closed
	return a
}

func (a *Asks) saveLocked() {
	cut := time.Now().Add(-decidedKeep).UTC().Format(time.RFC3339)
	a.decided = slices.DeleteFunc(a.decided, func(d ProposalDecision) bool { return d.At < cut })
	if n := len(a.closed) - closedMax; n > 0 { // closed asks go with their session (DropSession); past the cap, the oldest
		a.closed = slices.Delete(a.closed, 0, n)
	}
	a.saveDecisionsLocked()
	b, err := json.MarshalIndent(askFile{Next: a.next, Asks: a.asks, Decided: a.decided, Closed: a.closed}, "", "  ")
	if err == nil {
		err = a.st.WriteState(AsksState, b)
	}
	if err != nil {
		log.Printf("tasks: plan asks: %v", err)
	}
}

// Put keeps ask for owner, replacing an open one on the same step (a
// model ask: of the same move); the ask with its id.
func (a *Asks) Put(owner string, ask proto.StepAsk) proto.StepAsk {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.next++
	prefix := a.Prefix
	if prefix == "" {
		prefix = "pa"
	}
	ask.ID = prefix + strconv.Itoa(a.next)
	ask.Kind = proto.AskKind(ask.Kind)
	ask.Revises, ask.RevisedBy = "", ""
	a.asks = slices.DeleteFunc(a.asks, func(r Rec) bool { return sameSlot(r.StepAsk, ask) })
	a.asks = append(a.asks, Rec{Owner: owner, StepAsk: ask})
	a.saveLocked()
	return ask
}

// AskPerson is Put: the Approver.
func (a *Asks) AskPerson(principal string, ask proto.StepAsk) proto.StepAsk {
	return a.Put(principal, ask)
}

// KeepAsk keeps an ask on a step of plan (a session): plansvc's
// AskKeeper, for a host whose plans are kept by Service.
func (a *Asks) KeepAsk(_ context.Context, plan string, ask Ask) (string, error) {
	owner := ""
	if a.PrincipalOf != nil {
		owner = a.PrincipalOf(plan)
	}
	ask.Session = plan
	if ask.At == "" {
		ask.At = time.Now().UTC().Format(time.RFC3339)
	}
	got, err := a.PutAsk(owner, ask)
	return got.ID, err
}

// Take removes and returns owner's ask id.
func (a *Asks) Take(owner, id string) (Rec, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.asks, func(r Rec) bool { return r.ID == id && r.Owner == owner })
	if i < 0 {
		return Rec{}, false
	}
	r := a.asks[i]
	a.asks = slices.Delete(a.asks, i, i+1)
	a.saveLocked()
	return r, true
}

// Restore puts back an ask taken for an answer that did not reach its
// session, unless a newer one took its step meanwhile; its record as
// answered, kept before the acts (answer), goes.
func (a *Asks) Restore(r Rec) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.restoreLocked(r)
	a.saveLocked()
}

// restoreLocked is Restore. Called with a.mu held; the caller saves.
func (a *Asks) restoreLocked(r Rec) {
	a.closed = slices.DeleteFunc(a.closed, func(x Rec) bool { return x.ID == r.ID && x.Status == proto.AskAnswered })
	if slices.ContainsFunc(a.asks, func(x Rec) bool { return sameSlot(x.StepAsk, r.StepAsk) }) {
		return
	}
	a.asks = append(a.asks, r)
}

// sameSlot: x and y are asks one replaces the other of: the same session
// and step, and the same model move (a model ask is on no step).
func sameSlot(x, y proto.StepAsk) bool {
	return x.Session == y.Session && x.Step == y.Step && moveKey(x) == moveKey(y)
}

func moveKey(a proto.StepAsk) string {
	if a.Move == nil {
		return ""
	}
	return a.Move.Fingerprint
}

// OpenMove is session's open model ask for move fingerprint fp.
func (a *Asks) OpenMove(session, fp string) (Rec, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.asks, func(r Rec) bool { return r.Session == session && r.Kind == proto.AskModel && moveKey(r.StepAsk) == fp })
	if i < 0 {
		return Rec{}, false
	}
	return a.asks[i], true
}

// Reopen takes back the person's decision on ask id and puts the ask back
// open, as it was shown (its record as answered: answer keeps it before
// the acts), unless a newer ask took its step: the ask, and whether it
// was found. dund's, for an approval whose acts were pending when dund
// stopped (internal/dund/acts.go reopenPending).
func (a *Asks) Reopen(id string) (Rec, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.closed, func(x Rec) bool { return x.ID == id && x.Status == proto.AskAnswered })
	if i < 0 {
		return Rec{}, false
	}
	r := a.closed[i]
	r.Status, r.Answer = "", nil
	a.decided = slices.DeleteFunc(a.decided, func(x ProposalDecision) bool { return x.ID == id })
	a.restoreLocked(r)
	a.saveLocked()
	return r, true
}

// DecisionOn is the person's decision on ask id, kept (false: none).
func (a *Asks) DecisionOn(id string) (ProposalDecision, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.decided, func(d ProposalDecision) bool { return d.ID == id })
	if i < 0 {
		return ProposalDecision{}, false
	}
	return a.decided[i], true
}

// Drop removes every ask gone says is gone; whether any went.
func (a *Asks) Drop(gone func(Rec) bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.dropLocked(gone, true)
}

// dropLocked is Drop; keep: a proposal that goes is kept closed, dropped
// (closed.go). Called with a.mu held.
func (a *Asks) dropLocked(gone func(Rec) bool, keep bool) bool {
	n := len(a.asks)
	a.asks = slices.DeleteFunc(a.asks, func(r Rec) bool {
		if !gone(r) {
			return false
		}
		if keep {
			a.closeLocked(r, proto.ProposalDropped)
		}
		return true
	})
	if len(a.asks) == n {
		return false
	}
	a.saveLocked()
	return true
}

// DropSession removes a forgotten session's asks, its closed ones too.
func (a *Asks) DropSession(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = slices.DeleteFunc(a.closed, func(r Rec) bool { return r.Session == id })
	if n := len(a.decisions); n > 0 {
		a.decisions = slices.DeleteFunc(a.decisions, func(d DecisionRec) bool {
			if d.Session == id {
				delete(a.reversing, d.ID) // its claim goes with it
				return true
			}
			return false
		})
		a.decisionsDirty = a.decisionsDirty || len(a.decisions) != n
	}
	if !a.dropLocked(func(r Rec) bool { return r.Session == id }, false) {
		a.saveLocked()
	}
}

// Update changes ask id with f, and saves.
func (a *Asks) Update(id string, f func(r *Rec)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.asks {
		if a.asks[i].ID == id {
			f(&a.asks[i])
			a.saveLocked()
			return
		}
	}
}

// All is every kept ask.
func (a *Asks) All() []Rec {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.asks)
}

// Readdress points ask id at to ("" the person), saying why: a hop passed
// over, a forward. Nothing is copied: the ask stays its asker's.
func (a *Asks) Readdress(id, to, name, why string) (Rec, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.asks {
		if a.asks[i].ID == id {
			a.asks[i].To, a.asks[i].ToName, a.asks[i].ToWhy = to, name, why
			a.saveLocked()
			return a.asks[i], true
		}
	}
	return Rec{}, false
}

// WaitingOn is every open ask that waits on session id (StepAsk.To).
func (a *Asks) WaitingOn(id string) []Rec {
	var out []Rec
	for _, r := range a.All() {
		if r.To == id {
			out = append(out, r)
		}
	}
	return out
}

// Record is session's asks as a close reads them (proto.AskRecord): its
// open asks, and the steps whose approve ask was approved, newest last.
func (a *Asks) Record(session string) proto.AskRecord {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out proto.AskRecord
	for _, r := range a.asks {
		if r.Session == session {
			out.Open = append(out.Open, r.StepAsk)
		}
	}
	for _, d := range a.decided {
		if d.Session == session && d.Step != "" && d.Status == proto.ProposalApproved {
			out.Approved = append(out.Approved, d.Step)
		}
	}
	return out
}

// Get is owner's ask id.
func (a *Asks) Get(owner, id string) (Rec, bool) {
	for _, r := range a.All() {
		if r.ID == id && r.Owner == owner {
			return r, true
		}
	}
	return Rec{}, false
}

// PlanView is a session's plan as the asks see it: Known, the session
// exists; Mine, it is the listing principal's (another's is left alone);
// Graph its plan (nil: none); Paused its Budget.Paused.
type PlanView struct {
	Known, Mine bool
	Graph       *taskgraph.Graph
	Paused      string
	// Newer: the ask was put after this view was read, so the view may
	// not show what opened it (a step blocked, a budget paused). It stays
	// open; the next view judges it.
	Newer bool
}

// StillOpen is whether ask r still waits, its session's plan as v: its
// session known; a budget ask while its plan is paused for it; a
// deadline's while its step is open; one that
// waits on a session (To) while its step is open; any other while its
// step is blocked.
func StillOpen(r Rec, v PlanView) bool {
	switch {
	case v.Newer:
		return true
	case !v.Known:
		return false
	case !v.Mine:
		return true
	case r.Budget:
		return v.Paused == PausedBudget
	case r.Step == "":
		return true // a step-less ask (gateway mcpx `ask`): kept while its session is known
	case v.Graph == nil:
		return false
	}
	n := v.Graph.Get(r.Step)
	if r.Deadline {
		// dund's ask at a step's deadline: it lives while the step is
		// open; a step met (or switched) since closes it.
		return n != nil && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped
	}
	if n != nil && planfile.DecidedDoneWhen(n.DoneWhen) && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped && !Answered(n) {
		// An ask-root's ask (DelegatedPlan makes its root `## 1 [ ]`):
		// the root is not blocked while the owner waits, but the ask
		// lives until the person answers it (Answered) or the root
		// closes. A blocked step still waits, as before.
		return true
	}
	if r.To != "" && n != nil {
		// Waiting on a session (owner first): it lives until that session
		// answers or the step is closed; unblocking the step does not
		// take it back (a parent is not done while a child has work).
		return n.Status != taskgraph.Done && n.Status != taskgraph.Dropped
	}
	return n != nil && n.Status == taskgraph.Blocked
}

// Engine is an ask as the engine makes it (the peer op plan_ask),
// checked and made ready to keep: its files under the session's roots.
func Engine(ask *proto.StepAsk, session string, roots []string, at time.Time) (proto.StepAsk, error) {
	if ask == nil {
		return proto.StepAsk{}, errors.New("plan_ask: no ask")
	}
	if strings.TrimSpace(ask.Step) == "" || strings.TrimSpace(ask.Question) == "" {
		return proto.StepAsk{}, errors.New("plan_ask: a step and a question")
	}
	a := *ask
	a.Session, a.At = session, at.UTC().Format(time.RFC3339)
	a.Roots = roots
	a.Kind = proto.AskKind(a.Kind) // an engine from before the four kinds
	if a.Kind == proto.AskModel || a.Move != nil {
		return proto.StepAsk{}, errors.New("plan_ask: a model approval is the host's own ask (move_ask)")
	}
	if a.Doc != "" && !Under(a.Roots, a.Doc) {
		return proto.StepAsk{}, fmt.Errorf("plan_ask: the document %s is outside the session's folder and plan dir", a.Doc)
	}
	for _, p := range a.Picks {
		if !Under(a.Roots, p) {
			return proto.StepAsk{}, fmt.Errorf("plan_ask: the image %s is outside the session's folder and plan dir", p)
		}
	}
	a.Budget = false
	return a, nil
}

// Roots are where a session's ask files may be (its folder and its plan
// dir, as the host knows them), each with its links resolved.
func Roots(dirs ...string) []string {
	var out []string
	for _, r := range dirs {
		if real, err := filepath.EvalSymlinks(r); err == nil {
			r = real
		}
		out = append(out, filepath.Clean(r))
	}
	return out
}

// Under: p is in one of roots.
func Under(roots []string, p string) bool {
	for _, r := range roots {
		if rel, err := filepath.Rel(r, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// ── the answer ─────────────────────────────────────────────────────────

// AnswerWords is what the person said, as the owner is told it ("you
// chose \"B\""), or why the answer does not fit the ask.
func AnswerWords(a proto.StepAsk, p proto.PlanAnswer) (string, error) {
	note := strings.TrimSpace(p.Note)
	with := func(s string) string {
		if note == "" {
			return s
		}
		return s + ", and wrote: " + note
	}
	doc := filepath.Base(a.Doc)
	if Rejected(p) {
		what := "it"
		switch {
		case len(a.Artifacts) > 0:
			what = "proposal " + a.ID + " (" + a.Use + ")"
		case a.Kind == proto.AskApprove:
			what = doc
		}
		if note == "" {
			return RejectedWords + what + ", with no reason", nil
		}
		return RejectedWords + what + ": " + note, nil
	}
	switch a.Kind {
	case proto.AskChoose:
		if len(a.Picks) > 0 {
			if p.Pick == nil || *p.Pick < 0 || *p.Pick >= len(a.Picks) {
				return "", errors.New("pick one of the images")
			}
			i := *p.Pick
			return with(fmt.Sprintf("you chose image %d of %d, %s", i+1, len(a.Picks), filepath.Base(a.Picks[i]))), nil
		}
		choice := strings.TrimSpace(p.Choice)
		switch {
		case choice != "" && !slices.ContainsFunc(a.Options, func(o proto.StepAskOption) bool { return o.Label == choice }):
			return "", fmt.Errorf("%q is not one of the options", choice)
		case choice != "":
			return with(fmt.Sprintf("you chose %q", choice)), nil
		case note != "":
			return "you answered in your own words (none of your options): " + note, nil
		}
		return "", errors.New("pick an option, or write your answer")
	case proto.AskApprove:
		if p.Approve == nil {
			return "", errors.New("approve, or reject (a reason is optional)")
		}
		what := ApprovedWords + doc
		if len(a.Artifacts) > 0 {
			what = ApprovedWords + "proposal " + a.ID + " (" + a.Use + "): " + ArtifactsLine(a.Artifacts)
		}
		if note != "" {
			what += ", with a note: " + note
		}
		return what, nil
	case proto.AskClarify:
		if len(a.Options) == 0 && a.Decides == "" { // a plain question: the person's words
			if note == "" {
				return "", errors.New("write your answer")
			}
			return "you answered: " + note, nil
		}
		if who := strings.TrimSpace(p.Ask); who != "" {
			if note != "" {
				return fmt.Sprintf("you want %s asked, in your words: %s", who, note), nil
			}
			return fmt.Sprintf("you want %s asked", who), nil
		}
		theirs := ""
		if a.Decides != "" && a.Decides != "you" {
			theirs = fmt.Sprintf(" (the call was %s's, you judged: you decided it yourself)", a.Decides)
		}
		choice := strings.TrimSpace(p.Choice)
		switch {
		case choice != "" && !slices.ContainsFunc(a.Options, func(o proto.StepAskOption) bool { return o.Label == choice }):
			return "", fmt.Errorf("%q is not one of the readings", choice)
		case choice != "":
			return with(fmt.Sprintf("you chose the reading %q", choice)) + theirs, nil
		case note != "":
			return "you decided in your own words (none of the readings): " + note + theirs, nil
		}
		return "", errors.New("pick a reading, write your own, or ask the requester or someone else")
	}
	return "", fmt.Errorf("an ask of kind %q: choose, approve or clarify", a.Kind)
}

// Rejected: answer p rejects the ask (Reject, or an approve's false).
func Rejected(p proto.PlanAnswer) bool { return p.Reject || p.Approve != nil && !*p.Approve }

// ApprovedWords start an approval's words: a task's ratchet reads them in
// the step's body (Ratchet).
const ApprovedWords = "you approved "

// RejectedWords start a rejection's.
const RejectedWords = "you rejected "

// AnswerCopy puts the version answered into the owner's plan dir
// (answers/<ask>-r0-<name>), and says where; for an approved document its
// text goes in the message too (at most 16 KiB), so the owner uses it as
// given. The version answered is the one shown: the document's text as it
// was at the ask, not the file now.
func AnswerCopy(a proto.StepAsk, planDir string, p proto.PlanAnswer) (where, extra string) {
	if Rejected(p) {
		return "", ""
	}
	var src string
	switch {
	case a.Kind == proto.AskApprove && a.Doc != "":
		src = a.Doc
	case a.Kind == proto.AskChoose && p.Pick != nil && *p.Pick >= 0 && *p.Pick < len(a.Picks):
		src = a.Picks[*p.Pick]
	default:
		return "", ""
	}
	dir := filepath.Join(planDir, "answers")
	dst := filepath.Join(dir, fmt.Sprintf("%s-r0-%s", a.ID, filepath.Base(src)))
	var b []byte
	if a.Kind == proto.AskApprove {
		b = []byte(a.DocText) // the text shown, as asked
	} else {
		b, _ = os.ReadFile(src)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil || os.WriteFile(dst, b, 0o600) != nil {
		return "", ""
	}
	where = "the version answered: " + dst
	if a.Kind == proto.AskApprove {
		where += " " + DocHash(string(b))
	}
	if a.Kind == proto.AskApprove && len(b) <= 16<<10 {
		extra = "\n\nThe text as the person saw it:\n\n" + string(b)
	}
	return where, extra
}

// AnswerCommands are what an answer sends the owner: the control that
// records what (the answer's words) in the step's body and unblocks it,
// then the message that tells the model. A step-less ask (a gateway
// mcpx `ask`, no plan step to record or unblock) sends the message alone:
// the host's Writer delivers it as a prompt to the asking session.
func AnswerCommands(r Rec, what, extra string, p proto.PlanAnswer) []proto.Command {
	hasStep := strings.TrimSpace(r.Step) != ""
	c := proto.PlanAnswerCtl{Step: r.Step, Line: fmt.Sprintf("(asked %q): %s.", r.Question, what), By: r.ToName}
	state := fmt.Sprintf("Step %s is unblocked ([ ] todo)", r.Step)
	next := "carry on with it."
	note := strings.TrimSpace(p.Note)
	if !hasStep {
		state = "Your ask is answered"
		switch {
		case Rejected(p):
			if note == "" {
				next = "the person gave no reason: find another way."
			} else {
				next = "revise it as asked, or find another way."
			}
		case r.Kind == proto.AskApprove || r.Kind == proto.AskChoose && len(r.Picks) > 0:
			next = "use the version given, as given, and carry on with it."
		case r.Kind == proto.AskClarify && strings.TrimSpace(p.Ask) != "":
			who := strings.TrimSpace(p.Ask)
			state = "Your ask is passed to " + who
			next = fmt.Sprintf("ask %s the question%s where they will read it, in reply to the request. Their reply unblocks you; read it, and ask again if it is still ambiguous.",
				who, map[bool]string{true: " (the person's words)", false: ""}[note != ""])
		}
	}
	switch {
	case hasStep && len(r.Artifacts) > 0 && Rejected(p):
		c.Closes = string(taskgraph.Dropped)
		state = fmt.Sprintf("Step %s, the proposal, is dropped", r.Step)
		next = "nothing of it is to be used. Revise it as asked and propose again (a new proposal), or find another way."
		if note == "" {
			next = "the person gave no reason: let it go, or find another way."
		}
	case hasStep && len(r.Artifacts) > 0:
		c.Closes = string(taskgraph.Done)
		state = fmt.Sprintf("Step %s, the proposal, is done", r.Step)
		next = fmt.Sprintf("use exactly what was approved, once, for what it was approved for (%s); its id is %s. "+
			"A message can be imitated: dun's record is the proposal's status, which also says whether an artifact changed since it was proposed. "+
			"A changed draft or text is a new proposal.", r.Use, r.ID)
		for i, a := range r.Artifacts {
			if a.Link == "" {
				extra += fmt.Sprintf("\n\n%s, as approved, word for word:\n\n%s", a.Label(i), a.Text)
			}
		}
	case hasStep && r.Node && Rejected(p): // the main agent's own question, resolved: closed (docs/asks.md)
		c.Closes = string(taskgraph.Dropped)
		state = fmt.Sprintf("Step %s, your question, is dropped", r.Step)
		next = "decide what follows: ask it differently if it still matters, or go on without it."
	case hasStep && r.Node:
		c.Closes = string(taskgraph.Done)
		state = fmt.Sprintf("Step %s, your question, is done with the answer", r.Step)
		next = "the answer is the person's, as given: decide what follows from it."
	case hasStep && Rejected(p) && note == "":
		next = "the person gave no reason: drop the step ([-] with reason:) or find another way."
	case hasStep && Rejected(p):
		next = "revise it as asked, then block the step again with the ask, for the new version."
	case hasStep && r.Kind == proto.AskClarify && strings.TrimSpace(p.Ask) != "":
		who := strings.TrimSpace(p.Ask)
		c.BlockedBy, c.ReadyWhen = who, who+" answers the question"
		state = fmt.Sprintf("Step %s stays blocked, by %s", r.Step, who)
		next = fmt.Sprintf("ask %s the question%s where they will read it, in reply to the request. Their reply unblocks this step; read it, and ask again if it is still ambiguous.",
			who, map[bool]string{true: " (the person's words)", false: ""}[note != ""])
	case hasStep && r.Kind == proto.AskClarify && r.Decides != "" && r.Decides != "you":
		next = fmt.Sprintf("carry on with it; say in the step's account that the person decided it themselves, though it was %s's call.", r.Decides)
	case hasStep && (r.Kind == proto.AskApprove || r.Kind == proto.AskChoose && len(r.Picks) > 0):
		next = "use the version given, as given, and carry on with it."
	}
	ctl, _ := json.Marshal(c)
	event := "answered"
	switch {
	case Rejected(p):
		event = "rejected"
	case r.Kind == proto.AskApprove:
		event = "approved"
	}
	item := fmt.Sprintf("step %s (%q)", r.Step, r.Question)
	if !hasStep {
		item = fmt.Sprintf("your ask (%q)", r.Question)
	}
	msg := Resolution{Item: item, Event: event, By: r.ToName,
		What: []string{what + "."}, Next: []string{state + ": " + next + extra}, Wake: true}.Notice().Text()
	user := proto.NewCommand("", &proto.User{Content: msg})
	if !hasStep {
		return []proto.Command{user}
	}
	return []proto.Command{
		proto.NewCommand("", &proto.ControlCmd{ID: "plan-answer", Action: string(ctl)}),
		user,
	}
}

// AnswerTo is where an answer goes: the Writer that delivers it, the
// owner's plan dir (the version answered is copied there), and a
// session's name for an error.
type AnswerTo struct {
	Writer  Writer
	PlanDir func(session string) string
	Name    func(session string) string
	// By is who answers: "" the person; else the session the ask waits
	// on (StepAsk.To), by its name, which the words name in place of
	// "you" (owner first). The host sets it, never the answer.
	By string
	// Person: the answer is the person's own, from their client (the desk,
	// the TUI, the gateway; never a session's op, a message or a reading
	// of their words). The host sets it, never the answer. An ask that
	// makes acts (MakesActs) takes no other answer.
	Person bool
	// Decided is the host's hook on the person's decision on an ask that
	// makes acts (MakesActs): given the decision and the text shown, it
	// records the acts (dund), after the decision is kept and before the
	// control goes. An error takes the answer back, as a control not sent
	// does. Start, called once the control went, starts what the acts
	// spawn, off the caller: nothing spawns under this answer's call. Undo,
	// called when the control did not go, takes the acts back with the
	// decision, so an answer again makes its own. nil: no acts.
	Decided func(d ProposalDecision, shown string) (DecidedActs, error)
}

// DecidedActs are what the host does once an answer's control went
// (Start) or did not (Undo); nil, nothing.
type DecidedActs struct {
	Start, Undo func()
}

// MakesActs: ask r's subject names a kind of acts (proto.AskSubject.Acts):
// the host makes work from its approved text, so only the person answers
// it, from their own client (docs/notes/improve-process.md "What is
// trusted").
func MakesActs(r proto.StepAsk) bool { return r.Subject != nil && r.Subject.Acts != "" }

// ErrTextChanged: the text the person approved is not the ask's text now
// (a revision since they read it, or a client that does not say which
// text it showed).
var ErrTextChanged = errors.New("the text changed since you read it")

// errPersonOnly: an answer to an ask that makes acts not from the
// person's own client.
func errPersonOnly(r Rec) error {
	return fmt.Errorf("ask:%s starts work from its text: only the person answers it, from their own client (the desk); no session answers it, forwards it or reads it from their words", r.ID)
}

// Answer delivers the person's answer to their ask p.ID, whose record is
// r (found, still open): the control and the message, through the
// Writer. This is every surface's one answer path: the chat's card, the
// Asks and the phone all post the same answer, and the first to arrive
// takes the ask (Take); the others find it gone (ErrNoAsk). The answer is
// on the version shown, a copy of which goes into the owner's plan dir.
// The ask is gone once both went; when they could not, it is kept.
func (a *Asks) Answer(principal string, r Rec, p proto.PlanAnswer, to AnswerTo) (proto.PlanAnswered, error) {
	return a.answer(principal, r, p, to, "")
}

// answer is Answer, its words followed by cite (an answer in words: whose
// words, in which message).
func (a *Asks) answer(principal string, r Rec, p proto.PlanAnswer, to AnswerTo, cite string) (proto.PlanAnswered, error) {
	shown := r.StepAsk
	what, err := AnswerWords(shown, p)
	if err != nil {
		return proto.PlanAnswered{}, err
	}
	if MakesActs(shown) && (to.By != "" || !to.Person) {
		return proto.PlanAnswered{}, errPersonOnly(r)
	}
	if to.By != "" { // every answer's words start "you …"
		what = to.By + strings.TrimPrefix(what, "you")
	}
	what += cite
	r, ok := a.Take(principal, p.ID)
	if !ok {
		return proto.PlanAnswered{}, ErrNoAsk // another answer took it
	}
	r.ToName = to.By // the answer's words and the step's paragraph name who answered ("" the person)
	// An approval binds the version shown (revise.go): a revision since
	// is told, and the ask stays for the person to read again.
	if v := max(p.Version, 1); len(r.Artifacts) > 0 && !Rejected(p) && v != AskVersion(r.StepAsk) {
		a.Restore(r)
		return proto.PlanAnswered{}, staleErr(r.StepAsk, v)
	}
	// An approval of a document binds the text shown: the client says the
	// hash of the text it showed (PlanAnswer.DocHash); another hash is a
	// revision since. A client that says none (an older desk) is taken at
	// the ask's text, except on an ask that makes acts.
	docHash := ""
	if r.Kind == proto.AskApprove && r.Doc != "" && !Rejected(p) {
		docHash = DocHash(r.DocText)
		if got := strings.TrimSpace(p.DocHash); got != "" && got != docHash || got == "" && MakesActs(r.StepAsk) {
			a.Restore(r)
			if got == "" {
				return proto.PlanAnswered{}, fmt.Errorf("%w, or your client did not say which text it showed (an older desk): update it, read ask:%s again and answer what you see", ErrTextChanged, r.ID)
			}
			return proto.PlanAnswered{}, fmt.Errorf("%w: read ask:%s again and answer what you see", ErrTextChanged, r.ID)
		}
	}
	given, extra := "", ""
	if to.PlanDir != nil {
		given, extra = AnswerCopy(shown, to.PlanDir(r.Session), p)
	}
	if given != "" {
		what += " (" + given + ")"
	}
	// An approve ask's answer is the record a close reads (Record), and the
	// one an engine checks an approved version against (DocHash): kept
	// before the control goes, so the engine that acts on the control finds
	// it, and taken back when the control does not go.
	decided := len(r.Artifacts) > 0 || r.Kind == proto.AskApprove
	sent := what
	if strings.TrimSpace(r.Step) != "" {
		sent = "step " + r.Step + ": " + what
	}
	ans := proto.AskAnswer{By: to.By, At: time.Now().UTC().Format(time.RFC3339), Words: sent,
		Choice: strings.TrimSpace(p.Choice), Pick: p.Pick, Note: strings.TrimSpace(p.Note), Ask: strings.TrimSpace(p.Ask), Rejected: Rejected(p)}
	var acts DecidedActs
	if decided {
		st := proto.ProposalApproved
		if Rejected(p) {
			st = proto.ProposalRejected
		}
		d := ProposalDecision{ID: r.ID, Session: r.Session, Step: r.Step, By: to.By, Owner: r.Owner, Status: st,
			Note: strings.TrimSpace(p.Note), Use: r.Use, Artifacts: r.Artifacts, Subject: r.Subject, DocHash: docHash, Person: to.Person && to.By == ""}
		a.decide(d)
		if MakesActs(r.StepAsk) && to.Decided != nil {
			// Its record as answered, before the acts: what a dund that
			// stops before Start reopens (Reopen); Restore takes it back.
			a.mu.Lock()
			a.answeredLocked(r, ans)
			a.saveLocked()
			a.mu.Unlock()
			got, err := to.Decided(d, r.DocText) // the text whose hash the client said (above)
			if err != nil {
				a.undecide(r.ID)
				a.Restore(r)
				return proto.PlanAnswered{}, fmt.Errorf("the acts of your answer were not recorded (kept, answer again): %w", err)
			}
			acts = got
		}
	}
	if err := to.Writer.WriteCommands(r.Session, AnswerCommands(r, what, extra, p)...); err != nil {
		if acts.Undo != nil {
			acts.Undo() // the acts go with the decision: an answer again makes its own
		}
		if decided {
			a.undecide(r.ID)
		}
		a.Restore(r)
		name := r.Session
		if to.Name != nil {
			if n := to.Name(r.Session); n != "" {
				name = n
			}
		}
		return proto.PlanAnswered{}, fmt.Errorf("the answer did not reach session %s (kept, answer again): %w", name, err)
	}
	if acts.Start != nil {
		acts.Start()
	}
	a.mu.Lock()
	a.answeredLocked(r, ans)
	a.saveLocked()
	a.mu.Unlock()
	return proto.PlanAnswered{Sent: sent}, nil
}

// undecide takes back the decision on ask id (its answer did not go).
func (a *Asks) undecide(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.decided = slices.DeleteFunc(a.decided, func(x ProposalDecision) bool { return x.ID == id })
	a.saveLocked()
}

// DocHash is the hash of an approve ask's text as shown, as an approval's
// line and its decision name it: "sha256:<hex>".
func DocHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// decide keeps the person's answer to a proposal.
func (a *Asks) decide(d ProposalDecision) {
	a.mu.Lock()
	defer a.mu.Unlock()
	d.At = time.Now().UTC().Format(time.RFC3339)
	a.decided = slices.DeleteFunc(a.decided, func(x ProposalDecision) bool { return x.ID == d.ID })
	a.decided = append(a.decided, d)
	a.saveLocked()
}

// Approved: the person's decision on ask id is kept, an approval (dund
// starts an act of it only then: an answer whose control did not go was
// taken back).
// Known: a decision on ask id is kept (not pruned: decidedKeep).
func (a *Asks) Known(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(a.decided, func(d ProposalDecision) bool { return d.ID == id })
}

func (a *Asks) Approved(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(a.decided, func(d ProposalDecision) bool { return d.ID == id && d.Status == proto.ProposalApproved })
}

// Decided: the person answered an ask whose subject is item (an approval
// or a rejection, kept): dund then refuses a change to the item's steps
// and its merge (docs/notes/improve-process.md "What is trusted").
func (a *Asks) Decided(item string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(a.decided, func(d ProposalDecision) bool { return d.Subject != nil && d.Subject.Item == item })
}

// Status is session's proposal id as this host keeps it (propose.go):
// pending while its ask is open, else the person's answer; approved, it is
// changed when an artifact of now (the artifacts as they are, none: not
// asked) is not one approved. Only the person's answer makes it approved,
// and only the session that proposed it is told.
func (a *Asks) Status(session, id string, now []proto.Artifact) proto.ProposalStatus {
	id = strings.TrimSpace(id)
	out := proto.ProposalStatus{ID: id, Status: proto.ProposalUnknown}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.asks {
		if r.ID == id && r.Session == session && len(r.Artifacts) > 0 {
			out.Status, out.Use, out.Artifacts, out.Step = proto.ProposalPending, r.Use, r.Artifacts, r.Step
			out.Uncovered = Uncovered(r.Artifacts, now)
			return out
		}
	}
	for _, d := range a.decided {
		if d.ID != id || d.Session != session {
			continue
		}
		out.Status, out.Note, out.Use, out.Artifacts, out.Step, out.Hash, out.Subject = d.Status, d.Note, d.Use, d.Artifacts, d.Step, d.DocHash, d.Subject
		if d.Status == proto.ProposalApproved {
			if out.Uncovered = Uncovered(d.Artifacts, now); len(out.Uncovered) > 0 {
				out.Status = proto.ProposalChanged
			}
		}
		return out
	}
	return out
}

// StatusText is a proposal's status as its owner reads it.
func StatusText(st proto.ProposalStatus) string {
	switch st.Status {
	case proto.ProposalPending:
		s := "proposal " + st.ID + " is pending: the person has not answered it. Do not use it yet."
		if len(st.Uncovered) > 0 {
			s += " These are not what was proposed (changed since): " + strings.Join(st.Uncovered, ", ") + "."
		}
		return s
	case proto.ProposalApproved:
		return "proposal " + st.ID + " is approved (" + st.Use + "): " + ArtifactsLine(st.Artifacts) + withNote(st.Note) + ". Use exactly these."
	case proto.ProposalChanged:
		return "proposal " + st.ID + " was approved, and these changed since proposed, so the approval does not cover them: " +
			strings.Join(st.Uncovered, ", ") + ". Use what was approved (" + ArtifactsLine(st.Artifacts) + "), or propose the new version."
	case proto.ProposalRejected:
		return "proposal " + st.ID + " was rejected" + withNote(st.Note) + ". Nothing of it is to be used."
	case proto.ProposalWithdrawn:
		return "proposal " + st.ID + " was withdrawn (" + st.Note + "). Nothing of it is to be used; propose anew if it is wanted again."
	}
	return "no proposal of this session has the id " + st.ID + "."
}

func withNote(n string) string {
	if n == "" {
		return ""
	}
	return ", with the note: " + n
}
