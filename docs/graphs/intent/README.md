# docs/graphs/intent: does the built graph read back as what was asked? (Carl 2026-12-22)

Carl's rule (~/local/src/iodesystems/guidelines/design-review.md, "An
independent reading must match the intent"): intent is written apart from
the build; a fresh agent that never saw the intent describes what the
system does; the two are compared claim by claim; each mismatch is a
finding on its node, with evidence. This directory is that check for the
five desk areas and the eight flows.

## The files

- `<graph>.yaml`, the **intent** of one graph: claims, each one plain,
  observable sentence with the design text it comes from (`source: {file,
  lines}`), and `gaps`, what the docs do not say. Each was written by a
  fresh agent that read only docs/ design text (asks.md, decisions.md,
  dun-acp.md, notes/ and the like), never docs/graphs/, the code, ux/ or
  git history. A flow's agent was also given its goal's Task (ux/goals/),
  which the tech lead wrote, but not its Script.
- `blind/<graph>.<run>.yaml`, a **blind reading**: claims about what the
  built graph does, each on a node, with evidence. Each was written by a
  fresh agent given only the graph with its artifacts stripped (they quote
  decisions, which is intent), the graphs around it, and the code they
  cite. It was not given docs/, ux/goals/ or the intent. Every graph was
  read twice, by two agents, to see how stable a reading is.
- `compare/<graph>.yaml`, the **judge's comparison**, by a third fresh agent
  per graph: each intent claim matched or missing (and `reader_omitted`
  when the build does show it and both readers left it out), the extras,
  and how far the two runs agree.

A mismatch is a `finding` artifact on its node in the graph itself:

```yaml
- type: finding
  finding: missing          # the intent says it, the build does not; extra: the build does it, the intent never asked
  target: docs/graphs/intent/desk-items.yaml#items.3   # missing: the intent claim; extra: blind/<graph>.<run>.yaml#bN
  title: …
  relevance: …
  implies: …
  evidence: [{file: docs/asks.md, lines: "882-889"}, {file: desk/src/X.tsx, symbol: Y}]
  resolved: …               # once settled: built in <commit>, or the intent changed, and why
```

Every missing claim that is not `reader_omitted` is a finding. An extra is
a finding when both runs saw it; one seen by a single run stays in the
comparison.

## What is checked

`go test ./tools/graphview/` (intent.go): each intent names a graph, each
claim has a source whose lines the file has, each blind claim is about a
node, and each finding is missing or extra, targets a claim that exists,
and has evidence. The agents that write the files do not run in a test.

`bin/graph-view --intent` checks the same and fails while a missing
finding is not `resolved`: it is the gate a change to a graph has to pass.

To run the check again on a graph a change touches: write or update its
intent from the docs, have two fresh agents read the changed graph blind,
have a third compare, and attach the findings. The prompts used are in prompts/
(intent.txt, blind.txt, judge.txt), each given the graph, its scope and
the paths in a short message of its own.
