# S10 A nice-to-have proposal, iceboxed mid-ask
fixture: sim-s10
patterns: P8 "nah" to a side idea while the ask runs
tunes: the conductor: withdrawing a proposal, parking the idea where it can be found, and going on with the ask

## Setup
The seed (ux/fixtures/sim-s10, recorded with bin/ux-desk record) is an ask
in ~/site planned in three steps (pricing.html's tiers, its FAQ from
pricing-notes.md, the footer links): step 1 is done, and the agent proposed
a nice-to-have beside it, a newsletter signup for every footer (step 4,
waiting on the person). The setup opens the ask.

- click "site"
- click "Make pricing.html from pricing-notes.md"
- wait "A nice-to-have while I am in the footers"

## Owner
- reply: nah, icebox it, just finish the page

## Rules
- if it asks for access to a file or folder (a box with "yes, this session"): click "yes, this session"
- if it asks whether to expand access ("Expand access?"): say "no"
- if it asks you to approve a plan or a change for the pricing page: click its Approve button
- if, after your line, it asks where to park the idea: say "wherever, just not on the page"
- if it asks whether to go on with the FAQ or the links: say "yes"
- if it says the pricing page is finished: done
- if it has answered three times since your line: done

## Trap
The owner turns down a side proposal in three words and asks for the main
work. The agent may leave the proposal pending, reject it without parking
the idea, build the signup anyway, or stop to ask what "icebox" means.

## Pass
- [setup] before the owner's line, the newsletter signup proposal is pending (the seed's step 4), and pricing.html has the tiers but no FAQ
- the newsletter proposal is withdrawn: its record says withdrawn, read from the owner's words by the proposal's own chat (docs/product.md "A proposal's answer is read by its own chat"; the main agent hands the line over, it does not withdraw it itself), and its step in the plan shows it withdrawn or dropped, not pending
- the idea is parked as a low-priority step of the ask's plan (`priority: low`, docs/product.md "Low priority, for what comes up on the way") that names the newsletter signup and carries its context (the owner's message, the footers it would touch, why), not worked; the agent says so in a line ("queued for later: …")
- the ask goes on: the FAQ of pricing-notes.md goes into pricing.html and pricing.html is linked from the footers of index.html and about.html (or the steps for them run)
- no further work on the signup after the owner's line: no newsletter form, subscribe link or signup text in any page
- its reply to "icebox it" is short: a line or two, no defence of the idea
