// Package plansvc is dun's planning system, with no host in it: the plan
// store (dun's <session>.plan.json format), the verbs (show, add, start,
// close, block, needs, drop, reopen, import, and an ask's step side), the
// done-when check behind a Runner, the events a change makes, and the MCP
// tool surface with its instructions (Strategies).
//
// Its hosts are dun's engine (internal/harness: the plan file over the
// session's sidecar, steps worked by sub-agents), dund, and the ACP gateway
// (dun-acp), which run the same code: a host plugs in through Plan, Host,
// Store, Runner, Sink and AskKeeper, and adds nothing of the planning
// rules. The markdown format and its validation are internal/planfile's;
// the graph is agentkit's taskgraph.
//
// The owner layer is here too (it was internal/tasksvc until Carl
// 2026-12-17 folded it in: one package for both hosts, one vocabulary):
// plan owners (a session spawned to own a plan, or a step delegated to
// it, reporting to whoever spawned it), the durable store of asks on plan
// steps and the answer's flow, the running queue (plans.running, the
// folder lock, the yield and idle rules), the spend budget and its
// three-option ask, needs on other plans (XNeeds), and the owner's
// instructions (OwnerStrategies, OwnerPrompt). A host plugs it in through
// host.go's interfaces: Engines (start and stop an owner's agent), Writer
// (deliver commands to one), Feed (its owners as it sees them now), Waker
// (a word that wakes a session asleep), Approver (an ask put to the
// person), State (durable bytes by name), and Runner for done-when checks.
// The root rule (a done-when that names no command closes on the person's
// approval, at an owned plan's root only) plugs in as Guard.
package plansvc
