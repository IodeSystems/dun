# The organizer: knowing the person, pushing their goals (design)

Status: plan for Carl, 2026-12-11. The 2026-12-10 draft (three roles, the
GOAL.md DAG, the loop) is kept below, under "Earlier draft", as the goal
engine this plan builds on.

**Its foundation is built: projects** (docs/dun-acp.md "Projects (as
built)"). The organizer is a project like any other: its folder (below) is
a project registered on its host, and each goal is a subproject of it, made
from a prompt by the person (New subproject) or by the organizer itself
(`dun_subproject`), with a session started there. How a goal starts and
how it finishes are the organizer folder's own AGENTS.md `## Subprojects`
section (Startup: e.g. write the goal's GOAL.md task DAG; Teardown: e.g.
summarize into notes/ and close the tasks, asking the person what is
unclear), and goal helpers report the outcome with `dun_project_status`.
So GOAL.md is the organizer's convention, written by its startup, not
something dun-acp requires; the side bar's Projects mode is the goals
view, and an Inbox mode is the slot left for the organizer's own view.
The rest of this plan is not built.

Carl (2026-12-11): "Storage is solved more generically, with hosts
holding - but the organizer... Let's analyze best in class stuff here.
… muse, grokbot, and Claude duet. There are also things like obsidian
and graph traversal and rag. … The goal is to know about the account
user, about their projects, and be able to push their goals along with
tools, connectors, and context. What's our plan?" And earlier (12-10):
"something LIKE [para] (not IT, because it is far too complex as it is)".

## What the best ones do (read 2026-12-11)

| system | what it is | what to take |
|---|---|---|
| Meta Muse (Sep 2026) | a personal agent: one main conversation with persistent memory, side chats per project, a Goals view; makes a plan from a goal and advances it on its own; asks before critical actions; runs in its own VM | the shape of the surface: one main thread, project threads, a goals view; approval before side effects |
| Claude Duet (preview Oct, GA Dec 2026) | proactive: watches connected services (mail, calendar, chat) and starts tasks, messages you first; thousands of connectors; never sees credentials; refuses money moves | proactivity from watchers on connectors; credentials stay with the connector; a short list of never-do actions |
| Grok Build memory (Sep 2026) | markdown notes per project and global, read back in later sessions; `/memory` to inspect, `/dream` to consolidate | memory as plain files the person can read; a periodic consolidation pass |
| Letta / Mem0 / Zep-Graphiti | memory as self-edited blocks / vector facts / a temporal knowledge graph (facts with validity windows, supersession) | facts change over time: record when a fact held and what replaced it, not just the latest; and Letta's own finding that plain files score as well as specialised stores on LoCoMo — files first |
| Obsidian | a folder of markdown with `[[links]]`, backlinks and a graph view | the person's knowledge is files with links; the graph comes from the links, so it is editable by hand and by any agent |
| GraphRAG and kin | an entity graph over a corpus for questions vector search answers badly ("what's going on across my projects") | traverse from the entities in play (this project, this goal, this person) before searching text |

dun already has the pieces under these: memory notes that surface by
retrieval with attest/void/confirm and staleness checks (`memory.md`,
`surfacing.md`), dund's code and docs indexes and raglit (`rag.md`),
session search, the scheduler (`scheduling.md`), nudges (`nudges.md`),
skills extraction, aw4 for work items, and now forms, MCP layers and
host-provided servers in dun-acp. The plan joins them; it adds little
new machinery.

## The plan

