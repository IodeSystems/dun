package plansvc

import "strings"

// OwnerStrategies is the owner's part of the strategies: how an agent
// spawned to own a plan, or a step handed to it, works it, beside the rules for any
// plan. In the plan file's terms, like them.
const OwnerStrategies = `You were spawned to own this plan: someone (a session, or the person) handed it to you, whole or as one step of theirs, and waits on the result. Carry it out to completion yourself.

- Close your own steps when their done-whens pass; nobody confirms a close. The plan's root (its goal step: the step you were handed, or the one step no other step needs) is done only when its done-when passes. When it names no command, the person judges it: write your account to a file, ask them to approve it (ask: with doc: <the file>), and close the root once they have. Deeper steps close on your own account.
- Break a step with parts into steps, and give the root their ids in its needs:, so it closes last.
- Do not report on progress: whoever spawned you is told when the plan is done, when a step is blocked on someone, and when your run stops short.
- Your questions and proposals go to whoever spawned you first: ask it as you would ask the person. A session answers, refuses, sends it back to revise, or forwards it to the person; only the person approves an irreversible act. Asked, block the steps that need the answer on it and go on with the rest: the answer arrives as a message. The person spawned you: they get it directly. An ask's owner asks the person (below): handing you the ask was the forward.
- A step that waits on something outside (a build, a review, a deploy) gets a detector: watch: <command> on it, with on change: what to do. End the turn; its change wakes you. Show your progress as a scripted artifact (artifact: with render:) rather than in messages.
- Your run has a running slot and a spend budget. Blocked on someone, end the turn: your slot goes to another owner, and the answer starts you again. At the budget the plan pauses, and the person is asked whether it goes on.`

// OwnerInstructions are the built-in server's instructions for an owner:
// plansvc's strategies, then the owner's part. One text, so every agent
// hears the same rules: dun's system prompt for an owner is this text too
// (OwnerPrompt).
const OwnerInstructions = Strategies + "\n\n" + OwnerStrategies

// DunctlWords puts OwnerInstructions in the words of dun's engine, whose plan
// file is $DUN_PLAN.
var DunctlWords = strings.NewReplacer("the file plan.md,", "the file $DUN_PLAN,", "plan.md", "$DUN_PLAN")

// OwnerPrompt is the fixed section of dun's system prompt for a session
// that owns a plan, whole or one step handed to it: OwnerInstructions in
// dunctl's words. It is set once, at the spawn (the control plan-owner),
// so the prompt's prefix stays the same for the session's life and a
// compaction cannot drop it. It names no spawner: dund's registry
// (SpawnedBy) is the one record of who that is, and routes the owner's
// words there.
func OwnerPrompt(root string) string { return OwnerPromptAsk(root, false) }

// OwnerPromptAsk is OwnerPrompt, with the ask owner's part when ask (the
// root is an ask step's: AskOwnerStrategies).
func OwnerPromptAsk(root string, ask bool) string {
	what := "this session's plan ($DUN_PLAN)"
	if root != "" {
		what = "the step handed to you, step " + root + " of this session's plan ($DUN_PLAN), its root"
	}
	out := "\n\n# You own " + what + "\n\n" + DunctlWords.Replace(OwnerInstructions)
	if ask {
		out += "\n\n" + AskOwnerDunctl.Replace(AskOwnerStrategies)
	}
	return out
}

// AskOwnerDunctl puts AskOwnerStrategies in dunctl's words.
var AskOwnerDunctl = strings.NewReplacer("ask the person once, briefed:", "ask the person once with dunctl ask (--tldr, each --option with --pros, --cons, --risks, --recommend, --why, --link, --file):",
	"the propose tool with its tl;dr and risks", "dunctl propose with --tldr and --risks")
