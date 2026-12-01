package harness

import (
	"context"
	"time"
)

// loop_ctl — the model's hand on a /loop (docs/scheduling.md).
//
// A loop is dund's (internal/dund/schedule.go): it fires a prompt into this
// session again and again. The model paces it: a self-paced loop asks it
// when to come back, and any loop can be stopped by it once the work is
// done. That is this tool.
//
// It is in the tool set ONLY while this session has a loop (SetLoops, from
// dund's loops command and from the replies to /loop itself). Every first
// request is measured, and a tool nobody can use is nothing but tokens in
// it; the same rule as jobs, which joins once something went to the
// background. The dispatch is always there, so a call after the last loop
// went still answers, saying so.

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
