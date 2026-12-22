# Find what a finished ask did, and open its doc
fixture: site

## Task

In the folder "site", an ask about a launch checklist is finished. Find out
what it did, and open the document it wrote, so that its contents are on
the screen.

## Checks

- the checklist's contents are on the screen: `screen "minified"`

## Script: old

Both of the site's sessions are named "site"; the one that wrote the
checklist is told by its last reply, in Previous sessions.

look
click "Open the earlier session site: I wrote launch-checklist.md"
look
click "This computer"
click "Files"
click "launch-checklist.md"
look

## Script: asks

look
click "site"
click "Write a launch checklist for the site"
click "How it went"
click "launch-checklist.md"
look
