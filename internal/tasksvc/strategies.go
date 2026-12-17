package tasksvc

import (
	"strings"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// OwnerStrategies is the task owner's part of the strategies: how an agent
// spawned to own a plan or a task works it, beside plansvc's rules for any
// plan. In the plan file's terms, like them.
const OwnerStrategies = `You were spawned to own this plan or task: someone (a session, or the person) handed it to you and waits on the result. Carry it out to completion yourself.

- Close your own steps when their done-whens pass; nobody confirms a close. The task (step 1) is done only when its done-when passes. When it names no command, the person judges it: write your account to a file, ask them to approve it (ask: with doc: <the file>), and close the task once they have.
- Break a task with parts into steps, and give the task their ids in its needs:, so it closes last.
- What you send as the person who asked (a reply to the requester, a PR, a post) goes through the outbox like anything else others read; a question back to the requester is a clarify ask, not a message.
- Do not report on progress: whoever spawned you is told when the plan is done, when a step is blocked on someone, and when your run stops short.
- A step that waits on something outside (a build, a review, a deploy) gets a detector: watch: <command> on it, with on change: what to do. End the turn; its change wakes you. Show your progress as a scripted artifact (artifact: with render:) rather than in messages.
- Your run has a running slot and a spend budget. Blocked on someone, end the turn: your slot goes to another owner, and the answer starts you again. At the budget the plan pauses, and the person is asked whether it goes on.`

// Instructions are the built-in server's instructions for an owner:
// plansvc's strategies, then the owner's part. One text, so every agent
// hears the same rules: dun's system prompt for an owner is this text too
// (OwnerPrompt).
const Instructions = plansvc.Strategies + "\n\n" + OwnerStrategies

// DunctlWords puts Instructions in the words of dun's engine, whose plan
// file is $DUN_PLAN.
var DunctlWords = strings.NewReplacer("the file plan.md,", "the file $DUN_PLAN,", "plan.md", "$DUN_PLAN")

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
