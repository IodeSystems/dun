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
  each in the old view and the Asks view. A proposal may bring its own
  structure graph (`correct-proposal-structure.yaml`: the pieces its flow
  touches, today's `current` and the change's statuses), so the desk's
  graph of today stays all `current`.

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
    artifacts:
      - {type: render, path: /abs/png, caption: …}  # a picture of this state, from the real product
      - {type: doc, path: docs/asks.md, anchor: …, caption: …}
      - {type: decision, path: docs/decisions.md, anchor: …, caption: …}   # anchor required
      - {type: ref, path: … | url: …, caption: …}
      - {type: code, path: internal/harness/discuss.go, symbol: reviseToParent, caption: …}   # or text:; checked as a source is
      - {type: trial, path: /abs/run-dir, caption: …}
      # any artifact: relevance (how it bears on the node) and implies (what
      # it means for the design), together; a proposal's artifacts need both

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

**Phase.** A proposal that ships in increments marks each change, and
each spec, with `phase: a|b|…` (a working system at every phase); a
`current` node or edge has none.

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

The renders are the trials' step pictures, not committed. Make them anew
from the four goals, eight trials:

    export UX_TRIAL_OUT=/mnt/ssd/games/.cache/dun-ux/graphs/trials
    bin/ux-desk trial ux/goals/new-ask.md site --view old --script   # and asks; and the other three goals
    # then rename each trial-<goal>-<view>-<stamp> to <goal>-<view>

Each trial's `steps/NN-<cmd>.png` is the screen after step NN. A node's
render is the step that led into it.

## The viewer

    bin/graph-view [docs/graphs/*.yaml]                      → …/graphs/index.html
    bin/graph-view --base a.yaml --change b.yaml [graphs…]   → …/graphs/diff-a-b.html
    bin/graph-view --check

It writes one static page under /mnt/ssd/games/.cache/dun-ux/graphs/
(`--out` for another place), with desk/node_modules' mermaid copied beside
it, so there is no network. The page holds:

- each graph as a diagram;
- a flow's specs, each with what serves its step;
- a node's panel: its summary, its stuck point, its sources with the code,
  the structure nodes that serve it (or, on a structure node, the states
  and steps it serves), its edges, and its artifacts, with renders shown
  inline and decisions with their text.

Nodes and edges are coloured by status. A graph with changes lists the flows
they touch: a flow's own changes, or for a structure change, the flows whose
states or steps a changed node serves. `--base/--change` is a convenience.
It makes that annotated graph from two files.

The viewer is tools/graphview: main.go, graph.go and view.html.
