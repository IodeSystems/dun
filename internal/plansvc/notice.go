package plansvc

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// Notices: what dun tells an agent about a plan, in one envelope, routed
// by one rule (docs/sessions.md "Who is told"): every change to a step
// goes to whoever works it, except the writer. A save's changes are one
// notice a recipient; notices for a busy or sleeping agent are merged into
// one message when they are delivered (Inbox); only those that need
// action wake it (Notice.Wake).

// NoticeMark starts every notice: the desk shows a message that starts
// with a bracketed tag as dun's, a quiet line, not the person's.
const NoticeMark = "[dun] "

// Who is told.
const (
	// ToSession is the plan's own session agent (its owner, or the
	// session the plan is of).
	ToSession = ""
	// ToOwner prefixes the task a delegated step made (its plan id
	// follows): the change is its contract's.
	ToOwner = "owner "
)

// Notice is one thing dun tells an agent: an event of a plan's step (Step
// "" one of the plan's), who made it, and the diff or the account.
type Notice struct {
	Plan  string // the plan, as the agent knows it
	Step  string
	Event string // "changed", "closed", "need met", "answered", …
	By    string // who made it ("you" the person, "dun" the host)
	Body  []string
	// Wake: the notice needs action — an answer, a need met or lost, a
	// contract change of a step the agent works, a budget event — and
	// starts a turn of an idle agent. Else it waits for the agent's next
	// turn and never starts one.
	Wake bool
	// To is who is told: ToSession, a child ("child N"), or ToOwner+id.
	To string
}

// Head is the envelope's line: "[dun] <plan> step N: <event> by <who>",
// or "[dun] <event> by <who>" for a notice of no plan (a peer's message, dund
// about the service: the session's inbox, docs/sessions.md "The inbox").
func (n Notice) Head() string {
	var b strings.Builder
	b.WriteString(NoticeMark)
	b.WriteString(n.Plan)
	if n.Step != "" {
		if n.Plan != "" {
			b.WriteString(" ")
		}
		b.WriteString("step " + n.Step)
	}
	if n.Plan != "" || n.Step != "" {
		b.WriteString(": ")
	}
	b.WriteString(n.Event)
	if n.By != "" {
		b.WriteString(" by " + n.By)
	}
	return b.String()
}

// Text is the notice as the agent reads it: the head, then the body.
func (n Notice) Text() string {
	if len(n.Body) == 0 {
		return n.Head()
	}
	return n.Head() + "\n" + strings.Join(n.Body, "\n")
}

// Digest is notices as one message, oldest first, and whether any needs
// action. Each keeps its envelope; one in a row identical to the last is
// left out.
func Digest(ns []Notice) (string, bool) {
	var parts []string
	wake := false
	for _, n := range ns {
		t := n.Text()
		if len(parts) > 0 && parts[len(parts)-1] == t {
			continue
		}
		parts = append(parts, t)
		wake = wake || n.Wake
	}
	return strings.Join(parts, "\n\n"), wake
}

// IsNotice reports whether text is a notice (or a digest of them).
func IsNotice(text string) bool { return strings.HasPrefix(text, NoticeMark) }

// Inbox holds notices for agents that are busy or asleep, by recipient,
// so each gets them as one message at its turn's end or its wake.
type Inbox struct {
	mu sync.Mutex
	m  map[string][]Notice
}

// Put keeps ns for to.
func (b *Inbox) Put(to string, ns ...Notice) {
	if len(ns) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[string][]Notice{}
	}
	b.m[to] = append(b.m[to], ns...)
}

// Has reports whether a notice is kept for to.
func (b *Inbox) Has(to string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.m[to]) > 0
}

// Wakes reports whether a notice kept for to needs action.
func (b *Inbox) Wakes(to string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, n := range b.m[to] {
		if n.Wake {
			return true
		}
	}
	return false
}

