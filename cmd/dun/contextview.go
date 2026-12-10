package main

import (
	"fmt"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/numfmt"
	"github.com/iodesystems/dun/proto"
)

// The bare /context for a client with no screen (an ACP editor, the web
// app): the TUI's Context tab (internal/tui/tui_context.go contextText) as
// one reply's text. The TUI keeps its screen; it builds it from the events
// (context_cost, usage, compaction, recap, tool_result), and so does this,
// from the harness and the events this engine wrote (Carl 2026-12-09).

// ctxTally counts what shaped the context, from the events this engine
// emits: the TUI counts the same events for its Context tab.
type ctxTally struct {
	mu              sync.Mutex
	compactions     int
	tokensCompacted int
	recaps          int
	entriesRecapped int
	charsRecapped   int
	toolResults     int
	truncated       int
}

// observe counts one emitted event.
func (t *ctxTally) observe(payload any) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch p := payload.(type) {
	case *proto.Compaction:
		t.compactions++
		if p.TokensBefore > p.TokensAfter {
			t.tokensCompacted += p.TokensBefore - p.TokensAfter
		}
	case *proto.Recap:
		t.recaps++
		t.entriesRecapped += p.Entries
		t.charsRecapped += p.Chars
	case *proto.ToolResult:
		t.toolResults++
		// The LOD stub's marker, as the TUI reads it.
		if strings.Contains(p.Result, "[") && strings.Contains(p.Result, "characters elided") {
			t.truncated++
		}
	}
}

// snapshot is a copy of the counts.
func (t *ctxTally) snapshot() ctxCounts {
	t.mu.Lock()
	defer t.mu.Unlock()
	return ctxCounts{t.compactions, t.tokensCompacted, t.recaps, t.entriesRecapped, t.charsRecapped, t.toolResults, t.truncated}
}

type ctxCounts struct {
	compactions, tokensCompacted, recaps, entriesRecapped, charsRecapped, toolResults, truncated int
}

// contextView is the bare /context's reply: the window, the system prompt,
// what shaped the context, and the settings in force.
func contextView(h *harness.Harness, t *ctxTally) string {
	return contextText(h.Window(), h.SystemParts(), t.snapshot(), h.ContextStatus())
}

// contextText renders the reply; separate from the harness for its test.
func contextText(w harness.WindowBudget, bd harness.SystemBreakdown, c ctxCounts, settings string) string {
	var b strings.Builder
	row := func(label, value string) { fmt.Fprintf(&b, "\n  %-13s %s", label+":", value) }

	b.WriteString("window")
	if w.Window <= 0 {
		row("size", "not stated — no shaping, and no cap on a response (set it: /context config --max N)")
	} else {
		if w.Prompt > 0 {
			row("used", numfmt.Commaf("%d of %d tokens (%d%%), the last request", w.Prompt, w.Window, w.Prompt*100/w.Window))
		} else {
			row("used", numfmt.Commaf("nothing sent yet, of %d tokens", w.Window))
		}
		p := numfmt.Commaf("%d budget", w.PromptBudget)
		if w.Overhead > 0 {
			p += numfmt.Commaf(", %d of it overhead (schemas + template, once)", w.Overhead)
		}
		row("prompt", p)
		row("response", numfmt.Commaf("%d reserved (cap %d + margin)", w.Reserved, w.Cap))
		if w.Prompt > 0 {
			free := w.Window - w.Prompt
			room := numfmt.Commaf("%d", free)
			if free < w.Reserved {
				room += " — below the response's reservation"
			}
			row("room now", room)
		}
		how := numfmt.Commaf("default, nothing measured yet; %d rounds", w.Rounds)
		if w.Measured {
			how = numfmt.Commaf("measured over %d rounds", w.Rounds)
		}
		row("ratio", fmt.Sprintf("%.2f chars/token (%s)", w.CharsPerToken, how))
		if w.Cuts > 0 {
			cut := numfmt.Commaf("%d ", w.Cuts) + numfmt.Noun(w.Cuts, "reply", "replies") + " stopped for room"
			if w.Folds > 0 {
				cut += numfmt.Commaf(" (%d folded)", w.Folds)
			}
			row("cut short", cut)
		}
	}

	b.WriteString("\n\nsystem prompt")
	if bd.Total <= 0 {
		row("size", "not measured yet")
	} else {
		how := "estimated"
		if bd.Exact {
			how = "counted by the model's tokenizer"
		}
		row("size", numfmt.Commaf("%d tokens with the tool schemas (%s)", bd.Total, how))
		if bd.Prompt > 0 {
			row("prompt", numfmt.Commaf("%d", bd.Prompt))
		}
		if bd.RulesMode != "" {
			row("rules", numfmt.Commaf("%d of the prompt (/rules %s)", bd.Rules, bd.RulesMode))
		}
		for _, p := range bd.Parts {
			row(p.Name, numfmt.Commaf("%d", p.Tokens))
		}
		if bd.Shared > 0 {
			row("tool-use", numfmt.Commaf("%d (provider overhead, shared)", bd.Shared))
		}
	}

	b.WriteString("\n\nshaping (since this engine started)")
	comp := numfmt.Commaf("%d", c.compactions)
	if c.compactions > 0 {
		comp += numfmt.Commaf(", %d tokens saved", c.tokensCompacted)
	}
	row("compactions", comp)
	recap := numfmt.Commaf("%d", c.recaps)
	if c.recaps > 0 {
		recap += numfmt.Commaf(", %d entries, %d chars to disk", c.entriesRecapped, c.charsRecapped)
	}
	row("recaps", recap)
	row("tool results", numfmt.Commaf("%d, %d truncated to a tool-lod stub", c.toolResults, c.truncated))

	b.WriteString("\n\nsettings\n  " + strings.TrimPrefix(settings, "context: "))
	b.WriteString("\n  change: /context config [--max N] [--compact-buffer N] [--tool-lod N] [--recap-nudge N]")
	return b.String()
}
