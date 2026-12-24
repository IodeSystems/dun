package plansvc

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// The plan file's ratchet (docs/plan-format.md "What an edit may not do";
// Carl 2026-12-17: "What about just getting the markdown file, editing it
// and having it apply or error?"). An edit of the plan file is parsed and
// diffed against the plan as last applied; it applies whole, or not at
// all, and every problem is said at once with its line. One check for
// every place a plan file is edited: the file watcher (watch.go), dun's
// engine's write tool and bash check (harness), and the structure tool's
// validator (DocValidator) all call CheckText.
//
// Refused:
//
//   - the file's form and taskgraph's rules (planfile.CheckPreamble: ids,
//     titles, done when, needs and cycles in the plan, a step deleted
//     rather than dropped, status moves the transitions table refuses, a
//     close with no account);
//   - a text older than a change it would undo (planfile.Stale);
//   - dun's fields: a done step's account, the result line, a child's
//     owner line, a [>] step's dispatch fields, a dropped step brought
//     back;
//   - a reopen past MaxReopens (the host keeps the count);
//   - a step blocked by you with no ask, an ask's fields on a step that
//     is not, and an ask's options that do not make a choice;
//   - an answer ("Answer from you …") written by anyone but the person;
//   - a delegate line that is not "spawn" or the host's own;
//   - a sub-agent's edit of more than its own step's details.
//
// The host adds what needs it: a cycle through other plans (Refs), the
// task ratchet (Guard), an ask's files (BuildAsk), and a close of a step
// with a command where no check can run.

// Problem is one thing wrong with an edit: its line in the text (0 none),
// the step ("" none), and what is wrong, in the plan's words.
type Problem struct {
	Line int    `json:"line,omitempty"`
	Step string `json:"step,omitempty"`
	Msg  string `json:"msg"`
}

// String is the problem as a person reads it: "line 9: step 3 …".
func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("line %d: %s", p.Line, p.Msg)
	}
	return p.Msg
}

// ProblemsError is problems as one error, one a line.
type ProblemsError []Problem

func (ps ProblemsError) Error() string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.String()
	}
	return strings.Join(lines, "\n")
}

// ContentsErrors are problems as the contents block lists them.
func ContentsErrors(ps []Problem) []planfile.ContentsError {
	out := make([]planfile.ContentsError, len(ps))
	for i, p := range ps {
		out[i] = planfile.ContentsError{Line: p.Line, Msg: p.Msg}
	}
	return out
}

// EditOpts is who makes an edit, and what the host knows of the plan.
type EditOpts struct {
	// Preamble is the stored plan's preamble (a sub-agent may not change it).
	Preamble string
	// Reopens is how many times step id was sent back (nil: the cap is
	// not checked; CheckEdit has no host to ask).
	Reopens func(id string) int
	// Person: the edit is the person's, who may write an answer.
	Person bool
	// Child: the edit is a sub-agent's, who works step Step and changes
	// only its details.
	Child bool
	Step  string
	// NoChecks: the host runs no done-when checks, so a close of a step
	// whose done when names a command is refused.
	NoChecks bool
	// NoStart: the host gives every todo step to a sub-agent (dun's
	// conductor mode), so the editor's start of a todo step ([ ] to [>]) is
	// refused; a blocked one is its to decide, and that one it may start.
	NoStart bool
}

// Move is one step's status changing in an edit.
type Move struct {
	ID       string
	From, To taskgraph.Status
	// Why: the account (done), the reason (blocked, dropped, a reopen's).
	Why string
}

// CheckedEdit is an edit that may apply: the plan to keep (the text merged
// into the stored plan, planfile.Merge), its preamble, and its moves.
type CheckedEdit struct {
	Graph    *taskgraph.Graph
	Preamble string
	Moves    []Move
}

// CheckEdit is the problems of new as an edit of old, with no host: the
// plan old holds stands for the stored one, and what needs a host (the
// reopen cap, other plans, the files an ask shows) is not checked. nil:
// new may apply. structdoc's plan validator calls it.
func CheckEdit(old, new []byte) []Problem {
	var stored *taskgraph.Graph
	pre := ""
	if strings.TrimSpace(string(old)) != "" {
		stored, pre, _ = planfile.ParsePreamble(string(old))
	}
	_, probs := CheckText(stored, string(new), EditOpts{Preamble: pre})
	return probs
}

