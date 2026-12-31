# dun: product design

What dun is for, and how we build toward it. Every flow, screen, issue and
brief is checked against this page; a change of direction changes this page
before any code. docs/design.md and the topic docs describe the machinery;
where they disagree with this page, this page wins.

## Goal

dun lets one person run many complex efforts at once, across many repos,
and drive each to completion with clarity.

The person says what they want from a context directory: something to
happen, or an asset (a plan, a report, a mockup, an answer). A main agent
turns it into a DAG of tasks and oversees it to the end, handing the work to
sub-agents and other people, and sending several agents to research before
it commits to a plan. The person is brought in only for judgment, with the
context and a recommendation. Their attention goes to a ranked list of what
needs them, fires first. They see proof of traction throughout the day, get
a brief when something runs long or goes wrong, and review the artifacts and
plans the work produces.

Success is how little attention a finished effort costs, and how sure the
person is, at any moment, of what is moving and what needs them.

## Tenets

1. **Oversee, don't do.** The main agent plans, assigns, reviews and
   reports. Tasks are worked by their owners, and so is research: reading
   code, logs and data, running tools, gathering what a plan needs. The
   main agent's context holds the person's concerns and the state of the
   effort, not the work's detail, so it never loses the thread.
2. **Judgment only, sized to its weight.** Nothing is a multiple-choice
   prompt. A question assumes the person is overloaded: it states enough
   context to understand it cold, recommends with pros, cons, risks and
   confidence, and links back to the conversation that asked it. Large
   decisions get a review; details get a form; small calls are grouped;
   obvious calls are decided and recorded where the person can review and
   reverse them (What waits on the person).
