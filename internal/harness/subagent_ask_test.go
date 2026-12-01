package harness

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// A child asks its parent by ENDING its turn with the question (USER
// 2026-10-27). These tests spawn a real child on a scripted model: the turn
// end is the only delivery path, so it has to be the real one.

// textRound is a model round that replies with text and calls nothing.
func textRound(text string) roundFn {
	return func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		out <- llm.StreamChunk{Content: text}
		out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	}
}

// startParentOf starts a root harness whose children run on child.
func startParentOf(t *testing.T, child *scriptRunner) *Harness {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	dir := t.TempDir()
	h, err := Start(context.Background(), Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: &scriptRunner{},
		ClientFor:   func(string, string) (ChildClient, error) { return ChildClient{Runner: child}, nil },
		SessionFile: filepath.Join(dir, "s.jsonl"), Exec: &HostShell{Dir: dir}, Lean: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func spawnKid(t *testing.T, h *Harness, prompt string) *subAgent {
	t.Helper()
	sa, err := h.spawnAgent(context.Background(), prompt, "", "kid", "", "")
	if err != nil {
		t.Fatal(err)
	}
	return sa
}

func toolNamesOf(h *Harness) []string {
	var out []string
	for _, d := range h.Session.Tools {
		out = append(out, d.Function.Name)
	}
	return out
}

// The whole exchange: the child's turn ends with a question, the question
// reaches the parent as a notification, the parent's tell starts the child's
// next turn, and the child sees the answer with its context intact.
func TestSubAgent_QuestionIsATurnEndAndTellAnswersIt(t *testing.T) {
	var second []llm.Message
	child := &scriptRunner{rounds: []roundFn{
		textRound("Which season should the haiku be about?"),
		func(ctx context.Context, msgs []llm.Message, out chan<- llm.StreamChunk) {
			second = msgs
			textRound("Snow on the pine")(ctx, msgs, out)
		},
	}}
	h := startParentOf(t, child)
	sa := spawnKid(t, h, "write a haiku; ask your parent which season first")
	waitIdle(t, sa)

	var note string
	for _, n := range h.notes() {
		if strings.Contains(n, "agent #1 is idle") {
			note = n
		}
	}
	if !strings.Contains(note, "Which season should the haiku be about?") {
		t.Fatalf("the parent must get the question's text, not just 'idle': %q", note)
	}
	if !strings.Contains(note, `agent({id:1, tell:"…"})`) {
		t.Errorf("the notification must say how to answer: %q", note)
	}

	if out := agentOp(h, sa.num, "winter", "", false, false); !strings.Contains(out, "Told agent #1") {
		t.Fatalf("tell must start the next turn: %s", out)
	}
	waitIdle(t, sa)
	if out := sa.report(); !strings.Contains(out, "Snow on the pine") {
		t.Fatalf("its report must carry the next turn's answer: %s", out)
	}
	if len(second) == 0 {
		t.Fatal("the child never ran a second turn")
	}
	if last := second[len(second)-1]; last.Role != "user" || !strings.Contains(last.Content, "winter") {
		t.Errorf("the child's next message must be the answer, got %s: %q", last.Role, last.Content)
	}
	if !strings.Contains(sentText(second), "Which season should the haiku be about?") {
		t.Errorf("the child must keep its context across the answer: %s", sentText(second))
	}
}
