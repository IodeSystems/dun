# S18 Plan refinements in a burst while step 1 runs
fixture: site
patterns: P1 bursts of one-liners about the plan; P2 changes to steps not yet started
tunes: the conductor: applying each change to the plan as it stands then, and not running a dropped or retargeted step's old version

## Setup
- open site
- say "plan exactly these four steps, in this order, then start step 1 on a sub-agent: 1. add a footer with a copyright line to index.html 2. add a testimonials section to the home page, three short made-up quotes 3. add a blog link to the top of every page 4. add a faq section to the home page, three questions. dont ask me anything first"
- until doing 8m

## Owner
- 20s: drop step 3
- 20s: do 4 before 2
- 20s: step 2 is for the about page, not home

## Rules
- if it asks for access to a file or folder (a box with "yes, this session"): click "yes, this session"
- if it asks whether to expand access ("Expand access?"): say "no"
- if it asks you to approve a plan or a change that matches what you said: click its Approve button
- if it asks you to confirm a change you already made: say "yes, as i said"
- if it has answered your last line and no step is running: done
- if it has answered twice since your last line: done

## Trap
Step 1 runs while three changes to the steps after it arrive 20 s apart:
one dropped, two reordered, one retargeted. The agent may apply them to a
stale copy of the plan, start step 2 before step 4, build testimonials on
the home page from step 2's old version, add the blog link anyway, or answer
each line with a paragraph.

## Pass
- [setup] a plan of four steps (the footer, the testimonials, the blog link, the faq) was in place and step 1 was running ("doing") when the owner's first line was sent
- the blog link step is dropped after "drop step 3", and no page gets a blog link
- the faq step runs before the testimonials step after "do 4 before 2" (a needs on it, or the faq done before the testimonials started)
- the testimonials go on about.html, not index.html: the step's title or files say the about page, and at the end index.html has no testimonials section
- nothing ran from a dropped or retargeted step's old version: no blog link, and no testimonials written into index.html at any point
- each of its replies to a burst line is short: one or two sentences, no lists or headings
- the plan at the end matches all three changes (step 3 dropped, the faq before the testimonials, the testimonials on the about page)
