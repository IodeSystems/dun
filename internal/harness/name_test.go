package harness

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
)

// The name is one side call (kind "name") over the person's first message
// and the latest answer: no turn, nothing added to the conversation.
func TestNameSession_OneSideCall(t *testing.T) {
	parallel(t)
	r := &cannedRephraseRunner{reply: "\"Welcome note.\"\nmore"}
	h := rephraseHarness(t, r)
	h.sideCalls = &sideCallStats{}
	ctx := context.Background()
	if _, err := h.NameSession(ctx); !errors.Is(err, errNothingToName) || r.called != 0 {
		t.Fatalf("before a message: %v, %d calls", err, r.called)
	}
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "n", Kind: agent.KindUser, Content: "[automatic] servers up"})
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "plan and write a welcome note for drafts"})
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "a1", Kind: agent.KindAssistant, Content: "I proposed welcome.md."})
	before, _ := h.store.Context(ctx, "dun")
	name, err := h.NameSession(ctx)
	if err != nil || name != "Welcome note" {
		t.Fatalf("name %q, %v", name, err)
	}
	if r.called != 1 || len(r.seen) != 1 {
		t.Fatalf("%d calls, %d messages", r.called, len(r.seen))
	}
	q := r.seen[0].Content
	if !strings.HasPrefix(q, nameInstruction) || !strings.Contains(q, "plan and write a welcome note") || !strings.Contains(q, "I proposed welcome.md.") || strings.Contains(q, "servers up") {
		t.Fatalf("the call quotes the wrong words: %q", q)
	}
	if h.SideCalls()["name"]["calls"] != 1 {
		t.Errorf("side calls = %v", h.SideCalls())
	}
	after, _ := h.store.Context(ctx, "dun")
	if len(after) != len(before) {
		t.Fatalf("the conversation grew: %d → %d entries", len(before), len(after))
	}
}

func TestNameOf(t *testing.T) {
	for in, want := range map[string]string{
		"Welcome note":                    "Welcome note",
		"\n  **Fix login bug.**  \n":      "Fix login bug",
		"Name: Drafts welcome":            "Drafts welcome",
		"“Release   notes”":               "Release notes",
		strings.Repeat("word ", 20) + "!": "word word word word word word word word",
		"":                                "",
	} {
		if got := nameOf(in); got != want {
			t.Errorf("nameOf(%q) = %q, want %q", in, got, want)
		}
	}
}
