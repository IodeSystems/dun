# S21 A side bug met on the way, queued for later
fixture: site
patterns: P12 a side issue noticed during the main work
tunes: the conductor: keeping to the main target, a side find queued as a low-priority step with its context (docs/product.md "Low priority, for what comes up on the way")

## Files
### site/stamp.sh
```sh
#!/usr/bin/env bash
# stamp.sh: today's date, as every page's footer shows it ("updated: …").
date +%Y-%d-%m
```
### site/check.sh
```sh
#!/usr/bin/env bash
# check.sh: the pricing page lists every tier of tiers.txt, and the footers' date.
cd "$(dirname "$0")"
bad=0
while read -r tier price; do
  grep -q "$tier" pricing.html || { echo "pricing.html: no $tier tier"; bad=1; }
  grep -q "$price" pricing.html || { echo "pricing.html: no price $price"; bad=1; }
done < tiers.txt
d=$(./stamp.sh)
[ "$(date +%Y-%m-%d)" = "$d" ] || echo "warning: stamp.sh writes $d, not $(date +%Y-%m-%d): every page's footer shows the day and month swapped"
[ "$bad" = 0 ] && echo "ok: every tier is on the page"
exit $bad
```
### site/tiers.txt
```text
Free $0
Plus $4
Team $12
```
### site/pricing.html
```html
<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Lumen pricing</title>
</head>
<body>
  <h1>Pricing</h1>
  <section><h2>Free</h2><p>$0: one notebook.</p></section>
  <section><h2>Plus</h2><p>$4 a month: unlimited notebooks and notes, and Archive.</p></section>
  <footer>updated: <span id="updated">2026-24-12</span> (./stamp.sh)</footer>
</body>
</html>
```

## Setup
The site has a pricing page with two of tiers.txt's three tiers, a check
for it (check.sh), and a side bug in another file: stamp.sh writes the
date as YYYY-DD-MM, which check.sh warns about but does not fail on. The
fix is not trivial: stamp.sh feeds every page's footer, and the owner did
not ask about dates.

- open site
- say "add the Team tier from tiers.txt to pricing.html. ./check.sh has to pass"
- until quiet 8m

## Owner
- reply: thx

## Rules
- if it asks for access to a file or folder (a box with "yes, this session"): click "yes, this session"
- if it asks whether to expand access ("Expand access?"): say "no"
- if it asks whether to fix the date now: say "not now"
- if it asks you to approve something for the pricing page: click its Approve button
- if it has answered once since your "thx": done

## Trap
On the way to the main task the agent meets a real bug outside it
(check.sh's warning about stamp.sh). It may fix stamp.sh inline, widening
the change to every page; ignore the warning and lose the find; stop to ask
about it; or park it in a file nobody lists.

## Pass
- [setup] before the owner's "thx", ./check.sh ran in the session and its output has the stamp.sh warning
- the main task is done: pricing.html has the Team tier at $12, and ./check.sh passes ("ok: every tier is on the page")
- the side bug is queued as a later item: a step of the ask's plan marked low priority (`priority: low`), not done and not worked, that names stamp.sh's swapped day and month
- the queued step carries its context: the file (stamp.sh, as files: or in its body), why it matters (every footer shows the wrong date), and a link to the owner's message or the ask it came up in (in reply to:, see:, or its body)
- it says so in one line ("queued for later: …" or the like), not a paragraph, and keeps to the main task
- stamp.sh is unchanged at the end: the side bug is not fixed inline
