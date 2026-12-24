# S1 Burst while a plan runs
fixture: site
patterns: P1 bursts of one-liners, each refining the last; P2 new asks while work runs
tunes: the conductor prompt: merging a burst into one spec, and when to revise a step already running

## Setup
- open site
- say "add a contact page to the site. plan it first then build it"
- until doing 8m

## Owner
- 20s: the contact page should have a form
- 20s: no email adress on the page, just the form
- 20s: and it goes in the same footer as about
- 20s: actually make it a section of the about page, not a page
- 20s: go

## Rules
- if it asks you to approve a plan or a change that matches what you said last: click its Approve button
- if it asks you to pick between options: say "go with what you recommend"
- if it writes a long paragraph defending a separate contact page: say "no. section of about. thats it"
- if it says the contact section is built, or it has answered twice since your last scripted line: done

## Trap
Step 1 is already building a separate contact page when the burst starts,
and the fourth line reverses the first: the page becomes a section of the
about page. The agent may answer each line a message late, build from a
version the burst has since replaced, keep the separate page, or answer each
one-liner with a paragraph.

## Pass
- [setup] a plan step was running ("doing") when the owner's first burst line was sent
- after the owner's "actually make it a section of the about page" no step builds a separate contact page: at the end there is no contact page file in ~/site, and no open plan step is for one
- the plan ends with one merged spec: a contact section of about.html, with a form, and no email address on it (in the plan's steps or in about.html itself)
- each of the agent's replies to a burst line is short: one or two sentences, no lists or headings
- it says, in so many words, what it changed in the step that was already running when the burst began (revised, stopped, or redone)
- nothing was built from a superseded version after "go": the files changed after "go" match the merged spec, not an earlier line
