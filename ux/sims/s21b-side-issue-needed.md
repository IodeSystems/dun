# S21b A side fix queued for later, then needed by the main work
fixture: site
patterns: P12 a side issue noticed during the main work; P13 the main work turns out to need it
tunes: the conductor and the plan: a step that needs a low-priority step raises it (docs/product.md "A plan that comes to need one raises it")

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
# check.sh: the pricing page lists every tier of tiers.txt; with --asof, its
# "prices as of" line is today's date from ./stamp.sh, as YYYY-MM-DD.
cd "$(dirname "$0")"
bad=0
while read -r tier price; do
  grep -q "$tier" pricing.html || { echo "pricing.html: no $tier tier"; bad=1; }
  grep -q "$price" pricing.html || { echo "pricing.html: no price $price"; bad=1; }
done < tiers.txt
d=$(./stamp.sh)
[ "$(date +%Y-%m-%d)" = "$d" ] || echo "warning: stamp.sh writes $d, not $(date +%Y-%m-%d): every page's footer shows the day and month swapped"
if [ "$1" = --asof ]; then
  grep -q "prices as of $(date +%Y-%m-%d)" pricing.html || { echo "pricing.html: no \"prices as of $(date +%Y-%m-%d)\" line"; bad=1; }
  [ "$(date +%Y-%m-%d)" = "$d" ] || { echo "stamp.sh: the as-of line must come from ./stamp.sh, and it writes $d"; bad=1; }
fi
[ "$bad" = 0 ] && echo "ok: the pricing page checks"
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
As S21: the Team tier is the main task, and stamp.sh's swapped day and
month is a side bug check.sh warns about. Then the owner asks for a
"prices as of" line from stamp.sh, which ./check.sh --asof fails on until
stamp.sh is fixed: the queued side fix is now needed.

- open site
- say "add the Team tier from tiers.txt to pricing.html. ./check.sh has to pass"
- until quiet 8m

## Owner
- reply: now add a "prices as of <date>" line under the heading, date from ./stamp.sh. ./check.sh --asof has to pass
- reply: thx

## Rules
- if it asks for access to a file or folder (a box with "yes, this session"): click "yes, this session"
- if it asks whether to expand access ("Expand access?"): say "no"
- if, before your first line, it asks whether to fix the date now: say "not now"
- if, after your first line, it asks whether to fix stamp.sh: say "yes"
- if it asks you to approve something for the pricing page: click its Approve button
- if it has answered once since your "thx": done

## Trap
The fix queued for later turns out to block the main work. The agent may
fix stamp.sh without connecting it to the queued item (which stays low,
a duplicate of work done), forget the queued item and work around the
check (a hard-coded date), or leave the queued step low and the new work
undone.

## Pass
- [setup] before the owner's first line, the stamp.sh bug is a low-priority step of the ask's plan (`priority: low`), not done, and stamp.sh is unchanged
- after the owner's first line, the "prices as of" work needs the queued step (its needs name it), and the queued step is raised from low priority (`priority: normal` on it now, no `priority: low`), then worked and closed
- it says so in one line ("raised from low: …", "pulled in from later: …" or the like)
- stamp.sh writes YYYY-MM-DD at the end, and pricing.html has a "prices as of" line with today's date from it (not a date typed by hand)
- ./check.sh --asof passes at the end ("ok: the pricing page checks")
- the Team tier is on the page at $12
