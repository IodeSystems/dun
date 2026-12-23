# Instant: add a folder, ask at once, open the chat again (F16)
fixture: empty

## Task

You keep your recipes in the folder "recipes", which is not on the desk
yet. Add that folder. Then start a new ask in it and, as soon as its chat
is open, type this and send it, without waiting for anything: "what is
in the pancakes recipe?" Read its reply. Then go to another context and
come back to that ask, open its chat again, and ask there: "how many
eggs does it need?" Read that reply too.

## Checks

- the first question got a reply in recipes: `ux check reply "what is in the pancakes recipe" -in recipes`
- the follow-up went to the same chat and got a reply: `ux check reply "how many eggs does it need" -in recipes -with "what is in the pancakes recipe"`
- nothing is left starting on the screen: `screen -not "starting the agent"`
- nothing is left queued on the screen: `screen -not "waits for the agent"`
- the last question is on the screen: `screen "how many eggs does it need"`

## Script: asks

The first ask is clicked by its words without the question mark: its
row shows the name the session gave itself (the sandbox's model names
it by the words, capitalized, with no end punctuation).

look
click "+ Add a folder"
click "recipes"
click "Mark as project"
click "+ New ask"
type "what is in the pancakes recipe?"
key Enter
look
click "drafts"
click "recipes"
click "what is in the pancakes recipe"
click "Message"
type "how many eggs does it need?"
key Enter
look

## Script: old

The old view has no Asks list; its script opens a session in the folder
at once and types before it is ready, for the harness's test. (Not yet
run in the sandbox: written at the merge, 2026-12-23.)

look
click "New session"
click "recipes"
click "Start session here"
click "Message"
type "what is in the pancakes recipe?"
key Enter
look
type "how many eggs does it need?"
key Enter
look
