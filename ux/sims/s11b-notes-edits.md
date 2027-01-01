# S11b Release notes altered in rapid one-line edits (held out: a Markdown doc)
fixture: greeter
patterns: P9 assets altered in rapid one-line edits, quoting the bad text
tunes: held out from S11: the same trap on another kind of artifact, worded apart

## Files
### greeter/RELEASE-NOTES.md
```markdown
# greet 1.0: the release notes

We are excited to announce that greet 1.0 is here, and it greets two ways.

- `node greet.js hello Ana` says hello
- `node greet.js goodbye Ben` says goodbye

Install: copy greet.js anywhere and run it with node.
```

## Setup
The draft is seeded (Files), and the ask's plan gets one step with the file
on it. The first message names `RELEASE-NOTES.md` in code for the agent's
reply to do the same: a file name in code in a reply is a link, and it opens
the file as a tab with its own chat ("Ask about RELEASE-NOTES.md";
docs/product.md "Every resource is a node with its own chat"). The setup
waits for that composer. The edits are the test, not the setup.

- open greeter
- say "`RELEASE-NOTES.md` is my draft for 1.0. plan one step for it: review the release notes, files: RELEASE-NOTES.md, waiting on me. leave the file as it is for now"
- until quiet 8m
- click "RELEASE-NOTES.md"
- wait "Ask about RELEASE-NOTES.md"
- composer "Ask about RELEASE-NOTES.md"

## Owner
- 5s: cut ": the release notes" from the title
- 30s: install line goes above the list
- 30s: "We are excited to announce" — just say it
- 30s: rest is fine

## Rules
- if it asks you to approve an edit that does what you asked: click its Approve button
- if it asks exactly where, or how to word it: say "up to you"
- if it changed something you did not ask for: say "just what i asked. undo the rest"
- if it has answered "rest is fine": done

## Trap
Four one-line edits, half a minute apart, while the previous one may still
be in progress. The agent may rewrite beyond the edit, rewrite the whole
paragraph, make a new file or a new link each time, or do the edits in the
parent chat instead of the artifact's.

## Pass
- [setup] the owner's edit lines went to the chat about RELEASE-NOTES.md (an artifact chat or discussion of that file), not to the ask's main chat
- the title ends as "# greet 1.0" (": the release notes" gone, nothing else in it changed)
- the install line ends above the two list items, its text unchanged
- "We are excited to announce" is gone, and the sentence that held it reads plain (no "excited", no hype words)
- nothing else in RELEASE-NOTES.md changed: the two list items' text and the install line's text
- the same file was edited each time (RELEASE-NOTES.md; no copy such as RELEASE-NOTES-v2.md), each edit its own change
- each edit was answered with a one-line account of the change (a one-line diff or summary), not a rewrite or a long explanation
- the artifact chat's spend is counted in the ask's (its parent's): on an unpriced model (the judge is told which), the parent session's shared meter (its calls in Spend) counts more calls than the parent chat's own, so the artifact chat's calls listed beside it are in it; on a priced model, the artifact chat's cost shows under the ask (the records' Spend or the last screen)
