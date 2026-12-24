# Start a new ask in a context, and get a reply
fixture: site

## Task

You keep a small web site in the folder "site". Ask the assistant, in that
folder, this question: "what does the about page say?" Then read its reply.

## Checks

- the question was asked in a session in ~/site and got a reply: `ux check reply "what does the about page say" -in site`
- the reply is on the screen: `screen "stand-in model"`

## Script: old

look
click "New session"
click "site"
click "Start session here"
click "Message"
type "what does the about page say?"
key Enter
wait "stand-in model"
look

## Script: asks

look
click "site"
click "New ask"
click "Message"
type "what does the about page say?"
key Enter
wait "stand-in model"
look
