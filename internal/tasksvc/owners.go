package tasksvc

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Plan owners (docs/sessions.md "Spawned plan owners"). A session, or the
// person, spawns a NEW session that owns a plan (plan spawn) or a task
// (task create): the host registers it with no agent running, and its
// first commands (StartCommands: plan-owner, plan-import, until and the
// kickoff) wait in the host's queue until it has a running slot (Queue).
// The owner works the plan, closes its steps itself when their checks
// pass, and reports to whoever spawned it (Report: the Waker, as
// `/schedule --to` would; for the person nothing is sent, the owner's
// session shows it).

// Person is the originator when the person spawned the owner.
const Person = proto.PlanOwnerOf

// InheritedFlags are the spawner's engine flags an owner keeps: where its
// commands run (--docker, --docker-network) and the data policy (--data).
// A spawn is never a way out of the spawner's confinement.
var InheritedFlags = []string{"--docker", "--docker-network", "--data"}

// CheckSpawn refuses a spawn request that cannot make an owner.
func CheckSpawn(req *proto.PlanSpawnReq) error {
	switch {
	case req == nil:
		return errors.New("plan_spawn: no request")
	case strings.TrimSpace(req.Text) == "":
		return errors.New("plan_spawn: the plan is empty")
	case strings.TrimSpace(req.Folder) == "":
		return errors.New("plan_spawn: no folder")
	case req.Budget != nil && !ValidBudget(*req.Budget):
		return errors.New("plan_spawn: the budget is an amount in USD, 0 for none")
	}
	return nil
}

// Originator is who spawned the owner: the asking session, or the person.
func Originator(req *proto.PlanSpawnReq, from string) string {
	if req.Person {
		return Person
	}
	return from
}

// SpawnBudget is the owner's budget: the request's, else the default.
func SpawnBudget(req *proto.PlanSpawnReq, def float64) Budget {
	if req.Budget != nil {
		return NewBudget(*req.Budget)
	}
	return NewBudget(def)
}

// OwnerArgs are the owner's engine flags: the ones asked, the spawner's
// confinement (InheritedFlags), and the spawner's model and provider
// unless a model is named. takesValue says whether a flag's value may be
// its next argument.
func OwnerArgs(spawner, asked []string, takesValue func(string) bool) []string {
	args := slices.Clone(asked)
	for _, name := range InheritedFlags {
		args = append(args, CopyFlag(spawner, name, takesValue)...)
	}
	if FlagOf(args, "--model") == "" {
		for _, name := range []string{"--model", "--url"} {
			args = append(args, CopyFlag(spawner, name, takesValue)...)
		}
	}
	return args
}

// CopyFlag is name's tokens in args (either spelling, its value with it),
// the last one given.
func CopyFlag(args []string, name string, takesValue func(string) bool) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == name && takesValue != nil && takesValue(name) && i+1 < len(args):
			out = []string{name, args[i+1]}
			i++
		case args[i] == name || strings.HasPrefix(args[i], name+"="):
			out = []string{args[i]}
		}
	}
	return out
}

// FlagOf is flag name's value in args ("" none): --name v or --name=v.
func FlagOf(args []string, name string) string {
	v := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == name && i+1 < len(args):
			v = args[i+1]
			i++
		case strings.HasPrefix(args[i], name+"="):
			v = strings.TrimPrefix(args[i], name+"=")
		}
	}
	return v
}

// Worktree: the owner's flags give it a git worktree of its own, so the
// folder lock does not hold it.
func Worktree(args []string) bool { return slices.Contains(args, "--worktree") }

// OwnerControl is the control plan-owner's action: who spawned the owner,
// and the task step when it owns a task.
type OwnerControl struct {
	By     string `json:"by"`
	ByName string `json:"by_name"`
	Task   string `json:"task,omitempty"`
}

// StartCommands are an owner's first commands, in order: plan-owner (who
// spawned it), plan-import (the plan), until (its stop condition) and the
// kickoff. They are queued whole before anyone can start it: an owner seen
// between two of them would look idle.
func StartCommands(o OwnerControl, planText, until string) []proto.Command {
	owner, _ := json.Marshal(o)
	plan, _ := json.Marshal(map[string]string{"text": planText})
	return []proto.Command{
		proto.NewCommand("", &proto.ControlCmd{ID: "plan-owner", Action: string(owner)}),
		proto.NewCommand("", &proto.ControlCmd{ID: "plan-import", Action: string(plan)}),
		proto.NewCommand("", &proto.ControlCmd{ID: "until", Action: until}),
		proto.NewCommand("", &proto.User{Content: Kickoff(o.Task != "")}),
	}
}

