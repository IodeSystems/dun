package tasksvc

import (
	"context"
	"fmt"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// The task layer's host surface, with no tools (Carl 2026-12-17: the plan
// file is the interface): a task is made by a step's "delegate: task"
// (plansvc.Service.Delegate, which a host gives as CreateTask), and the
// tasks and asks are read from tasks.md, which the host writes beside the
// plan file (TasksMarkdown); the person answers asks in the desk.

// TaskHost is what the task layer asks of a host: make a task (a new
// session that owns it), list the caller's plans and asks, and answer an
// ask. caller is the principal the call is for.
type TaskHost interface {
	CreateTask(ctx context.Context, caller string, o CreateOpts) (string, error)
	ListTasks(ctx context.Context, caller string) (proto.PlanListing, error)
	AnswerTask(ctx context.Context, caller string, p proto.PlanAnswer) (proto.PlanAnswered, error)
}

// CreateOpts is one task create: the task, and its owner's agent (dun-acp:
// one of the host's ACP agents; "" the caller's; dund's owners are dun),
// folder, model, budget ("$2"; "" the default), isolation profile and
// worktree. For is a step of the caller's plan that is to need the task's
// step (TaskRef: the delegation, a step owned by a task as a child owns
// one; "" none): the host knows the caller's plan, and adds the need once
// the task is made (plansvc.Verbs.NeedsOn).
type CreateOpts struct {
	TaskSpec
	Agent, Folder, Model, Budget, Profile string
	Worktree                              bool
	For                                   string
}

// PlanState is a plan row's run, in plain words: "queued", "paused",
// "stopped", "spend unknown", the spend against its budget; "" running
// with nothing to say.
func PlanState(p proto.OpenPlan) string {
	var w []string
	switch {
	case p.Paused == PausedStopped:
		w = append(w, "stopped")
	case p.Paused != "":
		w = append(w, "paused")
	case p.Queued:
		w = append(w, "queued")
	}
	switch {
	case p.SpendUnknown && p.Spend == nil:
		w = append(w, "spend unknown")
	case p.Spend != nil && p.Budget > 0:
		w = append(w, fmt.Sprintf("$%s of $%s", Money(*p.Spend), Money(p.Budget)))
	case p.Spend != nil:
		w = append(w, "$"+Money(*p.Spend))
	}
	return strings.Join(w, " · ")
}

// ShowTasks is a listing as task_show says it: one line a plan, then the
// asks; with id, that plan's steps and asks.
func ShowTasks(l proto.PlanListing, id string) (string, error) {
	id = strings.TrimSpace(id)
	var b strings.Builder
	line := func(p proto.OpenPlan) {
		fmt.Fprintf(&b, "%s %s: %s · %d of %d steps closed", p.Session, p.Name, p.Goal, p.Closed, p.Total)
		if st := PlanState(p); st != "" {
			b.WriteString(" · " + st)
		}
		if p.Asks > 0 {
			fmt.Fprintf(&b, " · %d ask(s)", p.Asks)
		}
		b.WriteString("\n")
	}
	ask := func(a proto.StepAsk) {
		fmt.Fprintf(&b, "  %s (step %s, %s): %s\n", a.ID, a.Step, a.Kind, a.Question)
		for _, o := range a.Options {
			fmt.Fprintf(&b, "    - %s\n", o.Label)
		}
	}
	if id == "" {
		if len(l.Plans) == 0 {
			b.WriteString("No open tasks or plans.\n")
		}
		for _, p := range l.Plans {
			line(p)
		}
		if len(l.Asks) > 0 {
			b.WriteString("Asks waiting on the person:\n")
			for _, a := range l.Asks {
				ask(a)
			}
		}
		return strings.TrimRight(b.String(), "\n"), nil
	}
	for _, p := range l.Plans {
		if p.Session != id {
			continue
		}
		line(p)
		for _, s := range p.Steps {
			fmt.Fprintf(&b, "  %s [%s] %s", s.ID, s.Status, s.Title)
			if s.DoneWhen != "" {
				b.WriteString(" · done when: " + s.DoneWhen)
			}
			b.WriteString("\n")
		}
		for _, a := range l.Asks {
			if a.Session == id {
				ask(a)
			}
		}
		return strings.TrimRight(b.String(), "\n"), nil
	}
	return "", fmt.Errorf("no open task or plan %s (task_show lists them)", id)
}

// TasksMarkdown is tasks.md: the open tasks and plans, one line each, with
// their steps, then the asks waiting on the person. Read-only: the host
// writes it again as they change.
func TasksMarkdown(l proto.PlanListing) string {
	var b strings.Builder
	b.WriteString("<!-- dun writes this file: the tasks and the asks waiting on the person. Read it; edits are overwritten. -->\n# Tasks\n\n")
	if len(l.Plans) == 0 {
		b.WriteString("No open tasks or plans.\n")
	}
	for _, p := range l.Plans {
		fmt.Fprintf(&b, "## %s %s\n%s · %d of %d steps closed", p.Session, p.Name, p.Goal, p.Closed, p.Total)
		if st := PlanState(p); st != "" {
			b.WriteString(" · " + st)
		}
		b.WriteString("\n\n")
		for _, s := range p.Steps {
			fmt.Fprintf(&b, "- %s [%s] %s\n", s.ID, s.Status, s.Title)
		}
		b.WriteString("\n")
	}
	if len(l.Asks) > 0 {
		b.WriteString("## Asks waiting on the person\n\n")
		for _, a := range l.Asks {
			fmt.Fprintf(&b, "- %s (%s step %s, %s): %s\n", a.ID, a.Session, a.Step, a.Kind, a.Question)
		}
	}
	return b.String()
}
