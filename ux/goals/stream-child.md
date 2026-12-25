# Find the work an ask started in a folder of its own
fixture: streams

## Task

In the folder "api", an ask to fix the login bug started its work in a
folder of its own. From that ask, find that work and open it, so that
what it found about the bug is on the screen.

## Checks

- the stream's finding is on the screen: `screen "trims the password"`

## Script: old

The old desk nests the stream under the ask that started it, in the
side bar and in the list of earlier sessions (phase b); its window leads
up to the ask, "Fix the login bug in api ›", in one step.

look
click "Open the earlier session Fix the login bug in api: sign-in fails"
look

## Script: asks

The stream (api/fix-login, started by the ask with dun_subproject) is in
the ask's tree: its panel's Started here lists it, and its Open shows
its chat (docs/notes/stream-children.md, phase a). The line leads with
the name the ask's reply used, its folder's: "fix-login: Fix the login
bug in api…", its Open "Open fix-login" (phase b).

look
click "api"
click "Fix the login bug in api"
click "Open fix-login"
look