// Kickoff is the owner's first message, a notice: what an owner is for,
// and how it works, are in its system prompt (OwnerPrompt), set once at
// the spawn so a compaction cannot drop them.
func Kickoff(task bool) string {
	if task {
		return plansvc.Notice{Plan: "your plan", Step: TaskStep, Event: "your task", By: "its originator", Wake: true,
			Body: []string{"Your task is step " + TaskStep + " of this session's plan ($DUN_PLAN): carry it out to completion."}}.Text()
	}
	return plansvc.Notice{Plan: "your plan", Event: "yours", By: "its originator", Wake: true,
		Body: []string{"Your plan is this session's ($DUN_PLAN): carry it out to completion."}}.Text()
}

// IsKickoff reports whether text is an owner's kickoff (Kickoff).
func IsKickoff(text string) bool {
	return strings.HasPrefix(text, plansvc.NoticeMark+"your plan step "+TaskStep+": your task by") ||
		strings.HasPrefix(text, plansvc.NoticeMark+"your plan: yours by")
}

// QueuedPlan is the plan text waiting in an owner's queue (its
// plan-import, not yet sent): what a plan list shows of an owner queued
// from its spawn.
func QueuedPlan(queued []proto.Command) (string, bool) {
	for _, c := range queued {
		if ctl, ok := c.Payload.(*proto.ControlCmd); ok && ctl.ID == "plan-import" {
			var p struct {
				Text string `json:"text"`
			}
			if json.Unmarshal([]byte(ctl.Action), &p) != nil {
				return "", false
			}
			return p.Text, true
		}
	}
	return "", false
}

// ReportTo is where an owner's word goes: to (the originator), and send
// false when it is the person (nothing is sent: the owner's session shows
// it). by is who spawned the owner ("" not an owner).
func ReportTo(by, text string) (to string, send bool, err error) {
	switch {
	case by == "":
		return "", false, errors.New("plan_report: this session was not spawned to own a plan")
	case strings.TrimSpace(text) == "":
		return "", false, errors.New("plan_report: nothing to say")
	case by == Person:
		return by, false, nil
	}
	return by, true, nil
}

// Report delivers an owner's word to its originator through w; to is who
// that is.
func Report(w Waker, principal, owner, by, text string) (to string, err error) {
	to, send, err := ReportTo(by, text)
	if err != nil || !send {
		return to, err
	}
	if w == nil {
		return "", errors.New("plan_report: no way to wake the session that spawned this one")
	}
	return to, w.Tell(principal, to, owner, ReportNotice(owner, text))
}

// ReportNotice is an owner's word as the notice its originator gets: it
// needs action (a report, or its budget).
func ReportNotice(owner, text string) plansvc.Notice {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "[plan] "))
	return plansvc.Notice{Plan: owner, Event: "report", By: "its owner", Body: []string{text}, Wake: true}
}

// An owner's /until turns: untilPerStep a step, at least untilMin (dun's
// default /until cap), at most untilMax: a plan of 12 steps needs more
// than 20 turns, and the stall stop ends a run that goes nowhere first.
const (
	untilPerStep = 4
	untilMin     = 20
	untilMax     = 200
)

// OwnerTurns is the /until turns an owner of a plan of steps gets.
func OwnerTurns(steps int) int { return min(max(untilMin, untilPerStep*steps), untilMax) }

// OwnerUntil is an owner's stop condition: /until plan, with its turns.
func OwnerUntil(steps int) string { return fmt.Sprintf("plan turns %d", OwnerTurns(steps)) }

// CreatedText is a task create's answer: the owner, and dund's word on
// its run (note: queued, its budget).
func CreatedText(name, id, folder, title, who, note string) string {
	out := fmt.Sprintf("Created the task %q: session %s (%s) in %s owns it, running /until plan. "+
		"It is done only when its done-when passes (with no command, you approve the account); %s hears when it is done, blocked on someone, or stopped short.",
		title, name, id, folder, who)
	if note != "" {
		out += " " + note
	}
	return out
}
