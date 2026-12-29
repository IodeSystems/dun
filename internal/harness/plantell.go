package harness

import (
	"context"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/plansvc"
)

// Who hears a change of the plan (docs/sessions.md "Who is told";
// plansvc.Route, the one rule every host routes by): whoever works each
// changed step, except the writer. A child working a [>] step hears an
// edit of it by anyone else, or a need of it reopened (its brief is the
// step as it was when it started); the main session hears a child's edit;
// a delegated step's owner hears a change of its contract. Each save
// (saveAs) puts them in control.tells; they are sent once the root's
// control.mu is let go (sendTells).

// tell is a notice for the in-process child num, the main session (num
// 0), a delegated step's owner session (owner), or a step's spawned child
// (kid, its session id: by the one message verb, while it runs).
type tell struct {
	num   int
	owner string
	kid   string
	n     plansvc.Notice
}

// ownerNum is the child an owner line names ("child N").
func ownerNum(owner string) (int, bool) {
	n, ok := strings.CutPrefix(owner, "child ")
	if !ok {
		return 0, false
	}
	k, err := strconv.Atoi(n)
	return k, err == nil && k > 0
}

// selfBy is the main session as a writer of its plan (dun's own edits are
// its too: they arrive as their own messages).
const selfBy = "main"

// queueTells puts in control.tells who hears what of the change from
// stored to g, made by the child working step skip ("" the main session
// or dun). Caller holds the root's control.mu.
func (r *Harness) queueTells(stored, g *taskgraph.Graph, skip string) {
	by := selfBy
	if skip != "" {
		if n := g.Get(skip); n != nil && n.Owner != "" {
			by = n.Owner
		}
	}
	for _, n := range plansvc.Route(stored, g, plansvc.RouteOpts{Plan: r.planLabel(), By: by, Self: selfBy, Skip: skip}) {
		switch {
		case n.To == plansvc.ToSession:
			r.control.tells = append(r.control.tells, tell{n: n})
		case strings.HasPrefix(n.To, plansvc.ToOwner):
			n.Body = append(n.Body, "This is the contract of the step handed to you: work to it (your step "+plansvc.DelegatedStep+", your plan's root).")
			r.control.tells = append(r.control.tells, tell{owner: strings.TrimPrefix(n.To, plansvc.ToOwner), n: n})
		default:
			if id, ok := ownerChild(n.To); ok {
				if k := r.control.steps[n.Step]; k != nil && k.id == id && k.running {
					r.control.tells = append(r.control.tells, tell{kid: id, n: n})
				}
			} else if num, ok := ownerNum(n.To); ok {
				r.control.tells = append(r.control.tells, tell{num: num, n: n})
			}
		}
	}
}

// planLabel is the plan as notices name it.
func (r *Harness) planLabel() string {
	if id := r.root().SessionID(); id != "" {
		return id
	}
	return "the plan"
}

// sendTells sends the queued tells, each into its session's inbox: a
// running child's (an idle child has reported: the main session reads its
// report against the step as it is), the main session's, and a delegated
// step's owner's through dund. Called with the root's control.mu not held: a tell may
// wait for the child's turn to settle.
func (r *Harness) sendTells() {
	r = r.root()
	r.control.mu.Lock()
	ts := r.control.tells
	r.control.tells = nil
	r.control.mu.Unlock()
	for _, t := range ts {
		switch {
		case t.owner != "" || t.kid != "":
			to := t.owner + t.kid
			if r.cfg.Peers == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), refsTimeout)
			if _, err := r.cfg.Peers.Send(ctx, 0, to, t.n.Text(), t.n.Wake); err != nil {
				r.AsideWith("[plan] "+to+" was not told of its step's change: "+err.Error(), AsideOpts{Key: "plan-owner-tell", Tag: "plan"})
			}
			cancel()
		case t.num == 0:
			r.Tell(t.n)
		default:
			// Into the child's inbox, as any notice (inbox.go): read at its
			// next tool result, or the turn its work loop runs for it (Wake).
			sa := r.agentByID(t.num)
			if sa == nil || sa.isDismissed() {
				continue
			}
			if st, _, _, _ := sa.snapshot(); st == agentRunning {
				if ch := sa.harness(); ch != nil {
					ch.Gate().Notice(ch, t.n)
				}
			}
		}
	}
}