// CheckText checks text, the plan file's new content, against stored (nil:
// a new plan) for an edit o says who makes: the plan it would keep, or
// every problem (nothing applies).
func CheckText(stored *taskgraph.Graph, text string, o EditOpts) (CheckedEdit, []Problem) {
	if stored == nil {
		stored = &taskgraph.Graph{}
	}
	g0, pre, _ := planfile.ParsePreamble(text)
	merged := planfile.Merge(stored, g0)
	heads := map[string]int{}
	for _, s := range planfile.Spans(text) {
		if _, ok := heads[s.ID]; !ok {
			heads[s.ID] = s.Start
		}
	}
	if stale := planfile.Stale(stored, merged, text); stale != "" { // the rest may be its effects
		return CheckedEdit{}, []Problem{{Msg: stale}}
	}
	var probs []Problem
	add := func(id, format string, a ...any) {
		probs = append(probs, Problem{Line: heads[id], Step: id, Msg: fmt.Sprintf(format, a...)})
	}
	next, _, err := planfile.CheckPreamble(stored, text)
	if err != nil {
		var ps planfile.Problems
		if !errors.As(err, &ps) {
			probs = append(probs, Problem{Msg: err.Error()})
		}
		for _, p := range ps {
			line := p.Line
			if line == 0 && p.ID != "" {
				line = heads[p.ID]
			}
			p.Line = 0
			probs = append(probs, Problem{Line: line, Step: p.ID, Msg: planfile.Problem(p)})
		}
	}
	clearUnblocked(stored, merged)
	guard(stored, merged, g0, heads, o, add)
	if o.NoStart && !o.Child {
		for _, n := range merged.Nodes {
			if s := stored.Get(n.ID); n.Status == taskgraph.Doing && (s == nil || s.Status == taskgraph.Todo) {
				add(n.ID, "step %s cannot start here: conductor mode gives ready steps to sub-agents and the main session does not work them; "+
					"a step is yours to start only when it is blocked (dunctl agent run --step %s gives it to a sub-agent now)", n.ID, n.ID)
			}
		}
	}
	if o.Child {
		if err := childGuard(stored, merged, pre, o.Preamble, o.Step); err != nil {
			probs = append(probs, Problem{Msg: err.Error()})
		}
	}
	probs = dedupe(probs)
	if len(probs) > 0 {
		return CheckedEdit{}, probs
	}
	clearUnblocked(stored, next)
	return CheckedEdit{Graph: next, Preamble: pre, Moves: moves(stored, next)}, nil
}

// clearUnblocked: a step that leaves [!] in the edit drops its blocker
// fields (blocked by, ready when) and its ask's, as a block's end always
// did: they are a blocked step's, and the editor need not delete them.
func clearUnblocked(stored, g *taskgraph.Graph) {
	if g == nil {
		return
	}
	for _, n := range g.Nodes {
		if s := stored.Get(n.ID); s == nil || s.Status != taskgraph.Blocked || n.Status == taskgraph.Blocked {
			continue
		}
		for _, k := range append([]string{planfile.MetaBlockedBy, planfile.MetaReadyWhen}, planfile.AskFields...) {
			planfile.SetMeta(n, k, "")
		}
	}
}

// Unblocked reports whether a step stored has [!] is not [!] in g: the
// edit dropped its blocker fields (clearUnblocked), so the file is written
// from the plan.
func Unblocked(stored, g *taskgraph.Graph) bool {
	for _, n := range g.Nodes {
		if s := stored.Get(n.ID); s != nil && s.Status == taskgraph.Blocked && n.Status != taskgraph.Blocked {
			return true
		}
	}
	return false
}

