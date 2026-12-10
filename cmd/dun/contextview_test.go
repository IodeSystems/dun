package main

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// /context is the engine's, so an ACP editor is offered it, with config and
// config loops (Carl 2026-12-09: "/context is missing").
func TestCommandList_Context(t *testing.T) {
	for _, c := range enginecmd.CommandList(nil, "").Items {
		if c.Name != "context" {
			continue
		}
		var vals []string
		for _, ch := range c.Choices {
			vals = append(vals, ch.Value)
		}
		if strings.Join(vals, ",") != "config,config loops" || !strings.Contains(c.Usage, "--recap-nudge N") || !strings.Contains(c.Usage, "config loops") {
			t.Errorf("/context: usage %q, choices %v", c.Usage, vals)
		}
		return
	}
	t.Fatal("/context is not in the engine's command list")
}

// The engine routes /context: bare, its text; config, the settings;
// config loops, loop detection; the values as typed.
func TestRouteSlash_Context(t *testing.T) {
	type call struct{ kind, a, b string }
	var calls []call
	r := slashRoutes{
		server:  func(a, b string) { calls = append(calls, call{"server", a, b}) },
		control: func(a, b string) { calls = append(calls, call{"control", a, b}) },
		reset:   func(clearChoice) { calls = append(calls, call{"reset", "", ""}) },
		reply:   func(m string) { calls = append(calls, call{"reply", m, ""}) },
	}
	for line, want := range map[string]call{
		"/context":                             {"control", "context", ""},
		"context config":                       {"control", "ctxconfig", ""},
		"/context CONFIG --max 128k":           {"control", "ctxconfig", "--max 128k"},
		"context config --tool-lod=4000":       {"control", "ctxconfig", "--tool-lod=4000"},
		"context config loops":                 {"control", "loops", ""},
		"context config loops cut":             {"control", "loops", "cut"},
		"/context config Loops tolerance 3":    {"control", "loops", "tolerance 3"},
		"context config --recap-nudge default": {"control", "ctxconfig", "--recap-nudge default"},
	} {
		calls = nil
		routeSlash(line, r)
		if len(calls) != 1 || calls[0] != want {
			t.Errorf("%q: %v, want %v", line, calls, want)
		}
	}
	calls = nil
	routeSlash("context frob", r)
	if len(calls) != 1 || calls[0].kind != "reply" || !strings.HasPrefix(calls[0].a, "usage: /context") {
		t.Errorf("context frob: %v", calls)
	}
}

// The bare /context's text says what the TUI's Context tab says: the
// window used of its size, the system prompt, what shaped the context, the
// settings. Counted from the events the engine wrote.
func TestContextText(t *testing.T) {
	var tl ctxTally
	tl.observe(&proto.Compaction{TokensBefore: 90000, TokensAfter: 30000})
	tl.observe(&proto.Recap{Entries: 12, Chars: 48000})
	tl.observe(&proto.ToolResult{Result: "ok"})
	tl.observe(&proto.ToolResult{Result: "head…\n[12,000 characters elided; read the file]"})
	tl.observe(&proto.Token{Text: "x"})
	w := harness.WindowBudget{Window: 200000, Reserved: 34000, Cap: 32000, PromptBudget: 160000, Prompt: 50000,
		Overhead: 1200, CharsPerToken: 3.71, Measured: true, Rounds: 14}
	bd := harness.SystemBreakdown{Exact: true, Prompt: 5200, Total: 9400, Rules: 1800, RulesMode: "full",
		Parts: []harness.ContextPart{{Name: "dun", Tokens: 3100}, {Name: "raglit", Tokens: 900}}, Shared: 200}
	got := contextText(w, bd, tl.snapshot(), "context: max 200,000 tokens, from the server · compact-buffer 32,000 · tool-lod 4,000 chars · recap-nudge 0 · ceiling unset · cache-ttl unset")
	t.Log("\n" + got)
	for _, want := range []string{
		"used:         50,000 of 200,000 tokens (25%)",
		"response:     34,000 reserved (cap 32,000 + margin)",
		"room now:     150,000",
		"3.71 chars/token (measured over 14 rounds)",
		"size:         9,400 tokens with the tool schemas (counted by the model's tokenizer)",
		"rules:        1,800 of the prompt (/rules full)",
		"raglit:       900",
		"compactions:  1, 60,000 tokens saved",
		"recaps:       1, 12 entries, 48,000 chars to disk",
		"tool results: 2, 1 truncated",
		"max 200,000 tokens, from the server · compact-buffer 32,000 · tool-lod 4,000 chars",
		"change: /context config",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q", want)
		}
	}
	// No window stated: said, not shown as zero.
	got = contextText(harness.WindowBudget{}, harness.SystemBreakdown{}, ctxCounts{}, "context: max unknown")
	if !strings.Contains(got, "not stated") || !strings.Contains(got, "not measured yet") {
		t.Errorf("no window:\n%s", got)
	}
}

// The emitter counts the shaping events it writes, for the bare /context.
func TestEmitterCountsShaping(t *testing.T) {
	em := &emitter{w: &strings.Builder{}}
	em.emit(&proto.Compaction{TokensBefore: 10, TokensAfter: 4})
	em.emit(&proto.Recap{Entries: 2})
	if c := em.ctx.snapshot(); c.compactions != 1 || c.tokensCompacted != 6 || c.recaps != 1 {
		t.Errorf("counts: %+v", c)
	}
}
