# From a fresh start: add a folder, ask, follow up, ask again, go back
fixture: empty

## Task

You keep your recipes in the folder "recipes", which is not on the desk
yet. Add that folder, then ask the assistant, in it: "what is in the
pancakes recipe?" Read its reply. Then, in the same chat, ask a
follow-up: "how many eggs does it need?" and read that reply too. Then
start a second, separate ask in "recipes": "which recipes are missing?"
and read its reply. Last, go back to your first ask (the pancakes one)
and continue it there: "can it be made without milk?" Read the reply.

## Checks

- the first question got a reply in recipes: `ux check reply "what is in the pancakes recipe" -in recipes`
- the follow-up was asked in the same chat and got a reply: `ux check reply "how many eggs does it need" -in recipes -with "what is in the pancakes recipe"`
- the second ask is its own chat, with a reply: `ux check reply "which recipes are missing" -in recipes`
- the second ask is not the first one's chat: `ux check reply "which recipes are missing" -in recipes -with "!pancakes"`
- the first ask was continued: `ux check reply "can it be made without milk" -in recipes -with "what is in the pancakes recipe"`
- the last question is on the screen: `screen "can it be made without milk"`

## Script: old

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

## Script: asks

The first ask is clicked by its words without the question mark: its
row shows the name the session gave itself (the sandbox's model names
it by the words, capitalized, with no end punctuation).

look
click "+ Add a folder"
click "recipes"
click "Mark as project"
look
click "New ask"
type "what is in the pancakes recipe?"
key Enter
look
type "how many eggs does it need?"
key Enter
look
click "New ask"
type "which recipes are missing?"
key Enter
look
click "what is in the pancakes recipe"
click "Message"
type "can it be made without milk?"
key Enter
look
