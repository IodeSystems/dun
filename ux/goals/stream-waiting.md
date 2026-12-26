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
