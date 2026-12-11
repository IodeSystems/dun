# The organizer: goals pushed to done by agents (design, 2026-12-10)

Status: draft for Carl. Nothing here is built.

Carl (2026-12-10): "something LIKE [para] (not IT, because it is far too
complex as it is). A simple re-imagining of a master prompt, and child
prompts that intend to help the user push goals along to completion - that
have extensive plan dags with responsible parties, cron checks, etc." —
"I was expecting an organizer root helper, then a goal helper who has task
dag that gets subagent-ed and loop checked" — "the organizer can be run on
any host, and it's subagents are on the same."

## What it is

Three prompts and a folder, run by dun-acp:

| role | one per | is | does |
|---|---|---|---|
| **organizer** | person | an ACP session in the org folder | knows every goal; takes new ones from the person, splits them off to goal helpers, reports what waits on whom, keeps goals few |
| **goal helper** | goal | an ACP session in the goal's folder | owns the goal's task DAG: plans it, keeps it true, dispatches ready tasks, chases blocked ones, says when the goal is done or stuck |
| **task worker** | task run | an ACP session in the task's working directory | does one task, reports the outcome, ends |

Every one is an ordinary session: it shows in the desk, can be opened,
talked to, moved between desks, and rebuilt from its log like any other.
The agent behind each is configurable (default: the gateway's first agent,
i.e. dun on corrallm).

What is deliberately **not** here, compared with para: areas, projects as a
separate kind, people records, vault domains, egress rules, sources,
templates beyond the three below. A goal is the only container; a recurring
concern is a goal that is never done (`done when: never`), with checks.

## Where it runs

The org folder lives on one host; the organizer and every session it
starts run on that host (the gateway that holds the folder starts them).
The desk can be anywhere and reaches them through `/h/<host>/`. Moving the
organizer to another host is moving the folder; nothing else holds state.
This follows "moving a session: its agent stays with its files"
(decisions.md, 2026-12-10).

## The folder

Plain files, so a person, git, raglit and every agent can read them:

```
~/org/                      (path set in the gateway's org.json)
  ORGANIZER.md              the organizer's notes: priorities, limits, who's who
  prompts/
    organizer.md            the three role prompts; edit them to change behaviour
    goal.md
    task.md
  goals/
    ship-dun-acp/
      GOAL.md               the goal and its DAG (below)
      log.md                one line per event, appended by the gateway
      runs/t3-1.md          a task run's report (written by the task worker)
```

### GOAL.md

```markdown
---
goal: Ship dun-acp to the office
status: active            # active | parked | done | dropped
owner: carl               # who the goal is for; answers questions
helper: dun               # agent for the goal helper and its workers
workdir: ~/local/src/iodesystems/dun
check: "weekdays 09:00"   # the goal helper's loop check
done when:
  - dun.office.iodesystems.com serves the desk on the VPN
  - sign-in works from the phone
---

Free text: context, decisions, links. The helper may rewrite this part.

## Tasks

- [x] t1 Durable session logs · owner: agent
- [ ] t2 hz token with OTP · owner: carl · due: 2026-12-12
- [ ] t3 hz service for dun.office · owner: agent · after: t2 · ask: yes
- [ ] t4 Switch the OIDC redirect · owner: agent · after: t3
- [ ] t5 Check sign-in from the phone · owner: carl · after: t4
- [ ] t6 Weekly: prune dead sessions · owner: agent · every: "mon 08:00"
```

