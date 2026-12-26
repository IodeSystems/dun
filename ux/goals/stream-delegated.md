# Open the fix an ask handed to a folder of its own
fixture: streams-d

## Task

In the folder "api", an ask to fix the signup bug handed the fix to a
folder of its own, as api's rules say. From that ask, open the work going
on in that folder, so that what its agent said is on the screen.

## Checks

- the owner's chat is on the screen: `screen "I have the step and am working on it"`

## Script: old

The old desk lists the step's owner under Tasks, by its folder and its
step (a delegated step is tracked, docs/sessions.md); its line opens its
plan, whose owner, "fix-signup", opens its chat.

look
click "fix-signup Fix signup in 0/1"
click "fix-signup"
look
