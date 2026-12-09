package harness

import (
	"context"
	"time"
)

// The model's hand on a /loop (docs/scheduling.md): `dunctl loop`
// (leanloop.go) through LoopLink. A loop is dund's (internal/dund/schedule.go):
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