// moves is every status change from stored to next, in next's order.
func moves(stored, next *taskgraph.Graph) []Move {
	var out []Move
	for _, n := range next.Nodes {
		from := taskgraph.Todo
		if s := stored.Get(n.ID); s != nil {
			from = s.Status
		}
		if from == n.Status {
			continue
		}
		why := n.Why
		if n.Status == taskgraph.Done {
			why = n.Account
		}
		out = append(out, Move{ID: n.ID, From: from, To: n.Status, Why: why})
	}
	return out
}

func dedupe(ps []Problem) []Problem {
	seen := map[string]bool{}
	out := ps[:0]
	for _, p := range ps {
		k := p.String()
		if !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b Problem) int { return a.Line - b.Line })
	return out
}

// parentOwner is the owner line of a step dun gave its main agent.
const parentOwner = "parent"

// guard is the ratchet beyond the form, on next (the text merged into
// stored) and parsed (the text as written: an answer it adds).
func guard(stored, next, parsed *taskgraph.Graph, heads map[string]int, o EditOpts, add func(id, format string, a ...any)) {
	for _, n := range next.Nodes {
		s := stored.Get(n.ID)
		from, fromOwner := taskgraph.Todo, ""
		if s != nil {
			from, fromOwner = s.Status, s.Owner
		}
		if (s != nil && planfile.IsProposal(s)) || planfile.IsProposal(n) {
			if msg := proposalGuard(s, n); msg != "" {
				add(n.ID, "%s", msg)
				continue
			}
		}
		// The parent may close, drop or send back (todo with a reason) a
		// step a child works: the host's verbs release the child or give it
		// the step again. Any other change to it is dun's.
		ends := !o.Child && n.Owner == fromOwner && (n.Status == taskgraph.Done || n.Status == taskgraph.Dropped ||
			(n.Status == taskgraph.Todo && strings.TrimSpace(n.Why) != ""))
		if s != nil && from == taskgraph.Doing && strings.HasPrefix(fromOwner, "child ") &&
			(n.Status != from || n.Owner != fromOwner) && !ends {
			add(n.ID, "step %s is [>] and %s works it: its status and owner are dun's to change, "+
				"not a file edit's: [x] with account: closes it, [-] with reason: drops it, [ ] with reason: sends it back (dunctl agent stop %s ends the child's work)", n.ID, fromOwner, n.ID)
			continue
		}
		if strings.HasPrefix(n.Owner, "child ") && n.Owner != fromOwner {
			add(n.ID, "step %s: the owner line %q is dun's to set", n.ID, n.Owner)
			continue
		}
		if s != nil && n.Result != s.Result {
			add(n.ID, "step %s: the result line is dun's (the path of the sub-agent's report): leave it as it is", n.ID)
			continue
		} else if s == nil && n.Result != "" {
			add(n.ID, "step %s: the result line is dun's (the path of the sub-agent's report): leave it out", n.ID)
			continue
		}
		if s != nil && from == taskgraph.Done && n.Status == taskgraph.Done && n.Account != s.Account {
			add(n.ID, "step %s: a done step's account stays as it was; to redo the step, reopen it ([ ] with reason: what is wrong)", n.ID)
			continue
		}
		// A doing step's dispatch (agent, effort, isolation) is set for its
		// duration; a step dun gave the parent may still be handed to a
		// sub-agent (only agent changes). A close or a drop in the same
		// edit ends that duration.
		if s != nil && from == taskgraph.Doing && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
			handBack := fromOwner == parentOwner && n.Status == taskgraph.Doing && n.Effort == s.Effort && planfile.Isolation(n) == planfile.Isolation(s)
			if !handBack && (n.Effort != s.Effort || planfile.Agent(n) != planfile.Agent(s) || planfile.Isolation(n) != planfile.Isolation(s)) {
				add(n.ID, "step %s is [>] doing: its agent, effort and isolation are set for the step's duration; close [x] or drop [-] it first, then change them", n.ID)
				continue
			}
		}
		if from == taskgraph.Dropped && n.Status != taskgraph.Dropped {
			add(n.ID, "step %s is dropped and stays so: add a new step", n.ID)
			continue
		}
		if from == taskgraph.Done && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped && o.Reopens != nil {
			if c := o.Reopens(n.ID); c >= MaxReopens {
				add(n.ID, "step %s was sent back %d times already (the cap): block it ([!] with reason:) for a decision, or drop it ([-] with reason:)", n.ID, c)
				continue
			}
		}
		if o.NoChecks && from != taskgraph.Done && n.Status == taskgraph.Done && planfile.CheckCommand(n.DoneWhen) != "" {
			add(n.ID, "step %s stays open: this host runs no done-when checks, so `%s` cannot be checked; close it where the check runs, or block it",
				n.ID, planfile.CheckCommand(n.DoneWhen))
			continue
		}
		askGuard(s, n, add)
		if s == nil || planfile.Delegate(s) != planfile.Delegate(n) {
			delegateGuard(s, n, add)
		}
		if !o.Person {
			if p := parsed.Get(n.ID); p != nil {
				for _, para := range strings.Split(p.Details, "\n\n") {
					para = strings.TrimSpace(para)
					if strings.HasPrefix(para, planfile.AnswerPrefix) && (s == nil || !strings.Contains(s.Details, para)) {
						add(n.ID, "step %s: an answer (%q) is the person's to write: they answer the ask, and dun writes it here", n.ID, clip(para, 40))
						break
					}
				}
			}
		}
	}
}

