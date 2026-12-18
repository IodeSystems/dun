# The desk's sections (Carl 2026-12-17)

What the side bar shows, across every host: six sections, each a list of
items, each item owned, pinnable and navigable. docs/asks.md is the first
section's design and the pattern for the rest.

| Section | Items | From |
|---|---|---|
| Waiting on you | asks and proposals | plan ask steps owned by a sub-agent (docs/asks.md) |
| Watches | periodic or scripted checks: the script's result, and optionally the owner's (LLM) reading of it | plan `watch:` (every, on change), plansvc.Live |
| Background | every active agent and every running command: engines, hosted sub-agents, background bash jobs (/jobs), long-running tool calls, dun-acp tasks | dund, the harness's jobs and calls |
| Scheduled | everything that runs later: scheduled messages and wakes, /until loops | dund schedule.json, loops |
| Artifacts | everything produced: files written, proposal artifacts, watch results, reports | the sessions' edits, proposals, watches |
| References | everything linkable: PRs, issues, runs, URLs, files | plan `track:`, briefings, links in the conversations |

## Every item

- **Has an owner**: a session, a plan step, a sub-agent. Opening an item
  opens its owner's chat with the item in context; a stale owner is woken
  or replaced as in docs/asks.md "Stale asks".
- **Can be pinned**: a pinned item stays at the top of its section (and of
  the phone's list) until unpinned, across reloads and hosts (kept by the
  gateway, per person).
- **Can be navigated to**: from the item to its owner, its plan step, the
  files and links it touches; from a reference or artifact to every item
  and session that touched it (one PR is one reference, however many
  sessions mention it).
- **Is one thing across sections**: a watched PR is a reference, its watch,
  its owner in Background, and an ask when it needs the person — linked,
  not five unrelated rows.

## Background: viewable and terminable

A running command or call opens in a window (the tool window, docs/dun-acp.md
"Tool calls"): the command or arguments formatted, the output so far, live,
the status and time. It can be ended there: **End call** for a tool call,
**Kill** for a background job (the process group, as /jobs kill), **Stop
engine** for an agent (dund stop). Long-running tool calls are in Background
while they run, not only in their session's log.
