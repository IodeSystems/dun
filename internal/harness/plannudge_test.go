package harness

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// nudgeRunner is a scripted model that records each request's tool_choice
// and messages. reply decides each round from its index and whether a plan
// call was forced; refuse makes a forced request fail as a 400 would.
type nudgeRunner struct {
	mu     sync.Mutex
	choice []string
	sent   [][]llm.Message
	reply  func(i int, forced bool) *llm.ToolCall // nil: answer with text
	text   func(i int) string                     // that text; nil: "done"
	refuse bool
	caps   *llm.Capabilities
}

func (r *nudgeRunner) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	choice := ""
	if opts != nil {
		choice = opts.ToolChoice
	}
	forced := strings.Contains(choice, `"plan_`)
	r.mu.Lock()
	if forced && r.refuse {
		r.choice = append(r.choice, choice)
		r.sent = append(r.sent, msgs)
		r.mu.Unlock()
		return nil, errors.New("llm: 400 tool_choice is not supported")
	}
	i := len(r.choice)
	r.choice = append(r.choice, choice)
	r.sent = append(r.sent, msgs)
	r.mu.Unlock()
	var tc *llm.ToolCall
	if r.reply != nil {
		tc = r.reply(i, forced)
	}
	out := make(chan llm.StreamChunk, 2)
	if tc != nil {
		out <- llm.StreamChunk{ToolCall: tc}
	} else if r.text != nil {
		out <- llm.StreamChunk{Content: r.text(i)}
	} else {
		out <- llm.StreamChunk{Content: "done"}
	}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	close(out)
	return out, nil
}

func (r *nudgeRunner) Capabilities() llm.Capabilities {
	if r.caps != nil {
		return *r.caps
	}
	return llm.Capabilities{}
}

// forcedAt is the indexes of the requests that forced a plan call.
func (r *nudgeRunner) forcedAt() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	var at []int
	for i, c := range r.choice {
		if strings.Contains(c, `"plan_`) {
			at = append(at, i)
		}
	}
	return at
}

// sentHas reports whether request i carried text anywhere in its messages.
func (r *nudgeRunner) sentHas(i int, text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= len(r.sent) {
		return false
	}
	for _, m := range r.sent[i] {
		if strings.Contains(m.Content, text) {
			return true
		}
	}
	return false
}

func (r *nudgeRunner) anySentHas(text string) bool {
	for i := range r.calls() {
		if r.sentHas(i, text) {
			return true
		}
	}
	return false
}

func (r *nudgeRunner) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.choice)
}

// planNudgeCall is nudgeCall for "name {args}", the form stall scripts use.
func planNudgeCall(id, nameArgs string) *llm.ToolCall {
	name, args, _ := strings.Cut(nameArgs, " ")
	return nudgeCall(id, name, args)
}

func nudgeCall(id, name, args string) *llm.ToolCall {
	tc := &llm.ToolCall{ID: id, Type: "function"}
	tc.Function.Name, tc.Function.Arguments = name, args
	return tc
}

// execs runs `cmd` for rounds before upto, answering a forced round with a
// plan add when plan is true, and ends with text.
func execs(cmd string, upto int, plan bool) func(int, bool) *llm.ToolCall {
	return func(i int, forced bool) *llm.ToolCall {
		id := fmt.Sprintf("c%d", i)
		if forced && plan {
			return nudgeCall(id, "plan_add", `{"title":"finish","done_when":"it works"}`)
		}
		if i >= upto {
			return nil
		}
		return nudgeCall(id, "exec", fmt.Sprintf(`{"command":%q}`, cmd))
	}
}

// startNudge starts a session with the stalled-plan nudge off, so these tests
// see the no-plan nudge alone.
func startNudge(t *testing.T, r *nudgeRunner, rounds, fails int) *Harness {
	t.Helper()
	return startStall(t, r, rounds, fails, -1)
}

func startStall(t *testing.T, r *nudgeRunner, rounds, fails, stall int) *Harness {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("DUN_PLAN_NUDGE_ROUNDS", "")
	t.Setenv("DUN_PLAN_NUDGE_FAILS", "")
	t.Setenv("DUN_PLAN_STALL_ROUNDS", "")
	dir := t.TempDir()
	h, err := Start(context.Background(), Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: r, Exec: &HostShell{Dir: dir},
		SessionFile:     filepath.Join(dir, "s.jsonl"),
		PlanNudgeRounds: rounds, PlanNudgeFails: fails, PlanStallRounds: stall, NoAsks: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func askOK(t *testing.T, h *Harness) {
	t.Helper()
	if _, err := h.Ask(context.Background(), "do the task"); err != nil {
		t.Fatal(err)
	}
}
