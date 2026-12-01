package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/memory"
)

// forkRunner answers a fork with a dunctl memory add and one other bash call.
type forkRunner struct {
	prefixRunner
	opts []*llm.ChatOpts
}

func (r *forkRunner) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.opts = append(r.opts, opts)
	if len(r.msgs) == 0 {
		return r.prefixRunner.ChatStream(ctx, msgs, tools, opts)
	}
	r.msgs = append(r.msgs, msgs)
	r.tools = append(r.tools, tools)
	ch := make(chan llm.StreamChunk, 4)
	call := func(id, cmd string) *llm.ToolCall {
		tc := &llm.ToolCall{ID: id}
		tc.Function.Name, tc.Function.Arguments = "bash", `{"command":`+jsonString(cmd)+`}`
		return tc
	}
	ch <- llm.StreamChunk{ToolCall: call("a", "touch /tmp/dun-fork-must-not-run")}
	ch <- llm.StreamChunk{ToolCall: call("b", `dunctl memory add "The user wants fragments, not prose."`)}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

// The fork starts with the turn's prefix, forces bash, and runs only the
// dunctl memory add — every tool rides along for the cache, no other call
// may run.
func TestRemember_ForksWithTheTurnsPrefixAndRunsOnlyMemory(t *testing.T) {
	h, _, _ := leanMemHarness(t)
	r := &forkRunner{}
	h.Session.Runner = r
	ctx := context.Background()
	_ = h.store.Append(ctx, h.Session.SessionID, agent.Entry{ID: "u1", Kind: agent.KindUser, Content: "short answers please"})
	if _, err := h.Session.Turn(ctx); err != nil {
		t.Fatal(err)
	}

	out, err := h.Remember(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "saved ") || !strings.Contains(out, "not run") {
		t.Errorf("want the memory call's result and the other call refused, got %q", out)
	}
	turn, fork := r.msgs[0], r.msgs[1]
	if len(fork) != len(turn)+2 { // + the turn's reply + the instruction
		t.Fatalf("fork has %d messages, turn %d", len(fork), len(turn))
	}
	for i := range turn {
		if fork[i].Role != turn[i].Role || fork[i].Content != turn[i].Content {
			t.Errorf("message %d differs from the turn's", i)
		}
	}
	if len(r.tools[1]) != len(h.Session.Tools) {
		t.Errorf("fork sent %d tools; the cache needs all %d", len(r.tools[1]), len(h.Session.Tools))
	}
	if got := r.opts[1].ToolChoice; !strings.Contains(got, `"name":"bash"`) {
		t.Errorf("tool_choice %q does not force bash", got)
	}
}

// No RagLink is DUN_MEMORY=0: /rag on would not help, so it is not named.
func TestRemember_NeedsTheProjectIndex(t *testing.T) {
	h := newNoteHarness(t)
	if _, err := h.Remember(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "DUN_MEMORY=0") {
		t.Errorf("want a pointer to DUN_MEMORY=0, got %v", err)
	}
}

func TestRaglitStoreFlags_KeepsTheStoreNotTheIndex(t *testing.T) {
	got := strings.Join(raglitStoreFlags([]string{"serve", "--project", "dun", "--index", "dun-main"}), " ")
	if got != "--project dun" {
		t.Errorf("daemon config: got %q", got)
	}
	got = strings.Join(raglitStoreFlags([]string{"serve", "--embedded", "--home=/h", "--index", "m0", "--embed"}), " ")
	if got != "--embedded --home=/h" {
		t.Errorf("embedded config: got %q", got)
	}
}

// testNotes is a notes store with no index, in a temp DUN_HOME.
func testNotes(t *testing.T) *memory.Store {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	return memory.NotesFor(nil, t.TempDir())
}
