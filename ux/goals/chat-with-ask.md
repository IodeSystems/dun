# Talk to an open ask in its chat, then start a new ask from inside it
fixture: perf

## Task

In the folder "work", open the ask about summarizing the work done on
Friday. In that ask's own chat, ask it: "who made the import faster?"
and read its reply. Then, without leaving that ask first, start a new
ask in "work": "what is in the README?" and read its reply.

## Checks

- the question went to the Friday ask's own chat and got a reply: `ux check reply "who made the import faster" -in work -with "summarize the work done on friday"`
- the new ask got a reply in work: `ux check reply "what is in the README" -in work`
- the new ask is a chat of its own: `ux check reply "what is in the README" -in work -with "!friday"`
- the new ask's question is on the screen: `screen "what is in the README"`

## Script: old

look
click "Can we summarize the work done on friday?"
click "Message"
type "who made the import faster?"
key Enter
look
click "New session"
click "work"
click "Start session here"
click "Message"
type "what is in the README?"
key Enter
look

## Script: asks

look
click "work"
click "Can we summarize the work done on friday?"
click "Message"
type "who made the import faster?"
key Enter
look
click "New ask"
type "what is in the README?"
key Enter
look
