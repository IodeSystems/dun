package harness

import (
	"context"
	"time"
)

// dun↔dun messaging — the dun_list and dun_msg tools.
//
// One session's model sees the other live dun sessions of the same owner and
// messages them out of band. dund does the finding and the delivering
// (internal/dund/peer.go); the engine reaches it over its stdio, which is
// what PeerLink hides. A root that runs without dund has no PeerLink and so
// no tools; a sub-agent never has them either (childConfig): each session
// lists and messages only top-level sessions. A message that arrives goes
// into the session's inbox (inbox.go, PeerMessage).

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
	Send(ctx context.Context, to, text string, wake bool) (PeerSent, error)
}
