package plansvc

import (
	"context"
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
// side), then the message that tells the model ("[plan ask] step 5 …: you
// chose …").
//
// This is the one ask store (docs/decisions.md "One ask"): every ask the
// person answers later, of any of the four kinds, is a Rec here, on dund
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
}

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

	mu   sync.Mutex
	next int
	asks []Rec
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
	a.next, a.asks = f.Next, f.Asks
	return a
}

func (a *Asks) saveLocked() {
	b, err := json.MarshalIndent(askFile{Next: a.next, Asks: a.asks}, "", "  ")
	if err == nil {
		err = a.st.WriteState(AsksState, b)
	}
	if err != nil {
		log.Printf("tasks: plan asks: %v", err)
	}
}

// Put keeps ask for owner, replacing an open one on the same step; the
// ask with its id.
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
	a.asks = slices.DeleteFunc(a.asks, func(r Rec) bool { return r.Session == ask.Session && r.Step == ask.Step })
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
	return a.Put(owner, ask).ID, nil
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
// session, unless a newer one took its step meanwhile.
func (a *Asks) Restore(r Rec) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if slices.ContainsFunc(a.asks, func(x Rec) bool { return x.Session == r.Session && x.Step == r.Step }) {
		return
	}
	a.asks = append(a.asks, r)
	a.saveLocked()
}

// Drop removes every ask gone says is gone; whether any went.
func (a *Asks) Drop(gone func(Rec) bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := len(a.asks)
	a.asks = slices.DeleteFunc(a.asks, gone)
	if len(a.asks) == n {
		return false
	}
	a.saveLocked()
	return true
}

// DropSession removes a forgotten session's asks.
func (a *Asks) DropSession(id string) { a.Drop(func(r Rec) bool { return r.Session == id }) }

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
}

