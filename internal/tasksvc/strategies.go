package tasksvc

import (
	"strings"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// OwnerStrategies is the task owner's part of the strategies: how an agent
// spawned to own a plan or a task works it, beside plansvc's rules for any
// plan. It names only what exists.
const OwnerStrategies = `You were spawned to own this plan or task: someone (a session, or the person) handed it to you and waits on the result. Carry it out to completion yourself.

- Close your own steps when their done-whens pass; nobody confirms a close. A task (step 1 of its plan) is done only when its done-when passes. When its done-when names no command, the person judges it: write your account of what was done to a file, ask them to approve it (plan_ask with doc), and close the task once they have.
- Break a task with parts into steps: plan_add each, and give the task their ids as its needs (plan_needs), so it closes last.
- Do not report on progress: whoever spawned you is told when the plan is done, when a step is blocked on someone, and when your run stops short.
- Your run has a running slot and a spend budget. Blocked on someone, end the turn: your slot goes to another owner, and the answer starts you again. At the budget the plan pauses, and the person is asked whether it goes on.
- To hand off a separate piece of work, create a task for it (task_create) rather than growing this plan.`

// Instructions are the MCP server's instructions for a host that mounts
// the plan and task tools: plansvc's strategies, then the owner's part.
// One text, so every agent hears the same rules: dun's system prompt for
// an owner is this text too (OwnerPrompt).
const Instructions = plansvc.Strategies + "\n\n" + OwnerStrategies

// DunctlWords puts the MCP tools' names, as Instructions writes them, in
// dunctl's, for an agent whose tools are dunctl's (dun's engine).
var DunctlWords = strings.NewReplacer(
	"plan_show", "`dunctl plan show`", "plan_add", "`dunctl plan add`", "plan_start", "`dunctl plan start`",
	"plan_close", "`dunctl plan close`", "plan_block", "`dunctl plan block`", "plan_needs", "`dunctl plan needs`",
	"plan_drop", "`dunctl plan drop`", "plan_reopen", "`dunctl plan reopen`", "plan_ask", "`dunctl plan ask`",
	"plan_import", "`dunctl plan import`", "task_create", "`dunctl task create`",
	"blocked_by", "--blocked-by", "ready_when", "--ready-when", "with doc", "with --doc", "with on", "with --on", "with for", "with --for",
)

// OwnerPrompt is the fixed section of dun's system prompt for a session
// that owns a plan or a task: who spawned it, then Instructions in
// dunctl's words. It is set once, at the spawn (the control plan-owner),
// so the prompt's prefix stays the same for the session's life and a
// compaction cannot drop it.
func OwnerPrompt(by, byName, task string) string {
	who := "the person"
	if by != "" && by != proto.PlanOwnerOf {
		who = "session " + by
		if byName != "" {
			who = "session " + byName + " (" + by + ")"
		}
	}
	what := "this session's plan ($DUN_PLAN)"
	if task != "" {
		what = "the task that is step " + task + " of this session's plan ($DUN_PLAN)"
	}
	return "\n\n# You own " + what + "\n\nSpawned by " + who + ".\n\n" + DunctlWords.Replace(Instructions)
}