// proposalGuard is what is wrong with a file edit that touches a
// proposal's step (propose.go): none may make one, and none may change
// one, its fields, its body or its status: the person's answer is the
// only thing that moves it, and dun writes it. "" when n is s unchanged.
func proposalGuard(s, n *taskgraph.Node) string {
	if s == nil || !planfile.IsProposal(s) {
		return fmt.Sprintf("step %s: a proposal is made with the propose tool, not in the file (take out propose: and use:)", n.ID)
	}
	same := n.Status == s.Status && n.Title == s.Title && n.DoneWhen == s.DoneWhen && n.Why == s.Why && n.Account == s.Account &&
		strings.TrimSpace(n.Details) == strings.TrimSpace(s.Details) && maps.Equal(n.Meta, s.Meta)
	if same {
		return ""
	}
	return fmt.Sprintf("step %s is a proposal: the file does not change it; leave the step as it is. To change it: dunctl revise %s (its title, use, why, artifacts); to take it back: dunctl withdraw %s --reason \"…\"", n.ID, n.ID, n.ID)
}

// askGuard: a step blocked by you holds an ask, an ask's fields are on
// such a step, and an answer ask's options make a choice. A step blocked
// by you before the edit and unchanged is let be.
func askGuard(s, n *taskgraph.Node, add func(id, format string, a ...any)) {
	q := planfile.Ask(n)
	onYou := n.Status == taskgraph.Blocked && (planfile.BlockedBy(n) == "" || planfile.OnPerson(planfile.BlockedBy(n)))
	if planfile.IsProposal(n) {
		return // a proposal is its own ask; its fields are planfile's to check (MoreAskProblems)
	}
	if q == "" {
		for _, k := range planfile.AskFields[1:] {
			if k == planfile.MetaWhy && planfile.Meta(n, planfile.MetaPriority) != "" {
				continue // a low-priority step, or one raised, says why it matters (planfile priority.go)
			}
			if planfile.Meta(n, k) != "" {
				add(n.ID, "step %s: %s: is an ask's field, and the step has no ask: <question>", n.ID, k)
				return
			}
		}
		was := s != nil && s.Status == taskgraph.Blocked && planfile.OnPerson(planfile.BlockedBy(s)) && planfile.Ask(s) == ""
		if n.Status == taskgraph.Blocked && planfile.OnPerson(planfile.BlockedBy(n)) && !was {
			add(n.ID, "step %s is blocked by you with no ask: write ask: <the question> (and options:, recommend:, doc: or picks:), "+
				"so the person is asked; or block it on someone else", n.ID)
		}
		return
	}
	if !onYou {
		add(n.ID, "step %s has an ask: it goes on a [!] step blocked by you (box [!], blocked by: you)", n.ID)
		return
	}
	opts := planfile.List(planfile.Meta(n, planfile.MetaOptions))
	rec := planfile.Meta(n, planfile.MetaRecommend)
	if len(opts) > 0 {
		var r []string
		if rec != "" {
			r = []string{rec}
		}
		if msg := CheckChoice(q, opts, nil, false, r); msg != "" {
			add(n.ID, "step %s: %s", n.ID, fieldWording.Replace(msg))
		}
	} else if rec != "" && planfile.Meta(n, planfile.MetaKind) != planfile.KindClarify {
		add(n.ID, "step %s: recommend: names one of the options:, and the step has none", n.ID)
	}
	if planfile.Meta(n, planfile.MetaDoc) != "" && len(opts) > 0 {
		add(n.ID, "step %s: an ask has options: (a choice) or doc: (a document to approve), not both", n.ID)
	}
	if p := planfile.List(planfile.Meta(n, planfile.MetaPicks)); len(p) > 0 && (len(p) < 2 || len(p) > AskPicksMax) {
		add(n.ID, "step %s: picks: shows %d to %d images side by side (it has %d)", n.ID, 2, AskPicksMax, len(p))
	}
}

