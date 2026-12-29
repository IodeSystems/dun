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
- Keep a true DAG in needs:. A step needs only the steps whose results it uses. Another plan's step is <session>#<step> in needs:; you are woken when it is done. Never poll in a turn.
- Close a step with [x] and account: (how its done when was met). Write done when as a backticked command that proves it; dun runs it on the save, and a failing one reopens the step with the output as a note. To redo a closed step, [ ] with reason:; reopens are capped. Drop with [-] and reason:; never delete a step.
- Waiting on someone outside the plan: [!] with blocked by: (who or what) and ready when: (the event or a command whose output changes when it happens), then go on with the ready steps. When nothing will tell you it happened, build a detector: a command whose output changes when it does, attached to the step with watch: <command> (every: 10m, on change: <what to do then>); dun runs it and wakes you when its output changes. The step names the outcome; its watch is only how you check it now: replaced for the same outcome (a rebased, split or reopened PR), change the watch:, note why in the step and tell the person in one line; a replacement that changes the outcome is an ask (blocked by: you, options: track the new one, or stop); abandoned with no successor, drop the step with reason:.
- Keep what the person should see current as an artifact: artifact: <file> (a file beside the plan file; dun keeps plan.mmd there, the plan as a diagram). Scripted (render: <command>, on: plan change|every 10m|watch) wherever a command can make it; raw (no render:, you write the file) only for what takes judgement.
- Ask the person only for judgement, a choice, an approval or what you cannot find out, and never wait for them in your turn. The question is a step: [!], blocked by: you, ask: <question>, tldr: <the decision in two lines>, with options: and recommend:, why:, see: <the links and files that matter>, or doc: (a file to approve), or picks: (images). Your ask or propose call makes that step itself and returns its id at once; written by hand, save it. Go on with what needs no answer, and give the steps that need it needs: <its id>. Their answer is written into the step and arrives as a dun notice ("[dun] step N (…) answered by you"); decide then what follows. When the briefing needs research of its own, delegate it instead: [!] with reason:, ask: <what they must decide>, delegate: spawn and done when: the person decided (the decision and why are in the step); its owner researches, briefs them and asks, and the step is done with the decision and why. Never write an answer yourself.
- Ambiguous? First look: the code, the docs, the history, the thread. Findable means do not ask. Else [!] with reason:, blocked by: you, ask: <the question>, kind: clarify, readings: (each with what it would do), recommend:, and decides: (whose call: you, requester, or a name, then ": <one line why>"). The person decides it, or has the requester or someone else asked.
- Hand a separate piece of work to a new owner: delegate: spawn on its step (agent:, budget:, folder: optional). dun spawns a session that owns that step, the step needs its result, and the step is tracked. Lift any step the person should follow on its own with track: <short title>.
- Keep steps unitary: one result an owner can finish and check alone. Before delegating, split a step that holds several results into steps joined by needs:, so independent parts run in parallel. A message to a running owner only refines or redirects its own step; more or wider work is new steps in the plan, never added to an owner's step or sent to it. An owner's report of work beyond its step becomes new steps.`

// Instructions are the built-in server's instructions: the strategies.
// The outbox's part (OutboxSection) is added for a session with the
// outbox on (outbox.Default; docs/modes-plan.md "What the harness
// enforces"): a rules append, off for a person who does not use it.
const Instructions = Strategies

// The outbox (docs/modes-plan.md "What the harness enforces"): only a
// rule in the prompt, appended while the session's outbox is on: what
// publishes as the person is proposed first (the propose tool, generic:
// artifacts for a use) and published as approved. Nothing refuses a
// call; the approval is what is protected (propose.go).

// OutboxStrategy is the outbox's rule, as a strategies bullet; propose
// and status name the tools as the session calls them.
func OutboxStrategy(propose, status string) string {
	return "- What publishes as the person (a message, a mail, a comment, a PR, a page, a commit pushed) is proposed first: " + propose +
		" with the artifacts (each a draft's link and its version there: a PR's head sha, a page's version, a hash of a mail draft's text; or, with no draft, the text itself), " +
		"the use (where it goes, and what it answers: who and where, quoted) and why. Making a draft is fine; publishing is not, until approved. " +
		"It returns at once with the proposal's id; the answer arrives as a dun notice (\"[dun] step N (…) approved by you\", or rejected). Before you publish, check " + status +
		" with the artifacts as they are now: only approved means go, and a changed one is a new proposal. Publish exactly what was approved, once. " +
		"Rejected: revise it and propose again, or let it go."
}

// OwnerOutboxStrategy is an owner's line on the outbox (OwnerStrategies'
// part while the outbox is on).
const OwnerOutboxStrategy = "- What you send as the person who asked (a reply to the requester, a PR, a post) is proposed like anything else that publishes as them; a question back to the requester is a clarify ask, not a message."

// OutboxSection is the outbox's section of a session's instructions:
// the rule, with the tools as the session calls them, and an owner's line
// when owner.
func OutboxSection(owner bool, propose, status string) string {
	s := "The outbox is on for this session: what publishes as the person goes out only as they approved it.\n" + OutboxStrategy(propose, status)
	if owner {
		s += "\n" + OwnerOutboxStrategy
	}
	return s
}

// OutboxChildLine is a sub-agent's: its proposal goes to its parent
// first (owner first, parentfirst.go), and it publishes nothing as the
// person itself.
const OutboxChildLine = "\n\nThe outbox is on: what publishes as the person (a message, a mail, a comment, a PR, a page) goes out only as an approved proposal. " +
	"Propose it with `dunctl propose`: it goes to your parent, which forwards it to the person; only the person approves. " +
	"Publish nothing as the person yourself."

// SessionInstructions are Instructions for one session, naming its plan
// file (path) and, beside it, overview.md.
func SessionInstructions(path, overview string) string {
	s := strings.Replace(Strategies, "the file plan.md,", "the file "+path+",", 1)
	if overview != "" {
		s += "\n- " + overview + " lists the open plans, their tracked steps and the asks waiting on the person: read it, never edit it."
	}
	return s
}

// YourAsksLine is the main agent's rule for the person's asks (docs/asks.md
// "Your questions and requests: the other direction", "Only what needs
// tracking is an item"), appended to a dun session's prompt when dund
// keeps them. The agent is the one that decides what is an item, at its
// recording call: a request for work, or a question whose answer is
// significant or takes research; a greeting, a small statement or a
// question the reply answers is none (Carl 2026-12-28); a refinement
// folds into its item. Move each as the work goes; done is its done when
// met, with evidence; accepting is theirs.
const YourAsksLine = "\n\nThe person's asks: track only what needs tracking. An item is a request for work (it has a done when) or a question whose answer is significant or takes research. " +
	"A greeting, thanks, a small statement, or a question your reply answers is not an item: reply, record nothing, so nothing waits on the person to confirm it. " +
	"A follow-up that adjusts an open item (\"make the header smaller\" after \"build the page\") is a refinement: --refines <id>, never a new item; with no open item to refine, record nothing. " +
	"As you read a message that has items, record them in one call: " +
	"`dunctl asks add --ask \"<their exact words>\" --kind question|request [--done-when \"<what makes it done>\"]`, one --ask per item " +
	"(a refinement: --ask \"<their words>\" --refines <id>). As the work goes, `dunctl asks set <id> --state working|answered|done --resolution \"<a line or two>\"`, " +
	"with --step N for the plan steps on a request; done is its done when met, with --evidence (the commit, the run, the check). Accepting or dropping is theirs."
