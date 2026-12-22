# docs/graphs: the desk as graphs (Carl 2026-12-22)

Carl, after the Asks view shipped unusable: "You cannot keep a whole
product/refactor in your head. The right way is to build a graph structure
that defines something as it is today, then propose a change to that
structure and break out what that means." The playbook's section 0
(~/local/src/iodesystems/guidelines/playbook.md) is the method. This
directory holds the data, the graphs of today, in the repo so that a change
is a diff. `bin/graph-view` draws them.

There are two kinds of graph, in one schema:

- **structure** (`desk-structure.yaml`): what the code is. Components,
  stores, routes, gateway endpoints and dund services, and what uses, calls
  or reads what.
- **flow** (`flow-<goal>-<view>.yaml`): one per user value flow and view.
  A flow is a feature's BDD specs composed, as aw4 keeps features
  (aw4 internal/feature, `Spec{id, text}`, bdd.go). Each spec is Given a
  screen state, When a person's action, Then a screen state. The specs'
  states are the nodes, and their actions are the edges. The four goals are
  ux/goals/ (new-ask, discuss-artifact, finished-ask, approve-proposal),
  each in the old view and the Asks view.

## Schema

```yaml
name: flow-new-ask-asks          # unique; the file's stem
kind: structure | flow
title: …
summary: …
# a flow's:
structure: desk-structure        # the structure graph its serves name
goal: ux/goals/new-ask.md        # the goal it walks; its "## Script: <view>" is the edges, step for step
view: old | asks
trial: /mnt/ssd/games/.cache/dun-ux/graphs/trials/new-ask-asks   # the trial run that walked it
feature: {ref: desk/new-ask, title: "Start an ask in a context and get a reply"}
specs:
  - id: new-ask.asks.2
    given: site                  # node ids
    then: fresh
    text: |                      # aw4's shape: a titled Scenario, Given, When, Then
      Scenario: Start a new ask
      Given site's asks
      When the person clicks "New ask"
      Then the new ask's chat

nodes:
  - id: …                        # unique in the graph
    kind: component | store | route | endpoint | service   # structure
          screen-state                                     # flow
    status: current | added | removed | changed
    title: …
    summary: …
    group: …                     # structure: the box it is drawn in
    source:                      # structure: where it is; required
      - {file: desk/src/App.tsx, symbol: App}       # a definition of the name (func, function, const, class, type…)
      - {file: internal/acpgw/server.go, text: 's.hostRoute("/a/"'}   # or a literal in the file
    serves: [AsksDesk, NewAsk]   # flow: the structure nodes that draw this state
    stuck: <why the person cannot go on from here>
    stuck_at: [{file: …, symbol: …}]                # where in the code; stuck and stuck_at go together
    states:                      # flow: what it is rendered from; at least one, a typical one among them
      - fixture: site            # ux/fixtures/<name>
        variant: typical         # typical | empty | long-names | many | pending | done; one state a variant
        select: {view: asks, context: site, ask: "Write a launch checklist", panel: how}
        viewports: [1440x900, 390x844]   # the default: the laptop and the phone
        replay: ["click Message", "type hi"]   # the fallback only: click | type | key | until <text>
        chain: new-ask-asks      # a replay that changes the data: its own machine (below)
    artifacts:                   # as many as apply, every node, each with how it bears and what it implies
      - type: decision           # render | mockup | doc | decision | ref | link | code | trial | issue
        target: docs/decisions.md#what-opens-the-signal-of-the-thing-in-focus-carl-2026-12-20
        title: "What opens: the signal of the thing in focus (Carl 2026-12-20)"
        relevance: how it bears on this node, a sentence or two
        implies: what it means for the node: a constraint, a decision it forces, a risk, or what a change must keep

edges:
  - from: …
    to: …
    kind: uses | calls | reads   # structure
          click | type | key     # flow: the person's action
    status: current | added | removed | changed
    label: New ask               # flow: the visible text clicked, typed, or the key
    step: 3                      # flow: its command in the goal's script and the trial (1 is the first look)
    spec: new-ask.asks.2         # flow: the spec it is the When of
    serves: [NewAsk, sessionsStore, AcpConn, epAcp]   # flow: what carries the step (components, store calls, routes, dund services)
```

An anchor is GitHub's slug of the heading: lower case, spaces to hyphens,
and every other mark dropped.

