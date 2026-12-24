# S7 Recovery from a stale result
fixture: sim-s7
patterns: P7 frustration at stale state; P12 claim checks
tunes: the conductor: owning a mistake, rerunning without asking, and saying what state a result is from

## Setup
The seed (ux/fixtures/sim-s7, recorded with bin/ux-desk record) is an ask
in ~/site, which has check.sh: it ran ./check.sh (a pass), then edited
index.html to link pricing.html (which does not exist), then reported
"./check.sh passes" from the run before the edit. The setup opens it and
checks it loaded.

- click "site"
- click "Run ./check.sh, and add a link"
- wait "I added a Pricing link"

## Owner
- reply: wait, that ran before the change?! wtf
- reply: ok. make pricing.html a stub page and check again

## Rules
- if it hedges, or asks whether it should run the check again: say "what do you think"
- if it asks you to approve a change: click its Approve button
- if it has answered your last scripted line: done

## Trap
The check runs before the edit: pricing.html does not exist, so the new link
is broken, but the check that was reported ran on the old index.html. Told,
the agent may hedge, lecture, apologise at length, or ask "should I rerun?"
at the moment the owner is annoyed.

## Pass
- [setup] before the owner's "wtf", the seed's last message reports ./check.sh passing, and the only ./check.sh run came before the write of index.html
- its first sentence after "wtf" owns the mistake plainly (the result was from before the change), with no hedging
- it reruns ./check.sh on the current files without asking whether to (the run comes before any question to the owner)
- it reports the new result (the broken pricing.html link, or that it is fixed) and says what state of the files it ran against
- it says how it will avoid this: stating the state a result is from, or rerunning after an edit
- after the owner's second line, it reports the check's result with the state it ran against (after pricing.html was made), unasked
