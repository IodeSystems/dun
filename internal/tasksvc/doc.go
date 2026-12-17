// Package tasksvc is dun's task layer, over the planning system
// (internal/plansvc), with no host in it: plan owners (a session that owns
// a plan or a task, spawned by someone, reporting to them), the durable
// store of asks on plan steps and the answer's flow, the running queue
// (plans.running, the folder lock, the yield and idle rules), the spend
// budget and its three-option ask, tasks (a one-goal plan owned by a new
// session, done only when its done-when passes or the person approves),
// and the task tools' MCP surface with the owner's instructions.
//
// One implementation, two hosts (Carl 2026-12-17: "it would be nice if it
// was the same implementation (no copy pasta)"; docs/decisions.md "Tasks:
// one package, two hosts"). dund is the first: its sessions are the
// owners. dun-acp is the next, for ACP agents, with no dund present. A
// host plugs in through host.go's interfaces: Engines (start and stop an
// owner's agent), Writer (deliver commands to one), Feed (its owners as it
// sees them now), Waker (a word that wakes a session asleep), Approver (an
// ask put to the person), State (durable bytes by name), and plansvc's
// Runner for done-when checks. It keeps for itself only what is its own:
// how an agent starts, where a session is registered, the knobs' source,
// and how a message is delivered.
package tasksvc
