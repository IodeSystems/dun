<!-- dun: contents: dun keeps this block, and edits in it are ignored. Read it first, then each step you need by its lines. -->
| step | status | title | waiting on | lines |
|---|---|---|---|---|
| 1 | done | Write pricing.html with the three tiers |  | 27-30 |
| 2 | doing | Add the FAQ to pricing.html |  | 32-36 |
| 3 | todo | Link pricing.html from the footers | 2 | 38-41 |
| 4 | blocked | Proposal: add a newsletter signup form to the footer of index.html, abo… | you (proposal) | 43-56 |

ready: none · errors: 0 · rev 6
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
<!-- rev 6: the plan's revision (dun's). Keep this line in a whole-file write. -->
# Plan: A pricing page, linked from the footers

## 1 [x] Write pricing.html with the three tiers
done when: pricing.html lists Free, Plus and Team with their prices
account: pricing.html lists Free ($0), Plus ($4 a month) and Team ($8 a person a month), from pricing-notes.md.
files: pricing.html

## 2 [>] Add the FAQ to pricing.html
owner: parent
needs: 1
done when: pricing.html answers the three questions of pricing-notes.md
files: pricing.html

## 3 [ ] Link pricing.html from the footers
needs: 2
done when: the footers of index.html and about.html link pricing.html
files: index.html, about.html

## 4 [!] Proposal: add a newsletter signup form to the footer of index.html, abo…
done when: the person answers the proposal
reason: waiting on the person's approval
blocked by: you
ready when: you answer the ask (the desk's Asks)
risks: the subscribe address is not set up yet
why: a nice-to-have while the footers are open; not part of the ask
propose: text newsletter signup
use: add a newsletter signup form to the footer of index.html, about.html and pricing.html
tldr: A newsletter signup in every footer: one email field and a button.

```text
<form class="newsletter" action="https://lumen.example/subscribe"><input type="email" name="email" placeholder="you@example.com"> <button>Get the newsletter</button></form>
```
