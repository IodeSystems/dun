package main

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/proto"
)

// The person's answer as dund's work item (CapAnswerItems;
// docs/notes/work-queue-pull.md "Sent means kept"): the result of the
// question's call commits it; an answer to no open question commits by a
// mark line, and the log says so.

// askRunner asks the person once (dunctl ask, which dun runs as
// ask_user), then ends each turn with text.
type askRunner struct {
	mu    sync.Mutex
	calls [][]llm.Message
}

func (r *askRunner) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	i := len(r.calls)
	r.calls = append(r.calls, append([]llm.Message(nil), msgs...))
	r.mu.Unlock()
	out := make(chan llm.StreamChunk, 3)
	if i == 0 {
		tc := &llm.ToolCall{ID: "call_ask"}
		tc.Function.Name = "bash"
		tc.Function.Arguments = `{"command":"dunctl ask \"Which db?\" --option Postgres --pros p --cons c --risks none --option SQLite --pros p --cons c --risks none --recommend SQLite --tldr t --why w --file f.go"}`
		out <- llm.StreamChunk{ToolCall: tc}
	} else {
		out <- llm.StreamChunk{Content: "done"}
	}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	close(out)
	return out, nil
}

// The answer item to the open question is the call's result: its record
// line carries the id, and the next Next names it.
func TestPull_AnAnswerItemIsCommittedOnTheCallsResult(t *testing.T) {
	home := t.TempDir()
	g := newPullRig(t, home, &askRunner{})
	g.next("the first Next", anyNext)
	g.item("w1", &proto.User{Content: "ask me"})
	ask := g.waitFor("the question", isType("ask"))
	g.item("p1", &proto.Answer{Value: "SQLite", AskID: ask["ask_id"].(string)})
	g.waitFor("its turn's end", isType("done"))
	g.next("the Next naming p1", func(n map[string]any) bool { return n["last"] == "p1" })
	ids, lines := recordItems(home)
	var on string
	for i, id := range ids {
		if id == "p1" {
			on = lines[i]
		}
	}
	if !strings.Contains(on, "call_ask") {
		t.Fatalf("p1 is not on the call's result: %v %v", ids, lines)
	}
}

// An answer item to no open question commits by a mark line, and the
// session's log says the question was no longer open.
func TestPull_AnAnswerItemToNoQuestionIsCommittedAndSaid(t *testing.T) {
	home := t.TempDir()
	r := &askRunner{}
	g := newPullRig(t, home, r)
	g.next("the first Next", anyNext)
	g.item("p2", &proto.Answer{Value: "late", AskID: "gone"})
	g.waitFor("the log's line", func(ev map[string]any) bool {
		return ev["type"] == "notification" && ev["text"] == answerNotOpen
	})
	g.next("the Next naming p2", func(n map[string]any) bool { return n["last"] == "p2" })
	r.mu.Lock()
	calls := len(r.calls)
	r.mu.Unlock()
	if ids, _ := recordItems(home); calls != 0 || len(ids) != 1 || ids[0] != "p2" {
		t.Fatalf("model calls %d, ledger %v: want none, [p2]", calls, ids)
	}
}

// A second answer to a question already answered commits by a mark line,
// and the log says it was already answered.
func TestPull_AnAnswerItemToAnAnsweredQuestionIsSaid(t *testing.T) {
	home := t.TempDir()
	g := newPullRig(t, home, &askRunner{})
	g.next("the first Next", anyNext)
	g.item("w1", &proto.User{Content: "ask me"})
	ask := g.waitFor("the question", isType("ask"))
	id := ask["ask_id"].(string)
	g.item("p1", &proto.Answer{Value: "SQLite", AskID: id})
	g.waitFor("its turn's end", isType("done"))
	g.next("the Next naming p1", func(n map[string]any) bool { return n["last"] == "p1" })
	g.item("p2", &proto.Answer{Value: "Postgres", AskID: id})
	g.waitFor("the log's line", func(ev map[string]any) bool {
		return ev["type"] == "notification" && ev["text"] == answerClosed
	})
	g.next("the Next naming p2", func(n map[string]any) bool { return n["last"] == "p2" })
}

// Two questions open at once (a command's form beside the turn's
// question): each answer finds its own, and closing one leaves the other.
func TestOpenAsks_TwoOpenEachFindsItsAnswer(t *testing.T) {
	in := &inputStream{}
	doneA := in.opened("a", "call_a")
	doneB := in.opened("b", "")
	in.mu.Lock()
	callA, okA := in.openFor(proto.Answer{AskID: "a"})
	_, okB := in.openFor(proto.Answer{AskID: "b"})
	_, okNone := in.openFor(proto.Answer{}) // no id, two open: neither's
	in.mu.Unlock()
	if !okA || callA != "call_a" || !okB || okNone {
		t.Fatalf("a %v %q, b %v, no id %v", okA, callA, okB, okNone)
	}
	doneB()
	in.mu.Lock()
	callA, okA = in.openFor(proto.Answer{AskID: "a"})
	_, okB = in.openFor(proto.Answer{AskID: "b"})
	closedB := in.wasClosed("b")
	in.mu.Unlock()
	if !okA || callA != "call_a" || okB || !closedB {
		t.Fatalf("after b closed: a %v %q, b open %v, b closed %v", okA, callA, okB, closedB)
	}
	doneA()
}