**1. The person's knowledge is a folder of linked markdown on one
host.** Per system (work and personal never mix), an Obsidian-compatible
folder on one host of the system: the organizer's session runs in it and
each goal helper's in its goal's directory, as the earlier draft has it
(Carl 2026-12-11: "Vault sync isn't necessary now, as it's acp, it's
basically a directory for the organizer with directories for the goal
agents on one of the hosts"). Other hosts reach it the way they reach
any host (sessions, files, the `org` server as a host-provided MCP
server); nothing is synced. Moving it is moving the folder.

```
me/            who the person is: profile.md (role, preferences, how they
               work, constraints), people/<name>.md
projects/      one note per project: what it is, where it lives (host,
               folder, repo), status, its goals, links
goals/         one folder per goal: GOAL.md (the DAG from the earlier draft)
notes/         anything else; daily/ for the consolidation pass's digest
```

Notes link with `[[…]]` and carry small typed frontmatter (`type:
project`, `host:`, `repo:`, `status:`, `owner:`). The person can open it
in Obsidian; any agent reads and edits it as files. This is the truth;
everything below is derived from it and can be rebuilt.

**2. Three derived indexes, rebuilt from the folder and the sessions.**

- **The link graph**: notes, their links and typed fields, plus entities
  found in them (people, repos, hosts). Answers "what's related to this
  project", "what does this goal depend on".
- **The fact timeline** (Graphiti's idea, kept simple): a fact is a line
  with a source (a session, a note, a connector event), when it was
  learned, and, when replaced, by what. "Carl's deploy target is the hz
  box" supersedes the older one rather than deleting it, so "what did we
  think in November" still answers. Stored as a log on the host, shown
  in the notes it touches.
- **Text retrieval**: dund's indexes and raglit over the folder, the
  projects' code and docs, and past sessions.

**3. Context comes to work, not the other way round.** When a session
starts in a project (any agent, through dun-acp), the gateway assembles
a small **context pack**: the profile's relevant lines, the project note,
its open goals and their next tasks, recent decisions, and links. It is
delivered through the system-prompt route already designed for rules (so
it survives compaction), within a token budget. During the session,
dun's surfacing rule (a miss is cheaper than noise) and an `org` MCP
server let the agent pull more: traverse the graph, search facts, read
and propose edits to notes.

**The harness brings its own** (Carl 2026-12-11: "with acp, we leverage
the harnesses features, which may include rag tooling, right?"). Yes: an
ACP agent arrives with its harness's features — dun with its surfacing,
memory notes, dund and raglit indexes, skills; Claude Code with its own
memory files and sub-agents; others with less. The organizer does not
duplicate them; it supplies only what no harness has, the person's
vault and goals, and fills gaps per agent:

- each agent's entry says what its harness already does (retrieval,
  memory, scheduling);
- for **dun**, the vault is registered as one more index (raglit, dund),
  so dun's own surfacing finds it, and the context pack is just the
  short orientation (profile lines, project, goals) — no second
  retrieval layer on top of dun's;
- for an agent **without retrieval**, the gateway's context pack and the
  `org` MCP server's search carry it;
- the `org` server is offered to every agent either way, since only it
  can traverse the vault's graph and propose edits.

**4. Knowledge is written back by consolidation, with the person in
charge of what's said about them.** After sessions end (and nightly, as
Grok's `/dream`), a pass on the local model (no spend) reads what
happened and proposes: new facts and what they supersede, decisions,
project status, task progress. Project and goal updates apply and are
logged; anything about the person (profile, people) is recorded and shown in
"What I know about you", where it can be discussed, corrected or removed. Every fact keeps its
source, so "why do you think that" always has an answer.

**5. Goals move by the engine from the earlier draft.** The organizer,
goal helpers and workers talk to each other (and to any other session)
by the cross-agent messaging in decisions.md (the MCP design entry,
"Sessions message each other"), whatever agent runs each. Organizer, goal
helper and task workers as sessions; GOAL.md task DAGs with owners,
checks and schedules (dund's scheduler); workers are ordinary sessions
on the host that has the project. Questions reach the person as forms
(built), with the chime and, off-desk, a push.

**6. Proactive, under an I/O policy the person sets.** (Carl 2026-12-11:
"The autonomy should be configurable but with a sensible default. At work
I have io policy, input scan schedule, and output mailbox of verifying
everything an agent makes public on behalf of me (if there's a linkable
draft, Gmail, pr, etc, then it does it and links to me, but if it is
immediately visible, I need to approve it and discuss-edit it).") The
policy is per system, editable in the desk, and this is its default:

- **Input: a scan schedule.** Per connector, what is read and how often
  (Gmail every 15 min, Calendar hourly and before each day starts,
  GitHub and aw4 notifications every 15 min; on demand any time).
  Reading is free: watchers note, triage, update goals and propose.
- **Output: everything made public goes through the outbox.** An action
  someone else can see is sorted by whether the service has a draft:
  - **A draft exists** (a Gmail draft, a draft PR, an unpublished
    calendar event, an aw4 issue the person has not filed): the agent
    makes the draft and puts a link to it in the outbox, with what it
    is for. Nothing is visible to anyone else until the person sends it
    from the service, or says "send" in the outbox.
  - **Immediately visible** (sending a mail, a comment, a review, a
    merge, a chat message, accepting an invite): the agent does not do
    it. It goes to the outbox as a proposal; the person approves it, or
    opens it to **discuss and edit** (a session with the agent on that
    item: "shorter", "don't mention the date") and approves the result.
    Only then does the agent act, and the outbox keeps the link to what
    was published.
  - **Never**, whatever the policy: moving money, deleting the person's
    data, accepting terms, changing account security.
- **Private writes** (the vault, the person's own goals and notes, a
  branch nobody else watches) need no outbox.
- **Configurable**: per connector and action, the person can loosen
  (e.g. "comments on my own repos' issues: send") or tighten (drafts
  too need a look first); each change is logged, and the organizer
  says what a change allows.

The outbox is a desk view (and a section of Today), with a chime and an
off-desk push for items that wait on the person.

**Connectors are MCP servers plus a little code** (Carl 2026-12-11:
"Connectors are just mCP servers, with some custom code. So, Claude duet
has one for … Gmail and others, we would be similar (but with self setup
client id secret for Gmail for instance)"). A connector is:

- **an MCP server** in the system's MCP layers (built: inline or mcpx,
  global/project/session, host-provided so its credentials stay on the
  host that runs it); an existing one where it exists (Gmail, Calendar,
  GitHub, Slack, …), ours where none does;
- **a watcher**: a little code that turns the service's changes into
  events for triage (Gmail's history since the last id, Calendar's sync
  token, GitHub's notifications, aw4's issues); polling first, push only
  where it needs no public endpoint;
- **a setup guide in the desk** for its credentials. Google is the model
  case: the person makes their own OAuth client in their Google Cloud
  project (we cannot ship one: a shared client for Gmail's restricted
  scopes needs Google's verification and a security assessment), pastes
  the client id and secret, and the secret is kept on the host. dun
  already does OAuth for MCP servers with a hand-registered Google client
  (`mcp-and-tools.md` "Remote servers and OAuth"); its one gap is that
  the redirect is loopback only, so the browser must be on the host.
  **The fix**: the redirect goes to the app (`app.dun…/oauth/callback`
  or the host's own desk), and the desk passes the code to the host
  through the system's tunnel; with PKCE the code is useless to anyone
  without the host's verifier. To check when building: whether a Google
  client in "Testing" status still expires refresh tokens after 7 days
  (which would push personal setups to "In production", unverified, for
  their own account).

**Bring-your-own tools: personal access tokens, no admin** (Carl
2026-12-11: "My connectors there are slack, jira, git, confluence,
Gmail. I don't have admin to those accounts, so I built tools on my host
with pats to script access."). At work, OAuth apps need an admin, so the
person's own scripts with their own tokens are the connectors. So a
connector can also be:

- **a script or CLI on the host** (with its PAT in the host's config),
  wrapped as an MCP server by a small manifest: each command a tool,
  its arguments a schema, and each tool marked **read**, **draft** or
  **visible** for the outbox. dun-acp runs the wrapper; nothing about the
  script changes;
- with a **watcher** that is the same script on the scan schedule
  (`jira search 'updated > -15m'`, `slack history …`), its output turned
  into events.

**No code per connector** (Carl asked whether this means custom code per
connector). The outbox needs only one fact per tool: read, draft or
visible. Where that comes from, in order:

1. **The tool's own MCP annotations**: MCP tools may carry
   `readOnlyHint` (and `destructiveHint`, `openWorldHint`); a read-only
   tool is read.
2. **Well-known manifests we ship** for common servers and APIs (GitHub's
   MCP server with a PAT; Atlassian's Jira and Confluence REST with an
   API token; Slack with a user token; Gmail): which of their tools are
   drafts and which are visible.
3. **The person's own manifest** for a script: a few lines per command
   (name, command line, arguments, read/draft/visible). Config, not code.
4. **Anything unmarked that writes is visible**: it goes to the outbox.
   A new tool can never publish unasked by being forgotten.

The sandbox (below) is one mechanism for every agent and connector, not
per connector either.

**Making the outbox hold, not just ask.** A tool marked visible is not
run when the agent calls it: the gateway puts the call in the outbox and
runs it after the person approves. That holds only if the agent cannot
reach the token another way. An agent with bash on the same host, as the
same user, can read the PAT files and call the API itself, and then the
outbox is a convention. To enforce it:

- connector tools reach the agent only through the gateway (mcpx, or an
  inline server proxied by the gateway), never as a server the agent
  starts itself;
- the agent's process runs without read access to the connectors'
  tokens: in a sandbox (bubblewrap or a rootless container, the host's
  folders mounted, the token directory not), or as a second user. The
  connectors and the gateway keep the tokens.

The work system should run this way; the personal one can choose.

**7. The surfaces** (Muse's shape). The organizer's and the goal
helpers' sessions are **ordinary sessions in the standard desk** (Carl
2026-12-11: "The goal sessions and organizer sessions should be loadable
in the standard UI as well"): in the sidenav and the session list,
opened as tiles, talked to, moved, reopened and rebuilt from the log like
any other, marked with their role (organizer, goal: …). The views below
are on top of them, not instead of them: a **Today** view in the desk (what
waits on you, proposals to accept, goals moving and stuck, what ran
overnight), the **main conversation** with the organizer, and **project
threads** that are the project's sessions. The vault is browsable in the
desk (files window, rendered markdown, Mermaid, the link graph).

**Who does the work** (Carl 2026-12-11: "The organizer uses configured
keys and models by the system, yeah? Or a configured acp session"). Each
role is set per system, in the system's config its hosts hold:

| role | runs as |
|---|---|
| organizer, goal helper, task worker | a configured ACP agent on a host of the system (dun, Claude Code, Codex, …), as ordinary sessions |
| consolidation, triage of connector events, context packs | either a configured ACP agent, or a direct model call with the system's own provider keys and model choice |

Provider keys live on the system's hosts with the rest of its config,
never on the relay or in the app; work and personal each have their own.
A goal can name a different agent or model than the default.

**8. Kept small.** No areas, sources, egress rules or vault domains
(para's weight). One container for work (a goal), one for knowledge (a
note), one for context (a project). Models: local for background passes,
a stronger one per goal when the person chooses.

## A new account, from empty

Carl 2026-12-11: "What exists for a new account? I would, for me, start
empty." What a person has, in order:

1. **The system** (app.dun, first visit): this device's key, TOTP, a
   name. No hosts yet; the app shows "Add a host" with the install line.
2. **A host**: its agents as found on it (dun, Claude Code, Codex, … —
   whatever the install finds or the person adds), the browser, its
   terminal and files. No MCP servers but the gateway's own (the browser),
   no rules. Everything from here works without the organizer: sessions,
   terminals, the browser.
3. **The organizer, on first open** ("Start your organizer", choosing
   the host and the agent): the folder is made with a skeleton and
   nothing in it about the person:
   `me/profile.md` (headings only), empty `projects/`, `goals/`,
   `notes/`, the three role prompts as defaults, and the organizer's
   session opened in it. Its first message offers, never assumes: tell it
   about yourself and what you're working on, or add a first goal, or
   just start working and let it learn from sessions.
   **It introduces itself and guides** (Carl 2026-12-11: "Organizer
   should introduce and guide with what can be done"): its first
   message says what it can do here, with what this system has (its
   hosts, agents, connectors), and offers next steps as choices (a form):
   add a goal, tell it about yourself, connect GitHub or Google (the
   setup guide), look at a project, or just work. It keeps a short
   "what you can do" it brings up when asked ("what can you do?"),
   when something new becomes possible (a connector added, a host
   joined), and when a goal stalls for want of something the person
   could enable. Never a tour that blocks; each step is skippable.
4. **Learning starts with use**: consolidation after sessions writes
   project notes for the folders the person works in, and facts about
   them, without asking first, but never out of sight (Carl
   2026-12-11: "no, but we should be able to see these things and
   discuss them"): **What I know about you** in the desk lists every
   fact with its source and when it was learned; any one can be
   opened to discuss it with the organizer, corrected or removed, and
   a removed fact is not learned again from the same source.

**Import is opt-in and per source**, offered in the organizer, never at
setup: find projects on a host (git repos, folders with past sessions)
as proposed project notes; read existing notes (an Obsidian vault,
CLAUDE.md and memory files, para's data, aw4); each lands as proposals
to accept. Carl's own start: empty.

## Build order

1. The vault format on its host; the indexer for
   the link graph and fact log; the `org` MCP server (read, traverse,
   search, propose).
2. Context packs into sessions (any agent), through the rules route.
3. Consolidation after sessions and nightly; the proposals inbox.
4. The goal engine (earlier draft): organizer, goal helpers, workers,
   checks.
5. Watchers on connectors and standing permissions.
6. The Today view and the vault in the desk.
7. Measure: recall on a private set of the person's own questions
   (LongMemEval-style), proposal acceptance rate, context pack size vs.
   use.

## Questions for Carl

0. **Enforcing the outbox at work**: run agents sandboxed from the
   connector tokens (recommended for the work system), or keep the
   outbox as a convention the agents follow?

1. ~~Connectors first~~: GitHub, aw4, Gmail and Calendar (the Google two
   with the person's own OAuth client), the first pass (Carl 2026-12-11).
2. ~~Autonomy~~: configurable per system; the default is the I/O policy
   (scan schedule in, outbox out: drafts made and linked, anything
   immediately visible approved or discussed and edited first).
3. ~~Profile facts~~: recorded without asking, always visible with
   their sources, discussable and removable (Carl).
4. ~~Vault sync~~: none; the folder lives on one host (Carl).
5. ~~Import~~: start empty; import is opt-in per source, later (Carl).

## Earlier draft (2026-12-10): the goal engine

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

## Open questions for Carl (2026-12-10; superseded by "Questions for Carl" above where they overlap)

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
