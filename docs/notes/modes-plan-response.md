# Modes plan: what main already has, and what changes (2026-12-17)

A response to docs/modes-plan.md (round 7). The grill (modes-plan-grill.md)
read the tree at the structure-MCP merge, before the watched plan file, the
watches and the outbox landed, so some of its citations are out of date.

- **Already built.** These parts of the plan exist on main:
  - an owner session per plan, with an originator that is told;
  - many open plans with no cap, and a running cap of 3;
  - ask suspend/resume for blocked steps;
  - stop and park;
  - a per-plan budget, which is cost only, with add / stop / once.
- **(a) Mode: an enum, set by the model.** Settled through the persona
  sims. One field per session, set by the plan-file header or a built-in
  MCP tool; no new CLI verb. The desk reads it only to decide what to
  surface. Hysteresis, the scope gate, the skip rule and the risk floor
  are prompt text (tasksvc.OwnerPrompt's section).
- **(b) Root step only.** A done-when that names no command closes on the
  person's approval only at the plan's root (its goal). Deeper steps
  close on their owner's account.
- **(c) task.** The word goes: dunctl task, /task and "Tasks" in the desk.
  Whether internal/tasksvc is deleted or renamed is Carl's call.
  - Against "aliases": it is no longer aliases of PlanSpawn. It holds the
    owner layer both hosts import: the queue, the folder lock, budgets,
    the asks store, owner prompts and xneeds.
  - Carl asked for one implementation hosted twice (2026-12-16), so that
    code moves into plansvc or a renamed package. It isn't dropped.
- **Loop gates set by the model: kept.** A model-set gate runs inside the
  session's isolation (dund/schedgate.go runGate), not on the host. It is
  the cheap detector the task prompt asks for, not a budget, so it isn't
  the self-approval pattern.
- **One budget.** Turns, wall time and cost in one budget per plan and per
  session. It replaces `until plan turns N` and the per-model spend budget
  from the aw4 rescue.
