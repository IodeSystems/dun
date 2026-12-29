package harness

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/proto"
)

// An older engine's in-process child's id is <parent>.<n> (childid.go): the
// one read of the shape (proto.ParseChildSession) and its transcript.
func TestChildID_Address(t *testing.T) {
	if got := proto.ChildSession("20261217-010203", 5); got != "20261217-010203.5" {
		t.Errorf("ChildSessionID = %q", got)
	}
	for _, c := range []struct {
		id     string
		parent string
		n      int
		ok     bool
	}{
		{"20261217-010203.5", "20261217-010203", 5, true},
		{"20261217-010203-2.12", "20261217-010203-2", 12, true},
		{"20261217-010203", "", 0, false},
		{"20261217-010203.0", "", 0, false},    // children count from 1
		{"a.1.2", "", 0, false},                // one level
		{"dun#3.5", "", 0, false},              // an address, not a session id (proto.ParseAddress)
		{"20261217-010203#5", "", 0, false},    // the old alias is the address parser's
		{"20261217-010203.sub5", "", 0, false}, // the file's name, not the id
	} {
		p, n, ok := proto.ParseChildSession(c.id)
		if p != c.parent || n != c.n || ok != c.ok {
			t.Errorf("proto.ParseChildSession(%q) = %q %d %v, want %q %d %v", c.id, p, n, ok, c.parent, c.n, c.ok)
		}
	}
	// A child's transcript is the file children have always had.
	if got := filepath.Base(SessionFile(t.TempDir(), "s.3")); got != "s.sub3.jsonl" {
		t.Errorf("SessionFile(s.3) = %q, want s.sub3.jsonl", got)
	}
}

// costedRound is a model round that replies with text and reports a cost.
func costedRound(text string, amount float64, currency string) roundFn {
	return func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		out <- llm.StreamChunk{Content: text}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{Cost: llm.Cost{Amount: amount, Currency: currency, Reported: true}}}
	}
}

// A sub-agent's spawn is refused with the way on: a sub-plan.
func TestChildHost_SpawnRefusedSaysSubPlan(t *testing.T) {
	if r := depthRefusal(); !strings.Contains(r, "does not launch sub-agents") || !strings.Contains(r, "Write a sub-plan instead") {
		t.Errorf("refusal: %s", r)
	}
}
