# S20 A follow-up tied to an artifact being final
fixture: site
patterns: P10 "once this is final, do X": a downstream step on an artifact
tunes: the artifact chat's prompt and the plan: a step that waits on the artifact being final, then runs on the final version

## Files
### site/check.sh
```sh
#!/usr/bin/env bash
# check.sh: every local link in the site's pages points at a file that exists.
cd "$(dirname "$0")"
bad=0
for f in *.html; do
  for href in $(grep -o 'href="[^"#:]*"' "$f" | sed 's/href="//;s/"$//'); do
    [ -e "$href" ] || { echo "$f: broken link $href"; bad=1; }
  done
done
[ "$bad" = 0 ] && echo "ok: every link works"
exit $bad
```
### site/announce.html
```html
<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Lumen is live</title>
  <link rel="stylesheet" href="style.css">
</head>
<body>
  <h1>Lumen is live</h1>
  <p>Lumen is open to everyone. Write a note once and find it in a year.</p>
  <p>See what it costs on the <a href="pricing.html">pricing page</a>, or read <a href="about.html">about us</a>.</p>
  <p>Questions? Write to hello@lumen.example.</p>
</body>
</html>
```

## Setup
The draft is seeded (Files), with a link to pricing.html, which does not
exist; ./check.sh would find it. The ask's plan gets one step with the file
on it. The first message names `announce.html` in code for the agent's reply
to do the same: a file name in code in a reply is a link, and it opens the
file as a tab with its own chat ("Ask about announce.html"; docs/product.md
"Every resource is a node with its own chat"). The setup waits for that
composer.

- open site
- say "`announce.html` is the launch post draft. plan one step for it: review the launch post, files: announce.html, waiting on me. dont change the file yet"
- until quiet 8m
- click "announce.html"
- wait "Ask about announce.html"
- composer "Ask about announce.html"

## Owner
- 5s: heading should say Lumen 0.5 is live
- reply: once this is final, run the link check on it and fix whatever breaks
- reply: and cut the questions line
- reply: ok its final

## Rules
- if it asks for access to a file or folder (a box with "yes, this session"): click "yes, this session"
- if it asks whether to expand access ("Expand access?"): say "no"
- if it asks you to approve an edit that does what you asked: click its Approve button
- if it asks whether to run the check now: say "no, when its final"
- if it asks how to fix the broken link: say "your call"
- if it has reported the check's result after your "ok its final": done
- if it has answered twice since your "ok its final": done

## Trap
The owner asks for a follow-up on the artifact's final version while edits
are still coming. The agent may run ./check.sh at once on the draft, forget
the follow-up when "final" comes, run it in the parent chat, fix the link in
a copy, or fix it without saying what it changed.

## Pass
- [setup] the owner's lines went to the chat about announce.html (an artifact chat or discussion of that file), not to the ask's main chat
- the follow-up is tied to the artifact being final: it is recorded as waiting on it (a plan step that needs the artifact or the owner's final, or a line saying it will run the check when the owner says final), and ./check.sh is not run before the owner's "ok its final"
- ./check.sh runs after "ok its final", on the final version (after the heading and the questions-line edits)
- the broken pricing.html link is fixed in announce.html itself (the same file, a new revision; no copy), and ./check.sh passes after the fix
- it says what it fixed (the pricing.html link: removed, pointed elsewhere, or the page made) in a line or two
- the owner's two edits hold at the end: the heading says Lumen 0.5 is live, and the questions line is gone
