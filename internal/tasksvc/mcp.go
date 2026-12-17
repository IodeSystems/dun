package tasksvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// The task tools, defined once beside plansvc's plan tools, so every host
// mounts the same definitions (dund's MCP socket, dun-acp's built-in
// server) with one instructions text (Instructions). A host lists
// plansvc.Tools() and Tools() in tools/list, and sends a tools/call of
// one of these to Call with its TaskHost and the caller.

// TaskHost is what the task tools ask of a host: make a task (a new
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

type taskArgs struct {
	Title    string `json:"title"`
	DoneWhen string `json:"done_when"`
	Context  string `json:"context"`
	Agent    string `json:"agent"`
	Folder   string `json:"folder"`
	Model    string `json:"model"`
	Budget   string `json:"budget"`
	Profile  string `json:"profile"`
	Worktree bool   `json:"worktree"`
	For      string `json:"for"`
	ID       string `json:"id"`
	Choice   string `json:"choice"`
	Pick     *int   `json:"pick"`
	Approve  *bool  `json:"approve"`
	Note     string `json:"note"`
}

type taskParam struct {
	name, typ, desc string
	required        bool
}

type taskTool struct {
	name, desc string
	params     []taskParam
	call       func(ctx context.Context, h TaskHost, caller string, a taskArgs) (string, error)
}

var taskTools = []taskTool{
	{name: "task_create", desc: "Create a task: a one-goal plan owned by a new session, which carries it out to completion and may break it into steps. " +
		"It is done only when its done-when passes; with no backticked command in it, the person approves the owner's account. " +
		"Its owner runs when a running slot is free (plans.running), one at a time in a folder unless worktree, and pauses at its spend budget with an ask to the person.",
		params: []taskParam{{"title", "string", "the task, one line", true},
			{"done_when", "string", "how it is known done: a backticked command that must pass (default: the person approves the account)", false},
			{"context", "string", "what the owner needs to know: links, notes, what to do", false},
			{"agent", "string", "the agent that owns it, where the host runs several (dun-acp: claude, codex, …; default: yours)", false},
			{"folder", "string", "the folder it works in (default: yours, where the host knows it)", false},
			{"model", "string", "its model", false},
			{"budget", "string", "its spend budget in USD, as $2 (0: none; default plans.budget)", false},
			{"profile", "string", "its isolation profile", false},
			{"worktree", "boolean", "it works in a git worktree of its own", false},
			{"for", "string", "a step of your plan that is to need the task: it starts once the task is done, and you are woken then with its account", false}},
		call: func(ctx context.Context, h TaskHost, caller string, a taskArgs) (string, error) {
			return h.CreateTask(ctx, caller, CreateOpts{TaskSpec: TaskSpec{Title: a.Title, DoneWhen: a.DoneWhen, Context: a.Context},
				Agent: a.Agent, Folder: a.Folder, Model: a.Model, Budget: a.Budget, Profile: a.Profile, Worktree: a.Worktree, For: strings.TrimSpace(a.For)})
		}},
	{name: "task_show", desc: "Show the open tasks and plans: one line each (queued, paused, spend), then the asks waiting on the person; with id (a task's session), its steps and its asks.",
		params: []taskParam{{"id", "string", "a task's session id (default: all)", false}},
		call: func(ctx context.Context, h TaskHost, caller string, a taskArgs) (string, error) {
			l, err := h.ListTasks(ctx, caller)
			if err != nil {
				return "", err
			}
			return ShowTasks(l, a.ID)
		}},
	{name: "task_answer", desc: "Answer an ask waiting on the person (task_show lists them), for the person who said so: choice (an answer ask's option), pick (a choose ask's image, from 0), approve (an approve ask), note (your words).",
		params: []taskParam{{"id", "string", "the ask's id (pa…)", true},
			{"choice", "string", "answer: the option, as written", false}, {"pick", "integer", "choose: the image, from 0", false},
			{"approve", "boolean", "approve: true approves, false asks for changes (with a note)", false},
			{"note", "string", "your words", false}},
		call: func(ctx context.Context, h TaskHost, caller string, a taskArgs) (string, error) {
			got, err := h.AnswerTask(ctx, caller, proto.PlanAnswer{ID: a.ID, Choice: a.Choice, Pick: a.Pick, Approve: a.Approve, Note: a.Note})
			if err != nil {
				return "", err
			}
			return "Sent: " + got.Sent, nil
		}},
}

// Tools are the task tools' MCP definitions.
func Tools() []plansvc.Tool {
	out := make([]plansvc.Tool, 0, len(taskTools))
	for _, t := range taskTools {
		props := map[string]any{}
		var req []string
		for _, p := range t.params {
			props[p.name] = map[string]any{"type": p.typ, "description": p.desc}
			if p.required {
				req = append(req, p.name)
			}
		}
		schema := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			schema["required"] = req
		}
		b, _ := json.Marshal(schema)
		out = append(out, plansvc.Tool{Name: t.name, Description: t.desc, InputSchema: b})
	}
	return out
}

// ToolNames are the task tools' names.
func ToolNames() []string {
	out := make([]string, len(taskTools))
	for i, t := range taskTools {
		out[i] = t.name
	}
	return out
}

// ErrNoTool is Call's error for a name that is not one of Tools.
var ErrNoTool = errors.New("no such task tool")

// Call runs task tool name with args for caller on h.
func Call(ctx context.Context, h TaskHost, caller, name string, args json.RawMessage) (string, error) {
	for _, t := range taskTools {
		if t.name != name {
			continue
		}
		var a taskArgs
		if len(args) > 0 && string(args) != "null" {
			if err := json.Unmarshal(args, &a); err != nil {
				return "", fmt.Errorf("%s: arguments: %w", name, err)
			}
		}
		out, err := t.call(ctx, h, caller, a)
		if err != nil {
			return "", errors.New(plansvc.ToolWords.Replace(err.Error()))
		}
		return plansvc.ToolWords.Replace(out), nil
	}
	return "", fmt.Errorf("%w: %s (%s)", ErrNoTool, name, strings.Join(ToolNames(), ", "))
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
