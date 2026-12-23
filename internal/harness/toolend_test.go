package harness

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/testwait"
)

// blockExec is a command that runs until it is killed: it says it started,
// then waits on its context (the job's, which a kill cancels).
type blockExec struct {
	started chan string
	gone    chan struct{}
}

func (b *blockExec) Run(ctx context.Context, command string, w io.Writer) ExecResult {
	_, _ = io.WriteString(w, "partial\n")
	b.started <- command
	<-ctx.Done()
	close(b.gone)
	return ExecResult{Output: "partial\n", Code: -1}
}

// dispatchAsync runs call id of tool name with args; the result arrives on
// the channel.
func dispatchAsync(h *Harness, id, name string, args map[string]any) <-chan llm.ToolResult {
	b, _ := json.Marshal(args)
	tc := llm.ToolCall{ID: id, Type: "function"}
	tc.Function.Name, tc.Function.Arguments = name, string(b)
	out := make(chan llm.ToolResult, 1)
	go func() {
		r, _ := h.Session.Dispatch(context.Background(), tc)
		out <- r
	}()
	return out
}

// End call on a bash command: its process is killed, the call alone
// ends with the person's reason as an error result (the tool_result event
// failed), and a second end is refused.
func TestEndCall_Bash(t *testing.T) {
	parallel(t)
	be := &blockExec{started: make(chan string, 1), gone: make(chan struct{})}
	var mu sync.Mutex
	var ends []ToolEnd
	h, _ := harness(t, func(c *Config) {
		c.Exec = be
		c.OnToolStart = func(ToolStart) {}
		c.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends = append(ends, e); mu.Unlock() }
	})
	res := dispatchAsync(h, "c1", "bash", map[string]any{"command": "make the-long-thing", "timeout": 600})
	testwait.Recv(t, "the command to start", 0, be.started)
	if err := h.EndCall("c1", "wrong  repo"); err != nil {
		t.Fatal(err)
	}
	out := testwait.Recv(t, "the ended call's result", 0, res)
	select {
	case <-be.gone: // the call waited for the kill to take
	default:
		t.Error("the call ended before its command was killed")
	}
	if !strings.HasPrefix(out.Text, "The user ended this call: wrong repo") || !strings.Contains(out.Text, "partial") {
		t.Errorf("result %q", out.Text)
	}
	if err := h.EndCall("c1", "again"); !errors.Is(err, ErrNoCall) {
		t.Errorf("second end: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 1 || !ends[0].IsError || !strings.HasPrefix(ends[0].Result, "The user ended this call: wrong repo") {
		t.Errorf("tool_result %+v", ends)
	}
}

// End call on a dunctl ask: the question is withdrawn (the Ask's context
// says why) and the call answers with the error, not the ask's own words.
func TestEndCall_Ask(t *testing.T) {
	parallel(t)
	asked := make(chan string, 1)
	why := make(chan string, 1)
	h, _ := harness(t, func(c *Config) {
		c.NonInteractive = false
		c.Ask = func(ctx context.Context, q string, _ []string, _, _ bool, _ []string) (string, error) {
			asked <- q
			<-ctx.Done()
			r, _ := EndedReason(ctx)
			why <- r
			return "", ctx.Err()
		}
	})
	res := dispatchAsync(h, "c2", "bash", map[string]any{"command": carlAsk})
	if q := testwait.Recv(t, "the question", 0, asked); !strings.HasPrefix(q, "Which repos") {
		t.Fatalf("asked %q", q)
	}
	if err := h.EndCall("c2", ""); err != nil {
		t.Fatal(err)
	}
	if r := testwait.Recv(t, "the ask to end", 0, why); r != "" {
		t.Errorf("reason %q", r)
	}
	if out := testwait.Recv(t, "the result", 0, res); out.Text != "The user ended this call." {
		t.Errorf("result %q", out.Text)
	}
	if err := h.EndCall("c2", ""); !errors.Is(err, ErrNoCall) {
		t.Errorf("after it ended: %v", err)
	}
}

// A call that is not running is refused, and nothing changes.
func TestEndCall_NotRunning(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if err := h.EndCall("nope", "x"); !errors.Is(err, ErrNoCall) {
		t.Errorf("unknown call: %v", err)
	}
	if out := fileCall(t, h, "bash", map[string]any{"command": "echo hi"}); !strings.Contains(out, "hi") {
		t.Errorf("a call after: %q", out)
	}
}
