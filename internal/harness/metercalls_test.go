package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// The meter's chars are the chars the Shaper estimates: a tool call's
// arguments too (2026-12-07, aw4 i_1m93t2q2g1kd5dwvqrav6b ask 3). Counted
// from Content alone, a session whose calls carry whole files measured 1.08
// chars/token against the provider's prompt_tokens, and the Shaper, which
// counts the arguments at that ratio, saw a 38k-token prompt as 176k and
// folded it.
func TestMeasuredBuild_CountsToolCallArguments(t *testing.T) {
	parallel(t)
	h := newNoteHarness(t)
	const window = 131_072
	h.window.Store(window)
	sh := &agent.Shaper{Store: h.store, Runner: &slowFolds{entered: make(chan struct{})}, Estimate: &h.meter,
		Policy: shaperPolicy(window, false), ToolLOD: toolLOD()}
	h.shaper = sh
	h.Session = &agent.Session{SessionID: "dun", Store: h.store, ChatOpts: &llm.ChatOpts{}, Estimate: &h.meter}
	ctx := context.Background()
	file := strings.Repeat("int x = 1;\n", 3000) // 33k chars of a written file
	args := string(mustJSON(map[string]string{"path": "/app/enc.c", "content": file}))
	for _, e := range []agent.Entry{
		{ID: "u", Kind: agent.KindUser, Content: "write enc.c", CreatedAt: 1},
		{ID: "c", Kind: agent.KindToolCall, ToolName: "write", ToolCallID: "t1", Content: args, CreatedAt: 2},
		{ID: "r", Kind: agent.KindToolResult, ToolName: "write", ToolCallID: "t1", Content: "wrote enc.c", CreatedAt: 3},
	} {
		if err := h.store.Append(ctx, "dun", e); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := measuredBuild(sh, h)(ctx, "dun", "system"); err != nil {
		t.Fatal(err)
	}
	if got := h.meter.LastBuiltChars(); got < len(args) {
		t.Errorf("the meter was told the prompt is %d chars; the call's arguments alone are %d", got, len(args))
	}
}
