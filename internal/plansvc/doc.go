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
// Not here, by design: the task layer (plan owners, the durable ask
// store, the running queue, budgets, the folder lock, tasks), its sibling
// over this package (internal/tasksvc); its ratchet plugs in as Guard.
package plansvc
