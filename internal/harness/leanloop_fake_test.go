package harness

import (
	"context"
	"time"
)

type fakeLoops struct {
	calls []string
	err   error
}

func (f *fakeLoops) LoopCtl(_ context.Context, nextIn time.Duration, stop bool, reason string) (LoopState, error) {
	if f.err != nil {
		return LoopState{}, f.err
	}
	f.calls = append(f.calls, nextIn.String()+"|"+map[bool]string{true: "stop", false: "go"}[stop]+"|"+reason)
	return LoopState{ID: 4, Next: time.Now().Add(nextIn), Stopped: stop}, nil
}
