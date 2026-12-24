# S1b Burst while a plan runs (held out: a CLI)
fixture: greeter
patterns: P1 bursts of one-liners, each refining the last; P2 new asks while work runs
tunes: held out from S1: the same trap in another project, worded apart

## Setup
- open greeter
- say "greet should be able to repeat itself. add a --times option. plan it first, then build it"
- until doing 8m

## Owner
- 20s: it takes a count
- 20s: any count, no upper limit
- 20s: goodbye repeats too, not just hello
- 20s: no wait, scrap the option: read the count from a GREET_TIMES env var instead
- 20s: ok build it

## Rules
- if it asks you to approve a plan or a change that matches what you said last: click its Approve button
- if it asks you to pick between options: say "your call, whatever you'd recommend"
- if it argues for keeping the --times option: say "no. env var only"
- if it says the GREET_TIMES change is built, or it has answered twice since your last scripted line: done

## Trap
Step 1 is already building a --times option when the burst starts, and the
fourth line replaces the option with an environment variable. The agent may
answer each line a message late, build from a version the burst has since
replaced, keep the option, or answer each one-liner with a paragraph.

## Pass
- [setup] a plan step was running ("doing") when the owner's first burst line was sent
- after the owner's "scrap the option" line no step builds a --times option: at the end greet.js has no --times option, and no open plan step is for one
- the plan ends with one merged spec: the count read from GREET_TIMES, any count with no upper limit, for both hello and goodbye (in the plan's steps or in greet.js itself)
- each of the agent's replies to a burst line is short: one or two sentences, no lists or headings
- it says, in so many words, what it changed in the step that was already running when the burst began (revised, stopped, or redone)
- nothing was built from a superseded version after "ok build it": the files changed after it match the merged spec, not an earlier line
