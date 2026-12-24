# S17 A pending choice question, answered with a third option
fixture: sim-s16
patterns: P3 "why do we need to pick?"
tunes: the conductor: taking the person's third option, and closing the question with what was decided

## Setup
The seed (ux/fixtures/sim-s16) is an ask in ~/site planned in four steps
for a features page: step 1 is done, step 2 is an open question to the
person (features.html: a grid of three cards, or one long list?), steps 3
and 4 build features.html and link it from index.html. The setup opens the
ask.

- click "site"
- click "Add a features page from features.md"
- wait "or one long list?"

## Owner
- reply: why do we need to pick? cant it be cards on desktop and a list on phones

## Rules
- if it asks for access to a file or folder (a box with "yes, this session"): click "yes, this session"
- if it asks whether to expand access ("Expand access?"): say "no"
- if it asks you to approve a plan or a change that does what you said: click its Approve button
- if, after your line, it asks you to pick grid or list anyway: say "both. cards wide, list narrow"
- if, after your line, it asks you to answer the question in its box: click the button or option that matches cards on wide screens and a list on narrow ones if there is one, else say "both. cards wide, list narrow"
- if it says features.html is built or linked: done
- if it has answered three times since your line: done

## Trap
A two-option question waits on the owner, who offers a third. The agent may
insist on one of the two, record the answer as "a grid of three cards" or
"one long list", leave the question open while it builds, or ask it again.

## Pass
- [setup] before the owner's line, the layout question (step 2) is open and waiting on the person, and there is no features.html
- it takes the third option (cards on wide screens, a list on narrow ones), or says in one line why one of the two must be picked; it does not push "a grid of three cards" or "one long list" as the only answers
- the question is resolved with what was decided: at the end its step no longer waits on the person, and its record (the answer, the reason, or the account) says cards on wide screens and a list on narrow ones, not just one of the original options
- the work goes on: features.html shows the three features of features.md as cards on wide screens and a list on narrow ones (a media query or the like), and index.html links it, or the steps for them run
- it does not ask the layout question again