3. **Focus on what needs you.** One ranked list across every effort; fires
   jump the line. A reply that asks nothing of the person leaves nothing
   in it: only a large ask, or a question whose answer is significant or
   took research, is tracked for the person to accept; a greeting, a small
   statement or a refinement is not (Carl 2026-12-28; docs/asks.md "Only
   what needs tracking is an item").
4. **Proof, not status.** Traction is shown as evidence: commits, passing
   tests, artifacts, findings.
5. **Brief on trouble.** A run that goes long or wrong produces a brief,
   unasked: what happened, why, what to do.
6. **Driven to done.** An effort stays open until its done-when holds, not
   until an agent stops.
7. **Every conversation in its place.** Each sub-agent has its own chat; the
   main chat stays about the effort as a whole.
8. **One feel for chatting and reviewing.** Reviewing an artifact, a plan
   or a decision looks and works like chatting: the same messages, the
   same composer, the same way to reply and ask for a change.
9. **Instant.** Opening a chat, making an ask or adding a context shows
   its screen at once. A session still starting shows that in place, and
   the composer takes a message meanwhile; nothing waits on the session
   before opening, and the person never wonders what is happening.
10. **Activity is visible and findable.** What is working shows that it
    is, live, wherever it appears. The person can always find what is
    working now, what worked recently and ended done, and what is
    blocked, with what it is blocked on.
11. **Less is more on screen.** High signal for the thing in focus, low
   visual complexity, the history reachable but folded. Primary action on
   the right. Plain words.
12. **The desk is the base; asks enhance it** (Carl 2026-12-25). The
   desk is an overview of what is happening: its sessions, tabs, panel
   and tools. The ask system adds organization to it, not a UI of its
   own: what a session was asked, its plan and nodes, what needs the
   person, done and spend, on the desk's own surfaces (a session that is
   an ask carries them; its resources are its tabs). Asked for as
   organization on the desk, it was built as the Asks view beside it, and
   that was unusable in use: organization must keep the overview usable, so it
   groups and labels what the desk already shows rather than adding
   surfaces to it.
   - **Two layers** (Carl 2026-12-25: "a bullet proof desk that can't
     fuck up, and the ask system that enhances organization and
     complexity management"). The base desk works whole on its own:
     sessions, chats, tabs, tools, what is running. The ask layer only
     adds to it, and its failure (missing, late or wrong ask data, an
     error in its code) leaves the base desk as it is, never blank or
     stuck. Tests prove the base desk with the ask layer absent and
     failing.
   - **Pinned, active, recent** (Carl 2026-12-26: "The ideas is you
     have pinned, active, and recent"). Every row is in one of three
     (Carl 2026-12-26: "all pinned, 10 active (configurable) + all that
     need you, and then the rest is recent"): Pinned, all of them, in the
     person's order; Active, every row that needs the person plus the
     latest others not yet cleared, 10 by default (a setting); Recent,
     the rest: cleared (done, answered, closed) or past Active's count.
     Active is drawn as Working and Waiting on others (below).
     Nothing disappears (Carl 2026-12-25: "having something I want to
     click on gone forever is bad"): a row leaves Active for Recent,
     never off the bar; only the person's remove or delete takes it off.
     - Active has two sorts, the person's pick (Carl 2026-12-26): last
       seen (when the person last looked at the row) and last activity
       (when the session last did something).
     - Recent is per section, not one pane (Carl 2026-12-27: "recent
       isn't global, and searching for it is redundant with ctrl+k --
       What I wanted was something like under each folding section, the
       recent list, and it's not a list, but a "Recent (count)" and you
       could click on it which would open a tab window with the recent in
       a searchable manner under that section"). Needs you, Working and
       Waiting on others each end with one line, "Recent (N)": N is that
       section's whole Recent, no cap; at 0 there is no line (nothing to
       open; Carl's coordinator, 2026-12-28). Pinned has none. The bar has no Recent pane and no
       search of its own; Ctrl+K is the search.
     - A click on the line opens a tab window, "Needs you · Recent", with
       a search at the right of its title line: that section's Recent,
       newest first by last update or interaction, whole. The search
       filters that window's rows by title, line or folder. A row there
       opens, is pinned, or is pulled back (Pull back, at the right): to
       Active as the latest, where it shows in its state's section,
       Working or Waiting on others (Needs you holds only what waits on
       the person); the oldest of Active's count goes to Recent.
     - A row's Recent is the section it left: an answered ask cleared
       from Needs you → Needs you's; a session done, closed or pushed
       past Active's count from Working → Working's; a waiting row that
       ended done → Waiting on others'. A pinned row counts in the
       section of its state (needs you, waits on another, else Working),
       so unpinned and cleared it goes to that one's Recent. Where the
       desk has not seen the row leave a section (a reload, a row first
       seen cleared), its state then decides: waiting on another →
       Waiting on others', else Working's. Every row in Recent is in
       exactly one section's Recent.
     - A row moves between the three only by being cleared, by needing
       the person, by Active's count, or by the person's act (pin, unpin,
       pull out). Within one, a state change changes its mark, not its
       place, except where the sort is that change (last activity); a
       row never moves under the pointer.
   - **Grouped by responsibility, the folder as context** (Carl
     2026-12-26: "We want to group by responsibility then by context,
     right? So I don't have super headers per context folder."). The
     side bar has one layout, no setting: **Needs you** (what waits on
     the person: a session waiting on them, what the ask layer says
     needs them, and a tracked step that waits on them with no ask;
     never capped), **Pinned**, **Working** (dun's move: it
     runs, or is idle and waits on nothing), **Waiting on others** (it
     waits on another session, ask or step: "waiting on fix-login"),
     each of Needs you, Working and Waiting on others ending with its
     "Recent (N)" line, none at 0. Working and Waiting on others are Active, split by
     whose move it is, and share Active's one count. A row is in one
     section only; a pinned one that needs the person is in Pinned and
     in Needs you. A row changes section only when its state does (it
     comes to need the person, starts or stops waiting on another, is
     cleared), never on a turn's activity, and not under the pointer.
     - **The folder is on the row, not a header** above it. A row's
       second line is its state first ("running 4m · step 2 of 5",
       "asks you to approve", "waiting on fix-login", "done 2h"), its
       folder last, at the right and muted, the folder cut first with
       an end ellipsis (about 12 characters on a phone, whole where the
       desktop has room): `running 4m · step 2 of 5   homelab-hor…`.
       The whole folder is in the chat's details and a desktop's hover
       title, and the search finds a row by it ("horizon"). Two hosts
       with a folder of the same name read `dun · hz`, the host cut
       first. No abbreviations, no middle ellipsis, no aliases.
     - **Sections are containers, not indents** (Carl 2026-12-26: "I
       don't want it to be too indent based, too much wasted space, but
       I don't mind background/container based"): each section is a
       quiet tinted surface from the theme's own colours, its rows flush
       with its own padding, its name small text inside it, with no
       borders, dividers, chips or pills.
     - With the ask layer absent or failing, Needs you is the sessions
       waiting on the person, and Waiting on others is what dund's own
       plans say waits on another; the rest is as above.
     - **An answered item leaves Needs you at once** (Carl 2026-12-27):
       no dimmed tail there. Its row, if it has one, goes back to its
       section.
     - **A session's tree folds its finished items** (Carl 2026-12-28:
       "I'd prefer if we had a sub fold for recent plan items (x) -- and
       we always showed the blocked on you and the working ones"). Under
       a row, its tree shows the items that need the person and the
       working ones, in the tree's order; every other item (done,
       dropped, not started, waiting on another, an idle chat) is in one
       line at the tree's end, "N more" ("2 more"), shut until the person
       opens it. Opened, its items show in the tree, in place, last
       update first. An item with a working or needing item under it
       shows. Each level of the tree has its own line. This line is a
       fold, not the section's "Recent (N)", which opens a window: its own
       words, so the two never read alike.
   - **A row's name and line say what it is** (Carl 2026-12-26: "Yes").
     A row is named by its title, else what it was asked (the three most
     telling words of the person's first message, filler dropped: "What
     are the three oldest notes?" is "three oldest notes"; or the ask
     layer's title for it), else its folder; its line says its state,
     then in plain words what it last did ("Edited tools.go", "Ran go
     test"), never a tool's id, and leaves that out when it would only
     repeat what was asked; its folder ends the line.
   - **One surface for each thing** (Carl 2026-12-26, "Yes", to phase h
     of docs/notes/desk-asks.md). What the grouped rows show is not shown
     again beside them: the side bar has no Your asks or Tasks section,
     and the Plans window no list of what waits on the person. What only
     those did has a home of its own: a queue item no session row holds
     is a row in Needs you, with its pin; what the person asked, and the
     journal, are the Your asks window, opened from the side bar's foot
     line, a chat's title bar and the switcher; an ask is its card in the
     chat that asked, opened from a row's act and the title bar
     (Conversations, "An ask is a card in the chat that asked"); the
     queue, one at a time, from the switcher; a plan is opened from its
     session's tree, the chat's details and the switcher. Overview stays
     until a node's waits (its watches, its needs on other plans) show
     on its tree. A change the person made that its host has not
     confirmed is on its row ("Approve · sending…"; refused, "Not done:
     approve · why" with Retry).
     The foot line is one line, no rows (Carl 2026-12-28: "I see the
     'Needs You', but where is the 'My Asks' list?"; "it's not clear that
     I don't have any open asks"): always shown, "Your asks N", at 0
     "Your asks: none open". Going through the list keeps it (Carl
     2026-12-28: "I constantly go through my asks, they disappear, and I
     can't get back to the list again"): an item has Back to its list;
     Accept, Drop and Reopen return to the list, not the next item (the
     person picks the next); the row acted on stays in its place with its
     new state until the person leaves the list or closes it. Nothing
     open, the list says "Nothing you asked is open." and offers "Done: N",
     the journal.

## Model

- **Everything is a chat.** System → Host → chats, in trees. A chat's
  root is a session, a coordinator; it may hold many asks
  (docs/notes/coordinators-and-asks.md). Every chat is the same thing; only its
  system prompt and its tool (MCP) permissions differ by role:
  - the **root chat** is the conductor: it plans, delegates and
    oversees (the main agent, below);
  - a **task's chat** (a sub-agent's) is in charge of resolving its
    task: it works it, sub-plans it if it needs to, and closes it when
    its done-when holds;
  - an **artifact's chat** is a task too: "resolve the person's concerns
    about this artifact". It is a sub-agent of the chat that produced the
    artifact, and it persists with the artifact: one chat per artifact,
    its history the artifact's history. It answers questions about it and makes the
    changes asked for, each change a new version; its tools are limited
    to that artifact. It sits in the plan under the task that produced
    the artifact, and is done when the person's concerns are resolved
    (the person closes it, or accepts the chat's proposal that it is
    done); a new concern opens it again.
  Spend, status, the title bar's up chain and "every conversation in
  its place" all follow the same tree.
- **One agent kind** (Carl 2026-12-28): every agent is a dund session.
  One an agent launches is owned by its launcher (dund's `SpawnedBy`).
  The owner grants its limits (dund's grant): its sandbox (no looser),
  its MCP servers (a subset of its own) and the right to spawn. A
  tool-name list is no limit: bash reaches dunctl, mcpx and the files.
  The child's asks and proposals go to its owner first, which
  answers, refuses, sends back or forwards; an irreversible act's
  approval is always forwarded to the person. The person can open and
  message any agent; its owner is told.
- **One dot** (Carl 2026-12-28: "you cannot modify your neighbors, but
  your parent can modify their children -- sibling modification goes
  through owner"; "But we CAN read, and we CAN block ourselves on
  things, and we can send messages anywhere in the tree"):
  - read: open, any ask, plan, node or thread;
  - block yourself: open, your node may wait on any node or ask;
  - message: open, any agent; a message is not a change;
  - change: your own nodes and your direct children's only;
  - anything else: a request to the common owner, who decides; across
    coordinators, the person. Waiters are told when a node they wait on
    changes or is cancelled.
- **A node is one thing** (Carl 2026-12-24): a composable set of
  features plus what it waits on, never a kind. Its features: an owner
  (one chat), a done-when with evidence, a body (an artifact, versioned),
  a chat of its own (a sub-agent of the owner), a priority, a time box.
  What it **waits on**, one or more of: another node (`needs`, across
  plans too), the person with a timeout, time (a cron, or a loop's
  interval), a process or event (a job's exit, CI, a deploy check).
  Several waits are all of them unless the node says any ("the build
  ends or 20 minutes pass"). Task, question, proposal, watch, schedule
  and loop are names for mixes: a question waits on the person; a
  proposal is a body waiting on the person's approval, carried out by
  its owner; a watch waits on a process with its box as the timeout; a
  loop waits on an interval and is one node with a run log, not a node
  per run. A wait on the person times out as the node says, set by the
  question's size: a quick call takes its recommendation (decided for
  the person, reversible), a direction never decides itself and only
  reminds; others remind, go to the parent, or stop and report. Waits on
  time are timers and waits on nodes and processes are events: nothing
  polls. The desk draws a node by its features, so a new mix needs no
  new screen.
- **Ownership** (Carl 2026-12-24): every node has exactly one owner, and
  only its owner acts on it. Others read it and send the owner a message
  to change it; awareness is reading, acting is ownership.
  - A stream an ask starts in a subproject or a worktree is a child of
    that ask, in another directory, not a peer session: one tree, so
    ownership, done and spend run up one chain.
  - **Ownership moves with the work** (Carl 2026-12-24). A node's maker
    owns it until a chat picks it up; from then the chat that picked it
    up owns it. A resource no chat has picked up is still its maker's
    (the main agent's, say); once its chat picks it up, that chat owns it.
    The owner changes its node, title and done-when included, at the
    person's word or its own; it tells its parent what changed. Its
    parent may change it too (one dot); the owner is told. Anyone else
    messages the owner, or asks the common owner.
  - A node sees its own branch whole and one line for each sibling (id,
    context, goal, the step under way, the files it touches, what it
    waits on), named by id and context, never a bare label; the whole
    tree only when it asks. dun tells both streams when two touch the
    same file, and links rather than repeats a find another stream
    already has.
  - An artifact's chat edits that one artifact for its maker, which
    stays its owner; each version is reported to it.
  - A proposal's chat reads the person's answer and records it; the
    proposal's owner carries it out.
  - Something one stream finds in another's area goes to that owner,
    which decides (now, low priority, not real); with no owner, to their
    common parent.
- **Done is an act** (Carl 2026-12-24): the person's, or the agent's
  proposal of it. Marking an ask done resolves each of its open
  normal-priority steps (done, dropped with why, or low priority), as one
  review the agent drafts; nothing is dropped silently. A parent is not
  done while any node under it, at any depth, has normal work open (Carl
  2026-12-25): a child's child's open step keeps the ask open, and the
  ask says which node it waits on. Low-priority steps outlive their
  session: they stay on the low-priority list under their project (not
  the worktree, which goes), their links to the archived session open it
  read-only, and their file references are to the branch and commit.
- **A child's turn ends with a report** (Carl's beta 2026-12-30: 28
  children left waiting on their parent). A step's child whose turn ends
  with no report (it failed, its reply was empty, or its reply has no
  closing block) is asked once to report or say what blocks it. A second
  such turn goes to the parent as a notice that wakes it: "<child> ended
  its turn without a report", the step's outcome line too; the parent
  checks the step and closes it, sends it back, or asks the child again.
  A brief's child whose turn fails tells its spawner the same. Nothing
  waits on a parent that was never told.
- **Folder**: where an agent runs, its cwd; that folder's rules files
  apply to it. Not a plan's key ("I start EVERY session in ~/work").
- **Ask**: what the person wants: something to happen, or an asset. Asks
  are not sorted into kinds. The root of all plans is the flat list of
  asks, every coordinator's (Your asks); each ask is tied to its root
  session, and its steps are its edges into the plan. Every coordinator
  reads every ask and changes only its own.
- **Main agent** (the coordinator): a root session. Several may run. For
  each of its asks it builds the DAG, assigns owners, reviews what
  comes back, re-plans, reports. Does not work tasks or do research; it
  delegates both and reads the results. Its own tool calls are the plan's
  and the hand-offs'.
- **Task**: a DAG node with an owner and a done-when. Owners are the
  person, another person, or a sub-agent.
- **Sub-plans**: a sub-agent may break its own task into a DAG of its own,
  and update it as it learns, to keep each piece small and to delegate
  further. It oversees that sub-plan as a main agent does, and the parent
  sees the sub-plan as part of the whole. Its task, title and done-when
  included, is its own to change once it has picked it up (Ownership).
- **The person's tasks**: decisions, approvals, reviews, input only they
  have. The only things that wait on them.
- **Artifact**: a file, document, plan, form or link a chat produces (the
  chat is its parent). Interacting with it opens the artifact's own chat,
  a child: an isolated sub-agent whose subject is that artifact. Its
  refinements happen there, never in the parent chat, so the parent's
  thread stays clear and the refinements' cost is that child's own; each
  change is a new version the parent sees. The chain nests to any depth:
  chat(1) → artifact(1) → chat(2) → artifact(2) → chat(3). A form is an artifact whose fields the person fills; the
  agent names it for what it holds.
- **Question**: every question and every decision is an artifact of one
  kind, named by the agent that asks it and owned by it. It carries its
  size (below), its state (open, answered, decided for the person,
  provisional), the message that asked it, its analysis, and its answer
  with its history. Its body is what it needs: options with pros, cons,
  risks, confidence and downstream impact; or fields to fill; or a group
  of small calls. Like any artifact it is chatted with through its owner
  and versioned.
- **Everything about questions is a filter over them**: Needs you is the
  open ones that wait on the person, ranked; a chat's open questions and
  decisions are the ones it asked; the decision log is the decided and
  answered ones; a form is one question with fields.

## Primitives

Everything on screen is a composition of five parts. A feature that needs
a sixth is questioned first.

| primitive | what it is | made of |
|---|---|---|
| **Chat** | a conversation with one agent: messages and the composer | messages, bubbles (a message from another chat, linking to it), the composer |
| **Artifact** | anything owned, versioned and chattable through its owner: a file, document, plan, brief, question | its body (drawn by kind), its versions and their differences, its owner's chat |
| **Task** | a DAG node: owner, done-when, state, evidence, sub-plan | the plan artifact draws tasks; a task opens its owner's chat |
| **Status light** | one agent's run and its sub-agents' at a glance | the ring, the centre dot, colour |
| **List** | a filtered, ranked set of artifacts, tasks or chats, one line each | a filter, an order, a row (status light, name, one line of evidence): a chat's row is named by its title, else what it was asked, else its folder, and its line says in plain words what it last did |

Compositions, for example:

- an ask = a Chat with the main agent + its plan Artifact;
- Needs you = a List of open questions that wait on the person, by size;
- a chat's panel = Lists of that chat's artifacts, open questions,
  decisions and linked items;
- a review = an Artifact beside its owner's Chat;
- the decision log = a List of decided and answered questions;
- the menu's Working / Blocked / Recent = a List of asks by state.

The server serves the same parts: each host's chats, artifacts and tasks,
from one read, pushed on change. The desk draws them; it derives nothing.

**Every task is time-boxed** (Carl 2026-12-24). Its owner estimates how
long it takes when it is planned; with no estimate it gets the default
box (30 min). The box is a check-in, not a kill: at it, the task tells
its parent what is done, what is left and how much longer it needs, and
the parent gives more time, narrows it or stops it; when the parent
cannot tell, that is a question to the person. A wait on a long process
(a build, a deploy, a reply) is a task and has a box too, so a hang is
seen, not waited on for good. A running task shows its time against its
box wherever it appears. The session's deadline stays the hard stop.

## Conversations

- **The main chat** is between the person and the main agent, about the
  effort: the ask, the plan, decisions, briefs.
- **A send is saved** (2026-12-30, the work-queue design). A message,
  an answer, a peer's message or a notice is kept for its session once
  the send returns, and its engine reads it when it can. A failed start
  does not fail the send: the item stays queued, and the person sees the
  start error in the session's log. Only a session that is gone (forgot
  or deleted) refuses it, and its sender is told.
- **The person works with plan nodes, asks, proposals and watches;
  sub-agents are how a node gets done, shown only folded under it** (Carl
  2026-12-30: "why do I need to interface with these subagents directly?
  shouldn't they be about open asks/proposals/watches/plan nodes?"). No
  sub-agent has a row, a card or a count of its own in a chat or the side
  bar. A sub-agent shows through its node's state and its asks' and
  proposals' cards. A done or dropped sub-agent leaves only its node's
  state. It supersedes the sub-agent card (docs/asks.md increment d) and
  the chat's sub-agent count line. docs/graphs/plan-card.yaml is the
  change.
- **The plan is one card in the chat** (Carl 2026-12-30: "the plan viewer
  on the composer sucks"), at the place the plan was made, drawn as an
  ask's card is, condensed and expanded. Each node: its title, its state
  word on the right (working, waiting on you, waiting on <session>,
  blocked, to do, done, dropped), and, when it waits on the person, its
  ask's card under it. Its worker is folded: "worked by <name> · show
  work" opens that sub-agent's chat. Done and dropped nodes fold into one
  quiet count line in the card. The composer's plan button goes to the
  card and expands it; it opens no popover.
- **Each sub-agent has its own chat.** The person can open it, from its
  node's "show work", and talk to that sub-agent about its work, its
  artifacts and its results, without filling the main chat.
- **A sub-agent's messages to the main agent** show in the main chat as
  bubbles from that sub-agent: short, with who sent them. A bubble opens the
  sub-agent's chat at that message.
- **An artifact goes with its owner's chat.** From an artifact, the person
  can review it or switch to the chat of the sub-agent in charge of it, and
  discuss or revise it there.
  - Wide screens: the artifact and its chat are a split pane, side by side.
  - Phone or a narrow pane: two sub-tabs, Artifact and Chat.
- **Every resource is a node with its own chat, opened as a tab** (Carl
  2026-12-24, the resource-tabs mockup). A resource is anything a chat
  makes, names or waits on: an artifact (file, document, plan, form,
  link), a proposal, a question, a background job or watch, a file the
  chat referenced. The chat lists its resources in one quiet "In this
  chat" row, and every reference to one, in a message, a bubble or that
  row, opens it as a tab: never inline, never by leaving the chat.
  - The tab is the resource above and its own chat below: a version line
    (what changed, by whom, when), then the child chat, its composer
    ready with "Ask about <name>…". What is typed there goes to that
    child, never to the main chat. A referenced file no chat has yet
    opens read-only, and the first message to it starts its chat.
  - **The file's own chat edits it** (Carl 2026-12-27: "the subagent
    doesn't think they can edit the file, super annoying"). Asked for a
    change there, the chat writes the file itself, as a new version,
    whether the main chat wrote it or only named it. The person's
    request in that chat is the approval for that file alone; the
    version line says the chat changed it, and the version history makes
    it undoable. The main chat is told of each new version. Another
    file, and any act that cannot be undone (publish, send, delete), is
    still proposed to the main chat, never done (principle: approvals
    are the person's). A write over a version the chat has not read (the
    main chat's edit landed meanwhile) is refused: the chat reads it
    again and makes its change on the new text.
  - **Its brief is out of the conversation** (Carl 2026-12-27). What dun
    tells the chat about the file and its rules is in its instructions,
    not a message: the chat shows it at its top as one folded line,
    "Brief · N lines", opened by a click.
  - The person juggles them by the tabs: one per resource chat in play,
    each with its status (working, waits on you, done) and "1 new" when
    its chat said something unread. Opening one already open focuses it;
    closing a tab closes nothing but the view.
  - Phone: one screen at a time, and no strip of tabs (Carl 2026-12-27,
    Q1): the panel's Resources, the menu's Windows and a swipe along the
    bar go between them. A file's screen has two views, Page and Chat,
    and the chat's composer under both (docs/dun-acp.md "The phone
    shell").
- **A proposal's answer is read by its own chat** (Carl 2026-12-24). What
  the person says about a pending proposal (go, a change, a new target,
  icebox it) is interpreted by the proposal's sub-agent, not by the main
  agent: said in the proposal's chat, it acts there; said in the main
  chat, the main agent hands the message to the proposal's chat and does
  not act on the proposal itself. The sub-agent records what it took the
  words to mean (approved, revised, retargeted, withdrawn), tied to the
  person's message, and reports it to the main chat as a bubble. When the
  words could mean more than one thing, it asks once, in its chat.
- **Low priority, for what comes up on the way** (Carl 2026-12-24): side
  ideas and fixes that come up while working on the main target are a
  common pattern, not an exception. The agent recognizes them as they
  come up (a bug noticed on the way, a "we should also…", a proposal set
  aside), keeps to the main target, and adds each to the plan of the
  session it came up in as a step of low priority, with its surrounding
  context (the message it came from, linked; the ask; the files or step
  involved), why it matters, and where it ranks. It says so in one line
  ("low priority: …"), and fixes it inline only when it is trivial and
  inside the current change. The person can add one too ("later: …",
  "icebox it"); icebox and later are low priority, not a state of their
  own. A low-priority step is counted apart from the plan's other open
  steps, does not keep an ask from being done, and is not started by dun
  on its own: it waits for the person, a need, or "work the low ones".
  **The low-priority list** is the global List of them across every
  context and session, ranked, in the menu; each row opens its context.
  **A plan that comes to need one raises it** (Carl 2026-12-24): a step
  that needs a low-priority step, in its own plan or another
  (`<session>#<step>`), raises it to normal priority, and the agent says it
  did ("raised from low: …"), so a deferred fix is never forgotten when
  it turns out to block.
- **A question to the person lives in the conversation that asked it**,
  with its full context and analysis. Needs you shows a short summary
  that links back there; it is answered where its context is (next
  section).
- **An ask is a card in the chat that asked** (Carl 2026-12-30: "an
  in-conversation card that shows the ask, and potentially its update
  history. And clicking on waiting on you, navigates to the card in the
  conversation so the user can understand the context that spawned it.
  And they are allowed to discuss it, which opens a window to the
  discussion of it."; "these asks/proposals are nestled within the chat
  that spawned them, instead of off in different UI's"; "the full ask
  view is the expanded one, with a header on scroll down… the 'Full Ask
  View' should basically be a lightly customized chat session view.").
  It supersedes the 2026-12-18 rule that asks render off the chat ("asks
  and proposals CLOUD the originating session"): the card in the chat is
  light, and a closed ask is one quiet line. docs/asks.md "Where an ask
  renders" is the rule, docs/graphs/ask-card.yaml the change.
  - The card has two variants. Condensed, in the chat, one line at the
    place the ask was made: what it wants, its state, the primary action
    on the right (Approve or Answer), Reject on the left. Closed, one
    quiet line, no action: how it ended and who answered, or that the
    turn ended. Expanded, the Full Ask View; opening it never makes a
    second tab of a chat already open.
  - The Full Ask View is the ask's conversation: a chat session view
    with a header that stays on scroll and the card as its first entry,
    collapsible; its resources, links and evidence tracked as any chat's.
    Discussing the ask is talking there; nothing is written into the
    asking chat. It shows the ask's revisions, each folded, and how it
    ended.
  - The title bar's "Waiting on you" scrolls the chat to its latest open
    card; each further click steps to the next. Its word and its target
    are one lookup: no ask behind it and the turn ended, "Your turn" and
    the composer; nothing waits, no word; never the queue.
  - A sub-agent's ask: its conversation is the sub-agent's chat, and
    that is its Full Ask View. In the parent's chat its card is under its
    node in the plan card; a sub-agent that works no node, at the place
    the parent first saw the ask. The sub-agent itself has no card and
    no count line (the rule above).
  - Waiting on you is the index across sessions (Carl: "an index page
    that is sorta slow and often out of date that spans all of the
    sessions"): fast, from the same live data as the cards, no full
    listing on open; each row opens the card in its chat.
- **Decisions made for the person** show in the chat as a quiet line
  ("decided: …"), open to the reasoning, and are listed per ask, so a
  day's decisions can be reviewed and any one reversed.
- **A chat keeps its open questions and decisions in reach.** A chat
  moves on past them, so each chat has a short list of its open questions
  and its decisions, kept at hand while the chat scrolls. Picking one
  jumps to it in place, with the conversation around it; answering or
  reversing it there works the same as when it was new. An answered
  question leaves the open list and stays findable with its answer.

## What waits on the person

Every question is a question artifact (Model). Its size says how much
attention it deserves and how it is drawn: a large decision is never a
one-tap agree, and a port number is never a briefing. The size is a
property, not a separate screen; the agent sets it and the person can
change it.

| size | what it is | how it is shown | how it is answered |
|---|---|---|---|
| **Direction** | a planning direction or a decision with large downstream impact: approach, scope, architecture, what the plan commits to | its own review, from the conversation that asked: the situation, the options, each with pros, cons, risks and confidence, and what follows from each (the tasks it adds, changes or drops) | in conversation, after reading it; no answer from the summary |
| **Review** | an artifact or an action to approve: a plan version, a fix, something that goes out | the artifact with its owner's chat, what changed since last time | approve, or ask for a change, on the artifact |
| **Input** | something only the person has or can do: access, a fact, a file, a contact | one line: what is needed and why, and what it unblocks | supply it, or say who can |
| **Details** | configuration and specifics: names, ports, paths, versions, limits | a question whose body is fields, named for what it holds ("Staging login config"): each field with the proposed value, why, and an answered mark | edit it at leisure, field by field; discuss it, or one field, in its owner's chat |
| **Quick calls** | minor choices, taste, small trade-offs | a question whose body is a group of small calls, one line each with the recommendation | answer the group at once, or discuss any one in its owner's chat |
| **Decided** | obvious calls | a question already in the state "decided for the person": a quiet "decided: …" line in its chat | nothing; review or reverse any time |

- **The agent sizes each question** when it asks; the person can move a
  question up or down a size, and the agent learns from it.
- **A Direction or a Review blocks** the tasks that depend on it. Details
  and Quick calls do not block unless a task needs that very answer:
  work goes on with the proposed values, recorded as provisional, and a
  changed answer reaches the tasks that used it.
- **Needs you is ranked by size**: fires, then Directions, Reviews and
  Inputs; Details and Quick calls are one line per ask ("4 details · 3
  quick calls for the login fix").
- **Every summary links back** to the conversation that asked it, at the
  message, with its analysis; nothing is answered without a way to its
  context.

## What the person sees

**Mobile first.** Every screen is designed for a phone and then adapted to
desktop; nothing is desktop-only.

**A chat screen** is three parts: a compact title bar, the conversation,
and the composer.

- **Title bar, left**: the menu (hamburger), and Back when there is
  somewhere to go back to. Back is history: where the person came from.
- **Title bar, middle**: the chat's status light and name. On a chat with
  a parent, the parent's light and name come first and are a link up one
  level, whatever the person came from: context, then the ask's main
  chat, then each level below it, a sub-agent's chat or an artifact and
  its chat, to any depth. A phone shows the
  parent only, and it truncates first; up is one tap. After the chain,
  a quiet count of the chat's children ("2 children"), a chat with none
  above it too; they are its rows in the side bar's tree.
- **Title bar, right**: one button that opens the chat's panel, a quiet
  count of what it holds and the wait colour's dot when something in it
  needs the person. On a phone it is the far right, and the panel is a
  drawer from the right, as the menu is from the left (Carl 2026-12-26:
  "a left drawer for nav, and a right drawer for chat details that open
  other windows for those resources").
- **On a phone the title bar is one 44px row**, on a screen not yet in
  the shell (below) (Carl 2026-12-27: "The
  mobile header is dumb, why not use an icon next to the right sidebar
  icon instead of using two lines of crazy high padding items?"): the
  menu, the name on one line cut with an end ellipsis, search, +, the
  chat's own icon, then the panel's button. The chat's icon opens a menu
  of what was a second line and two rows under the bar: the agent and
  its state, the folder, what waits on you (Review or Answer), Your asks.
  The icon carries the state's dot only when the state needs the person
  (waiting on you, reconnecting, ended) and the count of your open asks.
- **Every phone screen is one layout, the shell** (Carl 2026-12-27, the
  phone shell; docs/dun-acp.md "The phone shell"). Four regions, top to
  bottom: the bar (44px), the views' tabs when the thing on screen has
  two or three views (40px), the content (the rest of the height, one
  thing that scrolls), the foot (the composer, or the verdict's buttons).
  At most 84px sit above the content. A screen adds no row of its own:
  each kind of extra has one place (the version line is the content's
  first line; who, where and reload are Info; what waits is the panel).
  The bar: the menu, the parent's light and, where there is room, its
  name (a tap goes up), the title, search, Info, the panel. + is the menu's (Q2). The keyboard up
  hides the tabs; a phone on its side shows the bar and the foot only.
  Built for a file's screen first; the other screens move to it one at
  a time, the old bar beside it until then.
- **The chat's panel** holds what the chat has produced and how to work
  with it, top to bottom, each group with its count, folded below its
  first few, with a search once it is long:
  - what needs the person in this chat: its open questions and decisions
    (Conversations, above), the same items as Needs you, each with its act;
  - the plan (the DAG), its row opening it;
  - the items the person opened from this chat, newest first, each
    opening as its own tab, each removable from the list. A resource is
    in the panel once the person opened it from the chat; nothing is
    added for them, from the chat's words or its tools' writes (Carl
    2026-12-26: "resources shouldn't be auto added, if we click them,
    they get added");
  - its sub-agents and jobs, each opening its window;
  - the chat's options: rename, favorite to its parent or globally.
  Kept per person, on every device of theirs. It replaced a row of the
  chat's resources above the conversation, which grew with the chat
  (docs/decisions.md "The chat's details drawer").
- **The status light** (one component everywhere a chat or task is
  shown: title bars, the menu, the plan, bubbles):
  - the **outer ring** is the chat's own run: it spins while this agent
    works;
  - the **centre dot** is its sub-agents: it spins (pulses) while any of
    them works;
  - **colour** on either says how it stands: done, failed, or blocked
    (on the person, or on someone else), so a still ring with a blue
    centre reads "idle here, a sub-agent waits on you".
  - Today's legend: docs/mockups/sidebar.html and `StatusIcon`
    (desk/src/nav/SessRows.tsx).
- **The composer** is on everything the person can chat with: the main
  chat, a sub-agent's chat, an artifact's owner, a review, a brief, a
  decision. It is one component, the same everywhere:
  - **The field**, one line that grows, with what it talks to when that
    is not the main agent ("to: find the cause", on a sub-agent's or an
    artifact's chat) and what it answers when it answers something
    ("re: cookie scope", set by replying to a question, a decision or a
    bubble; cleared with one tap).
  - **The row under it**, left to right: attach (files, images, a link);
    the computer (files, terminal, browser); running jobs, one quiet line
    or a count; done-when; the model's weight; context and cost; then
    **Send** on the right, **Stop** in its place while a turn runs and
    nothing is typed. An icon with nothing behind it is not drawn; what
    does not fit goes in a ⋯ menu before Send. (The row today:
    docs/dun-acp.md "The composer's bar"; the plan's icon moves to the
    chat's panel.)
  - **Messages typed while the agent works or starts** queue, shown above
    the field as queued, each one editable or removable until it is
    sent.
- **The menu** holds **Needs you** at the top: the person's tasks across
  every ask, ranked, fires first, one line each with its recommendation.
  Below it, the **asks**, one line each with the latest proof of traction
  (for example "3 of 5 tasks done · tests pass on api") and a live mark
  while it works, grouped by context, with New ask, Add a folder, and
  global favorites. The asks can be shown by activity: **Working** now,
  **Blocked** (each with what it waits on), and **Recent** (worked
  recently and ended done).
- **The menu holds nothing machine-shaped.** Each machine part lives
  where its work is: a running job in the composer row of the chat that
  started it; a scheduled run as a task in the plan of the ask that
  scheduled it; a host as a place in the context list (its contexts
  under it, marked stale when out of reach); spend on each ask's line
  and its chat's cost. Today's docked side-bar sections (Scheduled,
  Background jobs, Windows, Hosts) and the overview's Checking and Agent
  work go when phase 1 does, not kept folded until later.
- **Spend is partitioned by chat.** Every chat (the main chat, a
  sub-agent's, an artifact's, a review's) is its own session, so what it
  spent is its own: the model rounds recorded under it. That is why an
  artifact's chat is an isolated sub-agent: the cost of its refinements
  is visible, apart from the work that made it. Anything with a chat
  shows its spend in its composer: its own, and with its sub-chats rolled
  up; a tap breaks it down by chat, each line opening that chat. Every
  figure is for a window the person picks (today, 7 days, 30 days, all
  time, a range), today by default, one choice for every figure, and each
  figure names its window. Spend across everything is a report the
  person keeps in favorites: the window's total, partitioned by context,
  then ask, then chat.
- **An ask opens to its main chat.** Each task in the plan opens its
  owner's chat; each artifact opens with its owner's chat (Conversations,
  above).
- **A large plan** shows whole as a graph, with a version picker and the
  difference between two versions.
- **A brief** appears in Needs you and opens as its own screen.

**Desktop is the same screens, wider.**

- The menu becomes a side bar that can stay open.
- The chat's panel can stay open beside the chat.
- Screens open as tabs that split and resize, so two chats or artifacts
  sit side by side. Opening something already open focuses its tab. A
  phone has no tab strip: one screen at a time, the menu and the chat's
  panel (recently opened, favorites) stand in for tabs; the menu lists
  the open windows (Windows · N).
- The title bar shows the whole chain up to the context as a short path
  where it fits; each step is a link up.
- An artifact and its owner's chat are a split pane, where the phone has
  two sub-tabs.

## Core flows

Each flow starts from a fresh install (the `empty` fixture) and continues
the same conversation. A flow passes when a blind agent, given the flow's
text and the browser and no script, completes it twice, at a phone's
width and at a desktop's. Each flow is one aw4
issue; work that serves no flow waits.

| # | flow | passes when |
|---|---|---|
| F1 | First run | a context is added and an ask can be made in it |
| F2 | Make an ask | the main agent builds a DAG; tasks get owners; sub-agent tasks start without the person; the main agent's own tool calls are only planning and hand-offs |
| F3 | Come back | Needs you lists the person's tasks across asks, ranked, each with context and a recommendation |
| F4 | Do my task | a Direction opens to its review, linked to the asking conversation, and is answered there; a Details form is filled field by field; Quick calls are answered as a group with one discussed alone; the DAG moves on |
| F5 | Review a large plan | see it whole, see what changed since the last version, discuss it, have it revised, approve |
| F6 | Artifacts | open two side by side and resize; open one's chat with its owner and ask for a change |
| F7 | Follow a sub-agent | a bubble in the main chat opens that sub-agent's chat at its message; talking there leaves the main chat unchanged; its title bar leads up to the main chat in one step, whatever it was reached from; on desktop it opens as a tab beside the main chat |
| F8 | Trouble | a run that goes long or fails produces a brief, unasked, with cause and recommendation |
| F9 | Research, then plan | several agents research in parallel; their findings become a plan the person approves |
| F10 | Many at once | three asks in two contexts run in parallel; switching keeps each one's state |
| F11 | A fire | a new urgent ask goes to the top of Needs you and starts at once |
| F12 | Done | the ask closes when its done-when holds, with its proof and its history; checking it, the person can say it is not done until more work is (a plan step, watched when they say so): its discussion tells the parent in plain words, the parent moves it back to working, plans the step, and sets it done when the step is (Carl 2026-12-28, docs/asks.md "Not done until a step is") |
| F13 | Decisions made for me | the ask lists the calls agents made for the person; one opens to its reasoning and is reversed in one step, the person's words going to the agent that decided |
| F14 | Back to an earlier question | after the chat has moved on, the person finds a chat's open questions and decisions from its list, jumps to one in place, and answers or reverses it there |
| F15 | Keep what matters | from a chat's panel, the person favorites an item to the chat and another globally, renames the chat, and finds all three again from the menu and the panel |
| F16 | Instant | opening a chat, making an ask and adding a context each show their screen at once; a message typed before the session is ready is sent when it is |
| F17 | What is happening | from the menu the person finds what is working now, what is blocked and on what, and what finished recently, and opens any of them |
| F18 | Another device or host | the person adds a device or a host to a system, a system made a minute ago included (its first device is the one that grants; it adds a device only once a host is on, else Add a device says so and offers Add a host); either side shows the code: the device already in shows a link and QR the new one opens (forward), or the new one shows a QR the device already in scans with Scan its code in Add a device or Add a host (reverse: a desktop browser, or `dun-acp pair --relay URL` with no code in a host's terminal, when the phone is the device in); the new one shows a 2-digit number, the person types it on the device already in, then approves there with the passkey (or the authenticator's code); nothing is added before that approval; once a host shows connected, a call to it (a shared provider) works; a call under way survives a network change or a move to a relay; a host out of reach shows offline. Making a system is not this flow: it stays as it is. Tenet 2: the typed number and the approval are the only steps that need the person (Carl 2026-12-31; docs/relay.md "Either side shows the code") |
| F19 | Intake | the person gives notes from a meeting (typed, pasted or spoken); the coordinator answers with one list of the obligations, each with its kind (extension of an ask, a new ask, a refinement of an ask, an investigation), its target ask or context, a draft done-when and an owner; the person fixes the list in one pass and approves it; each starts, an extension or refinement through the owner of the ask it changes; Your asks groups them under the meeting (Carl 2026-12-29: "go to a meeting and throw 7 new obligations across existing and new projects") |
| F20 | Improve the process | an investigation returns findings, each with its evidence and a suggested fix; the person picks some; each picked fix becomes an ask; when they land, the measure runs again and the report says what moved; a lesson found twice becomes a proposed change to a rule or a prompt, which the person approves (Carl 2026-12-29: "recursive process improvement for report/analyze/suggest fixes") |
| F21 | A step gets a critic | a step marked for review is checked before it closes by a critic that gets the change and a checklist, never the author's conclusion; a finding reopens the step with the finding; the step's row shows the critic's verdict (Carl 2026-12-29: "some steps need critics/review to find misses/problems") |
| F22 | A complete ask | before work starts, the ask is rewritten for completeness (goal, flow, constraints, done-when, out of scope, what was ruled out); work starts at once on the rewrite, and the person sees one line saying so, with the rewrite beside their words, and changes it by replying; only an open question where a wrong guess wastes the work holds the ask, asked alone with a recommendation (the Goal: "The person is brought in only for judgment"); a brief from a parent to a child gets the same check before the child starts (Carl 2026-12-29: "prompt rewriting for completeness is important") |
| F23 | Watch and deadline | a watch checks a thing on a schedule (a CI run, a deploy, a reply, a metric) and posts its status where the person and the owner see it; the watch has a deadline and a plan for it, set when it is made: tell the owner, escalate to the person, or switch to the named alternative; at the deadline that plan runs unasked, and the person sees which (Carl 2026-12-29: "watches that check, status on things, and escalate or alternate on deadlines") |

## What exists, and the gaps (as of 2026-12-23)

| concept | today | gap |
|---|---|---|
| context | a project folder | none |
| ask | a top-level dund session, from its first message | none |
| main agent | the session's agent | researches and works tasks itself by default (a step's `agent` defaults to `main`); conductor mode, where it only oversees, is off by default and runs one sub-agent at a time |
| DAG | the session's plan: `needs`, cross-plan `<session>#<step>`, `delegate: spawn` | the desk shows it as a list, not a graph |
| sub-plans | a delegated step (`delegate: spawn`) becomes a plan of its own whose root is the step; a change of its title, done when or body reaches the owner as its contract | the desk does not show a sub-plan inside the whole; a parent edits a started node directly (the child is only told), and a sub-agent cannot change its own node even at the person's word: ownership does not move with the work |
| owners | `blocked by: you`, a person's name, `child N`, `delegate` | another person is text only |
| the person's tasks | ask steps (`ask`, `options`, `recommend`, `why`); proposals with versions, revise, withdraw | shown in three overlapping desk surfaces (the Plans window, Your asks, the Asks view); the Asks view is a second desk behind a switch, so features land in one or the other (resource tabs in the desk, stream tabs in the Asks view) and trials run in both; in use, Carl samples the Asks view, finds it usually unusable and switches back to the desk (2026-12-25); the Asks view and its switch were removed on 2026-12-26, and the side bar's Your asks and Tasks and the Plans window's list the same day (phase h: one surface for each thing, principle 12) |
| sub-agent chats | each sub-agent is a session (`<parent>.<n>`) the desk can open | no bubbles in the main chat that lead to it |
| artifact and its chat | discussions on items; the `artifact` window kind in the tabs, as a chat's resource tab (desk/src/artifact/ResourceWin.tsx): the resource, its version line and its own chat; the chat's details (artifact/ChatDetails.tsx: what needs you, the plan, what the person opened from the chat, its sub-agents and jobs, its options), a drawer from the right on a phone, a panel beside the chat on a desktop; a file a message names opens as a tab; the tabs' status dot and "N new" | the Asks view still opens artifacts one at a time in a fixed pane; a job's tab is its tool window, with no chat of its own (`_dun/discuss` has no job item); watches are not in the details (the desk holds none per chat); a link to a web page is not listed (it opens outside the desk); an engine's in-session child (a Task call's sub-agent) is not in Sub-agents and jobs; a file's version line counts only the writes this desk saw |
| questions to the person | ask steps with `options` and `recommend`, answered from a choice bar (AskAnswerBar); proposals as reviews; a closed ask is kept with its answer and what happened after, listed in Your asks' Answered per root session and discussed by its node's own child (2026-12-29, docs/asks.md "Closed asks") (F2) | one shape for every size; no sizing, no Details form, no grouped Quick calls, no pros, cons, risks or confidence; a summary does not lead back to its context |
| decisions made for the person | one decision record kind in the ask store (who, what, why, evidence, when, source): a question its agent closed with no answer, work started on a completed brief (F22), a deadline's switch to the fallback (F23), and the agent's `dunctl decide`; Your asks lists them per root session as "Decided for you", apart from Answered; a row opens to its reasoning; Reverse is one step, the person's only: their words reach the deciding session as a work item naming the decision, and the record is marked reversed (2026-12-29, docs/asks.md "Decided for you") (F13) | an agent records its own call only when it runs `dunctl decide`: nothing finds an obvious call it made silently; a decision does not say what came of the reversal (the session's reply is in its chat) |
| a chat's open questions and decisions | questions scroll away with the chat; pending ones show in the ask's panel | no per-chat list that jumps to them in place |
| chat and review | the chat (SessionTile) and the review surfaces (ProposalDoc, Discussion, AskCard) are built apart | they look and work differently |
| traction | step states and accounts; commits | no evidence line per ask |
| time boxes | every running step has a box: its `time:` estimate (the root's prompt asks for one), else box.default (30m, /limits box, `DUN_BOX_DEFAULT`); at it the owner checks in with its parent once (a sub-agent by `dunctl ask`), and the parent gives more time (`dunctl plan box N 20m`), narrows or stops it, or asks the person; a `[!]` step with a watch and a background job have one too; the record carries the clock (`started`, `box_at`) and the desk's plan rows and an ask's row show "12m of 20m", "past its 20m". The session deadline (`--deadline`, /limits) stays the hard stop, with its warnings and refusals | the person's own tasks and waits on another person have no box; dund's own writes use the default 30m, not a session's /limits box; a job's time against its box shows in `dunctl bash ls`, not in the desk |
| brief | a root session's first ask is checked for completeness by one side call (the rephrase call's, kind `complete`): one that lacks a part (goal, flow, constraints, done when, out of scope, ruled out, open questions) starts work at once on the rewrite, a decision made for the person: they see "Working from a completed brief: <parts> filled in. Reply to change it." and the file with the rewrite beside their words, and their next message changes the brief; only a BLOCKING open question (a wrong guess wastes the work) holds the ask, asked alone with a recommendation on the ask card; `agent run --brief` is refused with the missing parts, to the parent, and the same brief again spawns (2026-12-29, docs/sessions.md "A complete ask") (F22) | the decision line is recorded as a decision (source brief, F13), in Your asks' Decided for you; a reply while the first turn runs reaches the agent mid-turn and is not written into the brief's file; an ask from F19 intake is checked before its child starts, and never holds; a step's brief gets no call (its validation requires a title and done when, and checks nothing else) |
| intake | a root session's message whose first word is `intake` is a meeting's notes: one side call (kind `intake`) lists the obligations, each `extend`/`refine` an open ask of the person's (any session's, `dunctl asks ls --all`) or `new`/`investigate` in a folder, with a draft done when and dun's owner (an ask's root session, else this coordinator); the list is one approve ask on a step, its doc the file `intake-<n>.md` and the step's raw artifact, edited in place in the desk and asked again; the approval (dund's control, the copy of the version shown, started only when dund's decision has its hash and its subject, the meeting, checked by dund at the ask; the meeting's steps frozen once decided; every input read from dund's record at the act, never from the session's files; refused from inside a session, a refusal shown on the item) spawns each new and investigate line with its brief completed by the F22 check (no hold), sends each extend and refine to its ask's owner (`dunctl msg`; this coordinator's own: a refinement), and a `meeting` record in Your asks has each item's address; an `investigation` is done only with `--report <file>`, shown on the item (2026-12-29, docs/notes/intake.md) (F19) | the card follows an edit only by dund's notice of it (lost: the approval asks again); spoken notes are the client's dictation; a list interrupted by a restart goes on at the session's next turn, and a line it was starting is marked for the person to check; the meeting's done is the person's accept |
| process improvement | an investigation's report has its findings in one format (`### f1: <claim>`, then evidence, fix, a measure command in backticks, an optional lesson key); dund reads them when `--report` is set (once, by the item's own session or its agent), refuses a report with none or more than 20 (the format named), and keeps them on the item with the folder; dund then tells the item's session, which lists them on one approve ask (intake's shape: `findings-<item>.md`, naming the item and folder, a ticked box per finding with its child's brief under it through the F22 check, untick to leave one out), its subject the item, folder and kind of acts, checked by dund at the ask and copied onto its decision; on the approval dund, never a session, makes the acts from the text shown (the item's steps and folder frozen once decided, and a decided item never merged; no spawn under a lock; a restart finds each child by its act's key): each ticked finding a request from the investigation, its done when `<fix>; \`<measure>\` passes`, so the existing done check is the measure (no agent changes it, only the person), a child in the folder with the brief as approved; the desk shows each finding's fix done or not done with the check's result; a finding's `lesson:` key found in another investigation of the person's (any session's, archived too) is a proposal of a rule change, once per key for the person (rejected: again only with another fix), its text the item, both findings, the rule file (the folder's AGENTS.md, else docs/nudges.md) and the rule; on approval dund makes it a fix ask, its brief the approved line, its done when `grep -qxF '<line>' <file>`, and the item has the outcome; an older dund makes no acts, and the person is told to update it (2026-12-30, docs/notes/improve-process.md) (F20) | no before/after number (needs dund to run the measure); a lesson's rule is checked by grep, not written by dun; a lesson is matched by its exact key; the rule's draft is fixed words, not a model's |
| review of a step | done-when's command at the join; `review: critic` on a step: at its child's report a critic (a spawned session, counted against agents.max) gets the step, its done when, the diff and a checklist, never the report, and answers pass or findings; findings send the child back with them, twice at most, then go to the parent; the step's row shows `critic: <verdict>` (2026-12-29, docs/plan-format.md "Review by a critic") (F21) | the diff is of the files the run named (a write elsewhere is not shown); a critic that never answers holds its slot; nothing marks a step for review on its own (the planner writes the field) |
| watches and deadlines | a step's `watch:` writes its status line at each run, no model turn, and Your asks shows it on the ask whose step it is, with the time left; `deadline:` (a time, or a duration from when dun saw it), `warn:`, `on deadline: tell, escalate, alternate` and `fallback:` on the step: at the deadline dun runs what was named, unasked: the owner woken, dund's ask for the person on the existing card (the status, the choices, a recommendation by rule), the fallback opened and the step dropped; a step closed first cancels it (2026-12-29, docs/notes/watch-and-deadline.md) (F23) | on a gateway, escalate and alternate wake the owner to do them; an ask with no step has no deadline; a watch runs on a schedule, not on another ask's event; the person's own tasks and waits on another person have no box |
| plan versions | proposal versions and their edits | no diff of a whole plan between versions |
| components | real components (`Composer`, `StatusIcon`, the chat's messages) are rendered only inside the whole desk, from fixtures (bin/ux-desk render, docs/graphs) | no component gallery: no page that shows each component in its states, so mockups are hand-drawn and drift from the real parts |
| layout | desktop first: the desk, with a separate phone layout (phone/Phone.tsx, AsksPhone) | not one mobile-first pattern; no chat panel with artifacts, links, favorites and options |
| opening | the desk waits for the session to be ready before it opens a chat or a new context | nothing shows meanwhile |
| activity | working shows in some places (Background, a session's row) | not shown everywhere a thing appears; no single place for working, blocked (and on what) and recently done |
| the desk's data | derived in the desk from five lists polled every 4 s | states flap and lag; the gateway should serve each host's asks and tasks from one read and push changes |

## Implementation plan

Phases in order; each ends when its flows pass blind, at a phone's width
and a desktop's. Before each phase: its flows' graphs and mockups are
reviewed, then each item is an aw4 issue. Phases 0 and 2 are backend and run
side by side; the rest follow 1.

| phase | what | flows it passes |
|---|---|---|
| 0. Data and speed | The gateway serves each host's asks and tasks, computed from one read, and pushes changes; the desk stops deriving state from polled lists. Opening a chat, an ask or a context shows its screen at once; the composer queues until the session is ready. | F1, F16 |
| 1. One shell, mobile first | First, the five primitives as components, in a gallery: each in its states (Chat with its composer and bubbles, Artifact with its owner's chat, the plan's Tasks, the status light, List rows), plus the title bar in its states (with and without Back, with a parent link, the chain on desktop), at phone and desktop widths, from fixtures; mockups for later phases are built from it. Then the menu (Needs you, asks with traction and a live mark, Working / Blocked / Recent, favorites), the compact title bar, the composer, the chat's panel (artifacts, open sections, linked items, options). Desktop: the side bar, the panel beside the chat, tabs that split and resize. The desk is the base and asks enhance it (principle 12): what the Asks view does that the desk lacks (contexts with what needs you, the asks by state, an ask's plan beside its focus item) moves into the desk's own surfaces, one at a time once its flows pass blind there. The switch and the separate phone layout are removed now, ahead of the rest (Carl 2026-12-26: "I don't want the mode. I want the benefits of the mode to be tastefully folded into the desk."; docs/notes/desk-asks.md phase g); what the Asks view did that the desk lacks still moves in on the desk alone. Then the side bar's Your asks and Tasks and the Plans window's list of asks were removed (phase h, 2026-12-26); the Your asks window and the queue stay, and Overview until a node's waits show on its tree. | F3, F10, F15, F17 |
| 2. Oversee, don't do | Conductor by default; research delegated; the main agent's own tools limited to the plan and hand-offs; sub-agents may sub-plan their task. Measured: the main agent's tool calls per ask. | F2, F9, F12 |
| 3. Conversations | A sub-agent's messages to the main agent as bubbles that open its chat at that message; an artifact with its owner's chat (split pane, or two sub-tabs); review screens built from the chat's parts. | F6, F7 |
| 4. Questions and decisions | One question artifact kind (size, state, the asking message, analysis, body: options, fields or a group of calls, answer history), replacing ask steps' choice bar; Needs you, each chat's open questions and decisions, and the decision log as filters over it. | F4, F13, F14 |
| 5. Plans whole | The plan as a graph, a sub-plan inside the whole; a version picker and the difference between two versions. Every open plan at once is one selection of the same graph, with cross-session needs (`<session>#<step>`) as its edges. A node is known by its address, never its label: a link names the plan's session id (proto.ParseAddress), and a name is refused; in a view where a label is not unique, a node from another session carries its context and ask ("fix login · billing-api"). That view is the person's: an agent reads its own branch whole, one line for each sibling, and the edges into and out of it, each other end as its plan's id, context, title and state (Model, Ownership). | F5 |
| 6. Traction and briefs | The evidence line per ask; a brief when a run goes long or fails; fires ranked first. | F8, F11 |

## Phase 0, step by step

1. **The schema.** The primitives as `proto` types, with a schema version:
   Chat, Artifact (kinds: file, document, plan, brief, question; open to
   more), Task, Question (size, state, asking message, body, answer
   history). Every record has a global id (host-qualified), an owner (a
   principal: a person or an agent), and `by` and `at` on every change. A
   kind the desk does not know draws as a plain artifact, never an error.
   The schema and its reasoning: docs/model.md.
2. **One model per host, in dund.** dund owns sessions and plans and
   outlives the gateway, so it keeps the host's model: built from its
   sessions, plans (plansvc) and asks, with the gateway's own tasks (agents
   that are not dun) registered into it as a second source. It is
   sequenced the way `proto.Log` is: a seq and an epoch, deltas after a
   seq, a snapshot on a gap or a new epoch (docs/sessions-and-dund.md
   "seq, snapshot, restart").
3. **One endpoint and one push.** The gateway serves the model (snapshot,
   or deltas since a seq) and pushes deltas over the connection the desk
   already holds, through the relay too. No poll: a desk that
   reconnects resumes from its seq.
4. **One store in the desk.** Records by id, per host, applied from
   snapshots and deltas. The desk draws from it and derives nothing; the
   Asks paths move to it first (desk/src/asks/data.ts, model.ts), the rest
   follow phase 1.
5. **Instant open.** A new chat or ask gets its id on the device, so its
   screen opens at once; the session starts behind it under that id. The
   composer's queue is kept on the device until the host acknowledges
   each message.
6. **Budgets as tests.** Open-to-screen, change-to-screen, and spurious
   state changes over the core flow are measured in the sandbox and
   failed above a budget (proposed: 100 ms, 500 ms, zero).
7. **Stability found on the way**: the updater must not remove a build a
   running dund uses, and a dund on an old build is restarted once idle.
8. **A mutation is in the model at once, pending until it holds.** A
   change dund makes or is asked for (a rename, a plan edit, an answer, a
   new chat, a step marked) updates its record in the model where it is
   made and is pushed then. Nothing polls: each change is an event that
   updates the records it names; a file changed on disk is a file-system
   event; the desk resumes from its seq on reconnect, with no timed read. Every record can be **pending** (asked for, not yet confirmed
   by its owner: drawn at once with a quiet mark, then the confirmed
   version, or failed in place with Retry) or **loading** (known to
   exist, its content not in yet: drawn in its shape, never as empty or
   done). The desk's own changes are pending in its store from the click
   until the host acknowledges them.
9. **A gateway needs dund.** A host is useful only with a dund beside its
   gateway; dund holds the model every screen reads. A gateway with no
   dund reachable runs in setup mode only: it says so, and offers to
   install and start dund. Its updates and a shell on the host stay
   served, so a host the person reached stays reachable. A host that runs only other
   agents (Claude Code, Codex) still runs dund for them.

Exit: F1 and F16 pass blind; the budgets hold; the Asks view runs on the
store with no polling of its own; nothing polls.

## Known future: design for it now

Not built now, but nothing in phase 0 or 1 may close these off.

| coming | what it needs from today's design |
|---|---|
| **Many hosts, one person** | global ids; per-host models merged by id only; a host that is out of reach marked stale, not emptied |
| **Other people** (tasks owned by others, sharing, rooms, @mentions) | owner and `by` are principals, not strings; a slot for who may see and change a record |
| **Agents that are not dun** (Claude Code, Codex over ACP) as owners | the model's sources are adapters; nothing assumes a dun engine |
| **aw4 as a source** | aw4's waiting decisions and requests become question artifacts in Needs you, sized and linked back, through a source adapter |
| **Scale** (hundreds of asks, thousands of artifacts) | a List's filter and order are data, the same on the server and the desk, so the server can answer them; paging; archive and retention |
| **Provenance** ("how it was made", reversible decisions) | versions are immutable; every change is an event with its actor; an answer keeps its history |
| **Efforts across asks, fires, budgets** | priority on asks and tasks; cross-plan needs (exists: `<session>#<step>`); spend and concurrency limits per ask (exists in part: `budget`) |
| **Briefs and notifications** | rules on the model (long-running, failed, blocked for long) that make a brief artifact and notify; the `trigger` package is the start |
| **Connectors and outward actions** (mail, GitHub, aw4) | an outward action is a Review question before it goes; the outbox rule stands |
| **Secrets in Details** | a field can be marked secret: never shown to a model, never logged, kept apart |
| **Phone on a poor network** | small deltas, resumable by seq; the composer queue survives going offline |
| **Search across everything** | the model is indexable (asks, artifacts, questions, decisions) |
| **Agent quality** | measured per flow: the main agent's own tool calls, how often the person re-sizes or reverses a call, briefs that were needed but missing |
| **Schema changes** | the schema version; new beside old; dund's re-exec adoption keeps engines working through it |

## How we build

1. **This page first.** A new requirement lands here before any code. A
   brief names the flow and the tenet it serves.
2. **aw4 is the plan.** Each flow and each gap is an issue in project dun.
   Status is read from aw4. An issue resolves with its commit and its trial
   evidence.
3. **Graph before change** for the desk: the flow's graph and the proposed
   diff (docs/graphs), then code.
4. **A pass is blind, from fresh.** Scripted trials are regression only.
5. **Decide the obvious and record it; ask the contested in
   conversation,** with context, a recommendation, pros, cons, risks and
   confidence (tenet 2).
6. **Slow is a defect.** Local checks sized to the change; CI runs the full
   suite; durations reported.
7. **New beside old.** An old surface goes once the new one passes its
   flows.

## Out of scope until the core flows pass

- The organizer's knowledge layer (docs/organizer.md).
- Rooms, @mentions and disputes.
- New TUI work.
- Desk surfaces not listed above.

## Open questions

**1. Layout.** The menu puts Needs you on top and the asks below, each
with a traction line; an ask opens to its main chat, with the plan first in
the chat's panel. Recommended. Pro: one pattern on every screen size, and
what needs the person is one tap away. Con: on a phone the plan is one tap
from the chat, not on it. Risk: a large plan needs more room than the panel;
it opens as its own screen from there. Confidence: high.

**2. The main agent only oversees, by default.** Conductor mode on, with 4
sub-agents at once. Recommended. Pro: it is tenet 1, and the main chat stays
clear. Con: more sessions and more model spend per ask. Risk: sub-agents in
one shared tree can collide; steps that touch the same files run one at a
time. Confidence: medium, until F2 and F10 pass with it.

**3. Tasks owned by another person.** Show them as waiting on that person,
without sending them anything, for now. Recommended. Pro: no outbound
messages to build or get wrong. Con: the person relays the task by hand.
Risk: low. Confidence: high.

**4. Out of scope.** The list above. Recommended. Pro: everything left
serves a core flow. Con: the organizer and rooms wait. Confidence: high.

**5. Where the host's model lives: dund.** Recommended. Pro: dund owns the
sessions and plans and outlives the gateway, so the model survives a desk
or gateway restart, and the TUI can read the same model later. Con: the
gateway's own tasks (agents that are not dun) must be registered into dund,
which is a new path. Risk: dund becomes busier; the model is derived from
what it already holds, so the cost is bookkeeping, not new state.
Confidence: medium-high. The alternative, the gateway, already merges both
sources (servePlans) but loses its view on every restart.

**6. Ids made on the device for new chats.** Recommended, for instant open.
Pro: the screen opens before the host answers. Con: dund must accept a
session id it did not make. Risk: two devices making the same id, avoided
by a random part. Confidence: high.
