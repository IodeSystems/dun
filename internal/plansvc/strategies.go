package plansvc

import "strings"

// Strategies is how an agent that owns a plan works it, in the plan
// file's terms (Carl 2026-12-17: the file is the interface, no plan
// tools): the built-in server's instructions (Instructions), and the
// owner's part of dun's system prompt. One text, so every agent hears the
// same rules; the format itself is in the file's header and
// docs/plan-format.md.
const Strategies = `You own a plan: the file plan.md, steps each with a done when and the steps it needs. Drive it to completion in the fewest turns.

- Read its contents block first (the table at the top: each step's status, what it waits on, its lines), then only the sections you need, by their lines. Edit the file with your own tools; each save applies whole or not at all. Read the block again after saving: it lists every error with its line, and an edit with an error applied nothing.
- Keep a true DAG in needs:. A step needs only the steps whose results it uses. Another plan's step is <plan>#<step> in needs:; you are woken when it is done. Never poll in a turn.
- Close a step with [x] and account: (how its done when was met). Write done when as a backticked command that proves it; dun runs it on the save, and a failing one reopens the step with the output as a note. To redo a closed step, [ ] with reason:; reopens are capped. Drop with [-] and reason:; never delete a step.
- Waiting on someone outside the plan: [!] with blocked by: (who or what) and ready when: (the event or a command whose output changes when it happens), then go on with the ready steps. When nothing will tell you it happened, build a detector: a command whose output changes when it does, attached to the step with watch: <command> (every: 10m, on change: <what to do then>); dun runs it and wakes you when its output changes.
- Keep what the person should see current as an artifact: artifact: <file> (a file beside the plan file; dun keeps plan.mmd there, the plan as a diagram). Scripted (render: <command>, on: plan change|every 10m|watch) wherever a command can make it; raw (no render:, you write the file) only for what takes judgement.
- Ask the person only for judgement, a choice, an approval or what you cannot find out: [!], blocked by: you, ask: <question>, with options: and recommend:, or doc: (a file to approve), or picks: (images). The ask goes to them, not your turn; their answer is written into the step and unblocks it. Never write an answer yourself.
- Ambiguous? First look: the code, the docs, the history, the thread. Findable means do not ask. Else [!] with reason:, blocked by: you, ask: <the question>, kind: clarify, readings: (each with what it would do), recommend:, and decides: (whose call: you, requester, or a name, then ": <one line why>"). The person decides it, or has the requester or someone else asked.
- Hand a separate piece of work to a new owner: delegate: spawn on its step (agent:, budget:, folder: optional). dun spawns a session that owns that step, the step needs its result, and the step is tracked. Lift any step the person should follow on its own with track: <short title>.`

// Instructions are the built-in server's instructions: the strategies.
// The outbox's part (OutboxSection) is added for a session with the
// outbox on (outbox.Default; docs/modes-plan.md "What the harness
// enforces"): a rules append, off for a person who does not use it.
const Instructions = Strategies

// OutboxStrategy is the outbox's rule, as a strategies bullet: in the
// prompt only while the outbox is on, when the publish gate refuses a
// publishing call that carries no approved item.
const OutboxStrategy = `- Anything others will read goes out through the outbox: a message, a mail, a comment, a PR, a page, a commit message pushed. Never publish it yourself first. Drafts are fine to make (a draft PR, a mail draft, a page draft), but link each as an outbox item: [!] with reason:, blocked by: you, outbox: draft, link:, version: (its version there: a PR's head sha, a page's version, a hash of a mail draft's text), to:, why:. With no draft (a chat message), outbox: text, to:, in reply to: (who and where, quoted), why:, and the text as the step's first fenced block. The person approves, rejects (with a reason: revise it and block the step again; with none: drop it or find another way) or discusses it. Approved, you are told the item's id: publish exactly what was approved, passing the id as the _outbox argument of the publishing tool. A publishing tool refuses a call without one.`

// OwnerOutboxStrategy is an owner's line on the outbox (OwnerStrategies'
// part while the outbox is on).
const OwnerOutboxStrategy = "- What you send as the person who asked (a reply to the requester, a PR, a post) goes through the outbox like anything else others read; a question back to the requester is a clarify ask, not a message."

// OutboxSection is the outbox's section of a session's instructions, in
// the plan file's words (the gateway's built-in server; dun's engine puts
// it in DunctlWords): the rule, and an owner's line when owner.
func OutboxSection(owner bool) string {
	s := "The outbox is on for this session: what publishes as the person (a message, a mail, a comment, a PR, a page) goes out only once they approved it.\n" + OutboxStrategy
	if owner {
		s += "\n" + OwnerOutboxStrategy
	}
	return s
}

// OutboxChildLine is a sub-agent's: it writes no asks, so it publishes
// nothing as the person itself.
const OutboxChildLine = "\n\nThe outbox is on: a tool call that publishes as the person (a message, a mail, a comment, a PR, a page) is refused without an approved outbox item, and a sub-agent cannot make one. Put what should go out in your report; your parent sends it through its outbox."

// SessionInstructions are Instructions for one session, naming its plan
// file (path) and, beside it, overview.md.
func SessionInstructions(path, overview string) string {
	s := strings.Replace(Strategies, "the file plan.md,", "the file "+path+",", 1)
	if overview != "" {
		s += "\n- " + overview + " lists the open plans, their tracked steps and the asks waiting on the person: read it, never edit it."
	}
	return s
}