// StillOpen is whether ask r still waits on the person, its session's
// plan as v: its session known; a budget ask while its plan is paused for
// it; any other while its step is blocked.
func StillOpen(r Rec, v PlanView) bool {
	switch {
	case !v.Known:
		return false
	case !v.Mine:
		return true
	case r.Budget:
		return v.Paused == PausedBudget
	case v.Graph == nil:
		return false
	}
	n := v.Graph.Get(r.Step)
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
		switch a.Kind {
		case proto.AskApprove:
			what = doc
		case proto.AskOutbox:
			what = "the outbox item for " + outboxTo(a)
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
		if note != "" {
			return ApprovedWords + doc + ", with a note: " + note, nil
		}
		return ApprovedWords + doc, nil
	case proto.AskOutbox:
		if p.Approve == nil || !*p.Approve {
			return "", errors.New("approve and send, reject (a reason is optional), or discuss it")
		}
		if strings.TrimSpace(p.Item) == "" {
			return "", errors.New("an outbox item is approved where its publish gate is (the desk, through dun-acp): nothing else can give the publishing call its id")
		}
		what := ApprovedWords + "outbox item " + p.Item + " for " + outboxTo(a)
		if a.Outbox != nil && a.Outbox.Mode == "draft" {
			what += ", the draft " + a.Outbox.Link + " at version " + a.Outbox.Version
		} else if p.Rev > 0 {
			what += fmt.Sprintf(", revision %d of its text (the person's edit)", p.Rev)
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
	return "", fmt.Errorf("an ask of kind %q: choose, approve, clarify or outbox", a.Kind)
}

// Rejected: answer p rejects the ask (Reject, or an approve's false).
func Rejected(p proto.PlanAnswer) bool { return p.Reject || p.Approve != nil && !*p.Approve }

// outboxTo is where an outbox ask's item goes, in words.
func outboxTo(a proto.StepAsk) string {
	if a.Outbox == nil || a.Outbox.To == "" {
		return "its destination"
	}
	return a.Outbox.To
}

// ApprovedWords start an approval's words: a task's ratchet reads them in
// the step's body (Ratchet).
const ApprovedWords = "you approved "

// RejectedWords start a rejection's.
const RejectedWords = "you rejected "

// OutboxArg is the argument a publishing call carries the approved item's
// id in; the gateway takes it out before the call goes on (acpgw
// outbox.go).
const OutboxArg = "_outbox"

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
	if a.Kind == proto.AskApprove && len(b) <= 16<<10 {
		extra = "\n\nThe text as the person saw it:\n\n" + string(b)
	}
	return where, extra
}

// AnswerCommands are what an answer sends the owner: the control that
// records what (the answer's words) in the step's body and unblocks it,
// then the message that tells the model.
func AnswerCommands(r Rec, what, extra string, p proto.PlanAnswer) []proto.Command {
	c := proto.PlanAnswerCtl{Step: r.Step, Line: fmt.Sprintf("(asked %q): %s.", r.Question, what)}
	state := fmt.Sprintf("Step %s is unblocked ([ ] todo)", r.Step)
	next := "carry on with it."
	note := strings.TrimSpace(p.Note)
	switch {
	case Rejected(p) && note == "":
		next = "the person gave no reason: drop the step ([-] with reason:) or find another way."
	case Rejected(p) && r.Kind == proto.AskOutbox:
		next = "revise the item as asked (its text, or the draft and its new version), then block the step again ([!] blocked by: you): it comes back as a new outbox item."
	case Rejected(p):
		next = "revise it as asked, then block the step again with the ask, for the new version."
	case r.Kind == proto.AskOutbox:
		next = fmt.Sprintf("publish exactly what was approved, once: the publishing tool's call carries the argument %s: %q, and is refused without it or with anything else. "+
			"Then close the step.", OutboxArg, p.Item)
		if it := r.Outbox; it != nil && strings.TrimSpace(p.Item) != "" {
			// The approval for the engine's own gate (harness/outbox.go):
			// the item as asked, a text item's text as approved.
			ap := &proto.OutboxApproved{ID: p.Item, OutboxItem: *it, Rev: p.Rev}
			if it.Mode != "draft" && p.Text != "" {
				ap.Text = p.Text
			}
			c.Outbox = ap
		}
		if r.Outbox != nil && r.Outbox.Mode == "draft" {
			next += fmt.Sprintf(" The draft must still be at version %s: a newer one is a new item.", r.Outbox.Version)
		} else if p.Text != "" {
			extra += "\n\nThe text as approved, to send word for word:\n\n" + p.Text
		}
	case r.Kind == proto.AskClarify && strings.TrimSpace(p.Ask) != "":
		who := strings.TrimSpace(p.Ask)
		c.BlockedBy, c.ReadyWhen = who, who+" answers the question"
		state = fmt.Sprintf("Step %s stays blocked, by %s", r.Step, who)
		next = fmt.Sprintf("ask them through the outbox: a new step, [!] blocked by: you, outbox: text, to: (where %s will read it), in reply to: (the request), why:, "+
			"and the question as its text%s. Their reply unblocks this step; read it, and ask again if it is still ambiguous.", who, map[bool]string{true: " (the person's words)", false: ""}[note != ""])
	case r.Kind == proto.AskClarify && r.Decides != "" && r.Decides != "you":
		next = fmt.Sprintf("carry on with it; say in the step's account that the person decided it themselves, though it was %s's call.", r.Decides)
	case r.Kind == proto.AskApprove || r.Kind == proto.AskChoose && len(r.Picks) > 0:
		next = "use the version given, as given, and carry on with it."
	}
	ctl, _ := json.Marshal(c)
	msg := fmt.Sprintf("[plan ask] step %s (%q): %s. %s: %s%s", r.Step, r.Question, what, state, next, extra)
	return []proto.Command{
		proto.NewCommand("", &proto.ControlCmd{ID: "plan-answer", Action: string(ctl)}),
		proto.NewCommand("", &proto.User{Content: msg}),
	}
}

// AnswerTo is where an answer goes: the Writer that delivers it, the
// owner's plan dir (the version answered is copied there), and a
// session's name for an error.
type AnswerTo struct {
	Writer  Writer
	PlanDir func(session string) string
	Name    func(session string) string
}

// Answer delivers the person's answer to their ask p.ID, whose record is
// r (found, still open): the control and the message, through the
// Writer. This is every surface's one answer path: the chat's card, the
// Asks and the phone all post the same answer, and the first to arrive
// takes the ask (Take); the others find it gone (ErrNoAsk). The answer is
// on the version shown, a copy of which goes into the owner's plan dir.
// The ask is gone once both went; when they could not, it is kept.
func (a *Asks) Answer(principal string, r Rec, p proto.PlanAnswer, to AnswerTo) (proto.PlanAnswered, error) {
	shown := r.StepAsk
	what, err := AnswerWords(shown, p)
	if err != nil {
		return proto.PlanAnswered{}, err
	}
	r, ok := a.Take(principal, p.ID)
	if !ok {
		return proto.PlanAnswered{}, ErrNoAsk // another answer took it
	}
	given, extra := "", ""
	if to.PlanDir != nil {
		given, extra = AnswerCopy(shown, to.PlanDir(r.Session), p)
	}
	if given != "" {
		what += " (" + given + ")"
	}
	if err := to.Writer.WriteCommands(r.Session, AnswerCommands(r, what, extra, p)...); err != nil {
		a.Restore(r)
		name := r.Session
		if to.Name != nil {
			if n := to.Name(r.Session); n != "" {
				name = n
			}
		}
		return proto.PlanAnswered{}, fmt.Errorf("the answer did not reach session %s (kept, answer again): %w", name, err)
	}
	return proto.PlanAnswered{Sent: "step " + r.Step + ": " + what}, nil
}