// fieldWording puts a choice's refusal (in ask_user's words) in the
// file's.
var fieldWording = strings.NewReplacer("ask_user", "the ask", "`recommended`", "recommend:", "`details`", "details", " — ask again", "")

// delegateGuard: delegate is "spawn" (the host makes an owner) or the
// host's own (the owner's id); budget is a sum.
func delegateGuard(s, n *taskgraph.Node, add func(id, format string, a ...any)) {
	v, was := planfile.Delegate(n), ""
	if s != nil {
		was = planfile.Delegate(s)
	}
	switch {
	case was != "" && !planfile.DelegateRequest(was):
		add(n.ID, "step %s is delegated to %s: its delegate line is dun's, leave it as it is", n.ID, was)
	case v != "" && !planfile.DelegateRequest(v):
		add(n.ID, "step %s: delegate: %s: write delegate: spawn, and dun spawns its owner and writes its id here", n.ID, v)
	}
	if b := planfile.Meta(n, planfile.MetaBudget); b != "" {
		if f, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSpace(b), "$"), 64); err != nil || f < 0 {
			add(n.ID, "step %s: budget: %s: a sum in USD, as $2 (0: none)", n.ID, b)
		}
	}
	if v == "" && (planfile.Meta(n, planfile.MetaBudget) != "" || planfile.Meta(n, planfile.MetaFolder) != "") {
		add(n.ID, "step %s: budget: and folder: are a delegated step's (delegate: spawn)", n.ID)
	}
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// childGuard: a sub-agent's edit of the plan file changes the details of
// step own and nothing else: not the goal, the preamble, the order or set
// of steps, any other step, nor own's status, owner, needs, title, done
// when, effort, report or result.
func childGuard(stored, next *taskgraph.Graph, pre, storedPre, own string) error {
	refuse := func(what string) error {
		return fmt.Errorf("a sub-agent changes only the details of its own step %s in the plan file (%s); "+
			"report in your final message, or ask with dunctl ask \"<question>\". Read the plan again and write only your step's section", own, what)
	}
	if own == "" || stored.Get(own) == nil {
		return refuse("it has no step")
	}
	if next.Goal != stored.Goal || strings.TrimSpace(pre) != strings.TrimSpace(storedPre) {
		return refuse("the goal or preamble changed")
	}
	if len(next.Nodes) != len(stored.Nodes) {
		return refuse("steps were added or removed")
	}
	for i, n := range next.Nodes {
		s := stored.Nodes[i]
		if n.ID != s.ID {
			return refuse("steps were reordered")
		}
		a, b := planfile.Section(stored, n.ID), planfile.Section(next, n.ID)
		if n.ID == own {
			sc, nc := *s, *n
			sc.Details, nc.Details = "", ""
			a = planfile.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&sc}}, n.ID)
			b = planfile.Section(&taskgraph.Graph{Nodes: []*taskgraph.Node{&nc}}, n.ID)
		}
		if a != b {
			if n.ID == own {
				return refuse("it changed more than the step's details")
			}
			return refuse("step " + n.ID + " is not yours")
		}
	}
	return nil
}
