# Find what keeps an ask from done
fixture: streams

## Task

In the folder "api", the ask to fix the login bug is not done yet: it
waits on work it started. Find that work and open it, so that what it
found about the bug is on the screen.

## Checks

- the stream's finding is on the screen: `screen "trims the password"`

## Script: old

The old desk nests the stream under the ask that started it (phase b);
it draws no ask state, so phase e changes nothing here.

look
click "Open the earlier session Fix the login bug in api: sign-in fails"
look

## Script: asks

The ask is Working, not Done: the stream it started (api/fix-login) has
told no outcome (dun_project_status), so the host keeps the ask open
(docs/notes/stream-children.md, phase e). Its row's signal and the
panel's first line say "waiting on fix-login"; the line's Open, on the
right, shows the stream's chat as a tab beside the ask's.

look
click "api"
click "Fix the login bug in api"
look
click "Open fix-login"
look
