package tasksvc

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
)

// Tasks (docs/sessions.md "Tasks"): `dunctl task create "<title>"` or
// `/task new …` makes a one-goal plan owned by a new session, the same
// machinery as plan spawn: its step TaskStep is the task, with the
// done-when given, and the owner may break it into steps (plan add, and
// the task's needs). The ratchet: the task is done only when its
// done-when passes. A done-when with a backticked command is checked by
// plansvc's close as any step's is; one with none is the person's to
// judge, so the task closes only once they approved its account, through
// an approve ask (Ratchet).

// TaskStep is the task's step in its plan.
const TaskStep = "1"

// DefaultDoneWhen is a task's done-when when none is given.
const DefaultDoneWhen = "the person approves the account of what was done"

// TaskSpec is one task, as its creator gives it.
type TaskSpec struct {
	Title, DoneWhen, Context string
}

// TaskPlan is the task's plan text: its title as the goal and as its one
// step, the done-when, and the context as the step's body.
func TaskPlan(t TaskSpec) (string, error) {
	title := strings.Join(strings.Fields(t.Title), " ")
	if title == "" {
		return "", errors.New(`task create: a title: dunctl task create "<title>"`)
	}
	dw := strings.Join(strings.Fields(t.DoneWhen), " ")
	if dw == "" {
		dw = DefaultDoneWhen
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Plan: %s\n\n## %s [ ] %s\ndone when: %s\n", title, TaskStep, title, dw)
	if c := strings.TrimSpace(t.Context); c != "" {
		b.WriteString("\n" + c + "\n")
	}
	text := b.String()
	if _, _, probs := planfile.ParsePreamble(text); len(probs) > 0 {
		return "", fmt.Errorf("task create: %w", planfile.Problems(probs))
	}
	return text, nil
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

// Ratchet refuses closing task step n while its done-when is not met: a
// done-when with a command is plansvc's close check (nil here); one with
// none needs the person's approval of the account first.
func Ratchet(n *taskgraph.Node) error {
	if n == nil || planfile.CheckCommand(n.DoneWhen) != "" || Approved(n) {
		return nil
	}
	return fmt.Errorf("task step %s stays open: its done when (%s) names no command, so the person judges it. "+
		"Write your account of what was done to a file in your plan dir, then ask them to approve it: "+
		"dunctl plan ask %s \"Is this task done?\" --doc <file>. The step is blocked on them meanwhile; "+
		"once they approve, close it with that account", n.ID, n.DoneWhen, n.ID)
}

// Guard is the ratchet for a host whose plans plansvc.Service keeps:
// taskStep says plan's task step ("" not a task).
func Guard(taskStep func(plan string) string) func(plan string, n *taskgraph.Node, to taskgraph.Status) error {
	return func(plan string, n *taskgraph.Node, to taskgraph.Status) error {
		if to != taskgraph.Done || n == nil || taskStep == nil {
			return nil
		}
		if step := taskStep(plan); step != "" && n.ID == step {
			return Ratchet(n)
		}
		return nil
	}
}
