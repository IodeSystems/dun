<!-- dun: contents: dun keeps this block, and edits in it are ignored. Read it first, then each step you need by its lines. -->
| step | status | title | waiting on | lines |
|---|---|---|---|---|
| 1 | done | Gather what was done on Friday |  | 26-30 |
| 2 | done | Write the summary |  | 32-36 |
| 3 | blocked | Proposal: the post for #team about Friday's work | you (proposal) | 38-51 |

ready: none · errors: 0 · rev 10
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
<!-- rev 10: the plan's revision (dun's). Keep this line in a whole-file write. -->
# Plan: Summarize the work done on Friday

## 1 [x] Gather what was done on Friday
done when: the sub-agent reports Friday's commits
result: @HOME@/.dun/sessions/openai-claude-api-shim-25c4be/20261222-181749.plan/1.report.md
account: Friday (2026-12-18) had four commits in ~/work: Ana fixed the rounding in the monthly totals; Ben made the import three times faster with batched inserts; Sam wrote the release notes for 0.4; Ben added a retry to the bank fetch. Nothing is left open.
agent: sub

## 2 [x] Write the summary
needs: 1
done when: friday-summary.md lists Friday's work
account: friday-summary.md lists the four changes of Friday, by who made them.
files: friday-summary.md

## 3 [!] Proposal: the post for #team about Friday's work
done when: the person answers the proposal
reason: waiting on the person's approval
blocked by: you
ready when: you answer the ask (the desk's Asks)
risks: none: it says only what the commits say
why: the team asked what Friday brought
propose: text team-post.md
use: the post for #team about Friday's work
tldr: A four-line post for #team: what landed on Friday, by whom.

```text
Friday in ledger: monthly totals round correctly (Ana), the import is 3x faster (Ben), the bank fetch retries (Ben), and the 0.4 release notes are written (Sam). Details: friday-summary.md.
```
