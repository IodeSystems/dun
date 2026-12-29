package plansvc

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// The root rule (Carl 2026-12-17, docs/notes/modes-plan-response.md (b);
// decisions.md "One plan package, no tasks"): in a plan someone handed to
// an owner (plan spawn, or a step's delegate:), a done-when that names no
// command closes on the person's approval only at the plan's root, its
// goal step. Deeper steps close on their owner's account. A done-when
// with a backticked command is plansvc's close check, at any depth.
//
// The root is the step the owner was handed (DelegatedStep, recorded at
// the spawn) or, for a plan spawned whole, the one step no other step
// needs (RootStep). A plan with several such steps has no one goal step,
// and none is held.

// DelegatedStep is a delegated step's place in its owner's plan: the
// plan's root, the step the owner was handed.
const DelegatedStep = "1"

// DefaultDoneWhen is a delegated step's done-when when it has none.
const DefaultDoneWhen = "the person approves the account of what was done"

// DelegatedPlan is the plan a delegated step's owner gets: the step's
// title as the goal and as its root step (DelegatedStep), its done-when,
// and its body. The owner may break it into steps, which the root needs.
func DelegatedPlan(title, doneWhen, body string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return "", errors.New("delegate: the step has no title")
	}
	dw := strings.Join(strings.Fields(doneWhen), " ")
	if dw == "" {
		dw = DefaultDoneWhen
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Plan: %s\n\n## %s [ ] %s\ndone when: %s\n", title, DelegatedStep, title, dw)
	if c := strings.TrimSpace(body); c != "" {
		b.WriteString("\n" + c + "\n")
	}
	text := b.String()
	if _, _, probs := planfile.ParsePreamble(text); len(probs) > 0 {
		return "", fmt.Errorf("delegate: %w", planfile.Problems(probs))
	}
	return text, nil
}

// RootStep is g's goal step: the one live step (not dropped) that no other
// live step needs; "" when there are none or several.
func RootStep(g *taskgraph.Graph) string {
	if g == nil {
		return ""
	}
	needed := map[string]bool{}
	for _, n := range g.Nodes {
		if n.Status == taskgraph.Dropped {
			continue
		}
		for _, d := range n.Needs {
			needed[d] = true
		}
	}
	root := ""
	for _, n := range g.Nodes {
		if n.Status == taskgraph.Dropped || needed[n.ID] {
			continue
		}
		if root != "" {
			return ""
		}
		root = n.ID
	}
	return root
}

// OwnedRoot is an owned plan's root: fixed (the step delegated to it,
// recorded at the spawn) when set, else RootStep(g).
func OwnedRoot(fixed string, g *taskgraph.Graph) string {
	if fixed != "" {
		return fixed
	}
	return RootStep(g)
}

// Approved: the person approved step n's account (an approve ask's
// answer, recorded in its body).
func Approved(n *taskgraph.Node) bool {
	if n == nil {
		return false
	}
	for _, p := range strings.Split(n.Details, "\n\n") {
		if strings.HasPrefix(p, planfile.AnswerPrefix) && strings.Contains(p, "): "+ApprovedWords) {
			return true
		}
	}
	return false
}

// Answered: the person answered an ask on step n (an answer recorded in
// its body by dun), not a skip.
func Answered(n *taskgraph.Node) bool {
	if n == nil {
		return false
	}
	for _, p := range strings.Split(n.Details, "\n\n") {
		if strings.HasPrefix(p, planfile.AnswerPrefix) && !strings.Contains(p, "): skipped") {
			return true
		}
	}
	return false
}

// WaitsOn is the open ask in rec on step that waits on a session (owner
// first: StepAsk.To), nil none.
func WaitsOn(rec proto.AskRecord, step string) *proto.StepAsk {
	for i := range rec.Open {
		if a := &rec.Open[i]; a.Step == step && a.To != "" {
			return a
		}
	}
	return nil
}

// CloseRule refuses closing step n of a plan whose asks are rec: a step
// whose ask waits on a session cannot close until that session answers
// (a parent is not done while a child has work: Carl 2026-12-28), and an
// owned plan's root (root) is held to RootRule. A step asked of the person
// may close unanswered: its asker decides it (proto.AskDecided).
func CloseRule(n *taskgraph.Node, root bool, rec proto.AskRecord) error {
	if n == nil {
		return nil
	}
	if a := WaitsOn(rec, n.ID); a != nil {
		to := a.ToName
		if to == "" {
			to = a.To
		}
		return fmt.Errorf("step %s stays open: its ask (ask:%s) waits on %s, which spawned you. "+
			"Its answer arrives as a message and unblocks the step; go on with the rest meanwhile", n.ID, a.ID, to)
	}
	if root {
		return RootRule(n, slices.Contains(rec.Approved, n.ID))
	}
	return nil
}

// RootRule refuses closing root step n while its done-when is not met: a
// done-when with a command is the close check (nil here); one with none
// needs its account approved first: approved, by the ask store's record
// (the person, or the session the ask waited on), or by the person's
// answer in the step's body, as dun wrote it before the record kept
// approvals (and on a host that keeps none).
func RootRule(n *taskgraph.Node, approved bool) error {
	if n == nil || planfile.CheckCommand(n.DoneWhen) != "" || approved || Approved(n) {
		return nil
	}
	if planfile.DecidedDoneWhen(n.DoneWhen) {
		if Answered(n) {
			return nil // an ask step's root: the person's answer, in its body by dun, is the decision
		}
		return fmt.Errorf("step %s is your plan's root, an ask: it closes once the person has answered your ask (dun writes the answer into the step). "+
			"Ask them with your briefing first; then close it with account: the decision and why", n.ID)
	}
	return fmt.Errorf("step %s is your plan's root and stays open: its done when (%s) names no command, so the person judges it (or the session that spawned you: your ask goes to it first). "+
		"Write your account of what was done to a file in your plan dir, then ask them to approve it: "+
		"on step %s in $DUN_PLAN, [!] with blocked by: you, ask: Is this done?, doc: <file>. The step is blocked on them meanwhile; "+
		"once they approve, close it with that account. Deeper steps close on your own account", n.ID, n.DoneWhen, n.ID)
}

// Guard is the root rule for a host whose plans Service keeps: root says
// plan's root step ("" not an owned plan, or no one goal step).
func Guard(root func(plan string) string) func(plan string, n *taskgraph.Node, to taskgraph.Status) error {
	return func(plan string, n *taskgraph.Node, to taskgraph.Status) error {
		if to != taskgraph.Done || n == nil || root == nil {
			return nil
		}
		if step := root(plan); step != "" && n.ID == step {
			return RootRule(n, false) // this host's asks never wait on a session
		}
		return nil
	}
}
