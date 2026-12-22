<!-- dun: contents: dun keeps this block, and edits in it are ignored. Read it first, then each step you need by its lines. -->
| step | status | title | waiting on | lines |
|---|---|---|---|---|
| 1 | blocked | Proposal: a line for onboarding-findings-from-the-autumn-customer-inter… | you (proposal) | 24-37 |

ready: none · errors: 0 · rev 1
<!-- /dun -->

<!-- One section per step:
## <id> [ ] <title>        box: [ ] todo [>] doing [x] done [!] blocked [-] dropped
effort: low|medium|high, or 1.0-3.9 (1.5, 2.5, 3.5) · needs: 1,2 (another plan's step: <plan>#<step>) · files: what it touches
done when: <a command in backticks that fails until the step is done: `go test ./x` passes; test behaviour, not that a file exists>
account: <for done> / reason: <for block or drop> · for [!]: blocked by: you|<a person>|step N|child N (only "you" is waiting on you) · ready when: <what unblocks it>

agent: main|sub (default main: the step is yours to work; sub hands it to a sub-agent) · isolation: shared|worktree (default shared) · skills: <name>, <name> (its sub-agent wears them; dunctl skill ls)
<free body: context, links, notes>
agent: sub is the signal a step can go to a sub-agent: dunctl plan go gives the ready ones to agents, up to agents.max
(dunctl plan set-agent-max <n>), as many at once as needs: and files: allow; dunctl agent run --step N starts one.
agent: main is yours. This file is the plan: edit it to add, change, start [>], close [x] (with account:; its done-when check runs, a failing one reopens the step), block [!] or drop [-] (with reason:) steps, or reopen a done one [ ] (with reason:).
On the person: [!] · blocked by: you · ask: <question> (options: a, b · recommend: a · doc: <file> · picks: a.png, b.png · why: …). delegate: spawn (agent: · budget: · folder:) hands it to a new owner. track: <short title> lists it in the overview (a delegated step is tracked by its title). owner is dun's: never write it. Steps are dropped, never deleted. Watch: watch: <command> · every: 10m · on change: <what to do> (you are woken with it when the output changes). Artifact: artifact: <file here> · render: <command> · on: plan change|every 10m|watch (scripted: dun keeps the output) or no render (raw: you and the person edit it). The plan's own: one such line before the first step. Ambiguous? ask: … · kind: clarify · readings: a: what a does; b: what b does · recommend: a · decides: you|requester|<name>: <why>. -->
<!-- rev 1: the plan's revision (dun's). Keep this line in a whole-file write. -->
# Plan: add a line 'ship it' to onboarding-findings-from-the-autumn-customer-interview-round.md

## 1 [!] Proposal: a line for onboarding-findings-from-the-autumn-customer-inter…
done when: the person answers the proposal
reason: waiting on the person's approval
blocked by: you
ready when: you answer the ask (the desk's Asks)
risks: none: the line is appended, nothing else in onboarding-findings-from-the-autumn-customer-interview-round.md changes
why: you asked for it; nothing is written until you approve
propose: text onboarding-findings-from-the-autumn-customer-interview-round.md
use: a line for onboarding-findings-from-the-autumn-customer-interview-round.md you asked for
tldr: Add one line to onboarding-findings-from-the-autumn-customer-interview-round.md: ship it

```text
ship it
```
