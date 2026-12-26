# Open the fix an ask handed to a folder of its own
fixture: streams-d

## Task

In the folder "api", an ask to fix the signup bug handed the fix to a
folder of its own, as api's rules say. From that ask, open the work going
on in that folder, so that what its agent said is on the screen.

## Checks

- the owner's chat is on the screen: `screen "I have the step and am working on it"`

## Script: old

Grouped by what was asked (docs/notes/desk-asks.md phase c), the ask's
row has its tree under it, shown: the delegated step, its owner's folder
before its title ("by fix-signup" in its label), opens the owner's chat.

look
click "Switch to…"
type "Keyboard"
click "Keyboard shortcuts"
click "Group by what was asked"
key Escape
look
click "by fix-signup"
look
