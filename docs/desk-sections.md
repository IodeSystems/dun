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

## Background as built (2026-12-17)

docs/dun-acp.md "The Background section" has the routes, the rows and the
window. What differs from the design above:

- **Grouped by kind** (Agents, Commands, Tool calls), not by owner: the
  kind is what decides how a row ends (Stop engine, Kill, End call) and
  what "long" means for it; the owner is on every row and one click away.
- **Where it shows**: in the side bar's bottom, where Background jobs was,
  not yet at the top with Waiting on you.
- **Stop engine is on the row**, asked there, not in the agent's session
  window: opening an agent opens its session as any row does. A
  sub-agent's row has Stop in two layers instead (Stop agent, Stop all;
  docs/dun-acp.md "Stop all").
- **Jobs and long calls are the held sessions'**: those whose agent runs
  under the host's gateway (a `dun acp` it started). An engine dund runs
  for another client (an editor's, the TUI's) is listed as an engine, its
  jobs and calls not.
- **A sub-agent's job is not killed from Background**: Kill is offered for
  the session's own jobs; a child's is ended in the child.
- **Plan step**: a row that works a step links to its plan when the desk
  has that plan (`/plans`), else names the step in its tooltip only.
- **Pins** are generic (`desk/src/pinned.ts`: a section's id and its item
  key) and kept by the gateway per person; Background is the first user.
  A pinned row that ended stays, dimmed, until unpinned.
- **A sub-agent** (aw4 i_1ma5evt8p6629dr4ph7eev, 2026-12-18) is listed
  while it works (dund's hosted row busy or asking; it leaves when it
  ends, though its parent's engine runs on), named by its folder and three
  words of its step's title (dund hostedTitle), and opens its own session
  `<parent>.<n>`: the one window the side bar's tree, a plan step owned by
  `child N` and a tool window's maker link open too. That window links
  back to its parent ("sub-agent of …"); the row's owner link opens the
  parent as the desk holds it (the gateway's id for a held parent).
  decisions.md "A running sub-agent is one window, reached from
  everywhere".
- Not built: a row as one thing across sections (a job's watch, its
  reference), and the phone's own Background list (the drawer has the
  side bar's).
