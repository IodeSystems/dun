package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/proto"
)

// The interactivity tool records the state the session signals on the
// session and runs nothing else: any other call passes through untouched,
// and a state that is not done or waiting_on_other is refused without
// overwriting the record.
func TestSignalStateRecordsTheSession(t *testing.T) {
	parallel(t)
	h := &Harness{}
	innerCalled := false
	inner := func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		innerCalled = true
		return llm.TextResult("inner"), nil
	}
	d := withSignal(inner, h)
	call := func(name, args string) string {
		tc := llm.ToolCall{ID: "c1"}
		tc.Function.Name, tc.Function.Arguments = name, args
		out, err := d(context.Background(), tc)
		if err != nil {
			t.Fatalf("%s %s: %v", name, args, err)
		}
		return out.Text
	}

	if got := call(proto.ToolSignalState, `{"state":"waiting_on_other","note":"a job runs"}`); !strings.Contains(got, proto.SignalWaitingOther) {
		t.Errorf("waiting_on_other: %q", got)
	}
	if h.Signaled() != proto.SignalWaitingOther {
		t.Errorf("waiting_on_other not recorded: %q", h.Signaled())
	}
	if innerCalled {
		t.Error("the interactivity call reached the inner dispatch")
	}
	if got := call(proto.ToolSignalState, `{"state":"done"}`); !strings.Contains(got, proto.SignalDone) {
		t.Errorf("done: %q", got)
	}
	if h.Signaled() != proto.SignalDone {
		t.Errorf("done not recorded: %q", h.Signaled())
	}
	if got := call(proto.ToolSignalState, `{"state":"banana"}`); !strings.HasPrefix(got, "ERROR") {
		t.Errorf("a state that is not one of the two was accepted: %q", got)
	}
	if h.Signaled() != proto.SignalDone {
		t.Errorf("the refused state overwrote the record: %q", h.Signaled())
	}
	innerCalled = false
	if got := call("bash", `{"command":"true"}`); got != "inner" || !innerCalled {
		t.Errorf("another tool did not pass through: %q", got)
	}
	h.signal.reset() // a new turn signals nothing yet
	if h.Signaled() != "" {
		t.Errorf("reset left %q", h.Signaled())
	}
}
