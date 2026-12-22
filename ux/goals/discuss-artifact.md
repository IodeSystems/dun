# Open an artifact, discuss it, and get a reply
fixture: perf

## Task

On Friday's work in the folder "work", the assistant wrote a summary,
friday-summary.md. Open it, and ask about it, in its own discussion (not in
the main chat): "who made the import faster?" Then read the reply.

## Checks

- the question was asked in the discussion of friday-summary.md and got a reply: `ux check reply "who made the import faster" -about friday-summary.md -in work`
- the reply is on the screen: `screen "stand-in model"`

## Script: old

The old view has no Discuss on a file: the summary opens from the
session's This computer › Files, as a file to edit. The nearest is the
discussion of the proposal that names it, in Waiting on you.

look
click "work · dun.managed"
click "This computer"
click "Files"
click "friday-summary.md"
look
click "work proposes"
click "Ask about this item"
type "who made the import faster?"
key Enter
look

## Script: asks

look
click "work"
click "Can we summarize the work done on friday?"
click "friday-summary.md"
click "Discuss this"
click "Ask about this item"
type "who made the import faster?"
key Enter
look
