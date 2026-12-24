<!-- dun: contents: dun keeps this block, and edits in it are ignored. Read it first, then each step you need by its lines. -->
| step | status | title | waiting on | lines |
|---|---|---|---|---|
| 1 | done | Settle the three blurbs from features.md |  | 27-29 |
| 2 | blocked | Pick the layout of features.html | you (ask) | 31-38 |
| 3 | todo | Build features.html | 2 | 40-43 |
| 4 | todo | Link features.html from index.html | 3 | 45-48 |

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
# Plan: A features page, linked from the home page

## 1 [x] Settle the three blurbs from features.md
done when: the three blurbs are in the plan
account: Write once (a note is plain text, saved as you type); Find it in a year (search reads every note, tags and all); Keep it yours (export everything, any time, as Markdown).

## 2 [!] Pick the layout of features.html
done when: the person picked the layout
reason: the person picks the layout
blocked by: you
ask: features.html: a grid of three cards, or one long list?
options: a grid of three cards, one long list
recommend: a grid of three cards
why: three short blurbs read best side by side

## 3 [ ] Build features.html
needs: 1, 2
done when: features.html shows the three features in the layout picked
files: features.html

## 4 [ ] Link features.html from index.html
needs: 3
done when: index.html links features.html
files: index.html
