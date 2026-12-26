# Find the work an ask started in a folder of its own
fixture: streams

## Task

In the folder "api", an ask to fix the login bug started its work in a
folder of its own. From that ask, find that work and open it, so that
what it found about the bug is on the screen.

## Checks

- the stream's finding is on the screen: `screen "trims the password"`

## Script: old

Grouped by what was asked (docs/notes/desk-asks.md phase c), the ask's
row has its tree under it, shown: the stream it started, named by its
folder, "fix-login: …", opens the stream's chat.

look
click "Switch to…"
type "Keyboard"
click "Keyboard shortcuts"
click "Group by what was asked"
key Escape
look
click "fix-login:"
look
