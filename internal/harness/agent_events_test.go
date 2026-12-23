package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// callRound is a model round that makes one call to name with args.
func callRound(id, name, args string) roundFn {
	return func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		tc := &llm.ToolCall{ID: id, Type: "function"}
		tc.Function.Name, tc.Function.Arguments = name, args
		out <- llm.StreamChunk{ToolCall: tc}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	}
}

func TestNoticeAgent(t *testing.T) {
	parallel(t)
	for text, want := range map[string]int{
		"agent #3: found it":                                    3,
		"agent #12 is idle after 2m (1k tokens)\ntask: x":       12,
		"agent #2 is still running, quiet for 5m — task: x":     2,
		"[control/plan] agent #4 published plan node(s) 2 done": 4,
		"background job #3 ended":                               0,
		"the agent #3 said":                                     0,
		"agent #x: no":                                          0,
	} {
		if got := NoticeAgent(text); got != want {
			t.Errorf("NoticeAgent(%q) = %d, want %d", text, got, want)
		}
	}
	items := historyItems([]agent.Entry{{Kind: agent.KindNotification, Content: "agent #5: done"}}, newClientNames(""))
	if len(items) != 1 || items[0].Agent != 5 {
		t.Errorf("a replayed notice: %+v", items)
	}
}
