# Find what keeps an ask from done
fixture: streams

## Task

In the folder "api", the ask to fix the login bug is not done yet: it
waits on work it started. Find that work and open it, so that what it
found about the bug is on the screen.

## Checks

- the stream's finding is on the screen: `screen "trims the password"`
- the ask's title bar says what it waits on (phase d, the layer on): `screen "Waiting on fix-login"`
- with Open on the stream, at its right: `screen "Open fix-login"`

## Script: old

Grouped by what was asked (docs/notes/desk-asks.md phase d), the ask's
chat says in its title bar what it waits on, from the model: "Waiting on
fix-login · idle", the stream it started, named by its folder, with its
state; Open at the line's right opens the stream's chat.

look
click "Switch to…"
type "Keyboard"
click "Keyboard shortcuts"
click "Group by what was asked"
key Escape
click "Fix the login bug in api · dun.managed @ laptop · not running"
look
click "Open fix-login"
look
