package harness

import (
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/spendmeter"
)

// answeredBy takes the gateway's word for what answered, never the body's
// model alone, and a name that is the asked one past its prefix, case or a
// dated snapshot is not another model.
func TestAnsweredBy(t *testing.T) {
	parallel(t)
	route := func(served string) *llm.Route { return &llm.Route{Served: served} }
	for _, c := range []struct {
		name  string
		asked string
		u     llm.Usage
		want  string
	}{
		{"header names another member", "claude-sonnet", llm.Usage{ServedModel: "local-qwen4-35b-a3b", Model: "qwen4-35b-a3b", Route: route("local-qwen4-35b-a3b")}, "local-qwen4-35b-a3b"},
		{"late SSE comment on the route", "claude-sonnet", llm.Usage{ServedModel: "claude-sonnet", Model: "claude-sonnet", Route: route("local-qwen4-35b-a3b")}, "local-qwen4-35b-a3b"},
		{"header is the asked name", "claude-sonnet", llm.Usage{ServedModel: "claude-sonnet", Route: route("claude-sonnet")}, ""},
		{"body's own name alone", "coding", llm.Usage{ServedModel: "qwen4-35b-a3b", Model: "qwen4-35b-a3b", Route: &llm.Route{}}, ""},
		{"body echo of the asked name", "claude-sonnet", llm.Usage{ServedModel: "claude-sonnet", Model: "claude-sonnet"}, ""},
		{"provider prefix and case", "Claude-Sonnet-4.5", llm.Usage{Route: route("anthropic/claude-sonnet-4.5")}, ""},
		{"dated snapshot", "claude-sonnet-4-5", llm.Usage{Route: route("claude-sonnet-4-5-20250929")}, ""},
		{"dashed date", "gpt-4o", llm.Usage{Route: route("gpt-4o-2024-08-06")}, ""},
		{"a sibling is another model", "gpt-4o", llm.Usage{Route: route("gpt-4o-mini")}, "gpt-4o-mini"},
		{"an alias the client resolved", "opus-latest", llm.Usage{Route: &llm.Route{Served: "claude-opus-4-5", RequestedModel: "claude-opus-4-5"}}, ""},
		{"header without a route", "claude-sonnet", llm.Usage{ServedModel: "local-qwen4-35b-a3b", Model: "qwen4-35b-a3b"}, "local-qwen4-35b-a3b"},
		{"nothing said", "m", llm.Usage{}, ""},
	} {
		if got := answeredBy(c.asked, c.u); got != c.want {
			t.Errorf("%s: answeredBy(%q) = %q, want %q", c.name, c.asked, got, c.want)
		}
	}
}

// A turn says what answered its main rounds when it is not what dun asked
// for; a side model's round does not speak for the turn, and the next turn
// starts with nothing said.
func TestRoundStats_AnsweredBy(t *testing.T) {
	h := &Harness{cfg: Config{SessionFile: "/x/20261216-1.jsonl"}}
	m := spendmeter.NewMeter()
	m.SetRoundHook(h.noteRound)
	main := m.NoteAs(spendmeter.Source{Provider: "p", Model: "claude-sonnet", Role: spendmeter.RoleMain})
	side := m.NoteAs(spendmeter.Source{Provider: "p", Model: "small", Role: spendmeter.RoleModel})

	h.BeginTurnStats()
	main(llm.Usage{PromptTokens: 10, Route: &llm.Route{Served: "local-qwen4-35b-a3b"}})
	main(llm.Usage{PromptTokens: 10, Route: &llm.Route{Served: "claude-sonnet"}})
	if ts := h.EndTurnStats(); ts.AnsweredBy != "local-qwen4-35b-a3b" {
		t.Errorf("turn answered by %q", ts.AnsweredBy)
	}

	h.BeginTurnStats()
	main(llm.Usage{PromptTokens: 10, Route: &llm.Route{Served: "claude-sonnet"}})
	side(llm.Usage{PromptTokens: 10, Route: &llm.Route{Served: "other"}})
	if ts := h.EndTurnStats(); ts.AnsweredBy != "" {
		t.Errorf("turn answered as asked, but says %q", ts.AnsweredBy)
	}
}