A task is one line: checkbox, id, title, then `· key: value` fields.
Fields: `owner` (`agent`, `carl`, or any name: the responsible party),
`after` (ids it depends on: the DAG), `due`, `every` (a recurring task:
reopened on schedule), `ask` (`yes`: the worker must get the owner's OK
before anything outward), `cwd` (overrides the goal's workdir), `agent`
(overrides `helper`). Status beyond the checkbox: `[~]` running,
`[!]` blocked (the reason goes on an indented line below), `[-]` dropped.
Indented lines under a task are its notes.

Why a markdown list and not YAML: people edit it on a phone; a line per task
reads as a checklist; the gateway's parser is small and the format errors
it reports are one line each. Why fields and not a graph file: a DAG of a
goal's size (tens of tasks) is readable as `after:` references, and the
desk draws it.

## How the loop runs

The gateway runs a small scheduler for the org folder (it already runs the
sessions; nothing else is up all the time):

1. **Checks.** At a goal's `check` time, and when something changes in it
   (a task run ends, a blocked task's owner marks it done, the person edits
   GOAL.md), the gateway prompts that goal's helper session: "Check" plus
   what changed since the last check. A helper with nothing to do answers in
   a line; the turn is cheap.
2. **Dispatch.** A task is *ready* when its `after` tasks are done, its
   owner is `agent`, and it is not running. The helper dispatches it (a
   tool, below); the gateway starts a task worker session in the task's
   cwd with the task prompt, the goal's text, the task line and the reports
   of the tasks it depends on. Limits: 2 running workers per goal, 4 per
   org (ORGANIZER.md can change them).
3. **Report.** The worker ends with a report (`task_report`: done, blocked
   with a reason, or failed) written to `runs/`; the gateway updates the
   task line and triggers a check.
4. **People.** A task owned by a person is listed for them in the desk
   ("Waiting on you" / "Waiting on Jordan"); the helper's checks nudge
   (through the person's channel, see open question 3) when `due` passes.
5. **The organizer** gets a daily check (ORGANIZER.md `check`, default
   weekdays 08:30): every goal's state in a few lines, what waits on the
   person, goals stuck for more than N days, and new goals to propose or
   park. It never runs tasks itself.

Recurring work is `every:` on a task (reopened on schedule) or the goal's
`check`; there is no third mechanism.

## Tools the sessions get

An MCP server offered by the gateway (the way the browser tools are), bound
to the session's role and goal:

| tool | organizer | goal helper | task worker |
|---|---|---|---|
| `goals` (list, with state) | ✓ | own goal | — |
| `goal_create`, `goal_set` (status, check, done when) | ✓ | own goal (not status `done` without its conditions checked) | — |
| `tasks` (read the DAG) | ✓ | ✓ | own task and its inputs |
| `task_add`, `task_set` (fields, status) | — | ✓ | — |
| `dispatch` (start a worker on a ready task) | — | ✓ | — |
| `runs` (running and recent workers, their reports) | ✓ | ✓ | — |
| `task_report` | — | — | ✓ (ends the run) |
| `ask_owner` (a question to the task's or goal's owner) | ✓ | ✓ | ✓ |

The tools edit GOAL.md through the gateway's parser, so the file stays well
formed; the free text is edited with the agent's own file tools. Anything
outward (messages to people, spending, publishing) stays behind the
agent's own permission asks, shown in the desk; `ask: yes` makes it
explicit per task.

## The desk

An **Organizer** window: goals (state, next check, running workers, "waiting
on you" count), and per goal its DAG drawn from `after:` (the task list on a
phone), each task linking to its runs' sessions and reports. "Waiting on
you" is also a badge in the top bar. Every session is a normal window.

## Open questions for Carl

1. **Storage: a folder of markdown (above), or the gateway's own store?**
   Recommendation: the folder — readable, git-able, editable by hand and by
   any agent, and moving hosts is moving it.
2. **One org per person, or several (work / life)?** Recommendation: one
   folder per org, the gateway may hold several (`org.json` lists them);
   start with one.
3. **How do nudges reach a person?** The desk badge always. Off-desk:
   ntfy (hz already alerts through it), email, or nothing at first.
4. **Default agent for workers:** dun on local corrallm (no spend), with a
   per-goal override for a stronger model?
5. **Budget:** limits on worker runs per day per goal, beyond the running
   limits above?

## Build order (once agreed)

1. The folder format: parser and writer for GOAL.md, with tests.
2. The org MCP server and role-bound sessions (organizer, helper, worker)
   started by the gateway; the three default prompts.
3. The scheduler: checks, `every:`, change-triggered checks; persisted next
   times so a restart neither skips nor doubles a check.
4. The desk's Organizer window and the "waiting on you" badge.
5. Nudges off-desk (question 3).