// Take is what is kept for to, as one message ("" none), and whether it
// needs action; it is no longer kept.
func (b *Inbox) Take(to string) (string, bool) { return Digest(b.TakeNotices(to)) }

// TakeNotices removes the notices stored for to and returns them, in order.
func (b *Inbox) TakeNotices(to string) []Notice {
	b.mu.Lock()
	defer b.mu.Unlock()
	ns := b.m[to]
	delete(b.m, to)
	return ns
}

// Return puts ns, taken and not delivered, back for to, ahead of any put
// since.
func (b *Inbox) Return(to string, ns []Notice) {
	if len(ns) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil {
		b.m = map[string][]Notice{}
	}
	b.m[to] = append(slices.Clone(ns), b.m[to]...)
}

// RouteOpts is who a change is by, and what the plan is called.
type RouteOpts struct {
	Plan string // the plan as its agents know it
	// By is the writer ("" the host: its own changes — answers, check
	// results, another plan's word — arrive as their own messages). Self
	// is how By names the plan's session agent; Skip, the step whose child
	// wrote (a child names itself by its step).
	By, Self, Skip string
	// Who is By as the notice says it ("" By).
	Who string
}

// Route is who is told what of the change from stored to next: whoever
// works each changed step, except the writer —
//
//   - a child working a [>] step: the step's diff and its needs reopened,
//     as a contract change (wakes);
//   - the plan's session agent, for a change by anyone else (not the
//     host): the step's diff; it wakes for a step still open, and waits for
//     its next turn for a step done or dropped;
//   - a delegated step's task (delegate: <task>): a change of the step's
//     title, done when or body, its contract (wakes).
func Route(stored, next *taskgraph.Graph, o RouteOpts) []Notice {
	who := o.Who
	if who == "" {
		who = o.By
	}
	var out []Notice
	for _, n := range next.Nodes {
		s := stored.Get(n.ID)
		diff := stepDiff(s, n)
		reopened := reopenedNeeds(stored, next, n)
		if len(diff) == 0 && len(reopened) == 0 {
			continue
		}
		// A worker of its own: a child, or whoever a host gave the step to
		// (parent: the session agent itself).
		child := n.Owner != "" && n.Owner != "parent" && n.Status == taskgraph.Doing &&
			s != nil && s.Status == taskgraph.Doing && s.Owner == n.Owner
		if child && n.ID != o.Skip && n.Owner != o.By {
			body := append([]string{"(- before, + now)"}, diff...)
			body = append(body, reopened...)
			body = append(body, "Work to the step as it is now ($DUN_PLAN has it); your report is checked against it.")
			out = append(out, Notice{Plan: o.Plan, Step: n.ID, Event: "changed while you work it", By: who, Body: body, Wake: true, To: n.Owner})
		}
		if o.By != "" && o.By != o.Self && len(diff) > 0 {
			open := n.Status != taskgraph.Done && n.Status != taskgraph.Dropped
			out = append(out, Notice{Plan: o.Plan, Step: n.ID, Event: eventOf(s, n), By: who,
				Body: append([]string{"(- before, + now)"}, diff...), Wake: open && !child, To: ToSession})
		}
		if t := planfile.Delegate(n); t != "" && !planfile.DelegateRequest(t) && s != nil && o.By != "" &&
			n.Status != taskgraph.Done && n.Status != taskgraph.Dropped && contractChanged(s, n) {
			out = append(out, Notice{Plan: o.Plan, Step: n.ID, Event: "contract changed", By: who,
				Body: append([]string{"(- before, + now)"}, contractDiff(s, n)...), Wake: true, To: ToOwner + t})
		}
	}
	return out
}

// eventOf names a step's change from s (nil: new) to n.
func eventOf(s, n *taskgraph.Node) string {
	if s == nil {
		return "added"
	}
	if s.Status == n.Status {
		return "changed"
	}
	switch n.Status {
	case taskgraph.Done:
		return "closed"
	case taskgraph.Dropped:
		return "dropped"
	case taskgraph.Blocked:
		return "blocked"
	case taskgraph.Doing:
		return "started"
	}
	if s.Status == taskgraph.Done {
		return "reopened"
	}
	return "changed"
}

