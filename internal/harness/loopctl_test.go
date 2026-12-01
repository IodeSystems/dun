package harness

import (
	"context"
	"strings"
	"testing"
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

func TestLoopCtl_Calls(t *testing.T) {
	f := &fakeLoops{}
	d := withLoopCtl(nil, f, nil)
	out, _ := d(context.Background(), peerCall("loop_ctl", `{"next_in":"15m","reason":"build still running"}`))
	if !strings.HasPrefix(out.Text, "loop 4: next run in 15m") || f.calls[0] != "15m0s|go|build still running" {
		t.Errorf("next_in: %q %v", out.Text, f.calls)
	}
	out, _ = d(context.Background(), peerCall("loop_ctl", `{"stop":true,"reason":"done"}`))
	if out.Text != "loop 4 stopped." || f.calls[1] != "0s|stop|done" {
		t.Errorf("stop: %q %v", out.Text, f.calls)
	}
	out, _ = d(context.Background(), peerCall("loop_ctl", `{"next_in":"soon"}`))
	if !strings.HasPrefix(out.Text, "ERROR: next_in \"soon\"") || len(f.calls) != 2 {
		t.Errorf("bad next_in: %q %v", out.Text, f.calls)
	}
}
