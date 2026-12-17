package harness

import (
	"context"
	"time"
)

// The model's hand on a /loop (docs/scheduling.md): `dunctl loop`
// (loop.go) through LoopLink. A loop is dund's (internal/dund/schedule.go):
// it fires a prompt into this session again and again; the model paces it or
// stops it. The legacy profile's loop_ctl tool is gone; the wire command keeps
// its name.

// LoopState is what a loop_ctl call left: the loop, and its next run or that
// it stopped.
type LoopState struct {
	ID      int
	Next    time.Time
	Stopped bool
}

// LoopLink is the way to dund's scheduler. Its errors are dund's refusals,
// worded for the model.
type LoopLink interface {
	LoopCtl(ctx context.Context, nextIn time.Duration, stop bool, reason string) (LoopState, error)
}

// LoopSetter is a LoopLink that sets a new loop of this session's own —
// the model's, recorded against it as such (dund's; a link that cannot is
// told by `dunctl loop set` to the model).
type LoopSetter interface {
	LoopSet(ctx context.Context, spec LoopSpec, reason string) (LoopState, error)
}

// LoopSpec is what `dunctl loop set` asks the link for: the loop's trigger
// and action. Every is the interval (proto.SelfPaced, -1: no trigger, the
// model paces it with dunctl loop next); Cron and Idle are the other two
// triggers. Text is the prompt the loop fires; with Plan it is the typed
// plan action and Step the step ("": every ready agent: sub step). Gate is
// the loop's gate command, nil for none.
type LoopSpec struct {
	Every time.Duration
	Cron  string
	Idle  *time.Duration
	Text  string
	Gate  *string
	Plan  bool
	Step  string
}