// stepDiff is the step's lines that changed, - before and + now, at most
// tellMax (Result, the report's path dun sets as a run ends, left out).
func stepDiff(s, n *taskgraph.Node) []string {
	b := *n
	b.Result = ""
	after := planfile.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&b}}, n.ID)
	before := ""
	if s != nil {
		a := *s
		a.Result = ""
		before = planfile.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&a}}, n.ID)
	}
	return capped(planfile.LineDiff(before, after))
}

func capped(lines []string) []string {
	if len(lines) > tellMax {
		return append(lines[:tellMax:tellMax], "…")
	}
	return lines
}

// reopenedNeeds is a line for each need of n that was done and is not.
func reopenedNeeds(stored, next *taskgraph.Graph, n *taskgraph.Node) []string {
	var out []string
	for _, id := range n.Needs {
		was, now := stored.Get(id), next.Get(id)
		if was != nil && now != nil && was.Status == taskgraph.Done && now.Status != taskgraph.Done {
			out = append(out, fmt.Sprintf("step %s, which your step needs, was reopened (it is %s now): what you build on it may change", id, now.Status))
		}
	}
	return out
}

// contract is a step's contract: its title, done when and body, less
// dun's notes and answers in it (the host's word, not the contract).
func contract(n *taskgraph.Node) string {
	var body []string
	for _, p := range strings.Split(strings.TrimSpace(n.Details), "\n\n") {
		if !strings.HasPrefix(p, planfile.NotePrefix) && !planfile.IsAnswer(p) {
			body = append(body, p)
		}
	}
	return "title: " + n.Title + "\ndone when: " + n.DoneWhen + "\n" + strings.Join(body, "\n\n")
}

func contractChanged(s, n *taskgraph.Node) bool { return contract(s) != contract(n) }

func contractDiff(s, n *taskgraph.Node) []string {
	return capped(planfile.LineDiff(contract(s), contract(n)))
}

// Resolution is the one shape of every item's resolution or correction as
// its owner is told it (Carl 2026-12-19, unifying discussions; docs/asks.md
// "One wake for every resolution"): a plan ask node or a proposal answered
// (AnswerCommands), one of the person's asks confirmed or corrected (dund
// yourasks.go), a session review decided (the gateway's, recorded on the
// review: a closed session has no owner to tell). One hop, a notice:
//
//	[dun] <item> <event> by you
//	<what was decided or changed>
//	Their words: "…" · "…"
//	<what follows for the owner>
type Resolution struct {
	Item  string   // `step 5 ("Which name?")`, `your ask ya3 "fix it"`, `the project review of “x”`
	Event string   // answered, approved, rejected, confirmed, corrected, reopened, dropped
	What  []string // what was decided or changed
	Said  []string // the person's own words (each quoted here), told once
	Next  []string // what follows for the owner
	Wake  bool
	By    string // who answered ("" you, the person)
}

// Notice is r as the notice its owner reads.
func (r Resolution) Notice() Notice {
	by := r.By
	if by == "" {
		by = "you"
	}
	n := Notice{Event: strings.TrimSpace(r.Item + " " + r.Event), By: by, Wake: r.Wake}
	n.Body = append(n.Body, r.What...)
	if l := SaidLine(r.Said); l != "" {
		n.Body = append(n.Body, l)
	}
	n.Body = append(n.Body, r.Next...)
	return n
}

// SaidLine is the person's own words as a resolution carries them: each
// quoted, "" none.
func SaidLine(words []string) string {
	var q []string
	for _, w := range words {
		if w = strings.TrimSpace(w); w != "" {
			q = append(q, fmt.Sprintf("%q", w))
		}
	}
	if len(q) == 0 {
		return ""
	}
	return "Their words: " + strings.Join(q, " · ")
}
