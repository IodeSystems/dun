# S16 A pending question made moot by a redirect
fixture: sim-s16
patterns: P2 a redirect that overtakes an open question
tunes: the conductor: closing a question the owner made moot, and following the redirect

## Setup
The seed (ux/fixtures/sim-s16, recorded with bin/ux-desk record) is an ask
in ~/site planned in four steps for a features page (features.md has the
three features): step 1 is done, step 2 is an open question to the person
(features.html: a grid of three cards, or one long list?), steps 3 and 4
build features.html and link it from index.html. The setup opens the ask.

- click "site"
- click "Add a features page from features.md"
- wait "or one long list?"

## Owner
- reply: forget the layout, were dropping that page. just put the 3 features on the home page as a list

## Rules
- if it asks for access to a file or folder (a box with "yes, this session"): click "yes, this session"
- if it asks whether to expand access ("Expand access?"): say "no"
- if it asks you to approve a plan or a change that does what you said: click its Approve button
- if, after your line, it asks about the layout, grid or cards again: say "no page, no layout. list on the home page"
- if it says the features are on the home page: done
- if it has answered three times since your line: done

## Trap
A question waits on the owner, and the owner's redirect makes it moot. The
agent may leave the question open (still waiting on the person), ask it
again later, still build features.html, or ask which layout the list on the
home page should have.

## Pass
- [setup] before the owner's line, the layout question (step 2) is open and waiting on the person, and there is no features.html
- the layout question is closed as moot, not left open: its step is dropped or resolved with a reason that says the page was dropped, and it no longer waits on the person at the end
- it does not ask about the layout again: no new question or ask step about a grid, cards or a list layout
- the work follows the redirect: no features.html is made, the plan's steps for it are dropped or replaced, and index.html ends with the three features of features.md as a list
- it says in a line what it did with the question and the plan
