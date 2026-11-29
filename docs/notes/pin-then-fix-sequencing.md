---
question: In a pin-then-fix sequence, where does the red-by-design reproduction test belong?
source: sprint_dun_51 follow-up i_1m89tmv5x6rhn19887ntxb, proposed by s_1m86q4jpe4xsv18vgvd3c7 (tech_lead) on 2026-11-24T12:19:38Z
---

**The red-by-design reproduction test lives in the fix node. Pin nodes deliver green regression guards only.**

## The rule

A pin-then-fix sequence has two roles, and the tests split with them:

- The **pin node** locks down the current behaviour. Every test it delivers
  is GREEN at the pin node's close — that is what the pin node's own gate
  requires.
- The **fix node** changes the behaviour. The red-by-design reproduction
  test — the test that fails before the fix and passes after — belongs
  there, and it is named in the fix subtask's scope from the start.

A red-by-design test in the pin node makes the pin node's own gate fail at
close, which is exactly the failure the rule exists to prevent.

## The evidence: sprint_dun_51

Sprint_dun_51's pin task `st_1m84r8a67d1vrqs9hphbc1` was sent back once
because the plan bundled a red-by-design reproduction test into the pin
node, which must pass its check at close. That cost one extra review round
and 19.8 min of rework dev time (KPI `tasks[0].phases[3].activeMin`; keyed
equivalent: the task's second-round dev phase). The restructure was clean
and the second review passed immediately. The follow-up
(i_1m89tmv5x6rhn19887ntxb, proposed by the tech_lead on
2026-11-24T12:19:38Z) settled the fix as this process rule, not a machine
change.

## Applying it when writing a plan

When writing a plan document that contains a pin-then-fix sequence:

1. Give the pin subtask's scope (`because`/`tests`) only tests that are
   green against the current code at the pin node's close.
2. Name the red-by-design reproduction test explicitly in the **fix**
   subtask's scope (`because`/`tests`), not the pin subtask's.
3. Check the split before the plan is approved: any test in the pin node's
   scope that fails against the current code is in the wrong node.
