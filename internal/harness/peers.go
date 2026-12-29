package harness

import (
	"context"
	"time"
)

// dun↔dun messaging: dunctl sessions and dunctl msg (msg.go).
//
// An agent lists the other live dun sessions of the same owner and messages
// any of its agents. dund does the finding and the delivering
// (internal/dund/peer.go); the engine reaches it over its stdio, which is
// what PeerLink hides. A root that runs without dund has no PeerLink, and
// so no messages; a sub-agent sends through its root's. A message that
// arrives goes into the session's inbox (inbox.go, PeerMessage), or a
// sub-agent's input (AgentPeerMessage).

// PeerSession is one live session as dun_list shows it.
type PeerSession struct {
	ID, Name, Workspace, Branch, State, Task string
	// Worktree is the dun worktree it works in, on Branch; "" in place.
	Worktree string
	Attached int
	You      bool
	// LastActive is its last activity (zero: unknown); Shared: another
	// principal owns it (dund's member list).
	LastActive time.Time
	Shared     bool
	// SpawnedBy is the session that spawned it, "" a root (dund's
	// registry; proto.PlanOwnerOf the person).
	SpawnedBy string
}

// PeerSent is what a delivery did: the target's id and name, whether it was
// in a turn (it reads the message there) and whether it was idle and woken.
type PeerSent struct {
	ID, Name      string
	Busy, Started bool
	// Queued: idle, and not woken now because dund is upgrading; it reads
	// the message after the restart.
	Queued bool
	// Unwoken: wake was asked and dund did not give it, and why.
	Unwoken string
}

// PeerLink is the way to dund. Its errors are dund's refusals, worded for
// the model.
type PeerLink interface {
	List(ctx context.Context) ([]PeerSession, error)
	// Send delivers text to the agent at address to, from this session
	// (agent 0) or its sub-agent agent.
	Send(ctx context.Context, agent int, to, text string, wake bool) (PeerSent, error)
}
