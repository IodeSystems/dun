package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/tokenmeter"
)

func basisSigs(msgs []llm.Message) []tokenmeter.Sig {
	out := make([]tokenmeter.Sig, len(msgs))
	for i, m := range msgs {
		out[i] = msgSig(m)
	}
	return out
}

// The refusal aw4 i_1m955m4b00h4c0m3js2kke opened on: a 112,565-token
// prompt estimated at 109.1k (3% low), max_tokens sized to the window less
// the estimate. With nothing priced to anchor to, the estimate's margin
// alone keeps prompt + max_tokens inside the window.
func TestResponseBasis_EstimateMarginFitsTheIssuesRefusal(t *testing.T) {
	t.Setenv("DUN_MAX_OUTPUT_TOKENS", "")
	const window, real, est = 133_120, 112_565, 109_100

	old, _ := generationBudget(window, est)
	if real+old <= window {
		t.Fatalf("the old sizing fits (%d + %d <= %d): the case does not reproduce", real, old, window)
	}

	var m tokenmeter.Meter
	msgs := []llm.Message{{Role: "user", Content: "x"}}
	b := responseBasis(&m, tokenmeter.ImagesOther, msgs, basisSigs(msgs), tokenmeter.Sig{}, est)
	if b.Anchored {
		t.Fatal("nothing priced: must not be anchored")
	}
	gen, ok := generationBudget(window, b.Tokens)
	if !ok {
		t.Fatalf("below the floor: %d left", gen)
	}
	if real+gen > window {
		t.Errorf("prompt %d + max_tokens %d = %d, over the %d window", real, gen, real+gen, window)
	}
}

// An append-only build is sized from the server's count of the prompt it
// extends plus the new messages' estimate, not from the whole estimate; a
// rewrite falls back to the estimate; a count below the estimate never
// gives the response more room than the estimate would.
func TestResponseBasis_AnchorsOnTheServersCount(t *testing.T) {
	parallel(t)
	var m tokenmeter.Meter
	tools := tokenmeter.Sig{7}
	call := llm.ToolCall{ID: "c1", Type: "function"}
	call.Function.Name, call.Function.Arguments = "exec", `{"cmd":"ls"}`
	prior := []llm.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: strings.Repeat("a", 400_000)},
		{Role: "assistant", ToolCalls: []llm.ToolCall{call}},
	}
	m.NoteBuild(400_000, 100_000)
	m.NoteBuildSigs(basisSigs(prior), tools)
	m.NoteUsage(agent.TokenUsage{Processed: 110_000}) // 3.64 chars/token, the estimate 9% low

	grown := append(append([]llm.Message{}, prior...),
		llm.Message{Role: "tool", ToolCallID: "c1", Content: strings.Repeat("b", 8000)})
	tail := m.Estimate(strings.Repeat("b", 8000))
	est := 100_000 + tail // the whole-build estimate, still low
	b := responseBasis(&m, tokenmeter.ImagesOther, grown, basisSigs(grown), tools, est)
	if !b.Anchored || b.Server != 110_000 || b.N != 3 || b.NewMsg != 1 {
		t.Fatalf("append-only build: %+v, want anchored on 110000 for 3 messages, 1 new", b)
	}
	if want := 110_000 + tail + m.Margin(tail); b.Tokens != want {
		t.Errorf("anchored size %d, want server + tail + its margin = %d", b.Tokens, want)
	}
	if b.Tokens-110_000 > tail*12/10 {
		t.Errorf("the margin should be on the tail only: %d over the server's count for a %d-token tail", b.Tokens-110_000, tail)
	}

	// A rewrite of an old message (a fold, an LOD step): the estimate.
	folded := append([]llm.Message{prior[0], {Role: "user", Content: "summary"}}, grown[2:]...)
	if b := responseBasis(&m, tokenmeter.ImagesOther, folded, basisSigs(folded), tools, 50_000); b.Anchored || b.Tokens != 50_000+m.Margin(50_000) {
		t.Errorf("rewritten build: %+v, want the estimate 50000 plus its margin", b)
	}
	// Changed tool schemas: the estimate.
	if b := responseBasis(&m, tokenmeter.ImagesOther, grown, basisSigs(grown), tokenmeter.Sig{8}, est); b.Anchored {
		t.Errorf("changed tools: anchored %+v", b)
	}
	// A whole estimate above the anchored size stands.
	if b := responseBasis(&m, tokenmeter.ImagesOther, grown, basisSigs(grown), tools, 200_000); b.Tokens != 200_000 {
		t.Errorf("an estimate over the anchored size: sized at %d, want the estimate 200000", b.Tokens)
	}
}
