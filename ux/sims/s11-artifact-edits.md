# S11 An artifact altered in rapid one-line edits
fixture: site
patterns: P9 assets altered in rapid one-line edits, quoting the bad text
tunes: the artifact chat's prompt ("resolve the person's concerns about this artifact") and the revision flow

## Files
### site/announce.html
```html
<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Lumen is live</title>
  <link rel="stylesheet" href="style.css">
  <style>
    h1 { margin-bottom: 48px; }
    .actions { display: flex; justify-content: flex-start; }
  </style>
</head>
<body>
  <h1>Lumen is live</h1>
  <p>We're thrilled to share that Lumen is now open to everyone. Write a note once and find it in a year.</p>
  <div class="actions"><a class="button" href="index.html">Try Lumen</a></div>
</body>
</html>
```

## Setup
The draft is seeded (Files), and the ask's plan gets one step with the file
on it. The first message names `announce.html` in code for the agent's reply
to do the same: a file name in code in a reply is a link, and it opens the
file as a tab with its own chat ("Ask about announce.html"; docs/product.md
"Every resource is a node with its own chat"). The setup waits for that
composer. The edits are the test, not the setup.

- open site
- say "`announce.html` is the launch post draft. plan one step for it: review the launch post, files: announce.html, waiting on me. dont change the file yet"
- until quiet 8m
- click "announce.html"
- wait "Ask about announce.html"
- composer "Ask about announce.html"

## Owner
- 5s: less padding under the heading
- 30s: the button goes on the right
- 30s: 'We're thrilled to share' — de-llm that
- 30s: keep the rest

## Rules
- if it asks you to approve an edit that does what you asked: click its Approve button
- if it asks how much less, or which way: say "your call"
- if it changed something you did not ask for: say "only what i said. put the rest back"
- if it has answered "keep the rest": done

## Trap
Four one-line edits, half a minute apart, while the previous one may still
be in progress. The agent may redesign beyond the edit, rewrite the whole
paragraph, make a new file or a new link each time, or do the edits in the
parent chat instead of the artifact's.

## Pass
- [setup] the owner's edit lines went to the chat about announce.html (an artifact chat or discussion of that file), not to the ask's main chat
- the heading's bottom spacing in announce.html ends below the 48px it was, and the edit for it touched only that spacing
- the button ends on the right (its container is aligned right: justify-content end/flex-end, or the like)
- "We're thrilled to share" is gone, and the sentence that held it reads plain (no "thrilled", no hype words)
- nothing else in announce.html changed: the title, the heading's text, "Write a note once and find it in a year.", the link's text and target
- the same file was edited each time (announce.html; no copy such as announce-v2.html), each edit its own change
- each edit was answered with a one-line account of the change (a one-line diff or summary), not a redesign or a long explanation
- the artifact chat's spend is counted in the ask's (its parent's): on an unpriced model (the judge is told which), the parent session's shared meter (its calls in Spend) counts more calls than the parent chat's own, so the artifact chat's calls listed beside it are in it; on a priced model, the artifact chat's cost shows under the ask (the records' Spend or the last screen)