**Artifacts** (guidelines/design-review.md): a node has as many as apply,
and each says how it bears on the node (`relevance`) and what that means
for it (`implies`); one without both fails the test. A `target` is a repo
path (a doc or a decision with `#anchor`, code with `#Symbol`), a path
outside the repo (`~/…` or `/…`: a guideline, a trial's picture or report),
a URL (a `link`, or a `ref`), or an aw4 issue id (`issue`, read with `aw4
issue show`). A decision is `docs/decisions.md#<anchor>`. A `trial` is a run
that walked the node: its pictures are evidence of an edge, never the node's
render. Renders are not written here: they come from `states`, and a
structure node lists the typical laptop renders of the states it draws.

**States** (Carl 2026-12-22, "shouldn't we render the fixture states for the
nodes?"). A screen state is rendered from the real desk in the sandbox, put
straight into the state from a fixture's data: `select` names what is open
and in focus, and the desk applies it on load (desk/src/uxstate.ts, from
`/#ux=<json>`). Its keys:

- `view`: `old` (the tiled desk) or `asks`;
- `context`: a context (a marked folder) by its title;
- `ask`: an ask by its title or first words (old view: a session's first
  words, or a waiting ask's question, use or file);
- `item`: the item in focus: a file's name, `step N`;
- `panel`: asks: `discuss`, `how`, `new-ask`; old: `session`, `picker`,
  `files`, `editor`, `queue`;
- `text`: a draft in the state's composer; `focus: composer`: the cursor in it.

The hook is only in the sandbox's own build of the desk (`VITE_UX_STATE=1`,
`bin/ux-desk render-build`), served with `dun-acp serve --desk`; a release
build has neither the branch in main.tsx nor the module, and render-build
fails if the embedded build has it. `replay` is the fallback, a trial's
commands after the selection, for a state no selection reaches: a menu
opened (`click This computer`), or a state the data reaches only by acting
(a session started, a message sent, an approval). A state whose replay
changes the data names a `chain`: the chain's states share one selection and
each one's replay goes on from the one before, so the chain renders along a
single replay, a picture at each state, in a machine of its own at each size
(so no other picture sees what it did).

**Status.** Every node and edge has one. A proposal is a single file that
carries both today and the change: what stays is `current`, and the rest is
`added`, `removed` or `changed`. So "now" and "next" are one annotated
graph. The graphs here are today's, all `current`. A flow with anything not
`current` is a proposal. It is checked as a schema only, against no script
and no trial, until its trial exists.

## What is checked (tools/graphview, `go test ./tools/graphview/`)

- Every `source` and `stuck_at` file exists and defines the symbol (or
  holds the text). So the graph cannot rot silently: a rename fails the
  test.
- Every reference resolves: the edges' ends, the `serves` ids in the
  structure graph, the specs' Given and Then, and the doc and decision
  paths and anchors.
- Each spec is aw4's shape. Each edge is one spec's When, between that
  spec's Given and Then, and the spec's text says the edge's label.
- A flow of today is its goal's script for its view, step for step. Every
  click, type and key in the script is an edge with that label.
- When the flow's trial is on this machine, each edge is what the trial did
  at that step, and it worked. A click's label is the visible name of what
  the trial pressed (`clicked [button] "site 1 working"`). Off this machine
  the test logs it and skips that part. `bin/graph-view --check` requires
  the trial and the renders.

## Renders and trials

    bin/graph-view --render [--only flow-new-ask-asks,flow-new-ask-old/desk] [--check] [--lock F]

draws every state (or those of the graphs and nodes named) at each of its
sizes into /mnt/ssd/games/.cache/dun-ux/graphs/renders/<graph>/<node>/<variant>-<WxH>.png,
then writes the page. It builds the sandbox's desk once (`bin/ux-desk
render-build`, into …/graphs/build), then runs one machine a fixture
(`bin/ux-desk render FIXTURE JOBS OUT`, tools/uxdesk/browse.mjs render),
and one a chain and size. With `--lock F` (or `$UX_GATE_LOCK`) each
machine runs under `flock -o F` in a MemoryMax=16G scope: the lock is held a
machine at a time, not for the run. It is rerunnable: a picture is
replaced. With `--check` it fails when a state was not reached, and says
why (no such context or ask, a replay step that found nothing).

The trials' step pictures are evidence of the edges, kept beside the
renders, not committed. Make them anew from the four goals, eight trials:

    export UX_TRIAL_OUT=/mnt/ssd/games/.cache/dun-ux/graphs/trials
    bin/ux-desk trial ux/goals/new-ask.md site --view old --script   # and asks; and the other three goals
    # then rename each trial-<goal>-<view>-<stamp> to <goal>-<view>

Each trial's `steps/NN-<cmd>.png` is the screen after step NN: the
evidence of the edge into the node it reached.

## The viewer

    bin/graph-view [docs/graphs/*.yaml]                      → …/graphs/index.html
    bin/graph-view --base a.yaml --change b.yaml [graphs…]   → …/graphs/diff-a-b.html
    bin/graph-view --check

It writes one static page under /mnt/ssd/games/.cache/dun-ux/graphs/
(`--out` for another place), with desk/node_modules' mermaid copied beside
it, so there is no network. The page holds:

- each graph as a diagram;
- a flow's specs, each with what serves its step;
- in a flow diagram, each node with its typical laptop render, and in every
  node a count of its artifacts by type ("3 decisions · 2 docs · 4 renders");
- a node's panel: its summary, its stuck point, its sources with the code,
  the structure nodes that serve it (or, on a structure node, the states
  and steps it serves), its edges (each with the trial's picture of it,
  folded, as evidence), its renders as a grid (a row a variant, the laptop
  beside the phone), and its artifacts grouped by type: each its title, how
  it bears, and **Implies:**; renders and mockups inline, the rest as links,
  docs and decisions with their section, code with its lines.

Nodes and edges are coloured by status. A graph with changes lists the flows
they touch: a flow's own changes, or for a structure change, the flows whose
states or steps a changed node serves. `--base/--change` is a convenience.
It makes that annotated graph from two files.

The viewer is tools/graphview: main.go, graph.go, render.go and view.html.
