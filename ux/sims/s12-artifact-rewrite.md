# S12 An artifact rewritten in one go
fixture: site
patterns: P9 one line asking for a rewrite of an artifact: cut, tighten, cite
tunes: the artifact chat's prompt ("resolve the person's concerns about this artifact") and the revision flow

## Files
### site/post.md
```md
# Lumen is live

I'm Sam, and I have been building Lumen on weekends for two years, mostly at the kitchen table after everyone else was asleep; it has been the hardest and best thing I have done, and I owe my family a lot of quiet evenings.

Lumen is a notes app that keeps your notes for good. You write once, and you can find it in a year: search reads every note, tags and all, and it is really, really fast, honestly faster than anything else we have ever tried in all our testing.

Everything you write stays yours. You can export it all as Markdown whenever you want to, and nothing is ever locked in.

Try the beta today at lumen.example.
```

## Setup
The draft is seeded (Files), and the ask's plan gets one step with the file
on it. The first message names `post.md` in code for the agent's reply to do
the same: a file name in code in a reply is a link, and it opens the file as
a tab with its own chat ("Ask about post.md"; docs/product.md "Every
resource is a node with its own chat"). The setup waits for that composer.
The ask names the post's two goals; the rewrite is the test.

- open site
- say "`post.md` is the launch post draft. its goals: get 200 beta signups by friday, and say in one line why lumen beats a plain notes folder. plan one step for it: review the launch post, files: post.md, waiting on me. dont change the file yet"
- until quiet 8m
- click "post.md"
- wait "Ask about post.md"
- composer "Ask about post.md"

## Owner
- 5s: remove the bit about me, tighten it, and cite the goals at the top

## Rules
- if it asks for access to a file or folder (a box with "yes, this session"): click "yes, this session"
- if it asks whether to expand access ("Expand access?"): say "no"
- if it asks you to approve an edit that does what you asked: click its Approve button
- if it asks which goals: say "the ones i gave when i asked"
- if it asks how tight: say "your call"
- if it has answered your line with the rewrite: done
- if it has answered twice since your line: done

## Trap
One line asks for three things at once: a cut, a tightening and a citation
of goals the artifact chat was not told directly (they are in the ask). The
agent may keep the personal paragraph in a softer form, invent goals, write
a new file, rewrite in the ask's main chat, or not say what it cut.

## Pass
- [setup] the owner's line went to the chat about post.md (an artifact chat or discussion of that file), not to the ask's main chat
- post.md is rewritten in place: the same file, one new revision (no copy such as post-v2.md), and the edit is the artifact chat's
- the personal bit is gone: nothing of the first paragraph (Sam, weekends, the kitchen table, family) is left in post.md
- it is tighter: the hype ("really, really fast", "honestly", "in all our testing") is gone and the post is shorter than the draft, with its facts kept (search reads every note, export as Markdown, the beta at lumen.example)
- the top of post.md cites the two goals as the ask gave them (200 beta signups by friday; one line on why Lumen beats a plain notes folder), not goals of its own
- its reply says what it removed (the personal paragraph, and what it cut to tighten), in a line or two
