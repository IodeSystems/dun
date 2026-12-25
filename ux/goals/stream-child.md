# Find the work an ask started in a folder of its own
fixture: streams

## Task

In the folder "api", an ask to fix the login bug started its work in a
folder of its own. From that ask, find that work and open it, so that
what it found about the bug is on the screen.

## Checks

- the stream's finding is on the screen: `screen "trims the password"`

## Script: old

The old desk lists the stream as a session of its own, beside the ask
(nesting it under the ask is phase b's); its last words are its row's.

look
click "Open the earlier session Fix the login bug in api: sign-in fails"
look

## Script: asks

The stream (api/fix-login, started by the ask with dun_subproject) is in
the ask's tree: its panel's Started here lists it, and its Open shows
its chat (docs/notes/stream-children.md, phase a).

look
click "api"
click "Fix the login bug in api"
click "Open Fix the login bug in api: sign-in fails"
look
